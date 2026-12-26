package analyzer

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

func (b *relationshipScan) risk(kind, identity, summary, fp string, sites ...RelationshipSite) {
	key := kind + ":" + identity
	b.riskCounts[key]++
	// Preserve multiplicity without tying edge identity to source lines.
	key += "#" + strconv.Itoa(b.riskCounts[key])
	b.idx.Risks = append(b.idx.Risks, RiskPath{Key: key, Kind: kind, Strength: "observed", Summary: summary, Fingerprint: fp, Evidence: sites})
}

// Follow one resolved call, one formal parameter and one direct use. Looking
// up the actual method handles pointer receivers, promotion and instantiation.
// Method-set compatibility alone never creates a concrete call path.
func (b *relationshipScan) stubPaths() {
	for _, call := range b.calls {
		if len(call.target.uses) == 0 || call.target.reassigned {
			continue
		}
		info := call.caller.pkg.info
		offset := 0
		if e, ok := ast.Unparen(call.node.Fun).(*ast.SelectorExpr); ok {
			if sel := info.Selections[e]; sel != nil && sel.Kind() == types.MethodExpr {
				offset = 1
			}
		}
		for _, u := range call.target.uses {
			index := u.parameter + offset
			if u.parameter < 0 || index >= len(call.node.Args) {
				continue
			}
			t := info.TypeOf(call.node.Args[index])
			if t == nil {
				continue
			}
			if _, indirect := t.Underlying().(*types.Interface); indirect {
				b.limit("The concrete targets of forwarded interface arguments are unknown.")
				continue
			}
			stub := b.stubFor(t, u.method)
			if stub == nil {
				continue
			}
			fp := b.stubs[stub]
			if fp == "" {
				continue
			}
			concrete := types.TypeString(t, nil)
			identity := fmt.Sprintf("%s -> %s[%d] -> %s -> %s.%s", call.caller.Qualified, call.target.Qualified, index, concrete, stub.Qualified, types.TypeString(u.method.Type(), nil))
			summary := fmt.Sprintf("%s passes %s to %s, which calls %s. The selected stub %s. Runtime execution is unknown.", call.caller.Qualified, concrete, call.target.Qualified, u.method.Name(), stub.stubSite().Symbol)
			b.risk("stub-call", identity, summary, fp, call.site, u.site, stub.stubSite())
			if g := stub.stubGroup; g != nil {
				g.include(u.contract, fp)
				g.include(call.target, fp)
				g.Evidence = append(g.Evidence, call.site, u.site)
				g.Symbols = append(g.Symbols, call.caller.Qualified)
			}
			u.contract.Evidence = append(u.contract.Evidence, stub.stubSite())
			for _, d := range []*relationshipDecl{call.caller, call.target, u.contract, stub.owner} {
				if d != nil {
					d.Fingerprints = append(d.Fingerprints, fp)
				}
			}
		}
	}
}

func (b *relationshipScan) dispatchRisk(pos token.Position, subject, fp string) {
	if d := b.enclosing(pos); d != nil {
		b.risk("dispatch", subject+" -> "+d.Qualified, d.Qualified+" dispatches on "+subject, fp, b.site(pos, "dispatch", d.Qualified))
	}
}

func (b *relationshipScan) boundaryRisks(d *relationshipDecl, issue Issue) {
	fp := issue.Fingerprint()
	if d.boundaryChecked == nil {
		d.boundaryChecked = map[Rule]bool{}
	}
	if d.boundaryChecked[issue.Rule] {
		return
	}
	//nolint:exhaustive // Only checks that anchor one of the modeled boundary changes need edges.
	switch issue.Check {
	case CheckISPFatInterface, CheckISPUsageRatio:
		if d.Kind != "interface" {
			return
		}
		for _, consumer := range b.decls {
			for _, u := range consumer.uses {
				if u.contract != d {
					continue
				}
				summary := consumer.Qualified + " uses " + d.Qualified + "." + relationshipSignature(u.method)
				b.risk("wide-consumer", summary, summary, fp, u.site, d.Location)
				consumer.Fingerprints = append(consumer.Fingerprints, fp)
			}
		}
	case CheckSRPLargeType, CheckSRPGodType, CheckSRPLowCohesionType:
		for _, m := range b.decls {
			if m.owner == d {
				summary := d.Qualified + " exposes " + relationshipSignature(m.obj.(*types.Func))
				b.risk("method", summary, summary, fp, m.Location, d.Location)
			}
		}
	case CheckDIPConcreteDependency, CheckDIPHiddenConstruction, CheckDIPWiringOutsideRoot:
		hasConstructor := false
		for _, site := range d.Evidence {
			if site.Kind == "constructor" {
				hasConstructor = true
			}
		}
		if !hasConstructor {
			return
		}
		for _, site := range d.Evidence {
			if site.Kind == "construction" && !isDIPFactoryFunction(site.Symbol[strings.LastIndex(site.Symbol, ".")+1:]) {
				summary := site.Symbol + " constructs " + d.Qualified + " directly outside its constructor"
				b.risk("constructor-bypass", summary, summary, fp, site, d.Location)
			}
		}
	default:
		return
	}
	d.boundaryChecked[issue.Rule] = true
}
