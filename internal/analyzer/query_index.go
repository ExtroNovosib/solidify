package analyzer

import (
	"fmt"
	"go/ast"
	"go/types"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// QueryIndex keeps typed facts independently of diagnostics. It has no compiler
// pointers and is intentionally absent from the v1 relationship wire format.
type QueryIndex struct {
	Symbols     map[string]QuerySymbol
	Edges       []QueryEdge
	Imports     []QueryImport
	TestsLoaded bool
	Incomplete  bool
	Details     []string
}

type QuerySymbol struct {
	SymbolContext
	EndLine                  int
	Typed, Generated, Vendor bool
	SourceKey                string
	TestPackage              string // runnable entry point only
	Owner                    string
	MethodsUsed              []string
	Shape                    []string
}

type QueryEdge struct {
	From      string           `json:"from"`
	To        string           `json:"to"`
	Kind      string           `json:"kind"`
	Site      RelationshipSite `json:"site"`
	Potential bool             `json:"potential,omitempty"`
}

type QueryImport struct {
	Package   string           `json:"package"`
	Site      RelationshipSite `json:"site"`
	Forbidden bool             `json:"forbidden"`
	Layer     string           `json:"target_layer,omitempty"`
}

type queryBuilder struct {
	*relationshipScan
	typesByName map[string]types.Type
	keys        map[types.Object]string
	extraDecls  []*relationshipDecl
	calls       map[*ast.CallExpr]relationshipCall
	ids         map[*relationshipDecl]string
}

func (b *relationshipScan) projectQueries(pkgs []*packageFiles) {
	q := queryBuilder{
		relationshipScan: b,
		calls:            map[*ast.CallExpr]relationshipCall{},
		typesByName:      map[string]types.Type{},
		keys:             map[types.Object]string{},
		ids:              map[*relationshipDecl]string{},
	}
	b.idx.Queries = QueryIndex{Symbols: make(map[string]QuerySymbol), TestsLoaded: b.cfg.IncludeTests, Details: b.cfg.DIPDetailImports}
	for _, d := range b.decls {
		q.register(d, false)
	}
	for _, p := range pkgs {
		if !p.typeComplete || p.info == nil {
			b.idx.Queries.Incomplete = true
		}
		q.files(p)
	}
	for _, c := range b.calls {
		q.calls[c.node] = c
	}
	for _, d := range b.decls {
		if d.obj == nil {
			continue
		}
		q.references(d)
		if d.Kind == "interface" {
			q.implementers(d)
		}
	}
	for _, d := range q.extraDecls {
		q.references(d)
	}
}

func (q *queryBuilder) register(d *relationshipDecl, generated bool) {
	id := d.Qualified
	if d.Name == "init" || d.Name == "_" {
		id = fmt.Sprintf("%s@%s:%d:%d", id, d.Location.Path, d.Location.Line, d.Location.Column)
	}
	q.ids[d] = id
	pos := d.pkg.fset.PositionFor(d.node.Pos(), false)
	s := QuerySymbol{SymbolContext: d.SymbolContext, SourceKey: q.workspace.SourceKey(pos.Filename), EndLine: d.pkg.fset.PositionFor(d.node.End(), false).Line,
		Generated: generated, Vendor: strings.Contains("/"+d.Location.Path, "/vendor/"), Typed: d.obj != nil}
	s.Location = q.site(pos, "declaration", d.Qualified)
	if d.obj != nil {
		q.keys[d.obj] = id
		if d.Kind == "type" {
			q.typesByName[id] = d.obj.Type()
		}
		if fn, ok := d.obj.(*types.Func); ok {
			sig := fn.Signature()
			s.Signature = types.TypeString(sig, nil)
			if recv := sig.Recv(); recv != nil {
				if t := relationshipType(recv.Type()); t != nil && t.Pkg() != nil {
					s.Owner = t.Pkg().Path() + "." + t.Name()
				}
			}
			for param := range sig.Params().Variables() {
				s.Shape = append(s.Shape, "in "+types.TypeString(param.Type(), nil))
			}
			for result := range sig.Results().Variables() {
				s.Shape = append(s.Shape, "out "+types.TypeString(result.Type(), nil))
			}
			if strings.HasSuffix(d.Location.Path, "_test.go") && runnableTest(fn) {
				s.TestPackage = d.Package
				if strings.HasSuffix(d.pkg.pkgName, "_test") {
					s.TestPackage = strings.TrimSuffix(d.Package, "_test")
				}
			}
		}
		if st, ok := d.obj.Type().Underlying().(*types.Struct); ok {
			for f := range st.Fields() {
				s.Shape = append(s.Shape, f.Name()+" "+types.TypeString(f.Type(), nil))
			}
		}
		for _, u := range d.uses {
			s.MethodsUsed = append(s.MethodsUsed, u.contract.Qualified+"."+relationshipSignature(u.method))
		}
	}
	s.MethodsUsed = sortedRelationshipStrings(s.MethodsUsed)
	s.Shape = sortedRelationshipStrings(s.Shape)
	q.idx.Queries.Symbols[id] = s
}

func runnableTest(fn *types.Func) bool {
	rest, ok := strings.CutPrefix(fn.Name(), "Test")
	r, _ := utf8.DecodeRuneInString(rest)
	sig := fn.Signature()
	if !ok || unicode.IsLower(r) || sig.Recv() != nil || sig.TypeParams().Len() != 0 || sig.Params().Len() != 1 || sig.Results().Len() != 0 {
		return false
	}
	ptr, ok := types.Unalias(sig.Params().At(0).Type()).(*types.Pointer)
	if !ok {
		return false
	}
	t, ok := types.Unalias(ptr.Elem()).(*types.Named)
	return ok && t.Obj().Pkg() != nil && t.Obj().Pkg().Path() == "testing" && t.Obj().Name() == "T"
}

func (q *queryBuilder) files(p *packageFiles) {
	for _, f := range p.packageCheckFiles() {
		gen := skipGenerated(p, f)
		if !gen {
			for _, spec := range f.Imports {
				q.recordImport(p, spec)
			}
		}
		for _, decl := range f.Decls {
			switch n := decl.(type) {
			case *ast.FuncDecl:
				if gen {
					owner, kind := "", "function"
					if n.Recv != nil && len(n.Recv.List) > 0 {
						owner = receiverTypeName(n.Recv.List[0].Type) + "."
						kind = "method"
					} else if isDIPFactoryFunction(n.Name.Name) && n.Type.Results != nil {
						kind = "constructor"
					}
					q.extra(p, n, n.Name, kind, owner, true)
				}
			case *ast.GenDecl:
				for _, spec := range n.Specs {
					switch t := spec.(type) {
					case *ast.TypeSpec:
						iface, ok := t.Type.(*ast.InterfaceType)
						if gen {
							kind := "type"
							if ok {
								kind = "interface"
							}
							q.extra(p, t, t.Name, kind, "", true)
						}
						if ok {
							for _, field := range iface.Methods.List {
								for _, id := range field.Names {
									q.extra(p, field, id, "interface_method", t.Name.Name+".", gen)
								}
							}
						}
					case *ast.ValueSpec:
						for _, id := range t.Names {
							q.extra(p, t, id, n.Tok.String(), "", gen)
						}
					}
				}
			}
		}
	}
}

func (q *queryBuilder) extra(p *packageFiles, node ast.Node, id *ast.Ident, kind, owner string, gen bool) {
	name := p.pkgPath + "." + owner + id.Name
	d := &relationshipDecl{pkg: p, node: node, SymbolContext: SymbolContext{Qualified: name, Name: id.Name, Kind: kind, Package: p.pkgPath, Location: q.site(p.fset.Position(node.Pos()), "declaration", name)}}
	if p.typeComplete && p.info != nil {
		d.obj = p.info.Defs[id]
		if kind == "type" && d.obj != nil {
			for sel := range types.NewMethodSet(types.NewPointer(d.obj.Type())).Methods() {
				d.Methods = append(d.Methods, relationshipSignature(sel.Obj().(*types.Func)))
			}
		}
	}
	q.register(d, gen)
	if d.obj != nil {
		q.extraDecls = append(q.extraDecls, d)
	}
	if owner != "" {
		q.edge(name, p.pkgPath+"."+strings.TrimSuffix(owner, "."), "member", d.Location, false)
	}
}

func (q *queryBuilder) recordImport(p *packageFiles, spec *ast.ImportSpec) {
	imp, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return
	}
	cfg := q.cfg
	legacy := dipArchitectureEnabled(cfg) && matchesAnyPackagePattern(p.pkgPath, cfg.OCPLogicPackages) && dipForbiddenLogicImport(imp, cfg) && (imp != "net/http" || !httpImportIsDataOnly(p))
	layer := layerForPackage(p.pkgPath, cfg.ArchitectureLayers)
	forbidden := !matchesAnyPackagePattern(p.pkgPath, cfg.OCPCompositionRoots) && (legacy || layerForbidsImport(cfg.ArchitectureLayers, layer, imp))
	q.idx.Queries.Imports = append(q.idx.Queries.Imports, QueryImport{Package: p.pkgPath, Site: q.site(p.fset.Position(spec.Pos()), "import", imp), Forbidden: forbidden, Layer: layerForPackage(imp, cfg.ArchitectureLayers)})
}

