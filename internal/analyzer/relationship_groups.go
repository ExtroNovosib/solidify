package analyzer

import (
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// Bound the only all-pairs pass. The direct-call pass below does not depend
// on this inventory and still checks actual arguments in large workspaces.
const maxImplementationPairs = 250000

func (b *relationshipScan) implementations() {
	budget := maxImplementationPairs
	for _, iface := range b.decls {
		if iface.Kind != "interface" || iface.obj == nil {
			continue
		}
		contract := iface.obj.Type().Underlying().(*types.Interface)
		if contract.NumMethods() == 0 || !contract.IsMethodSet() {
			continue
		}
		for _, d := range b.decls {
			if d.Kind != "type" || d.obj == nil {
				continue
			}
			if budget == 0 {
				b.limit("Implementation search reached its pair limit. Candidate lists may be incomplete.")
				return
			}
			budget--
			t := d.obj.Type()
			name := d.Qualified
			if !types.Implements(t, contract) {
				t = types.NewPointer(t)
				if !types.Implements(t, contract) {
					continue
				}
				name = "*" + name
			}
			iface.Implementations = append(iface.Implementations, name)
			iface.Evidence = append(iface.Evidence, b.site(d.pkg.fset.Position(d.node.Pos()), "implementation", name))
			for method := range contract.Methods() {
				if stub := b.stubFor(t, method); stub != nil {
					// Across packages a matching method set alone is not a
					// connection to the finding. Direct arguments are linked
					// independently in stubPaths.
					if stub.Package != iface.Package {
						continue
					}
					iface.Evidence = append(iface.Evidence, stub.stubSite())
					if !slices.Contains(stub.contracts, iface) {
						stub.contracts = append(stub.contracts, iface)
					}
				}
			}
		}
	}
}

// A narrower contract can retain a hazardous candidate even when its own
// usage ratio is clean. Link only actual uses of the same selected method.
// If both contracts have findings, retain the shared fingerprint in both.
func (b *relationshipScan) linkStubContracts() {
	for stub, fp := range b.stubs {
		if stub.owner != nil {
			stub.owner.Fingerprints = append(stub.owner.Fingerprints, fp)
		}
		for _, contract := range stub.contracts {
			if !slices.ContainsFunc(contract.Signatures, func(sig string) bool { return strings.HasPrefix(sig, stub.Name+"(") }) {
				continue
			}
			contract.Fingerprints = append(contract.Fingerprints, fp)
			if stub.stubGroup != nil {
				stub.stubGroup.include(contract, fp)
			}
			if g := b.groups[string(RuleISP)+":"+contract.Qualified]; g != nil {
				g.Fingerprints = append(g.Fingerprints, fp)
				g.include(stub, fp)
			}
		}
	}
}

func (b *relationshipScan) stubFor(t types.Type, method *types.Func) *relationshipDecl {
	obj, _, _ := types.LookupFieldOrMethod(t, false, method.Pkg(), method.Name())
	fn, ok := obj.(*types.Func)
	if !ok {
		return nil
	}
	if d := b.objects[fn.Origin()]; d != nil && d.stub != "" {
		return d
	}
	return nil
}

func (d *relationshipDecl) stubSite() RelationshipSite {
	site := d.Location
	site.Kind = "stub"
	site.Symbol += " " + d.stub
	return site
}

func (b *relationshipScan) enclosing(pos token.Position) *relationshipDecl {
	for _, d := range b.byFile[pos.Filename] {
		start, end := positionRange(d.pkg.fset, d.node)
		if (pos.Line > start.Line || (pos.Line == start.Line && pos.Column >= start.Column)) &&
			(pos.Line < end.Line || (pos.Line == end.Line && pos.Column < end.Column)) {
			return d
		}
	}
	return nil
}

// Match on the machine evidence fields and enclosing declaration. A short
// interface name in a stub finding is local to the implementing package.
func (b *relationshipScan) subject(issue Issue, d *relationshipDecl, fields map[string]string) (string, *relationshipDecl) {
	if d == nil {
		return issue.Subject, nil
	}
	owner := d
	if d.owner != nil {
		owner = d.owner
	}
	switch issue.Rule {
	case RuleISP:
		if d.Kind == "interface" {
			return d.Qualified, d
		}
		if d.pkg.typeComplete && d.pkg.typePkg != nil {
			if iface := b.objects[d.pkg.typePkg.Scope().Lookup(fields["interface"])]; iface != nil && iface.Kind == "interface" {
				return iface.Qualified, iface
			}
			var contract *relationshipDecl
			ast.Inspect(d.node, func(n ast.Node) bool {
				f, ok := n.(*ast.Field)
				if !ok {
					return true
				}
				for _, id := range f.Names {
					if positionKey(d.pkg.fset.Position(id.Pos())) == positionKey(issue.Pos) {
						contract = b.objects[relationshipType(d.pkg.info.TypeOf(f.Type))]
					}
				}
				return false
			})
			if contract != nil && contract.Kind == "interface" {
				return contract.Qualified, contract
			}
		}
	case RuleOCP:
		if src := firstIdentityField(fields, "source", "field"); src != "" && !strings.HasPrefix(src, "syntax-binding:") {
			if src != "any" && src != "interface{}" {
				return src, owner
			}
		}
	case RuleDIP:
		if d.Kind == "import" {
			return d.Package + " -> " + d.Qualified, d
		}
		if d.Kind == "constructor" && d.obj != nil {
			result := d.obj.(*types.Func).Signature().Results()
			if result.Len() > 0 {
				if t := b.objects[relationshipType(result.At(0).Type())]; t != nil {
					return t.Qualified, t
				}
			}
		}
	case RuleLSP:
		contract := fields["contract"]
		if issue.Check == CheckLSPNonExactEOF {
			contract = "io.Reader"
		}
		if contract == "" {
			contract = fields["field"]
		}
		return owner.Qualified + " / " + contract, owner
	case RuleSRP:
	}
	return owner.Qualified, owner
}

func (b *relationshipScan) addFinding(issue Issue) {
	_, fields := parseEvidenceIdentity(issue.Evidence)
	d := b.enclosing(issue.Pos)
	subject, target := b.subject(issue, d, fields)
	key := string(issue.Rule) + ":" + subject
	g := b.groups[key]
	if g == nil {
		g = &FindingGroup{Key: key, Family: issue.Rule, Summary: subject, Signatures: []string{}, Uncertainty: []string{}, Symbols: []string{}, Evidence: []RelationshipSite{}}
		b.groups[key] = g
		if target == nil || target.obj == nil {
			g.Uncertainty = append(g.Uncertainty, "No resolved declaration for this site. Check missing types and file coverage.")
		}
		g.guidance(target, fields)
	}
	fp := issue.Fingerprint()
	g.Fingerprints = append(g.Fingerprints, fp)
	primary := b.site(issue.Pos, string(issue.Check), subject)
	g.Evidence = append(g.Evidence, primary)
	if d != nil {
		g.include(d, fp)
	}
	if target != nil && target != d {
		g.include(target, fp)
	}
	if d != nil && issue.Check == CheckISPStubImplementation {
		b.stubs[d] = fp
		d.stubGroup = g
		g.Evidence = append(g.Evidence, d.stubSite())
	}
	if issue.Rule == RuleOCP {
		if variants := firstIdentityField(fields, "variants", "shared"); variants != "" {
			g.Signatures = append(g.Signatures, strings.Split(variants, ",")...)
		}
		b.dispatchRisk(issue.Pos, subject, fp)
	}
	for _, related := range issue.Related {
		name := subject
		if other := b.enclosing(related.Pos); other != nil {
			name = other.Qualified
			g.include(other, fp)
		}
		g.Evidence = append(g.Evidence, b.site(related.Pos, "related", name))
		if issue.Rule == RuleOCP {
			b.dispatchRisk(related.Pos, subject, fp)
		}
	}
	if target != nil {
		b.boundaryRisks(target, issue)
	}
}

func (g *FindingGroup) include(d *relationshipDecl, fp string) {
	d.Fingerprints = append(d.Fingerprints, fp)
	if slices.Contains(g.Symbols, d.Qualified) {
		return
	}
	g.Symbols = append(g.Symbols, d.Qualified)
	g.Evidence = append(g.Evidence, d.Location)
	// Dispatch evidence comes from the specific switch sites and their
	// variants. Other calls inside those functions can be numerous and do
	// not imply a shared decision. They remain available through context.
	if g.Family == RuleOCP {
		return
	}
	g.Evidence = append(g.Evidence, d.Evidence...)
	g.Signatures = append(g.Signatures, d.Signatures...)
}

func (g *FindingGroup) guidance(d *relationshipDecl, fields map[string]string) {
	subject := g.Summary
	var constraint, exception, test string
	switch g.Family {
	case RuleISP:
		g.Summary = subject + " capability mismatch"
		g.Advice = "Narrow " + subject + " at the consumer to the operations it uses. Verify each candidate actually supports those operations."
		constraint = "Exclude implementations that cannot support the requested operation even if their method sets match."
		exception = "An adapter may deliberately signal an unsupported operation if the caller handles it."
		test = "Exercise each required operation with the wired implementation and check the result and error."
	case RuleSRP:
		g.Summary = subject + " method and state boundaries"
		g.Advice = "Review shared fields and calls in " + subject + " before moving any methods."
		if d != nil && len(d.Clusters) > 1 {
			g.Advice += " Consider extracting " + strings.Join(d.Clusters[0].Symbols, ", ") + " together after checking writes."
		} else {
			g.Uncertainty = append(g.Uncertainty, "No independent method cluster was established.")
		}
		constraint = "Preserve ownership of mutable fields and synchronization across method calls."
		exception = "A cohesive state machine can require many operations."
		test = "Exercise state transitions across the proposed boundary, including concurrent updates."
	case RuleDIP:
		g.Summary = subject + " dependency boundary"
		dependency := firstIdentityField(fields, "dependency", "callee", "to", "symbol", "type")
		if dependency == "" {
			dependency = "the dependency"
		}
		g.Advice = "Pass " + dependency + " into " + subject + " and move its construction to the composition root."
		constraint = "Preserve initialization errors and resource lifetime."
		exception = "Explicit application wiring and value objects can legitimately depend on concrete types."
		test = "Construct the consumer with a substitute and exercise real startup and cleanup."
	case RuleOCP:
		g.Summary = subject + " dispatch sites"
		g.Advice = "Review the dispatch sites for " + subject + " together and isolate one shared decision."
		constraint = "Preserve default handling and the behavior of each variant."
		exception = "A deliberately closed set of variants can justify exhaustive dispatch."
		test = "Exercise each shared variant and the unknown case at each affected site."
	case RuleLSP:
		g.Summary = subject + " contract failure"
		g.Advice = "Restore the " + subject + " contract at " + firstIdentityField(fields, "method", "field") + " before changing its callers."
		constraint = "Preserve behavior observable by callers through the interface."
		exception = "A restricted adapter needs an explicit narrower contract."
		test = "Call the promoted methods on the zero value and after initialization."
		if strings.Contains(subject, "io.Reader") {
			test = "Read with a short buffer until EOF. Check all bytes are retained and final error equals io.EOF."
		}
		if fields["contract"] == "net.Conn" {
			test = "Set an expired deadline and check that blocked I/O times out."
		}
	}
	g.Constraints = []string{constraint}
	g.Exceptions = []string{exception}
	g.Tests = []string{test}
}

func (b *relationshipScan) finish() RelationshipIndex {
	for _, g := range b.groups {
		g.Fingerprints = sortedRelationshipStrings(g.Fingerprints)
		g.Signatures = sortedRelationshipStrings(g.Signatures)
		g.Symbols = sortedRelationshipStrings(g.Symbols)
		g.Evidence = sortedRelationshipSites(g.Evidence)
		if g.Family == RuleISP {
			if len(g.Signatures) > 0 {
				g.Advice += " Required methods include " + strings.Join(g.Signatures, ", ") + "."
			} else {
				g.Uncertainty = append(g.Uncertainty, "No direct method use was resolved for this contract.")
			}
			for _, site := range g.Evidence {
				if site.Kind == "stub" {
					g.Advice += " " + site.Symbol + "."
				}
			}
		}
		b.idx.Groups = append(b.idx.Groups, *g)
	}
	for _, d := range b.decls {
		d.Fingerprints = sortedRelationshipStrings(d.Fingerprints)
		d.Methods = sortedRelationshipStrings(d.Methods)
		d.Dependencies = sortedRelationshipStrings(d.Dependencies)
		d.Signatures = sortedRelationshipStrings(d.Signatures)
		d.Implementations = sortedRelationshipStrings(d.Implementations)
		d.Evidence = sortedRelationshipSites(d.Evidence)
		b.idx.Symbols = append(b.idx.Symbols, d.SymbolContext)
	}
	slices.SortFunc(b.idx.Groups, func(a, c FindingGroup) int { return cmp.Compare(a.Key, c.Key) })
	slices.SortFunc(b.idx.Risks, func(a, c RiskPath) int { return cmp.Compare(a.Key, c.Key) })
	slices.Sort(b.idx.Limitations)
	return b.idx
}

func sortedRelationshipStrings(items []string) []string {
	slices.Sort(items)
	return slices.Compact(items)
}

func sortedRelationshipSites(items []RelationshipSite) []RelationshipSite {
	slices.SortFunc(items, func(a, c RelationshipSite) int {
		return cmp.Or(cmp.Compare(a.Path, c.Path), cmp.Compare(a.Line, c.Line), cmp.Compare(a.Column, c.Column), cmp.Compare(a.Kind, c.Kind), cmp.Compare(a.Symbol, c.Symbol))
	})
	return slices.Compact(items)
}
