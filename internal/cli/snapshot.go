package cli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/baseline"
	"github.com/ExtroNovosib/solidify/internal/report"
)

func reviewCommand(name string) bool {
	return slices.Contains([]string{"snapshot", "verify", "impact", "context", "policy", "simulate", "review"}, name)
}

func (o checkOptions) validateReviewCommand(cmd string) error {
	for _, pair := range [][2]string{{"symbol", "context"}, {"package", "context"}, {"interface", "context"}, {"constructor", "context"}, {"out", "snapshot"}, {"candidate", "simulate"}, {"focus", "verify"}, {"from", "impact"}} {
		if cmd == "review" && (pair[0] == "focus" || pair[0] == "from") || cmd == "simulate" && o.ranked && pair[0] == "focus" {
			continue
		}
		if o.set[pair[0]] && cmd != pair[1] {
			return fmt.Errorf("-%s requires %s", pair[0], pair[1])
		}
	}
	if o.set["before"] && cmd != "verify" && cmd != "simulate" && cmd != "review" {
		return errors.New("-before requires verify, review or simulate")
	}
	if !reviewCommand(cmd) {
		return nil
	}
	for _, key := range []string{"summary", "limit", "max-bytes", "write-baseline", "print-config", "version", "new-from", "changed-from", "agent-out", "json-out", "stats-out", "sarif-out"} {
		if o.set[key] {
			return fmt.Errorf("%s does not accept -%s", cmd, key)
		}
	}
	switch {
	case cmd == "review":
		return validateConsolidated(o)
	case cmd == "snapshot" && o.out == "":
		return errors.New("snapshot requires -out=<file>")
	case cmd == "impact" && o.from == "":
		return errors.New("impact requires -from=<revision>")
	case (cmd == "verify" || cmd == "simulate") && o.before == "":
		return fmt.Errorf("%s requires -before=<snapshot>", cmd)
	case cmd == "simulate" && (len(o.candidates) == 0 || slices.Contains(o.candidates, "")):
		return errors.New("simulate requires at least one -candidate=<patch>")
	case o.set["focus"] && o.focus == "":
		return errors.New("empty -focus")
	}
	return nil
}

func (r *analysisResult) recordHidden(i analyzer.Issue, state, reason string) {
	r.hidden = append(r.hidden, report.Disposition{State: state, Reason: reason, Fingerprint: i.Fingerprint(), ID: i.ID(), Subject: i.Subject, File: r.workspace.Path(i.PortablePath()), Severity: string(i.Severity)})
}

var (
	errExpiredBaseline = errors.New("baseline has expired entries")
	errStaleBaseline   = errors.New("baseline has stale entries")
)

func snapshotBaseline(p checkPolicy, s *report.Snapshot, r *analysisResult) error {
	o := p.options
	if o.baselinePath == "" {
		return nil
	}
	b, err := baseline.ReadAt(o.baselinePath, time.Now().UTC())
	if err != nil {
		return err
	}
	data, err := json.Marshal(b.Document)
	if err != nil {
		return err
	}
	s.BaselineDigest = fmt.Sprintf("%x", sha256.Sum256(data))
	if len(b.Expired) > 0 && o.baselineExpired == "error" {
		return errExpiredBaseline
	}
	if len(b.Expired) > 0 {
		r.warnings = append(r.warnings, fmt.Sprintf("%d expired baseline entries remain live", len(b.Expired)))
	}
	if stale := staleBaseline(b.Accepted, r.issues); len(stale) > 0 {
		if o.baselineStale == "error" {
			return errStaleBaseline
		}
		if o.baselineStale != "ignore" {
			r.warnings = append(r.warnings, fmt.Sprintf("%d stale baseline entries", len(stale)))
		}
	}
	reasons := map[string]string{}
	for _, e := range b.Document.Entries {
		reasons[e.Fingerprint] = e.Reason
	}
	for _, i := range r.issues {
		fp := i.Fingerprint()
		if b.Accepted[fp] {
			r.recordHidden(i, "baselined", reasons[fp])
		} else if reason, ok := reasons[fp]; ok {
			r.recordHidden(i, "expired", reason)
		}
	}
	r.issues = filterBaseline(r.issues, b.Accepted)
	return nil
}

func captureSnapshot(p checkPolicy, build BuildInfo) (report.Snapshot, error) {
	s := report.Snapshot{Kind: "snapshot", SchemaVersion: 1, Thresholds: analyzer.EffectiveThresholds(p.config)}
	if p.options.changedFrom != "" || p.options.newFrom != "" {
		return s, errors.New("snapshot requires a full selection")
	}
	p.options.capture = true
	r, err := executeAnalysis(p)
	if err != nil {
		return s, err
	}
	if err = snapshotBaseline(p, &s, &r); err != nil {
		return s, err
	}
	r.totals.AfterBaseline = len(r.issues)
	if p.options.extended {
		s.SchemaVersion, s.Routines = 2, &r.routines
	}
	s.Hidden = append([]report.Disposition{}, r.hidden...)
	s.Sources, s.Index = r.sources, r.index
	// Keep the full check evidence even when a workspace cannot be
	// materialized for verification or simulation.
	s.Review, err = makeAgentReview(p, r, build)
	if err != nil {
		return s, err
	}
	if p.options.simulation != nil {
		p.options.simulation.workspace = r.workspace
		return s, nil
	}
	err = snapshotLayout(r.workspace.Dir, s.Sources)
	return s, err
}

