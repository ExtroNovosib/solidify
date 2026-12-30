package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/report"
	"github.com/ExtroNovosib/solidify/internal/review"
)

type evidenceResult struct {
	meta                evidencePage
	rows                []review.Record
	legacy              any
	entries             map[string]any
	lease, from, commit string
}

func (r *evidenceResult) add(section, ref string, value any) {
	r.rows = append(r.rows, review.Record{Section: section, Ref: ref, Value: value})
}

func mcpPageArgs(args map[string]string) (pageOptions, error) {
	tokens, _ := strconv.Atoi(args["maxTokens"])
	size, _ := strconv.Atoi(args["maxBytes"])
	limit := -1
	if v := args["limit"]; v != "" {
		limit, _ = strconv.Atoi(v)
	}
	return pageSettings(args["view"], args["sections"], args["cursor"], limit, tokens, size)
}

func pageKey(tool string, args map[string]string, withSince bool) string {
	q := maps.Clone(args)
	delete(q, "cursor")
	if !withSince {
		delete(q, "since")
	}
	return queryDigest([]any{tool, q})
}

func (w *mcpWorkspace) call(ctx context.Context, name string, args map[string]string) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	po, err := mcpPageArgs(args)
	if err != nil {
		return nil, err
	}
	o := w.options
	o.ctx = ctx
	o.relationships = true
	o.session = w.acquire()
	defer w.release(o.session)
	if name == "get_affected_tests" {
		o.includeTests = true
	}
	p, err := w.policy(o)
	if err != nil {
		return nil, err
	}
	stamp, err := w.requestStamp(p.options, args)
	if err != nil {
		return nil, err
	}
	if po.cursor != "" {
		return w.continuePage(name, args, po, stamp)
	}
	r := evidenceResult{entries: map[string]any{}}
	delivered := false
	defer func() {
		if !delivered && r.lease != "" {
			w.state.release(r.lease)
		}
	}()
	if err = w.collect(ctx, name, args, p, stamp, &r); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if end, e := w.requestStamp(p.options, args); e != nil {
		return nil, e
	} else if end != stamp {
		return nil, errors.New("inputs changed during analysis, rerun the request")
	}
	return w.deliver(name, args, po, stamp, r, &delivered)
}

func (w *mcpWorkspace) deliver(name string, args map[string]string, po pageOptions, stamp string, r evidenceResult, delivered *bool) (any, error) {
	var err error
	var value any
	if r.legacy != nil && !slices.ContainsFunc(pageKeys, func(k string) bool { return args[k] != "" }) && legacyFits(r.legacy) {
		value = r.legacy
	} else {
		value, err = w.firstPage(name, args, po, stamp, r)
		if err != nil {
			return nil, err
		}
	}
	if len(r.entries) == 0 && r.lease == "" {
		return value, nil
	}
	result, err := w.state.stage(value, r.lease, r.entries)
	*delivered = err == nil
	return result, err
}

// Saved evidence and patch files are separate from Go's source generation.
func (w *mcpWorkspace) requestStamp(o checkOptions, args map[string]string) (string, error) {
	stamp, err := watchSnapshot(o)
	if err != nil {
		return "", err
	}
	var files []string
	if raw := args["candidates"]; raw != "" {
		if json.Unmarshal([]byte(raw), &files) != nil || len(files) > 16 {
			return "", errors.New("expected at most sixteen patch files")
		}
	}
	for _, name := range append(files, args["report"], args["before"]) {
		if name == "" {
			continue
		}
		sum, e := mcpRead(w.root, name, func(src io.Reader) (string, error) {
			h := sha256.New()
			_, copyErr := io.Copy(h, src)
			return fmt.Sprintf("%x", h.Sum(nil)), copyErr
		})
		if e != nil {
			return "", e
		}
		stamp += sum
	}
	return stamp, nil
}

func legacyFits(value any) bool {
	result := mcpResult(value, nil)
	b, err := json.Marshal(result)
	return err == nil && len(b) < mcpResultLimit-256 && result["isError"] != true
}

func (w *mcpWorkspace) firstPage(name string, args map[string]string, po pageOptions, stamp string, r evidenceResult) (evidencePage, error) {
	id := rand.Text()
	r.meta.ResultID = id
	rows := r.rows
	if since := args["since"]; since != "" && (name != "review_changes" || since != "previous") {
		last, e := retainedValue[savedPage](&w.state, since, false)
		if e != nil {
			return evidencePage{}, e
		}
		if last.Query != pageKey(name, args, false) {
			return evidencePage{}, errors.New("since requires a previous result for the same query")
		}
		rows = review.Delta(last.Rows, rows)
	}
	full, err := preparePage(r.meta, rows, po)
	if err != nil {
		return evidencePage{}, err
	}
	r.entries[id] = savedPage{Page: full, Rows: r.rows, Query: pageKey(name, args, false), CursorKey: pageKey(name, args, true), Stamp: stamp, From: r.from, Commit: r.commit}
	return full.page(po)
}

func (w *mcpWorkspace) continuePage(name string, args map[string]string, po pageOptions, stamp string) (any, error) {
	id, _, _ := strings.Cut(po.cursor, ":")
	saved, err := retainedValue[savedPage](&w.state, id, false)
	if err != nil {
		return nil, err
	}
	if saved.CursorKey != pageKey(name, args, true) {
		return nil, errors.New("cursor belongs to a different query")
	}
	if saved.From != "" {
		rev, e := w.revision(saved.From)
		if e != nil || rev.commit != saved.Commit {
			return nil, errors.New("stale revision, restart the query")
		}
	}
	if stamp != saved.Stamp {
		return nil, errors.New("stale workspace, restart the query")
	}
	return saved.Page.page(po)
}

