package review

import (
	"fmt"
	"go/token"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/report"
)

const (
	fakeAbstraction = "introduced-fake-abstraction"
	relocation      = "responsibility-relocation"
	dependency      = "dependency-leak"
	contract        = "contract-weakening"
	api             = "unnecessary-api-change"
	complexity      = "complexity-redistribution"
	suppression     = "suppression-regression"
)

type guidance struct {
	exception, uncertainty, correction string
}

var guidanceByID = map[string]guidance{
	fakeAbstraction: {"A single implementation can be an intentional testing or plugin seam.", "External implementations and planned variation are unknown.", "Define only the operations consumed here, or retain the concrete dependency if no seam is needed."},
	relocation:      {"A phased migration can move a responsibility intact.", "Matching code can operate on different state and invariants.", "Check shared writes and separate ownership before moving the operations."},
	dependency:      {"Construction roots and bridge adapters can own concrete dependencies.", "The scan cannot establish the intended architectural boundary.", "Keep concrete construction at the composition root and accept the existing narrow contract."},
	contract:        {"A reviewed contract migration may intentionally retire an operation.", "Method sets and call sites do not prove behavioral substitutability.", "Restore required operations or introduce a narrower contract and migrate each caller with contract tests."},
	api:             {"An approved migration may supersede the declared scope.", "Consumers outside the selection are unknown.", "Preserve the exported surface or explicitly agree and test a migration."},
	complexity:      {"A well-named helper can improve readability even when the branch count is unchanged.", "Branch counts cannot establish conceptual cohesion or execution frequency.", "Check whether the helper owns one decision and simplify duplicated branches."},
	suppression:     {"A documented false positive or time-limited baseline can be appropriate.", "A hidden finding may still describe a live issue.", "Review the reason and restore visibility outside the smallest justified scope."},
}

func ValidateChanges(scope string, enforce []string) error {
	if scope != "" && scope != "internal" && scope != "api-preserving" {
		return fmt.Errorf("unknown change scope %q (expected internal or api-preserving)", scope)
	}
	for _, id := range enforce {
		if _, ok := guidanceByID[id]; !ok {
			return fmt.Errorf("unknown change diagnostic %q", id)
		}
		if id == api && scope == "" {
			return fmt.Errorf("%s requires an explicit -change-scope", api)
		}
	}
	return nil
}

type changeScan struct {
	before, after map[string]analyzer.SymbolContext
	comparison    string
	enforce       []string
	out           []report.ChangeDiagnostic
}

func (s *changeScan) add(id, confidence, before, after string, sites ...analyzer.RelationshipSite) {
	g := guidanceByID[id]
	s.out = append(s.out, report.ChangeDiagnostic{
		ID: id, Comparison: s.comparison, Confidence: confidence, Before: before, After: after, Locations: sites,
		Exception: g.exception, Uncertainty: g.uncertainty, Correction: g.correction, Enforced: slices.Contains(s.enforce, id),
	})
}

func symbolMap(idx analyzer.RelationshipIndex) map[string]analyzer.SymbolContext {
	m := make(map[string]analyzer.SymbolContext, len(idx.Symbols))
	for _, sym := range idx.Symbols {
		m[sym.Qualified] = sym
	}
	return m
}

// Diagnostics compares the same pair as its parent verification. Never infer
// intent from a disappearing warning or a decrease in total finding count.
func Diagnostics(before, after report.Snapshot, v report.Verification, comparison, scope string, enforce []string) ([]report.ChangeDiagnostic, []string) {
	s := changeScan{symbolMap(before.Index), symbolMap(after.Index), comparison, enforce, []report.ChangeDiagnostic{}}
	var limits []string
	s.dispositions(before, v)
	s.policyChanges(before, after, v)
	typed := true
	for _, r := range []report.AgentReview{before.Review, after.Review} {
		if len(r.Stats.Packages) == 0 || slices.ContainsFunc(r.Stats.Packages, func(p analyzer.PackageAnalysisStats) bool { return !p.TypeComplete || p.SkippedLocal }) {
			typed = false
		}
	}
	if typed {
		s.boundaries(before.Index, after.Index, scope)
		for _, path := range v.Risks {
			if path.Kind == "stub-call" && path.Strength == "observed" {
				s.add(contract, "medium", "No matching observed unsupported call path.", path.Summary, path.Evidence...)
			}
		}
	} else {
		limits = append(limits, comparison+": incomplete type coverage prevents contract, dependency, API and abstraction diagnostics.")
	}
	if before.Routines == nil || after.Routines == nil {
		limits = append(limits, comparison+": responsibility and complexity comparisons need an extended snapshot.")
	} else {
		s.routines(*before.Routines, *after.Routines, after.Index.Queries.Edges)
	}
	return s.out, limits
}

