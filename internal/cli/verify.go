package cli

import (
	"fmt"
	"go/token"
	"maps"
	"slices"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/report"
)

func compareSnapshots(before, after report.Snapshot, focus string) (report.Verification, error) {
	v := report.Verification{SchemaVersion: 1, Verdict: "PASS", Behavior: "untested", Changes: []report.Change{}, Reasons: []string{}, Remaining: []analyzer.FindingGroup{}, Risks: []analyzer.RiskPath{}, Coverage: after.Review.Stats, Limitations: after.Index.Limitations}
	if before.Kind != "snapshot" || after.Kind != "snapshot" || !before.ValidVersion() || !after.ValidVersion() || before.Review.FingerprintVersion != 4 || after.Review.FingerprintVersion != 4 {
		return v, fmt.Errorf("incompatible snapshot or fingerprint algorithm")
	}
	if focus != "" {
		i, err := before.Review.Lookup(focus)
		if err != nil {
			return v, err
		}
		focus = before.Review.Findings[i].Fingerprint
	}
	left, right := before.Review, after.Review
	v.Reasons = append(v.Reasons, comparisonGaps(before, after)...)
	a, b := findingMap(left), findingMap(right)
	seen, now := map[string]bool{}, map[string]bool{}
	for key := range a {
		seen[key] = true
	}
	for key := range b {
		now[key] = true
	}
	diff := compareFindings(seen, now)
	v.Unchanged = diff.Unchanged
	hidden := changedDispositions(&v, before, after, seen)
	classifyRemoved(&v, before, after, a, hidden, diff.Removed)
	classifyAdded(&v, right, b, hidden, diff.Added)
	if focus != "" && now[focus] {
		v.Reasons = append(v.Reasons, "focused finding is still present: "+focus)
	}
	compareGroups(&v, before.Index, after.Index, diff.Removed, focus)
	compareRisks(&v, before.Index, after.Index)
	v.AddedAPI, v.RemovedAPI = surfaceDelta(before.Index, after.Index, false)
	v.AddedDependencies, v.RemovedDependencies = surfaceDelta(before.Index, after.Index, true)
	if len(v.Reasons) > 0 && v.Verdict == "PASS" {
		v.Verdict = "REVIEW_REQUIRED"
	}
	return v, nil
}

func changedDispositions(v *report.Verification, before, after report.Snapshot, seen map[string]bool) map[string]report.Disposition {
	hidden := map[string]report.Disposition{}
	for _, h := range after.Hidden {
		hidden[h.Fingerprint] = h
	}
	priorHidden := map[string]report.Disposition{}
	for _, h := range before.Hidden {
		priorHidden[h.Fingerprint] = h
	}
	for _, h := range after.Hidden {
		// Expired entries stay visible. A disappearance into a hidden state or
		// an appearance on expiry is classified once by the fingerprint diff.
		visible := h.State == "expired"
		if h == priorHidden[h.Fingerprint] || visible != seen[h.Fingerprint] {
			continue
		}
		v.Reasons = append(v.Reasons, "new or changed "+h.State+" disposition for "+h.Fingerprint)
		v.Changes = append(v.Changes, report.Change{State: h.State, ID: h.ID, File: h.File, Severity: h.Severity, Fingerprint: h.Fingerprint, Reason: h.Reason})
	}
	return hidden
}

func classifyRemoved(v *report.Verification, before, after report.Snapshot, a map[string]report.Change, hidden map[string]report.Disposition, removed []string) {
	for _, fp := range removed {
		change := a[fp]
		change.State = "absent"
		if h, ok := hidden[fp]; ok {
			change.State, change.Reason = h.State, h.Reason
		} else if _, ok := after.Sources["excluded:"+change.File]; ok {
			change.State = "excluded"
		} else if movedFinding(before.Review, after.Review, fp, before.Sources, after.Sources) {
			change.State = "possibly-moved"
		}
		if change.State != "absent" {
			v.Reasons = append(v.Reasons, fmt.Sprintf("%s is %s", fp, change.State))
		}
		v.Changes = append(v.Changes, change)
	}
}

func classifyAdded(v *report.Verification, right report.AgentReview, b map[string]report.Change, hidden map[string]report.Disposition, added []string) {
	for _, fp := range added {
		change := b[fp]
		change.State = "introduced"
		if h, ok := hidden[fp]; ok && h.State == "expired" {
			change.State = "expired"
			change.Reason = h.Reason
		}
		if blocks(change.Severity, right.FailLevel) {
			v.Verdict = "REGRESSION"
			v.Reasons = append(v.Reasons, change.State+" "+change.ID+" at "+change.File)
		} else if change.State == "expired" {
			v.Reasons = append(v.Reasons, "expired baseline entry for "+fp)
		}
		v.Changes = append(v.Changes, change)
	}
}

func blocks(level string, threshold analyzer.Severity) bool {
	return level == "error" || threshold == analyzer.SeverityNote || level == "warning" && threshold == analyzer.SeverityWarning
}

func findingMap(r report.AgentReview) map[string]report.Change {
	out := map[string]report.Change{}
	for _, f := range r.Findings {
		out[f.Fingerprint] = report.Change{ID: f.ID, File: f.File, Line: f.Line, Severity: f.Severity, Fingerprint: f.Fingerprint}
	}
	return out
}

