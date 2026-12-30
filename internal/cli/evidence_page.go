package cli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/review"
)

// Leave room for JSON-RPC, its bounded request ID, a second copy of the
// payload as escaped text, and a trailing newline.
const fullPageBytes = 224 << 10

type evidencePage struct {
	Version   int             `json:"schemaVersion"`
	ResultID  string          `json:"resultId"`
	SessionID string          `json:"sessionId,omitempty"`
	ReportID  string          `json:"reportId,omitempty"`
	Coverage  *pageCoverage   `json:"coverage,omitempty"`
	Verdict   string          `json:"verdict,omitempty"`
	Sections  []string        `json:"sections"`
	Total     int             `json:"total"`
	Returned  int             `json:"returned"`
	Omitted   int             `json:"omitted"`
	Cursor    string          `json:"cursor,omitempty"`
	Records   []review.Record `json:"records"`
}

type pageCoverage struct {
	Packages    int `json:"packages"`
	Incomplete  int `json:"incomplete"`
	Selected    int `json:"selected"`
	Skipped     int `json:"skipped"`
	Warnings    int `json:"warnings"`
	Limitations int `json:"limitations"`
}

func coverageSummary(stats analyzer.ExecutionStats, limits []string) *pageCoverage {
	c := &pageCoverage{Packages: len(stats.Packages), Selected: len(stats.SelectedChecks), Skipped: len(stats.SkippedChecks), Warnings: len(stats.Warnings), Limitations: len(limits)}
	for _, p := range stats.Packages {
		if !p.TypeComplete {
			c.Incomplete++
		}
	}
	return c
}

func queryDigest(v any) string {
	data, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(data))[:24]
}

type pageOptions struct {
	view, sections, cursor string
	limit, budget          int
}

func pageSettings(view, sections, cursor string, limit, tokens, maxBytes int) (pageOptions, error) {
	var budget int
	switch view {
	case "", "summary":
		budget = 1000
	case "detail":
		budget = 2500
	case "full":
		budget = fullPageBytes
	default:
		return pageOptions{}, errors.New("view must be summary, detail or full")
	}
	// One token per UTF-8 byte is a conservative upper bound for byte-level BPE.
	for _, n := range []int{tokens, maxBytes} {
		if n > 0 {
			budget = min(n, budget)
		}
	}
	if limit == 0 || limit < -1 {
		return pageOptions{}, errors.New("limit must be positive")
	}
	return pageOptions{view, sections, cursor, limit, budget}, nil
}

func (opts pageOptions) start(id string, total int) (int, error) {
	if opts.cursor == "" {
		return 0, nil
	}
	key, raw, _ := strings.Cut(opts.cursor, ":")
	start, err := strconv.Atoi(raw)
	if key != id || err != nil || start < 0 || start >= total {
		return 0, errors.New("stale or invalid cursor, restart the query")
	}
	return start, nil
}

// Split a large composite into independently meaningful JSON-pointer fields.
// One very long scalar is represented as ordered, lossless string parts.
func splitRecord(row review.Record, maxBytes int) ([]review.Record, error) {
	data, err := json.Marshal(row)
	if err != nil {
		return nil, err
	}
	if len(data) <= maxBytes {
		return []review.Record{row}, nil
	}
	var v any
	b, err := json.Marshal(row.Value)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if err = d.Decode(&v); err != nil {
		return nil, err
	}
	return splitFields(row, v, maxBytes)
}

func splitFields(row review.Record, v any, maxBytes int) ([]review.Record, error) {
	var out []review.Record
	var visit func(string, any) error
	visit = func(path string, value any) error {
		part := review.Record{Section: row.Section, Ref: row.Ref + path, Value: value}
		encoded, e := json.Marshal(part)
		if e != nil {
			return e
		}
		if len(encoded) <= maxBytes {
			out = append(out, part)
			return nil
		}
		switch t := value.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(t)) {
				name := strings.NewReplacer("~", "~0", "/", "~1").Replace(k)
				if e = visit(path+"/"+name, t[k]); e != nil {
					return e
				}
			}
		case []any:
			for i, x := range t {
				if e = visit(path+"/"+strconv.Itoa(i), x); e != nil {
					return e
				}
			}
		case string:
			runes := []rune(t)
			// Six JSON bytes per rune covers control characters and HTML escaping.
			part.Value = ""
			empty, _ := json.Marshal(part)
			step := (maxBytes - len(empty) - 32) / 6
			if step < 1 || len(runes) == 0 {
				return errors.New("budget too small for evidence reference, increase maxBytes or view")
			}
			for i := 0; i < len(runes); i += step {
				p := runes[i:min(i+step, len(runes))]
				out = append(out, review.Record{Section: row.Section, Ref: part.Ref + "/@part/" + strconv.Itoa(i), Value: string(p)})
			}
		default:
			return errors.New("budget too small for one evidence field")
		}
		if len(out) == 0 {
			return errors.New("budget too small for evidence")
		}
		return nil
	}
	err := visit("", v)
	return out, err
}

func preparePage(meta evidencePage, rows []review.Record, opts pageOptions) (evidencePage, error) {
	selected, sections, err := review.SelectRecords(rows, opts.sections)
	if err != nil {
		return meta, err
	}
	meta.Version = 1
	meta.Sections = append([]string{}, sections...)
	meta.Records = []review.Record{}
	// Reserve enough digits for the counts and the largest continuation offset.
	meta.Total, meta.Returned, meta.Omitted = 999999999, 999999999, 999999999
	meta.Cursor = meta.ResultID + ":999999999"
	header, _ := json.Marshal(meta)
	room := opts.budget - len(header)
	if room < 80 {
		return meta, fmt.Errorf("response budget is too small, allow at least %d bytes", len(header)+80)
	}
	for _, row := range selected {
		parts, e := splitRecord(row, room)
		if e != nil {
			return meta, e
		}
		meta.Records = append(meta.Records, parts...)
	}
	meta.Total = len(meta.Records)
	return meta, nil
}

func (p evidencePage) page(opts pageOptions) (evidencePage, error) {
	start, err := opts.start(p.ResultID, p.Total)
	if err != nil {
		return p, err
	}
	all := p.Records
	p.Records = []review.Record{}
	header, _ := json.Marshal(p)
	remaining := opts.budget - len(header)
	for _, r := range all[start:] {
		if opts.limit > 0 && len(p.Records) >= opts.limit {
			break
		}
		data, e := json.Marshal(r)
		if e != nil {
			return p, e
		}
		if len(data) > remaining {
			break
		}
		remaining -= len(data) + 1
		p.Records = append(p.Records, r)
	}
	p.Returned = len(p.Records)
	p.Omitted = p.Total - p.Returned
	p.Cursor = ""
	if next := start + p.Returned; next < p.Total {
		if next == start {
			return p, errors.New("budget too small for a complete record")
		}
		p.Cursor = p.ResultID + ":" + strconv.Itoa(next)
	}
	return p, nil
}