func (s *changeScan) dispositions(before report.Snapshot, v report.Verification) {
	locations := map[string]analyzer.RelationshipSite{}
	for _, f := range before.Review.Findings {
		locations[f.Fingerprint] = analyzer.RelationshipSite{Kind: "finding", Symbol: f.ID, Path: f.File, Line: f.Line, Column: f.Column}
	}
	prior := map[string]string{}
	for _, h := range before.Hidden {
		prior[h.Fingerprint] = h.State + " " + h.Reason
	}
	for _, c := range v.Changes {
		if c.State != "suppressed" && c.State != "baselined" && c.State != "excluded" {
			continue
		}
		old := prior[c.Fingerprint]
		loc, visible := locations[c.Fingerprint]
		if visible {
			old = "visible"
		} else {
			if old == "" {
				old = "no prior finding"
			}
			// A disposition does not carry a precise token position.
			// Mark the file explicitly instead of claiming a diagnostic line.
			loc = analyzer.RelationshipSite{Kind: "file", Symbol: c.ID, Path: c.File, Line: 1, Column: 1}
		}
		s.add(suppression, "high", c.Fingerprint+" "+old, c.State+" "+c.Reason, loc)
	}
}

// A policy change alone cannot distinguish a fix from a loss of visibility.
// Require an unchanged primary source and an actual check deselection or a
// previously satisfied measurement that crosses its own configured threshold.
func (s *changeScan) policyChanges(before, after report.Snapshot, v report.Verification) {
	absent := map[string]bool{}
	for _, change := range v.Changes {
		if change.State == "absent" {
			absent[change.Fingerprint] = true
		}
	}
	for _, f := range before.Review.Findings {
		if !absent[f.Fingerprint] || before.Sources[f.File] == "" || before.Sources[f.File] != after.Sources[f.File] {
			continue
		}
		id := analyzer.CheckID(f.ID)
		if !slices.Contains(before.Review.Stats.SelectedChecks, id) {
			continue
		}
		reason := "check no longer selected"
		if slices.Contains(after.Review.Stats.SelectedChecks, id) {
			issue := analyzer.Issue{Check: id, Metrics: f.Metrics, Evidence: f.Evidence, Groups: f.Groups}
			reason = relaxedThreshold(issue, before.Thresholds, after.Thresholds)
			if reason == "" {
				continue
			}
		}
		loc := analyzer.RelationshipSite{Kind: "finding", Symbol: f.ID, Path: f.File, Line: f.Line, Column: f.Column}
		s.add(suppression, "low", f.ID+" "+f.Fingerprint+" visible", "Absent with unchanged source and "+reason, loc)
		d := &s.out[len(s.out)-1]
		d.Uncertainty = "Possible policy effect. Changes elsewhere may have resolved the finding. Compare the same tree under the original policy."
	}
}

func relaxedThreshold(issue analyzer.Issue, before, after map[string]int) string {
	for _, metric := range analyzer.EvaluationMetrics(issue, before) {
		old, hadOld := before[metric.Name]
		current, hasCurrent := after[metric.Name]
		if !hadOld || !hasCurrent || old == current {
			continue
		}
		satisfied := func(threshold int) bool {
			switch metric.Comparator {
			case ">":
				return metric.Value > float64(threshold)
			case ">=":
				return metric.Value >= float64(threshold)
			case "<":
				return metric.Value < float64(threshold)
			default:
				return false
			}
		}
		if satisfied(old) && !satisfied(current) {
			return fmt.Sprintf("%s changed from %d to %d (prior measurement %g)", metric.Name, old, current, metric.Value)
		}
	}
	return ""
}

func (s *changeScan) boundaries(left, right analyzer.RelationshipIndex, scope string) {
	for _, now := range right.Symbols {
		old, exists := s.before[now.Qualified]
		if !exists {
			if scope != "" && exportedSymbol(now) {
				s.add(api, "high", scope+" scope, symbol absent", surface(now), now.Location)
			}
			continue
		}
		if scope != "" && exportedSymbol(now) && surface(old) != surface(now) {
			s.add(api, "high", surface(old), surface(now), old.Location, now.Location)
		}
		if old.Kind == "interface" && len(old.Methods) > 0 && (now.Kind != old.Kind || slices.ContainsFunc(old.Methods, func(m string) bool { return !slices.Contains(now.Methods, m) })) {
			s.add(contract, "medium", surface(old), surface(now), old.Location, now.Location)
		}
		s.dependencies(old, now)
	}
	if scope != "" {
		for _, old := range left.Symbols {
			if _, exists := s.after[old.Qualified]; !exists && exportedSymbol(old) {
				s.add(api, "high", surface(old), scope+" scope, symbol removed", old.Location)
			}
		}
	}
}

func exportedSymbol(sym analyzer.SymbolContext) bool {
	if sym.Kind == "method" {
		owner, _, _ := strings.Cut(strings.TrimPrefix(sym.Qualified, sym.Package+"."), ".")
		return token.IsExported(owner) && token.IsExported(sym.Name)
	}
	return token.IsExported(sym.Name)
}

