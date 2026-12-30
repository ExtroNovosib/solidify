package analyzer

import (
	"cmp"
	"fmt"
	"go/types"
	"slices"
	"strconv"
	"strings"
)

// A promoted method can itself be an interface method. Follow the
// embedded field selected by go/types before dispatching again.
func (f *flowFrame) dynamicTarget(site RelationshipSite, method *types.Func, t types.Type, v flowValue) (*types.Func, flowValue) {
	for range maxFlowCalls {
		if !f.visit() {
			break
		}
		fn, path := f.dispatch(site, method, t, v)
		if fn == nil || len(path) < 2 {
			return fn, v
		}
		v = f.field(v, path[:len(path)-1])
		method = fn
		t = fn.Signature().Recv().Type()
		if !types.IsInterface(t) {
			return fn, v
		}
	}
	f.gap(site, "truncated", "promoted dispatch exceeds eight selections")
	return nil, flowValue{}
}

// Look up the selected method on the actual receiver. A matching name on
// another implementation, or an overridden promoted method, is not a call.
func (f *flowFrame) dispatch(site RelationshipSite, method *types.Func, t types.Type, v flowValue) (*types.Func, []int) {
	b := f.trace.scan
	contract := b.objects[relationshipType(t)]
	site.Kind = "uses"
	subject := types.TypeString(t, nil) + "." + method.Name()
	if v.addr != nil && v.addr.reason != "" {
		v.reason = v.addr.reason
	}
	unknown := v.typ == nil || types.IsInterface(v.typ)
	if unknown || v.reason != "" {
		if !f.trace.methods[method.Name()] {
			return nil, nil
		}
		reason := v.reason
		if reason == "" {
			reason = "unresolved receiver"
		}
		for _, opt := range append(slices.Clip(v.choices), v) {
			if opt.typ == nil || types.IsInterface(opt.typ) {
				continue
			}
			if stub := b.stubFor(opt.typ, method); stub != nil && b.stubs[stub] != "" {
				f.gap(site, "possible", subject+" may select "+stub.Qualified+" ("+reason+")")
				return nil, nil
			}
		}
		f.coverage(site, subject, "unresolved target")
		f.gap(site, "unresolved", subject+" ("+reason+")")
		return nil, nil
	}
	obj, path, _ := types.LookupFieldOrMethod(v.typ, false, method.Pkg(), method.Name())
	fn, ok := obj.(*types.Func)
	if !ok {
		return nil, nil
	}
	if f.trace.methods[method.Name()] && !types.IsInterface(fn.Signature().Recv().Type()) {
		f.coverage(site, subject, "resolved")
		if stub := b.objects[fn.Origin()]; stub != nil && b.stubs[stub] != "" {
			f.recordStub(v, contract, method, site, stub)
			return nil, nil
		}
	}
	return fn, path
}

func (f *flowFrame) recordStub(v flowValue, contract *relationshipDecl, method *types.Func, site RelationshipSite, stub *relationshipDecl) {
	b := f.trace.scan
	fp := b.stubs[stub]
	names := []string{f.root.Qualified}
	decls := []*relationshipDecl{f.root, contract, stub.owner}
	var sites []RelationshipSite
	steps := slices.Clone(v.steps)
	for i, step := range f.path {
		step.slot = v.slots[i]
		steps = append(steps, step)
	}
	slices.SortStableFunc(steps, func(a, b flowStep) int { return cmp.Compare(a.order, b.order) })
	for _, step := range steps {
		name := step.decl.Qualified
		switch step.site.Kind {
		case "field", "assignment":
			name = step.site.Symbol
		case "return":
			if step.decl.obj.(*types.Func).Signature().Results().Len() > 1 {
				name = step.site.Symbol
			}
		default:
			if step.slot > 0 {
				name += fmt.Sprintf("[%d]", step.slot-1)
			}
		}
		names = append(names, name)
		decls = append(decls, step.decl)
		sites = append(sites, step.site)
	}
	concrete := types.TypeString(v.typ, nil)
	chain := strings.Join(names, " -> ")
	identity := fmt.Sprintf("%s -> %s -> %s.%s", chain, concrete, stub.Qualified, types.TypeString(method.Type(), nil))
	summary := fmt.Sprintf("%s selects %s for %s on %s. Runtime execution is unknown. Test %s with this receiver.", chain, stub.stubSite().Symbol, method.Name(), concrete, f.root.Qualified)
	sites = append(sites, site, stub.stubSite())
	b.risk("stub-call", identity, summary, fp, sites...)
	if g := stub.stubGroup; g != nil {
		if contract != nil {
			g.include(contract, fp)
		}
		g.include(f.decl, fp)
		g.Evidence = append(g.Evidence, sites...)
		for _, d := range decls {
			if d != nil {
				g.Symbols = append(g.Symbols, d.Qualified)
			}
		}
	}
	if contract != nil {
		contract.Evidence = append(contract.Evidence, stub.stubSite())
	}
	for _, d := range decls {
		if d != nil {
			d.Fingerprints = append(d.Fingerprints, fp)
		}
	}
}

