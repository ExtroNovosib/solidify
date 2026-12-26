package analyzer

import (
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type relationshipDecl struct {
	SymbolContext
	pkg             *packageFiles
	node            ast.Node
	obj             types.Object
	owner           *relationshipDecl
	stub            string
	reassigned      bool
	contracts       []*relationshipDecl
	boundaryChecked map[Rule]bool
	stubGroup       *FindingGroup
	uses            []interfaceUse
}

type interfaceUse struct {
	contract  *relationshipDecl
	method    *types.Func
	parameter int
	site      RelationshipSite
}

type relationshipCall struct {
	caller, target *relationshipDecl
	node           *ast.CallExpr
	site           RelationshipSite
}

type relationshipScan struct {
	idx        RelationshipIndex
	cfg        Config
	workspace  ReviewWorkspace
	decls      []*relationshipDecl
	objects    map[types.Object]*relationshipDecl
	byFile     map[string][]*relationshipDecl
	calls      []relationshipCall
	groups     map[string]*FindingGroup
	stubs      map[*relationshipDecl]string
	riskCounts map[string]int
}

// AnalyzeRelationships uses the same file policy as RunWithOptions. Only
// completed packages contribute object identities or concrete call edges.
func AnalyzeRelationships(pkgs []*packageFiles, cfg Config, issues []Issue, stats ExecutionStats) RelationshipIndex {
	pkgs = prepareRunPackages(pkgs, cfg)
	b := relationshipScan{idx: emptyRelationships(), cfg: cfg, workspace: DescribeReviewWorkspace(pkgs, nil),
		objects: map[types.Object]*relationshipDecl{}, byFile: map[string][]*relationshipDecl{},
		groups: map[string]*FindingGroup{}, stubs: map[*relationshipDecl]string{}, riskCounts: map[string]int{}}
	b.limit("External consumers and runtime reachability are unknown.")
	for _, p := range stats.Packages {
		if p.SkippedLocal {
			b.limit("Local checks skipped for " + p.Package + ".")
		}
	}
	for _, p := range pkgs {
		if !p.typeComplete || p.info == nil {
			b.limit("Incomplete types for " + p.pkgPath + ". Implementation and call evidence is unavailable.")
		}
		b.declarations(p)
	}
	slices.SortStableFunc(b.decls, func(a, c *relationshipDecl) int { return cmp.Compare(a.Qualified, c.Qualified) })
	for _, d := range b.decls {
		if d.obj != nil {
			b.inspect(d)
		}
	}
	b.implementations()
	for _, issue := range issues {
		b.addFinding(issue)
	}
	b.linkStubContracts()
	b.stubPaths()
	return b.finish()
}

func (b *relationshipScan) limit(reason string) {
	if !slices.Contains(b.idx.Limitations, reason) {
		b.idx.Limitations = append(b.idx.Limitations, reason)
	}
}

func (b *relationshipScan) site(pos token.Position, kind, name string) RelationshipSite {
	return RelationshipSite{Kind: kind, Symbol: name, Path: b.workspace.Path(pos.Filename), Line: pos.Line, Column: pos.Column}
}

func (b *relationshipScan) declarations(p *packageFiles) {
	names := map[string]*relationshipDecl{}
	for _, f := range p.files {
		if skipGenerated(p, f) {
			continue
		}
		for _, decl := range f.Decls {
			switch n := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range n.Specs {
					switch t := spec.(type) {
					case *ast.TypeSpec:
						kind := "type"
						if _, ok := t.Type.(*ast.InterfaceType); ok {
							kind = "interface"
						}
						names[t.Name.Name] = b.declare(p, t, t.Name, kind, "")
					case *ast.ImportSpec:
						path, _ := strconv.Unquote(t.Path.Value)
						pos := p.fset.Position(t.Pos())
						b.byFile[pos.Filename] = append(b.byFile[pos.Filename], &relationshipDecl{pkg: p, node: t, SymbolContext: SymbolContext{Qualified: path, Kind: "import", Package: p.pkgPath, Location: b.site(pos, "import", path)}})
					}
				}
			case *ast.FuncDecl:
				kind, owner := "function", ""
				if n.Recv != nil && len(n.Recv.List) > 0 {
					kind, owner = "method", receiverTypeName(n.Recv.List[0].Type)+"."
				} else if isDIPFactoryFunction(n.Name.Name) && n.Type.Results != nil {
					kind = "constructor"
				}
				b.declare(p, n, n.Name, kind, owner)
			}
		}
	}
	for _, profile := range buildSRPTypeProfiles(p.fset, p.files, p.info, p.typePkg, p) {
		if d := names[profile.name]; d != nil {
			d.Clusters = srpProfileSymbolGroups(profile)
		}
	}
}

