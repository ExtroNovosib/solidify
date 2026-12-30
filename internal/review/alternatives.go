package review

import (
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/report"
)

// Alternatives ranks compatible local changes before coordinated migrations.
// Only visible fingerprints are eligible, including when a group also contains
// a baselined member. Saved reviews can lack the full relationship index.
func Alternatives(s report.Snapshot, focus string) ([]report.Alternative, error) {
	out := []report.Alternative{}
	if focus != "" {
		i, err := s.Review.Lookup(focus)
		if err != nil {
			return nil, err
		}
		focus = s.Review.Findings[i].Fingerprint
	}
	symbols := map[string]analyzer.SymbolContext{}
	for _, sym := range s.Index.Symbols {
		symbols[sym.Qualified] = sym
	}
	groups := map[string]analyzer.FindingGroup{}
	for _, g := range s.Review.Groups {
		for _, fp := range g.Fingerprints {
			groups[fp] = g
		}
	}
	for _, f := range s.Review.Findings {
		if focus != "" && focus != f.Fingerprint {
			continue
		}
		fp := f.Fingerprint
		g, ok := groups[fp]
		if !ok {
			continue
		}
		detail := s.Review.Details[fp]
		plan := report.Alternative{
			Fingerprint: fp, Rank: 1, Scope: f.File, Action: g.Advice, Compatibility: "preserve callers",
			Methods: append([]string{}, g.Signatures...), Fields: []string{}, Dependencies: []string{},
			API:   "Retain exported signatures and delegate through the current entry points.",
			Tests: append([]string{}, g.Tests...), Exception: strings.Join(g.Exceptions, " "),
			Uncertainty: "External consumers and runtime behavior are unverified.",
		}
		if plan.Exception == "" {
			plan.Exception = detail.Exception
		}
		if len(g.Uncertainty) > 0 {
			plan.Uncertainty += " " + strings.Join(g.Uncertainty, " ")
		}
		if len(symbols) == 0 {
			plan.Uncertainty += " Saved group data lacks the complete symbol index."
		}
		for _, name := range g.Symbols {
			sym := symbols[name]
			plan.Methods = append(plan.Methods, sym.Methods...)
			plan.Dependencies = append(plan.Dependencies, sym.Dependencies...)
		}
		for _, e := range g.Evidence {
			if e.Kind == "field use" || e.Kind == "mutation" || e.Kind == "field" {
				plan.Fields = append(plan.Fields, e.Symbol)
			}
		}
		for _, c := range detail.ExtractionCandidates {
			plan.Methods = append(plan.Methods, c.Symbols...)
		}
		for _, list := range []*[]string{&plan.Methods, &plan.Fields, &plan.Dependencies} {
			slices.Sort(*list)
			*list = slices.Compact(*list)
		}
		migration := plan
		migration.Rank, migration.Compatibility = 2, "coordinate migration"
		migration.Scope = detail.Package + " and consumers"
		migration.API = "Inventory external callers before changing public signatures. Keep an adapter during migration."
		switch g.Family {
		case analyzer.RuleSRP:
			migration.Action = "Move one cohesive method cluster and its exclusively owned state into a collaborator. Audit shared writes and locks before migrating callers."
		case analyzer.RuleDIP:
			migration.Action = "Introduce a consumer-owned port for observed calls and move concrete wiring to the composition root."
		case analyzer.RuleISP:
			migration.Action = "Split the provider contract by consumer operation sets and migrate implementations with contract tests."
		case analyzer.RuleLSP:
			migration.Action = "Expose a narrower contract for restricted implementations and migrate consumers that require the full behavior."
		case analyzer.RuleOCP:
			migration.Action = "Move variant handling to separate strategies and migrate all dispatch sites together."
		default:
			continue
		}
		out = append(out, plan, migration)
	}
	return out, nil
}
