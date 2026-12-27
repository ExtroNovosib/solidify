package analyzer

import (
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