func loadSnapshot(path string) (report.Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return report.Snapshot{}, err
	}
	defer func() { _ = f.Close() }()
	return report.ReadSnapshot(f)
}

func saveSnapshot(p checkPolicy, build BuildInfo) error {
	// Reuse report path checks before touching a destination.
	p.options.agentOut = p.options.out
	if err := checkReportPaths(p); err != nil {
		return err
	}
	p.options.agentOut = ""
	s, err := captureSnapshot(p, build)
	if err != nil {
		return err
	}
	for _, w := range s.Review.Stats.Warnings {
		fmt.Fprintln(os.Stderr, "solidlint: warning:", w)
	}
	return writeReport(p.options.out, func(w io.Writer) error { return json.NewEncoder(w).Encode(s) })
}

func runReviewCommand(cmd string, args []string, build BuildInfo) int {
	o, err := commandOptions(cmd, args)
	if err != nil {
		return optionExit(err)
	}
	p, err := resolveCheckPolicy(o, build)
	if err != nil {
		return configUsageError(err.Error())
	}
	var v report.Verification
	switch cmd {
	case "review":
		return runConsolidated(p, build)
	case "snapshot":
		if err = saveSnapshot(p, build); err != nil {
			return configUsageError(err.Error())
		}
		return 0
	case "context":
		return runContext(p, build)
	case "impact":
		v, err = impactReview(p, build, o.from)
	case "verify", "simulate":
		before, e := loadSnapshot(o.before)
		if e != nil {
			return configUsageError(e.Error())
		}
		if cmd == "simulate" {
			return runSimulation(p, build, before)
		}
		after, e := captureSnapshot(p, build)
		if e != nil {
			return configUsageError(e.Error())
		}
		v, err = compareSnapshots(before, after, o.focus)
	}
	if err != nil {
		return configUsageError(err.Error())
	}
	if o.format == "json" {
		if code := encodeCommandJSON(v); code != 0 {
			return code
		}
	} else {
		printVerification(v)
	}
	if v.Verdict != "PASS" {
		return 1
	}
	return 0
}

func impactReview(p checkPolicy, build BuildInfo, from string) (report.Verification, error) {
	current, err := captureSnapshot(p, build)
	if err != nil {
		return report.Verification{}, err
	}
	v, _, _, err := compareRevision(p, build, from, current)
	return v, err
}

func compareRevision(p checkPolicy, build BuildInfo, from string, current report.Snapshot) (report.Verification, report.Snapshot, string, error) {
	var empty report.Verification
	rev, err := resolveRevision(p.options.paths, from)
	if err != nil {
		return empty, report.Snapshot{}, rev.commit, err
	}
	dir, err := os.MkdirTemp("", "solidlint-impact-*")
	if err != nil {
		return empty, report.Snapshot{}, rev.commit, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	targets, err := rev.snapshot(dir, p.options.paths)
	if err != nil {
		return empty, report.Snapshot{}, rev.commit, err
	}
	if len(targets) == 0 {
		return empty, report.Snapshot{}, rev.commit, errors.New("no selected package exists at the requested revision")
	}
	prev := p
	prev.options.paths = targets
	prev.options.session = nil
	prev.config.CacheEnabled = false
	base, err := captureSnapshot(prev, build)
	if err != nil {
		return empty, report.Snapshot{}, rev.commit, fmt.Errorf("base analysis: %w", err)
	}
	for _, pkg := range base.Review.Stats.Packages {
		if !pkg.TypeComplete {
			return empty, report.Snapshot{}, rev.commit, errors.New("impact requires complete base types")
		}
	}
	// Both scans use the same requested selection. A private Git materialization
	// changes absolute target names but must not be interpreted as a scope change.
	base.Review.Targets = current.Review.Targets
	v, err := compareSnapshots(base, current, "")
	if err == nil {
		addGitRelocations(&v, rev)
	}
	return v, base, rev.commit, err
}

// Relocation evidence complements portable keys and matching source digests.
// Git cannot associate a deleted file with an untracked replacement. Even
// strong similarity is only a hint, never permission to discard additions.
func addGitRelocations(v *report.Verification, rev revision) {
	if !slices.ContainsFunc(v.Changes, func(c report.Change) bool {
		return c.State == "absent" || c.State == "possibly-moved"
	}) {
		return
	}
	data, err := git(rev.root, nil, "diff", "--no-ext-diff", "--no-textconv", "-z", "--name-status", "--find-renames", "--diff-filter=R", rev.commit, "--", "*.go")
	if err != nil {
		v.Limitations = append(v.Limitations, "Git rename detection unavailable.")
		return
	}
	fields := strings.Split(data, "\x00")
	for len(fields) >= 3 {
		score, from, to := fields[0], fields[1], fields[2]
		fields = fields[3:]
		for i := range v.Changes {
			change := &v.Changes[i]
			if (change.State == "absent" || change.State == "possibly-moved") && (change.File == from || strings.HasSuffix(from, "/"+change.File)) {
				change.State = "possibly-moved"
				change.Reason = fmt.Sprintf("Git %s: %s to %s", score, from, to)
				v.Reasons = append(v.Reasons, change.Reason)
				if v.Verdict == "PASS" {
					v.Verdict = "REVIEW_REQUIRED"
				}
			}
		}
	}
}

func snapshotTarget(root, target string) (string, error) {
	path, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("target %q outside simulation root", target)
	}
	return rel, nil
}