func (w *mcpWorkspace) collect(ctx context.Context, name string, args map[string]string, p checkPolicy, stamp string, r *evidenceResult) error {
	switch name {
	case "get_finding", "get_related_findings", "suggest_refactoring":
		return w.finding(name, args, r)
	case "verify_changes":
		before, e := mcpRead(w.root, args["before"], report.ReadSnapshot)
		if e != nil {
			return e
		}
		after, e := captureSnapshot(p, w.build)
		if e != nil {
			return e
		}
		v, e := compareSnapshots(before, after, args["focus"])
		if e != nil {
			return e
		}
		r.legacy = v
		r.verification(v)
	case "check_changes":
		return w.changes(ctx, p, args, r)
	case "begin_review", "review_changes", "review_symbol", "compare_candidates", "finish_review":
		return w.sessionReview(ctx, name, args, p, r)
	default:
		return w.inspect(ctx, name, args, p, stamp, r)
	}
	return nil
}

func (w *mcpWorkspace) inspect(ctx context.Context, name string, args map[string]string, p checkPolicy, stamp string, r *evidenceResult) error {
	a, key, err := w.sharedContext(ctx, p, stamp)
	if err != nil {
		return err
	}
	if name == "get_architecture_context" || name == "get_interface_usage" {
		kind := args["kind"]
		if name == "get_interface_usage" {
			kind = "interface"
		}
		a.Index, err = a.Index.Select(kind, args["name"])
		if err != nil {
			return err
		}
		r.legacy = a
		r.rows = contextRecords(a, args["view"] == "" || args["view"] == "summary")
	} else {
		q, e := w.selectQuery(p, a, name, args, r)
		if e != nil {
			return e
		}
		r.rows, err = w.cache.project(key, a, q)
		if err != nil {
			return err
		}
	}
	r.meta.Coverage = coverageSummary(a.Coverage, a.Index.Limitations)
	return nil
}

func sourceDelta(a, b map[string]string) []string {
	files := []string{}
	for f, d := range a {
		if b[f] != d && strings.HasSuffix(f, ".go") {
			files = append(files, f)
		}
	}
	for f := range b {
		if _, ok := a[f]; !ok && strings.HasSuffix(f, ".go") {
			files = append(files, f)
		}
	}
	slices.Sort(files)
	return files
}

func (w *mcpWorkspace) finding(name string, args map[string]string, r *evidenceResult) error {
	saved, err := w.lookup(args["report"], args["reportId"])
	if err != nil {
		return err
	}
	if id := args["reportId"]; id != "" {
		entry, e := retainedValue[mcpReview](&w.state, id, false)
		if e != nil {
			return e
		}
		r.from, r.commit = entry.Review.Revision, entry.commit
	}
	value, err := mcpExplain(saved, name, args["fingerprint"])
	if err != nil {
		return err
	}
	r.legacy = value
	r.meta.Coverage = coverageSummary(saved.Stats, nil)
	if name == "suggest_refactoring" {
		alternatives, e := review.Alternatives(report.Snapshot{Review: saved}, args["fingerprint"])
		if e != nil {
			return e
		}
		for _, a := range alternatives {
			r.add("alternatives", a.Fingerprint, a)
		}
	}
	r.add("finding", args["fingerprint"], value)
	return nil
}

func (w *mcpWorkspace) changes(ctx context.Context, p checkPolicy, args map[string]string, r *evidenceResult) error {
	value, err := w.check(ctx, p, args["mode"], args["from"])
	if err != nil {
		return err
	}
	r.legacy = value
	r.from = args["from"]
	switch v := value.(type) {
	case mcpReview:
		r.commit = v.commit
		r.meta.ReportID = v.ID
		r.entries[v.ID] = v
		r.meta.Coverage = coverageSummary(v.Review.Stats, nil)
		for _, f := range v.Review.Findings {
			r.add("findings", f.Fingerprint, f)
		}
		r.add("coverage", "execution", v.Review.Stats)
	case report.Verification:
		rev, e := w.revision(r.from)
		if e != nil {
			return e
		}
		r.commit = rev.commit
		r.verification(v)
	}
	return nil
}

func (w *mcpWorkspace) selectQuery(p checkPolicy, a architectureContext, name string, args map[string]string, r *evidenceResult) (review.QueryOptions, error) {
	var err error
	cmd := queryCommands[name]
	if cmd == "" {
		return review.QueryOptions{}, fmt.Errorf("unknown tool %q", name)
	}
	o := p.options
	o.symbol, o.file, o.pkg, o.from, o.operation = args["symbol"], args["file"], args["package"], args["from"], args["operation"]
	o.line, _ = strconv.Atoi(args["line"])
	o.includeGenerated, o.includeVendor = args["includeGenerated"] == "true", args["includeVendor"] == "true"
	q := queryOptions(cmd, o)
	if id := args["sessionId"]; id != "" {
		if o.from != "" || o.file != "" || o.symbol != "" || o.line != 0 {
			return q, errors.New("choose only sessionId or a selector")
		}
		s, e := retainedValue[reviewSession](&w.state, id, false)
		if e != nil {
			return q, e
		}
		base := p
		base.options.includeTests = w.options.includeTests
		base.config.IncludeTests = w.options.includeTests
		now, e := captureSnapshot(base, w.build)
		if e != nil {
			return q, e
		}
		q.ChangedFiles = sourceDelta(s.Initial.Sources, now.Sources)
	} else if e := validateSelector(cmd, o); e != nil {
		return q, e
	}
	if o.from != "" {
		rev, e := w.revision(o.from)
		if e != nil {
			return q, e
		}
		r.from, r.commit = o.from, rev.commit
		q.ChangedFiles, err = queryChanges(rev, a.workspace)
		if err != nil {
			return q, err
		}
	}
	return q, nil
}