func surface(sym analyzer.SymbolContext) string {
	name := sym.Kind + " " + sym.Qualified
	if sym.Signature != "" {
		name += " " + sym.Signature
	}
	if sym.Kind == "interface" {
		name += " {" + strings.Join(sym.Methods, ", ") + "}"
	}
	return name
}

func (s *changeScan) dependencies(old, now analyzer.SymbolContext) {
	for _, added := range now.Dependencies {
		target, ok := s.after[strings.TrimPrefix(added, "*")]
		if !ok || slices.Contains(old.Dependencies, added) {
			continue
		}
		for _, prior := range old.Dependencies {
			prev := s.before[strings.TrimPrefix(prior, "*")]
			if slices.Contains(now.Dependencies, prior) {
				continue
			}
			left, right := old.Qualified+" uses "+prior, now.Qualified+" uses "+added
			if prev.Kind == "interface" && target.Kind == "type" && len(prev.Methods) > 0 &&
				slices.ContainsFunc(prev.Methods, func(m string) bool { return slices.Contains(target.Methods, m) }) {
				s.add(dependency, "medium", left, right, old.Location, now.Location, target.Location)
			}
			if target.Kind == "interface" && len(target.Implementations) == 1 && strings.TrimPrefix(target.Implementations[0], "*") == prev.Qualified && len(target.Methods) > 0 && slices.Equal(target.Methods, prev.Methods) {
				if _, exists := s.before[target.Qualified]; !exists {
					s.add(fakeAbstraction, "low", left, right+" mirroring "+strings.Join(target.Methods, ", "), old.Location, now.Location, target.Location)
				}
			}
		}
	}
}

func (s *changeScan) routines(left, right []analyzer.RoutineEvidence, edges []analyzer.QueryEdge) {
	calls := map[string][]analyzer.QueryEdge{}
	for _, e := range edges {
		if !e.Potential && (e.Kind == "call" || e.Kind == "wiring" || e.Kind == "composition root") {
			calls[e.From] = append(calls[e.From], e)
		}
	}
	old := map[string]analyzer.RoutineEvidence{}
	current := map[string]analyzer.RoutineEvidence{}
	newBodies := map[string][]string{}
	occurrences := map[string]int{}
	for _, r := range left {
		occurrences[r.Body]++
		old[r.Symbol] = r
	}
	for _, r := range right {
		current[r.Symbol] = r
		if _, exists := old[r.Symbol]; !exists {
			newBodies[r.Body] = append(newBodies[r.Body], r.Symbol)
		}
	}
	for _, r := range left {
		origin := s.before[r.Symbol]
		if origin.Qualified == "" || r.Complexity < 3 {
			continue
		}
		next := current[r.Symbol]
		if names := newBodies[r.Body]; len(names) == 1 && occurrences[r.Body] == 1 && next.Body != r.Body {
			dest := s.after[names[0]]
			if s.changedOwner(origin, dest) {
				s.add(relocation, "medium", fmt.Sprintf("%s has %d branches", r.Symbol, r.Complexity-1),
					"Same formatted body now in "+dest.Qualified, origin.Location, dest.Location)
			}
		}
		if next.Complexity == 0 || next.Complexity >= r.Complexity {
			continue
		}
		caller := s.after[r.Symbol]
		total := next.Complexity - 1
		var helpers []string
		sites := []analyzer.RelationshipSite{origin.Location, caller.Location}
		for _, edge := range calls[r.Symbol] {
			target := edge.To
			if old[target].Symbol != "" || current[target].Complexity < 2 || slices.Contains(helpers, target) {
				continue
			}
			helpers = append(helpers, target)
			total += current[target].Complexity - 1
			sites = append(sites, edge.Site)
		}
		if len(helpers) > 0 && total >= r.Complexity-1 {
			s.add(complexity, "medium", fmt.Sprintf("%s has %d branches", r.Symbol, r.Complexity-1),
				fmt.Sprintf("%s and new helpers %s have %d branches", r.Symbol, strings.Join(helpers, ", "), total), sites...)
		}
	}
}

// Exclude simple renames and wholesale receiver renames. A method relocation
// needs two distinct owners with the original owner still present.
func (s *changeScan) changedOwner(origin, dest analyzer.SymbolContext) bool {
	if dest.Qualified == "" || origin.Name != dest.Name || origin.Kind != dest.Kind || origin.Signature != dest.Signature {
		return false
	}
	if origin.Kind != "method" {
		return origin.Package != dest.Package
	}
	owner := strings.TrimSuffix(origin.Qualified, "."+origin.Name)
	_, retained := s.after[owner]
	return retained && owner != strings.TrimSuffix(dest.Qualified, "."+dest.Name)
}