func (q *queryBuilder) edge(from, to, kind string, site RelationshipSite, potential bool) {
	if from == "" || to == "" || from == to {
		return
	}
	q.idx.Queries.Edges = append(q.idx.Queries.Edges, QueryEdge{From: from, To: to, Kind: kind, Site: site, Potential: potential})
}

// Preserve object identity, including instantiated methods. A selected package
// and its test variant may use distinct go/types objects for the same source.
func (q *queryBuilder) lookup(obj types.Object) string {
	if obj == nil || obj.Pkg() == nil {
		return ""
	}
	if f, ok := obj.(*types.Func); ok {
		obj = f.Origin()
	}
	if id := q.keys[obj]; id != "" {
		return id
	}
	name := obj.Pkg().Path() + "."
	if fn, ok := obj.(*types.Func); ok && fn.Signature().Recv() != nil {
		t := relationshipType(fn.Signature().Recv().Type())
		if t == nil || t.Pkg() == nil {
			return ""
		}
		name = t.Pkg().Path() + "." + t.Name() + "."
	} else if obj.Parent() != obj.Pkg().Scope() {
		return ""
	}
	name += obj.Name()
	if _, ok := q.idx.Queries.Symbols[name]; ok {
		return name
	}
	return ""
}

func (q *queryBuilder) references(d *relationshipDecl) {
	from, info := q.ids[d], d.pkg.info
	calls := map[*ast.Ident]*ast.CallExpr{}
	ast.Inspect(d.node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if c, ok := q.calls[x]; ok {
				q.edge(from, q.ids[c.target], c.site.Kind, c.site, false)
			}
			fun := ast.Unparen(x.Fun)
			switch y := fun.(type) {
			case *ast.IndexExpr:
				fun = y.X
			case *ast.IndexListExpr:
				fun = y.X
			}
			switch y := fun.(type) {
			case *ast.Ident:
				calls[y] = x
			case *ast.SelectorExpr:
				calls[y.Sel] = x
			}
		case *ast.SelectorExpr:
			if sel := info.Selections[x]; sel != nil && sel.Kind() == types.FieldVal {
				t := relationshipType(sel.Recv())
				if t == nil {
					return true
				}
				to := q.lookup(t)
				q.edge(from, to, "field", q.site(d.pkg.fset.Position(x.Sel.Pos()), "field", x.Sel.Name), false)
			}
		case *ast.Ident:
			obj := info.Uses[x]
			to := q.lookup(obj)
			if to == "" || to == from {
				return true
			}
			kind, potential := "reference", false
			switch obj.(type) {
			case *types.TypeName:
				kind = "type"
			case *types.Func:
				if call := calls[x]; call != nil {
					if _, seen := q.calls[call]; seen {
						return true
					}
					kind = "call"
					if q.idx.Queries.Symbols[to].Kind == "constructor" {
						kind = "wiring"
					}
				} else {
					kind, potential = "function_value", true
				}
			}
			q.edge(from, to, kind, q.site(d.pkg.fset.Position(x.Pos()), kind, to), potential)
		}
		return true
	})
}

func (q *queryBuilder) implementers(d *relationshipDecl) {
	iface := d.obj.Type().Underlying().(*types.Interface)
	for _, name := range d.Implementations {
		impl := strings.TrimPrefix(name, "*")
		s := q.idx.Queries.Symbols[impl]
		q.edge(impl, d.Qualified, "implements", s.Location, true)
		typ := q.typesByName[impl]
		if typ == nil {
			continue
		}
		for m := range iface.Methods() {
			f, _, _ := types.LookupFieldOrMethod(typ, true, m.Pkg(), m.Name())
			concrete, contract := q.lookup(f), q.lookup(m)
			if concrete == "" || contract == "" {
				continue
			}
			q.edge(concrete, contract, "implements_method", q.idx.Queries.Symbols[concrete].Location, true)
			q.edge(contract, concrete, "possible_dispatch", q.idx.Queries.Symbols[contract].Location, true)
		}
	}
}
