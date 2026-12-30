package review

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

var operations = map[string]string{
	"modify_signature":      "Compare parameters and results at each call and interface boundary. Preserve the old signature through an adapter when callers cannot migrate together.",
	"add_method":            "Check the receiver and embedded method sets for conflicts. Adding an interface method requires every implementation and test double to support it.",
	"remove_method":         "Migrate observed method users and inspect interface satisfaction before removing the method. Check exported callers outside the workspace separately.",
	"split_interface":       "Group consumers by the methods each uses. Introduce narrow consumer contracts and check every implementation before retiring the provider interface.",
	"extract_type":          "Move cohesive fields and their mutating methods together. Preserve initialization, ownership and zero-value behavior at construction sites.",
	"extract_method":        "Isolate inputs and outputs first. Keep mutation order, deferred cleanup and error handling in the original control flow.",
	"move_symbol":           "Check imports, visibility and layer policy in both packages. Migrate references together and check for import cycles.",
	"replace_dependency":    "Match the methods used by each consumer. Update constructors and composition roots while preserving error handling and lifecycle.",
	"introduce_interface":   "Start with methods used by the consumer. Declare the interface at its owner and check the concrete implementations and test doubles.",
	"change_implementation": "Retain observable behavior at each contract and caller. Check errors, side effects and state transitions with focused regression tests.",
}

func (q *query) context(id string) error {
	s := q.symbols[id]
	q.add("target", id, brief(s))
	if q.opts.Kind == "plan-change" {
		action, ok := operations[q.opts.Operation]
		if !ok {
			return fmt.Errorf("unknown change operation %q", q.opts.Operation)
		}
		q.add("plan", q.opts.Operation, map[string]any{"operation": q.opts.Operation, "action": action, "compatibility": "Review exported consumers outside this build before changing a public contract.", "validation": "Run focused tests, go test ./... and solidlint check ./... after editing."})
	}
	for _, m := range s.Methods {
		q.add("methods", id+"."+m, m)
	}
	for _, m := range s.MethodsUsed {
		q.add("used_methods", m, m)
	}
	for _, f := range s.Fingerprints {
		q.add("findings", f, id)
	}
	for _, e := range s.Evidence {
		switch e.Kind {
		case "field", "field use", "mutation", "construction", "constructor", "stub":
			q.add("evidence", siteRef(e), e)
		}
	}
	for _, c := range s.Clusters {
		q.add("clusters", id, c)
	}
	for _, e := range q.outgoing[id] {
		q.add("dependencies", e.To, e)
	}
	for _, e := range q.incoming[id] {
		q.add("consumers", e.From, e)
	}
	risks := analyzer.DependencyFlows(q.index)
	for _, risk := range q.index.Risks {
		if risk.Kind != "stub-call" {
			risks = append(risks, risk)
		}
	}
	for _, risk := range risks {
		if slices.Contains(s.Fingerprints, risk.Fingerprint) || slices.ContainsFunc(risk.Evidence, func(e analyzer.RelationshipSite) bool {
			return e.Symbol == id || e.Path == s.Location.Path && e.Line >= s.Location.Line && e.Line <= s.EndLine
		}) {
			q.add("risks", risk.Key, risk)
		}
	}
	if q.opts.IncludeTests {
		tests, truncated := q.walk([]string{id})
		for _, w := range tests {
			if q.symbols[w.Symbol].TestPackage != "" {
				q.add("tests", w.Symbol, w)
			}
		}
		if truncated {
			q.add("limitations", "tests", "Test traversal reached its search bound.")
		}
	}
	if q.opts.Kind == "plan-change" {
		q.planEdits(id)
		q.packageRules(s.Package, false)
		if !s.Typed {
			q.add("limitations", "target", "Callers and implementation evidence require type information.")
		}
	}
	return nil
}

// Plan edits start with the definition. Calls, wiring and candidate methods
// are review sites, not an instruction to rewrite every reachable package.
func (q *query) planEdits(id string) {
	s := q.symbols[id]
	q.add("edits", siteRef(s.Location), map[string]any{"action": "edit declaration", "site": s.Location, "symbol": id})
	seen := map[string]bool{}
	for _, edge := range q.incoming[id] {
		if seen[edge.From] {
			continue
		}
		seen[edge.From] = true
		consumer := q.symbols[edge.From]
		action := "review caller"
		switch {
		case edge.Potential:
			action = "verify compatibility"
		case edge.Kind == "wiring" || edge.Kind == "composition root" || consumer.Kind == "constructor":
			action = "review wiring"
		case consumer.Owner == id:
			action = "review method"
		case consumer.TestPackage != "":
			action = "review test"
		}
		q.add("edits", edge.From, map[string]any{"action": action, "site": edge.Site, "symbol": edge.From, "required_methods": usedBy(consumer, id)})
	}
}

func usedBy(s analyzer.QuerySymbol, contract string) []string {
	methods := []string{}
	for _, m := range s.MethodsUsed {
		if name, ok := strings.CutPrefix(m, contract+"."); ok {
			methods = append(methods, name)
		}
	}
	return methods
}

func siteRef(e analyzer.RelationshipSite) string {
	return fmt.Sprintf("%s:%d:%d", e.Path, e.Line, e.Column)
}

