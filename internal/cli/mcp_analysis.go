package cli

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/ExtroNovosib/solidify/internal/review"
)

// Reuse artifacts only within the same source, policy, build and test
// generation. Compiler state stays exclusively owned by an analyzer session.
type queryCache struct {
	mu          sync.Mutex
	last        time.Time
	remaining   int
	key         string
	value       architectureContext
	projections map[string][]review.Record
	loads       map[string]*contextLoad
}

type contextLoad struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	value   architectureContext
	err     error
}

func (w *mcpWorkspace) sharedContext(ctx context.Context, p checkPolicy, stamp string) (architectureContext, string, error) {
	key := queryDigest([]any{stamp, p.config, p.plan.Identity(), p.options.includeTests, p.options.paths})
	c := &w.cache
	c.mu.Lock()
	if time.Since(c.last) >= w.state.ttl {
		c.value = architectureContext{}
		c.key = ""
		c.projections = nil
	}
	c.last = time.Now()
	if c.key == key {
		value := c.value
		c.mu.Unlock()
		return value, key, nil
	}
	if c.loads == nil {
		c.loads = map[string]*contextLoad{}
	}
	load := c.loads[key]
	if load == nil {
		scan, cancel := context.WithCancel(context.WithoutCancel(ctx))
		load = &contextLoad{done: make(chan struct{}), cancel: cancel}
		c.loads[key] = load
		p.options.ctx = scan
		go w.loadSharedContext(p, key, stamp, load)
	}
	load.waiters++
	c.mu.Unlock()
	select {
	case <-load.done:
		return load.value, key, load.err
	case <-ctx.Done():
		c.mu.Lock()
		load.waiters--
		if load.waiters == 0 && c.loads[key] == load {
			delete(c.loads, key)
			load.cancel()
		}
		c.mu.Unlock()
		return architectureContext{}, "", ctx.Err()
	}
}

func (w *mcpWorkspace) loadSharedContext(p checkPolicy, key, stamp string, load *contextLoad) {
	defer load.cancel()
	p.options.session = w.acquire()
	defer w.release(p.options.session)
	load.value, load.err = loadContext(p)
	if load.err == nil {
		load.err = checkGeneration(p.options, stamp)
	}
	c := &w.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loads[key] == load {
		delete(c.loads, key)
		if load.err == nil {
			data, err := json.Marshal([]any{load.value, load.value.Index.Queries})
			if err == nil && len(data) <= w.state.capacity/3 {
				c.remaining = w.state.capacity/3 - len(data)
				c.last = time.Now()
				c.key, c.value = key, load.value
				c.projections = map[string][]review.Record{}
			}
		}
	}
	close(load.done)
}

func checkGeneration(o checkOptions, stamp string) error {
	now, err := watchSnapshot(o)
	if err != nil {
		return err
	}
	if now != stamp {
		return errors.New("workspace changed during analysis, rerun the request")
	}
	return nil
}

func (c *queryCache) project(key string, a architectureContext, q review.QueryOptions) ([]review.Record, error) {
	id := queryDigest(q)
	c.mu.Lock()
	if rows, ok := c.projections[id]; ok && c.key == key {
		c.mu.Unlock()
		return rows, nil
	}
	c.mu.Unlock()
	rows, err := semanticRecords(a, q)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.key == key && len(c.projections) < 32 && len(rows) <= 256 {
		if _, exists := c.projections[id]; !exists {
			if data, e := json.Marshal(rows); e == nil && len(data) <= c.remaining {
				c.remaining -= len(data)
				c.projections[id] = rows
			}
		}
	}
	c.mu.Unlock()
	return rows, nil
}