func (b *relationshipScan) declare(p *packageFiles, n ast.Node, id *ast.Ident, kind, owner string) *relationshipDecl {
	name := p.pkgPath + "." + owner + id.Name
	pos := p.fset.Position(n.Pos())
	d := &relationshipDecl{pkg: p, node: n, SymbolContext: SymbolContext{Name: id.Name, Qualified: name, Kind: kind, Package: p.pkgPath,
		Location: b.site(pos, "declaration", name), Methods: []string{}, Implementations: []string{}, Dependencies: []string{}, Signatures: []string{}, Fingerprints: []string{}, Clusters: []SymbolGroup{}, Evidence: []RelationshipSite{}}}
	if p.typeComplete && p.info != nil {
		d.obj = p.info.Defs[id]
		if d.obj != nil {
			b.objects[d.obj] = d
			if _, ok := d.obj.Type().Underlying().(*types.Interface); ok {
				d.Kind = "interface"
			}
		}
	}
	b.decls = append(b.decls, d)
	b.byFile[pos.Filename] = append(b.byFile[pos.Filename], d)
	return d
}

func relationshipType(t types.Type) *types.TypeName {
	if t == nil {
		return nil
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if n, ok := t.(*types.Named); ok {
		return n.Obj()
	}
	return nil
}

func (b *relationshipScan) inspect(d *relationshipDecl) {
	switch n := d.node.(type) {
	case *ast.TypeSpec:
		t := d.obj.Type()
		if d.Kind != "interface" {
			t = types.NewPointer(t)
		}
		for sel := range types.NewMethodSet(t).Methods() {
			fn := sel.Obj().(*types.Func)
			d.Methods = append(d.Methods, relationshipSignature(fn))
			if m := b.objects[fn.Origin()]; m != nil {
				d.Evidence = append(d.Evidence, m.Location)
			}
		}
		if st, ok := n.Type.(*ast.StructType); ok {
			for _, f := range st.Fields.List {
				dep := types.TypeString(d.pkg.info.TypeOf(f.Type), nil)
				d.Dependencies = append(d.Dependencies, dep)
				d.Evidence = append(d.Evidence, b.site(d.pkg.fset.Position(f.Pos()), "field", dep))
			}
		}
	case *ast.FuncDecl:
		fn := d.obj.(*types.Func)
		sig := fn.Signature()
		d.Signature = types.TypeString(sig, nil)
		if sig.Recv() != nil {
			d.owner = b.objects[relationshipType(sig.Recv().Type())]
		}
		for param := range sig.Params().Variables() {
			name := types.TypeString(param.Type(), nil)
			d.Dependencies = append(d.Dependencies, name)
			d.Evidence = append(d.Evidence, b.site(d.pkg.fset.Position(param.Pos()), "input", name))
		}
		if d.Kind == "constructor" && sig.Results().Len() > 0 {
			if target := b.objects[relationshipType(sig.Results().At(0).Type())]; target != nil {
				target.Evidence = append(target.Evidence, b.site(d.pkg.fset.Position(n.Pos()), "constructor", d.Qualified))
			}
		}
		if n.Body == nil {
			return
		}
		if d.owner != nil {
			_, d.stub = stubStatement(n.Body, d.pkg.info)
		}
		ast.Inspect(n.Body, func(node ast.Node) bool {
			switch e := node.(type) {
			case *ast.CallExpr:
				b.call(d, e, sig)
			case *ast.CompositeLit:
				if target := b.objects[relationshipType(d.pkg.info.TypeOf(e))]; target != nil {
					site := b.site(d.pkg.fset.Position(e.Pos()), "construction", d.Qualified)
					target.Evidence = append(target.Evidence, site)
				}
			case *ast.SelectorExpr:
				if s := d.pkg.info.Selections[e]; s != nil && s.Kind() == types.FieldVal && d.owner != nil && relationshipType(s.Recv()) == d.owner.obj {
					d.owner.Evidence = append(d.owner.Evidence, b.site(d.pkg.fset.Position(e.Pos()), "field use", d.Qualified+" uses "+e.Sel.Name))
				}
			case *ast.AssignStmt:
				for _, lhs := range e.Lhs {
					b.write(d, lhs)
					if id, ok := lhs.(*ast.Ident); ok {
						for param := range sig.Params().Variables() {
							if param == d.pkg.info.ObjectOf(id) {
								if _, ok := param.Type().Underlying().(*types.Interface); ok {
									d.reassigned = true
									b.limit("Calls through reassigned interface parameters are unresolved.")
								}
							}
						}
					}
				}
			case *ast.IncDecStmt:
				b.write(d, e.X)
			}
			return true
		})
	}
}

func (b *relationshipScan) write(d *relationshipDecl, expr ast.Expr) {
	if e, ok := expr.(*ast.SelectorExpr); ok && d.owner != nil {
		if sel := d.pkg.info.Selections[e]; sel != nil && relationshipType(sel.Recv()) == d.owner.obj {
			d.owner.Evidence = append(d.owner.Evidence, b.site(d.pkg.fset.Position(e.Pos()), "mutation", d.Qualified+" writes "+e.Sel.Name))
		}
	}
}

func relationshipSignature(fn *types.Func) string {
	return fn.Name() + strings.TrimPrefix(types.TypeString(fn.Type(), func(p *types.Package) string { return p.Name() }), "func")
}

func (b *relationshipScan) call(d *relationshipDecl, call *ast.CallExpr, sig *types.Signature) {
	info := d.pkg.info
	fn, ok := typeutil.Callee(info, call).(*types.Func)
	if !ok {
		if _, indirect := info.TypeOf(call.Fun).(*types.Signature); indirect && !info.Types[call.Fun].IsBuiltin() {
			b.limit("Indirect calls through function values are unresolved.")
		}
		return
	}
	name := fn.FullName()
	site := b.site(d.pkg.fset.Position(call.Pos()), "call", d.Qualified+" calls "+name)
	d.Evidence = append(d.Evidence, site)
	if d.owner != nil {
		d.owner.Evidence = append(d.owner.Evidence, site)
	}
	if fn.Pkg() != nil && fn.Pkg() != d.pkg.typePkg {
		d.Dependencies = append(d.Dependencies, fn.Pkg().Path())
	}
	if target := b.objects[fn.Origin()]; target != nil {
		if target.Kind == "constructor" {
			site.Kind = "wiring"
			if matchesAnyPackagePattern(d.Package, b.cfg.OCPCompositionRoots) || d.Name == "main" {
				site.Kind = "composition root"
			}
			ctor := target.obj.(*types.Func).Signature()
			if ctor.Results().Len() > 0 {
				if supplied := b.objects[relationshipType(ctor.Results().At(0).Type())]; supplied != nil {
					supplied.Evidence = append(supplied.Evidence, site)
				}
			}
			for p := range ctor.Params().Variables() {
				if input := b.objects[relationshipType(p.Type())]; input != nil {
					input.Evidence = append(input.Evidence, site)
				}
			}
		}
		target.Evidence = append(target.Evidence, site)
		b.calls = append(b.calls, relationshipCall{d, target, call, site})
	}
	e, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return
	}
	sel := info.Selections[e]
	if sel == nil || sel.Kind() != types.MethodVal {
		return
	}
	if _, ok := sel.Recv().Underlying().(*types.Interface); !ok {
		return
	}
	contract := b.objects[relationshipType(sel.Recv())]
	if contract == nil {
		b.limit("Some interface declarations are outside the selected packages.")
		return
	}
	param := -1
	if id, ok := ast.Unparen(e.X).(*ast.Ident); ok {
		for i := 0; i < sig.Params().Len(); i++ {
			if info.ObjectOf(id) == sig.Params().At(i) {
				param = i
				break
			}
		}
	}
	if param < 0 {
		b.limit("Unresolved receiver flows through fields or local variables are not followed.")
	}
	site.Kind = "uses"
	use := interfaceUse{contract, fn, param, site}
	d.uses = append(d.uses, use)
	contract.Signatures = append(contract.Signatures, relationshipSignature(fn))
	d.Signatures = append(d.Signatures, relationshipSignature(fn))
	contract.Evidence = append(contract.Evidence, site)
}
