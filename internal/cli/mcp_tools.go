package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/report"
)

type mcpWorkspace struct {
	root     *os.Root
	options  checkOptions
	build    BuildInfo
	mu       sync.Mutex
	sessions []*analyzer.WorkspaceSession
	latest   mcpReview
}

type mcpReview struct {
	ID            string             `json:"reportId"`
	Review        report.AgentReview `json:"review"`
	stamp, commit string
}

// Each concurrent scan exclusively owns its incremental state. Reuse
// the most recently released session for sequential requests.
func (w *mcpWorkspace) acquire() *analyzer.WorkspaceSession {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := len(w.sessions); n > 0 {
		s := w.sessions[n-1]
		w.sessions = w.sessions[:n-1]
		return s
	}
	return new(analyzer.WorkspaceSession)
}

func (w *mcpWorkspace) release(s *analyzer.WorkspaceSession) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sessions = append(w.sessions, s)
}

func (w *mcpWorkspace) call(ctx context.Context, name string, args map[string]string) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch name {
	case "get_finding", "get_related_findings", "suggest_refactoring":
		review, err := w.lookup(args["report"], args["reportId"])
		if err != nil {
			return nil, err
		}
		return mcpExplain(review, name, args["fingerprint"])
	}
	opts := w.options
	opts.ctx = ctx
	opts.session = w.acquire()
	defer w.release(opts.session)
	opts.relationships = true
	// Resolve policy again on every call, including after a file is created or removed.
	file, err := analyzer.FindConfigForTargets(opts.paths)
	if err != nil {
		return nil, err
	}
	if file != "" {
		resolved, e := filepath.EvalSymlinks(file)
		if e != nil || filepath.Dir(resolved) != w.root.Name() {
			return nil, errors.New("configuration must be inside the declared workspace root")
		}
		opts.configPath = resolved
	}
	policy, err := resolveCheckPolicy(opts, w.build)
	if err != nil {
		return nil, err
	}
	switch name {
	case "get_architecture_context":
		return contextReview(policy, w.build, args["kind"], args["name"])
	case "get_interface_usage":
		return contextReview(policy, w.build, "interface", args["name"])
	case "verify_changes":
		before, e := mcpRead(w.root, args["before"], report.ReadSnapshot)
		if e != nil {
			return nil, e
		}
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		after, e := captureSnapshot(policy, w.build)
		if e != nil {
			return nil, e
		}
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		return compareSnapshots(before, after, args["focus"])
	case "check_changes":
		return w.check(ctx, policy, args["mode"], args["from"])
	default:
		return nil, errors.New("unknown tool")
	}
}

func (w *mcpWorkspace) revision(from string) (revision, error) {
	if strings.HasPrefix(from, "-") || strings.ContainsAny(from, " \t:") {
		return revision{}, errors.New("expected a Git revision")
	}
	rev, err := resolveRevision(w.options.paths, from)
	if err != nil {
		return revision{}, err
	}
	if rev.root != w.root.Name() {
		return revision{}, errors.New("use the Git repository root as -root")
	}
	return rev, nil
}

func (w *mcpWorkspace) check(ctx context.Context, p checkPolicy, mode, from string) (any, error) {
	rev, err := w.revision(from)
	if err != nil {
		return nil, err
	}
	switch mode {
	case "impact":
		return impactReview(p, w.build, from)
	case "changed":
		p.options.changedFrom = from
	case "new":
		p.options.newFrom = from
	default:
		return nil, errors.New("expected changed, new or impact")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	// Never issue a live handle for a scan that spanned two workspace states.
	start, err := watchSnapshot(p.options)
	if err != nil {
		return nil, err
	}
	result, err := executeAnalysis(p)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if code := applyLegacyBaselineOptions(p, &result); code >= 0 {
		return nil, fmt.Errorf("baseline check failed (exit %d)", code)
	}
	result.totals.AfterBaseline = len(result.issues)
	if err = restrictNewFindings(p, &result); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	review, err := makeAgentReview(p, result, w.build)
	if err != nil {
		return nil, err
	}
	stamp, err := watchSnapshot(p.options)
	if err != nil {
		return nil, err
	}
	if start != stamp {
		return nil, errors.New("workspace changed during review, retry check_changes")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return mcpReview{ID: rand.Text(), Review: review, stamp: stamp, commit: rev.commit}, nil
}

// Publish in response order. Cancelled or oversized replies must not
// invalidate a handle the client is still using.
func (w *mcpWorkspace) publish(review mcpReview) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.latest = review
}

func (w *mcpWorkspace) lookup(path, id string) (report.AgentReview, error) {
	if path != "" {
		return mcpRead(w.root, path, report.ReadAgentReview)
	}
	w.mu.Lock()
	latest := w.latest
	w.mu.Unlock()
	if id != "" && id == latest.ID {
		opts := w.options
		opts.session = new(analyzer.WorkspaceSession)
		stamp, err := watchSnapshot(opts)
		rev, e := w.revision(latest.Review.Revision)
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.latest.ID != id {
			return report.AgentReview{}, errors.New("stale reportId")
		}
		if err == nil && e == nil && stamp == latest.stamp && rev.commit == latest.commit {
			return latest.Review, nil
		}
		w.latest = mcpReview{}
	}
	return report.AgentReview{}, errors.New("stale or unknown reportId, run check_changes again")
}

func mcpExplain(r report.AgentReview, name, prefix string) (any, error) {
	i, err := r.Lookup(prefix)
	if err != nil {
		return nil, err
	}
	if name == "get_finding" {
		return agentExplanation(r, i), nil
	}
	fp := r.Findings[i].Fingerprint
	groups := r.Related(fp)
	if name == "suggest_refactoring" {
		return mcpObject{"fingerprint": fp, "groups": groups, "guidance": r.Details[fp]}, nil
	}
	keys := map[string]bool{}
	for _, g := range groups {
		for _, key := range g.Fingerprints {
			keys[key] = true
		}
	}
	findings := r.Findings[:0:0]
	for _, f := range r.Findings {
		if keys[f.Fingerprint] {
			findings = append(findings, f)
		}
	}
	return mcpObject{"fingerprint": fp, "groups": groups, "findings": findings}, nil
}

// Only the caller chooses the workspace. Client paths go through os.Root,
// including symlink resolution. Never follow a source path in a saved report.
func mcpRead[T any](root *os.Root, path string, read func(io.Reader) (T, error)) (T, error) {
	var zero T
	const maxBytes = 32 << 20
	if !filepath.IsLocal(path) {
		return zero, errors.New("expected a root-relative path")
	}
	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return zero, errors.New("expected a regular file inside the workspace of at most 32 MiB")
	}
	f, err := root.Open(path)
	if err != nil {
		return zero, err
	}
	defer func() { _ = f.Close() }()
	input := &io.LimitedReader{R: f, N: maxBytes + 1}
	result, err := read(input)
	if input.N == 0 {
		return zero, errors.New("input exceeds 32 MiB")
	}
	return result, err
}