// Anchor coverage at the entry call, preserving distinct callers of a
// common sink and allowing comparison without relying on line numbers.
func (f *flowFrame) coverage(site RelationshipSite, subject, kind string) {
	if len(f.path) > 0 {
		site = f.path[0].site
	}
	site.Kind = kind
	site.Symbol = f.root.Qualified + " reaches " + subject
	f.root.Evidence = append(f.root.Evidence, site)
}

// Keep uncertainty on symbol evidence so existing snapshots preserve it and
// v1 risk arrays remain exclusively observed, fingerprint-backed paths.
func (f *flowFrame) gap(site RelationshipSite, strength, reason string) {
	names := []string{f.root.Qualified}
	for _, s := range f.path {
		names = append(names, s.decl.Qualified)
	}
	if len(f.path) > 0 {
		site = f.path[0].site
	}
	site.Kind = strength
	site.Symbol = strings.Join(names, " -> ") + ": " + reason + ". Test " + f.root.Qualified + " with the production dependency."
	f.root.Evidence = append(f.root.Evidence, site)
	f.trace.scan.limit("Dependency flow " + strength + ". Inspect the affected symbol evidence and test the selected receiver.")
}

// DependencyFlows includes uncertainty in the expanded view, without changing
// the v1 relationship format. Occurrence counts keep keys stable across moves.
func DependencyFlows(index RelationshipIndex) []RiskPath {
	out := []RiskPath{}
	for _, risk := range index.Risks {
		if risk.Kind == "stub-call" {
			out = append(out, risk)
		}
	}
	counts := map[string]int{}
	for _, symbol := range index.Symbols {
		for _, site := range symbol.Evidence {
			switch site.Kind {
			case "possible", "unresolved", "truncated":
				key := "stub-" + site.Kind + ":" + site.Symbol
				counts[key]++
				out = append(out, RiskPath{Key: key + "#" + strconv.Itoa(counts[key]), Kind: "stub-" + site.Kind, Strength: site.Kind, Summary: site.Symbol, Evidence: []RelationshipSite{site}})
			}
		}
	}
	return out
}

// DependencyFlowChanges compares uncertainty separately from the observed
// risk delta. Unknown inputs on pre-existing interfaces are not regressions.
func DependencyFlowChanges(before, after RelationshipIndex) []string {
	old := map[string]bool{}
	for _, risk := range DependencyFlows(before) {
		old[risk.Key] = true
	}
	var reasons []string
	for _, risk := range DependencyFlows(after) {
		if old[risk.Key] {
			continue
		}
		if risk.Strength == "possible" || risk.Strength == "truncated" {
			site := risk.Evidence[0]
			reasons = append(reasons, fmt.Sprintf("new %s flow at %s:%d: %s", risk.Strength, site.Path, site.Line, risk.Summary))
		}
	}
	type coverage struct{ resolved, unknown int }
	counts := func(index RelationshipIndex) map[string]coverage {
		result := map[string]coverage{}
		for _, s := range index.Symbols {
			for _, e := range s.Evidence {
				c := result[e.Symbol]
				switch e.Kind {
				case "resolved":
					c.resolved++
				case "unresolved target":
					c.unknown++
				default:
					continue
				}
				result[e.Symbol] = c
			}
		}
		return result
	}
	a, b := counts(before), counts(after)
	for target, prior := range a {
		if b[target].resolved < prior.resolved && b[target].unknown > prior.unknown {
			reasons = append(reasons, "dependency flow is no longer resolved: "+target+". Test the selected receiver.")
		}
	}
	slices.Sort(reasons)
	return reasons
}