func comparisonGaps(before, after report.Snapshot) []string {
	a, b := before.Review, after.Review
	var reasons []string
	if a.PolicyDigest != b.PolicyDigest || !maps.Equal(before.Thresholds, after.Thresholds) || !slices.Equal(a.Stats.SelectedChecks, b.Stats.SelectedChecks) || a.FailLevel != b.FailLevel || a.Profile != b.Profile {
		reasons = append(reasons, "analysis policy, thresholds or check selection changed")
	}
	if a.ToolVersion != b.ToolVersion || a.BuildDigest != b.BuildDigest || a.Tests != b.Tests || a.Analysis != b.Analysis {
		reasons = append(reasons, "tool, build or analysis settings changed")
	}
	if !slices.Equal(a.Targets, b.Targets) {
		reasons = append(reasons, "target selection changed")
	}
	if before.BaselineDigest != after.BaselineDigest {
		reasons = append(reasons, "baseline changed")
	}
	for _, p := range a.Stats.Packages {
		if mod, ok := b.Modules[p.Package]; !ok || mod != a.Modules[p.Package] {
			reasons = append(reasons, "package no longer covered: "+p.Package)
		}
	}
	status := map[analyzer.CheckID]string{}
	for _, c := range a.Stats.CheckCoverage {
		status[c.Check] = c.Status
	}
	for _, c := range b.Stats.CheckCoverage {
		if c.Status != status[c.Check] {
			reasons = append(reasons, fmt.Sprintf("%s coverage changed from %s to %s", c.Check, status[c.Check], c.Status))
		}
	}
	for _, r := range []report.AgentReview{a, b} {
		for _, p := range r.Stats.Packages {
			if p.SkippedLocal || !p.TypeComplete {
				reasons = append(reasons, "incomplete type or package coverage: "+p.Package)
			}
		}
		if len(r.Stats.Packages) == 0 {
			reasons = append(reasons, "no packages analyzed")
		}
	}
	for file := range before.Sources {
		if _, ok := after.Sources["excluded:"+file]; ok {
			reasons = append(reasons, "file newly excluded: "+file)
		}
	}
	slices.Sort(reasons)
	return slices.Compact(reasons)
}

func movedFinding(a, b report.AgentReview, fp string, old, new map[string]string) bool {
	for _, f := range a.Findings {
		if f.Fingerprint != fp {
			continue
		}
		for _, g := range b.Findings {
			if f.File != g.File && f.ID == g.ID && (f.Identity == g.Identity || f.Subject == g.Subject) {
				return true
			}
		}
		if _, exists := new[f.File]; !exists {
			for path, hash := range new {
				if path != f.File && hash == old[f.File] {
					return true
				}
			}
		}
	}
	return false
}

func compareGroups(v *report.Verification, a, b analyzer.RelationshipIndex, removed []string, focus string) {
	touched := map[string]bool{}
	for _, fp := range removed {
		touched[fp] = true
	}
	if focus != "" {
		touched[focus] = true
	}
	for _, g := range a.Groups {
		if !slices.ContainsFunc(g.Fingerprints, func(fp string) bool { return touched[fp] }) {
			continue
		}
		for _, h := range b.Groups {
			if h.Key != g.Key && !slices.ContainsFunc(h.Fingerprints, func(fp string) bool { return slices.Contains(g.Fingerprints, fp) }) {
				continue
			}
			v.Remaining = append(v.Remaining, h)
			v.Reasons = append(v.Reasons, "related risk remains: "+h.Summary)
			break
		}
	}
}

func compareRisks(v *report.Verification, a, b analyzer.RelationshipIndex) {
	v.Reasons = append(v.Reasons, analyzer.DependencyFlowChanges(a, b)...)
	old := map[string]bool{}
	for _, risk := range a.Risks {
		old[risk.Key] = true
	}
	for _, risk := range b.Risks {
		if !old[risk.Key] {
			v.Risks = append(v.Risks, risk)
			v.Reasons = append(v.Reasons, "new risk path: "+risk.Summary)
		}
	}
}

func surfaceDelta(a, b analyzer.RelationshipIndex, dependencies bool) ([]string, []string) {
	surface := func(idx analyzer.RelationshipIndex) map[string]bool {
		m := map[string]bool{}
		for _, s := range idx.Symbols {
			if dependencies {
				for _, d := range s.Dependencies {
					m[s.Package+" -> "+d] = true
				}
				continue
			}
			if !token.IsExported(s.Name) {
				continue
			}
			name := s.Qualified
			if s.Signature != "" {
				name += " " + s.Signature
			}
			m[name] = true
			for _, sig := range s.Methods {
				m[s.Qualified+"."+sig] = true
			}
		}
		return m
	}
	left, right := surface(a), surface(b)
	d := compareFindings(left, right)
	return d.Added, d.Removed
}

func printVerification(v report.Verification) {
	fmt.Printf("%s  unchanged=%d changes=%d new-risks=%d behavior=%s\n", v.Verdict, v.Unchanged, len(v.Changes), len(v.Risks), v.Behavior)
	for _, c := range v.Changes {
		fmt.Printf("  %s %s %q:%d %s %q\n", c.State, c.ID, c.File, c.Line, c.Fingerprint, c.Reason)
	}
	for _, r := range v.Reasons {
		fmt.Printf("  %q\n", r)
	}
	for _, path := range v.Risks {
		fmt.Printf("  %s %s %q\n", path.Kind, path.Fingerprint, path.Strength)
		for _, site := range path.Evidence {
			fmt.Printf("    %q:%d %q\n", site.Path, site.Line, site.Symbol)
		}
	}
	for _, line := range v.Limitations {
		fmt.Printf("  scope: %q\n", line)
	}
	printItems("warnings", v.Coverage.Warnings)
	for _, c := range v.Coverage.CheckCoverage {
		if c.Status != "complete" && c.Status != "not-selected" {
			fmt.Printf("  %s %s\n", c.Check, c.Status)
		}
	}
	printItems("API added", v.AddedAPI)
	printItems("API removed", v.RemovedAPI)
	printItems("dependencies added", v.AddedDependencies)
	printItems("dependencies removed", v.RemovedDependencies)
}
