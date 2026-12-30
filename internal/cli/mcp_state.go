package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ExtroNovosib/solidify/internal/report"
	"github.com/ExtroNovosib/solidify/internal/review"
)

// The transport commits staged state only after writing the entire reply.
type pendingDelivery struct {
	value  any
	finish func(bool)
}

type reviewSession struct {
	Initial report.Snapshot
	Last    *report.Snapshot
	Commit  string
}

type savedPage struct {
	Page                                  evidencePage
	Rows                                  []review.Record
	Query, CursorKey, Stamp, From, Commit string
}

type retained struct {
	id   string
	data any
	size int
	used time.Time
	busy bool
}

type reviewState struct {
	mu                       sync.Mutex
	entries                  map[string]*retained
	ttl                      time.Duration
	capacity, used, reserved int
}

func (s *reviewState) expire(now time.Time) {
	for id, r := range s.entries {
		if !r.busy && now.Sub(r.used) >= s.ttl {
			delete(s.entries, id)
			s.used -= r.size
		}
	}
}

func retainedValue[T any](s *reviewState, id string, lease bool) (T, error) {
	var zero T
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.expire(now)
	r := s.entries[id]
	if r == nil {
		return zero, errors.New("stale, expired or unknown review handle")
	}
	value, ok := r.data.(T)
	if !ok {
		return zero, errors.New("incorrect review handle kind")
	}
	if r.busy {
		return zero, errors.New("review session busy, retry after the current call")
	}
	r.used, r.busy = now, lease
	return value, nil
}

func (s *reviewState) release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.entries[id]; r != nil {
		r.busy = false
	}
}

func (s *reviewState) discard(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.entries[id]; r != nil && !r.busy {
		delete(s.entries, id)
		s.used -= r.size
	}
}

// Reserve before writing so that concurrent responses cannot collectively
// exceed the configured budget. A leased session is replaced atomically.
func (s *reviewState) stage(value any, lease string, entries map[string]any) (any, error) {
	items := make([]*retained, 0, len(entries))
	need := 0
	for id, v := range entries {
		data, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		size := len(data) + len(id)
		items = append(items, &retained{id: id, data: v, size: size})
		need += size
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = map[string]*retained{}
	}
	s.expire(time.Now())
	if old := s.entries[lease]; old != nil {
		need = max(0, need-old.size)
	}
	if s.used+s.reserved+need > s.capacity {
		return nil, fmt.Errorf("review capacity exceeded (%d bytes), retry after expiration or raise -session-mib", s.capacity)
	}
	s.reserved += need
	return pendingDelivery{value: value, finish: func(sent bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.reserved -= need
		if old := s.entries[lease]; old != nil {
			old.busy = false
			if sent {
				s.used -= old.size
				delete(s.entries, lease)
			}
		}
		if sent {
			now := time.Now()
			for _, r := range items {
				r.used = now
				s.entries[r.id] = r
				s.used += r.size
			}
		}
	}}, nil
}
