package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/report"
	"github.com/ExtroNovosib/solidify/internal/review"
)

func (r *evidenceResult) verification(v report.Verification) {
	r.meta.Verdict = v.Verdict
	r.meta.Coverage = coverageSummary(v.Coverage, v.Limitations)
	r.add("summary", "verification", mcpObject{"behavior": v.Behavior, "unchanged": v.Unchanged, "changes": len(v.Changes), "risks": len(v.Risks)})
	for _, reason := range v.Reasons {
		r.add("reasons", queryDigest(reason), reason)
	}
	for _, risk := range v.Risks {
		r.add("risks", risk.Key, risk)
	}
	for _, c := range v.Changes {
		r.add("changes", c.Fingerprint, c)
	}
	for _, g := range v.Remaining {
		r.add("remaining", g.Key, g)
	}
	r.add("surface", "API", mcpObject{"added": v.AddedAPI, "removed": v.RemovedAPI})
	r.add("surface", "dependencies", mcpObject{"added": v.AddedDependencies, "removed": v.RemovedDependencies})
	for _, l := range v.Limitations {
		r.add("limitations", queryDigest(l), l)
	}
	r.add("coverage", "execution", v.Coverage)
}

func (w *mcpWorkspace) beginReview(p checkPolicy, from string, r *evidenceResult) error {
	var s reviewSession
	if from != "" {
		rev, e := w.revision(from)
		if e != nil {
			return e
		}
		s.Commit = rev.commit
	} else if rev, e := w.revision("HEAD"); e == nil {
		s.Commit = rev.commit
	}
	initial, err := captureSnapshot(p, w.build)
	if err != nil {
		return err
	}
	initial.Index.Queries = analyzer.QueryIndex{}
	s.Initial = initial
	id := rand.Text()
	r.entries[id] = s
	r.meta.SessionID = id
	r.meta.Coverage = coverageSummary(initial.Review.Stats, initial.Index.Limitations)
	r.add("summary", "initial", mcpObject{"revision": s.Commit, "findings": len(initial.Review.Findings), "sources": len(initial.Sources), "behavior": "untested"})
	for _, f := range initial.Review.Findings {
		r.add("findings", f.Fingerprint, f)
	}
	for _, l := range initial.Index.Limitations {
		r.add("limitations", queryDigest(l), l)
	}
	r.add("coverage", "execution", initial.Review.Stats)
	return nil
}

func (w *mcpWorkspace) sessionReview(ctx context.Context, name string, args map[string]string, p checkPolicy, r *evidenceResult) error {
	p.options.extended = true
	if name == "begin_review" {
		return w.beginReview(p, args["from"], r)
	}
	id := args["sessionId"]
	s, err := retainedValue[reviewSession](&w.state, id, true)
	if err != nil {
		return err
	}
	r.lease = id
	r.meta.SessionID = id
	p.options.focus = args["focus"]
	if name == "finish_review" {
		p.options.changeScope = args["changeScope"]
		if v := args["enforceChanges"]; v != "" {
			p.options.enforceChanges = strings.Split(v, ",")
		}
		p.options.from = s.Commit
		out, code, e := consolidatedReview(p, w.build, s.Initial)
		if e != nil {
			return e
		}
		if code == 2 {
			r.entries[id] = s
		}
		r.consolidated(out)
		return nil
	}
	if name == "compare_candidates" {
		r.entries[id] = s
		return w.comparePatches(ctx, p, s.Initial, args["candidates"], r)
	}
	return w.reviewEdits(name, args, p, s, r)
}

func (w *mcpWorkspace) reviewEdits(name string, args map[string]string, p checkPolicy, s reviewSession, r *evidenceResult) error {
	var policy analyzer.ArchitecturePolicy
	p.options.capturedPolicy = &policy
	current, err := captureSnapshot(p, w.build)
	if err != nil {
		return err
	}
	before := s.Initial
	if args["since"] == "previous" {
		if name != "review_changes" || s.Last == nil {
			return errors.New("no previously delivered change review")
		}
		before = *s.Last
	}
	v, err := compareSnapshots(before, current, p.options.focus)
	if err != nil {
		return err
	}
	if name == "review_symbol" {
		rows, e := review.Query(current.Index, policy, review.QueryOptions{Kind: "edit-context", Name: args["symbol"], IncludeTests: p.options.includeTests})
		if e != nil {
			return e
		}
		r.rows = rows
	} else {
		current.Index.Queries = analyzer.QueryIndex{}
		s.Last = &current
	}
	r.verification(v)
	r.entries[r.lease] = s
	return nil
}

func (r *evidenceResult) consolidated(out report.Consolidated) {
	r.meta.Verdict = out.Verdict
	stages := mcpObject{"check": out.Check.ExitCode, "behavior": out.Behavior, "exitCode": out.ExitCode}
	if out.Verify != nil {
		stages["verify"] = out.Verify.ExitCode
	}
	if out.Impact != nil {
		stages["impact"] = out.Impact.ExitCode
	}
	r.add("summary", "stages", stages)
	if out.Check.Review != nil {
		r.meta.Coverage = coverageSummary(out.Check.Review.Stats, out.Limitations)
	}
	if out.Check.Error != "" {
		r.add("errors", "check", out.Check.Error)
	}
	for _, d := range out.Diagnostics {
		r.add("diagnostics", d.Comparison+"/"+d.ID, d)
	}
	if out.Verify != nil {
		r.add("verify", "snapshot", out.Verify)
	}
	if out.Impact != nil {
		r.add("impact", "revision", out.Impact)
	}
	for _, a := range out.Alternatives {
		r.add("alternatives", a.Fingerprint, a)
	}
	for _, l := range out.Limitations {
		r.add("limitations", queryDigest(l), l)
	}
	r.add("check", "full", out.Check)
}

// Stage validated patch bytes in a private directory. Reopening the supplied
// path directly could race a symlink change after os.Root validation.
func (w *mcpWorkspace) comparePatches(ctx context.Context, p checkPolicy, before report.Snapshot, raw string, r *evidenceResult) error {
	var files []string
	if json.Unmarshal([]byte(raw), &files) != nil || len(files) == 0 || len(files) > 16 {
		return errors.New("supply 1–16 patch files")
	}
	if p.options.focus != "" {
		i, err := before.Review.Lookup(p.options.focus)
		if err != nil {
			return err
		}
		p.options.focus = before.Review.Findings[i].Fingerprint
	}
	dir, err := os.MkdirTemp("", "solidlint-patches-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for i, file := range files {
		data, e := mcpRead(w.root, file, func(src io.Reader) ([]byte, error) { return io.ReadAll(io.LimitReader(src, (16<<20)+1)) })
		if e != nil {
			return e
		}
		if len(data) > 16<<20 {
			return fmt.Errorf("candidate %q exceeds 16 MiB", file)
		}
		dst := filepath.Join(dir, strconv.Itoa(i)+".patch")
		if e = os.WriteFile(dst, data, 0600); e != nil {
			return e
		}
		p.options.candidates = append(p.options.candidates, dst)
	}
	p.options.ranked = true
	outcomes, err := simulate(ctx, p, w.build, before)
	if err != nil {
		return err
	}
	for i := range outcomes {
		outcomes[i].Candidate = files[i]
	}
	r.meta.Coverage = coverageSummary(before.Review.Stats, before.Index.Limitations)
	r.add("ranking", "comparison", rankSimulations(outcomes, p.options.focus))
	for _, c := range outcomes {
		r.add("candidates", c.Candidate, c)
	}
	return nil
}