func (q *query) rules(name string) ([]Record, error) {
	var packages []string
	for _, p := range q.policy.Packages {
		if p.Package == name {
			packages = []string{name}
			break
		}
		if name == "" || strings.HasSuffix(p.Package, "/"+name) {
			packages = append(packages, p.Package)
		}
	}
	slices.Sort(packages)
	packages = slices.Compact(packages)
	if name != "" {
		if len(packages) == 0 {
			return nil, fmt.Errorf("no matching package for %q", name)
		}
		if len(packages) > 1 {
			return nil, fmt.Errorf("ambiguous %q, candidates include %s", name, strings.Join(packages, ", "))
		}
	}
	for _, pkg := range packages {
		q.packageRules(pkg, true)
	}
	for _, contract := range q.policy.Contracts {
		if !slices.Contains(packages, contract.Owner) && name == "" {
			q.add("contracts", contract.Owner+"."+contract.Interface, contract)
		}
	}
	for _, check := range q.policy.Checks {
		q.add("checks", string(check.Check), check)
	}
	for _, warning := range q.policy.Warnings {
		q.add("warnings", "policy", warning)
	}
	return q.rows, nil
}

func (q *query) packageRules(pkg string, imports bool) {
	i := slices.IndexFunc(q.policy.Packages, func(p analyzer.PackagePolicy) bool { return p.Package == pkg })
	if i < 0 {
		q.add("rules", pkg, map[string]string{"status": "unavailable", "reason": "Package policy was not evaluated."})
		return
	}
	p := q.policy.Packages[i]
	status := "unavailable"
	if p.Layer != "" || p.Logic || p.Implementation || p.CompositionRoot || p.ISPConsumer && q.policy.ISPSource != "all packages" {
		status = "configured"
	}
	for _, contract := range q.policy.Contracts {
		if contract.Owner == pkg {
			status = "configured"
			q.add("contracts", pkg+"."+contract.Interface, contract)
		}
	}
	q.add("rules", pkg, map[string]any{"status": status, "package": p, "isp_source": q.policy.ISPSource})
	if layer, ok := q.policy.Layers[p.Layer]; ok && !p.CompositionRoot {
		q.add("layers", p.Layer, layer)
		for _, name := range layer.ForbiddenLayers {
			q.add("forbidden_layers", name, q.policy.Layers[name].Packages)
		}
	}
	if p.Logic && !p.CompositionRoot && len(q.policy.ImplementationPackages) > 0 {
		q.add("forbidden_imports", pkg, map[string]any{"implementation_packages": q.policy.ImplementationPackages, "details": q.index.Queries.Details, "exception": "Data-only net/http use unless a layer explicitly forbids it."})
	}
	if imports {
		for _, imp := range q.index.Queries.Imports {
			if imp.Package == pkg && (q.opts.IncludeTests || !strings.HasSuffix(imp.Site.Path, "_test.go")) {
				q.add("imports", siteRef(imp.Site), imp)
			}
		}
	}
	q.add("guidance", pkg, map[string]string{"status": "advisory", "advice": "Keep contracts close to consumers. Check composition roots before adding a concrete dependency."})
}

type match struct {
	Symbol   string                    `json:"symbol"`
	Score    int                       `json:"score"`
	Location analyzer.RelationshipSite `json:"location"`
	Reasons  []string                  `json:"reasons"`
}

func (q *query) similar(id string) {
	target := q.symbols[id]
	q.add("target", id, brief(target))
	roles := map[string][]string{}
	for _, p := range q.policy.Packages {
		if p.Logic {
			roles[p.Package] = append(roles[p.Package], "logic")
		}
		if p.Implementation {
			roles[p.Package] = append(roles[p.Package], "implementation")
		}
		if p.CompositionRoot {
			roles[p.Package] = append(roles[p.Package], "composition root")
		}
		if p.Layer != "" {
			roles[p.Package] = append(roles[p.Package], "layer "+p.Layer)
		}
	}
	targetContracts := q.contracts(id)
	var matches []match
	for _, other := range q.names {
		candidate := q.symbols[other]
		if other == id || target.Kind != candidate.Kind || !target.Typed || !candidate.Typed {
			continue
		}
		m := match{Symbol: other, Location: candidate.Location}
		compare := func(label string, weight int, a, b []string) {
			var overlap []string
			for _, item := range a {
				if slices.Contains(b, item) {
					overlap = append(overlap, item)
				}
			}
			if len(overlap) == 0 {
				return
			}
			slices.Sort(overlap)
			m.Reasons = append(m.Reasons, label+": "+strings.Join(slices.Compact(overlap), ", "))
			m.Score += weight
		}
		compare("shared contract", 50, targetContracts, q.contracts(other))
		compare("used method subset", 40, target.MethodsUsed, candidate.MethodsUsed)
		compare("method set", 30, target.Methods, candidate.Methods)
		compare("structural overlap", 15, target.Shape, candidate.Shape)
		compare("dependencies", 10, target.Dependencies, candidate.Dependencies)
		if m.Score == 0 {
			continue
		}
		compare("architectural role", 8, roles[target.Package], roles[candidate.Package])
		if target.Kind == "constructor" {
			m.Score += 10
			m.Reasons = append(m.Reasons, "constructor shape")
		}
		if target.Owner != "" && target.Owner == candidate.Owner {
			m.Score += 5
			m.Reasons = append(m.Reasons, "shared receiver "+target.Owner)
		}
		matches = append(matches, m)
	}
	slices.SortFunc(matches, func(a, b match) int { return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Symbol, b.Symbol)) })
	for _, m := range matches {
		q.add("similar", m.Symbol, m)
	}
	if len(matches) == 0 {
		reason := "No shared typed evidence in the selected build."
		if !target.Typed {
			reason = "Similarity requires type information."
		}
		q.add("unavailable", id, reason)
	}
}

func (q *query) contracts(id string) []string {
	var result []string
	for _, e := range q.outgoing[id] {
		if e.Kind == "implements" || e.Kind == "implements_method" || q.symbols[e.To].Kind == "interface" {
			result = append(result, e.To)
		}
	}
	return result
}
