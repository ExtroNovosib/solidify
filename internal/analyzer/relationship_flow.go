package analyzer

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// Keep only single-definition local values. Invalidate for the entire body,
// including closure writes, address escapes and range assignment.
func (d *relationshipDecl) collectBindings(body *ast.BlockStmt) {
	info := d.pkg.info
	d.bindings = make(map[types.Object]ast.Expr)
	bind := func(e ast.Expr, value ast.Expr) {
		if e == nil {
			return
		}
		id, ok := ast.Unparen(e).(*ast.Ident)
		if !ok {
			return
		}
		obj := info.ObjectOf(id)
		if obj == nil {
			return
		}
		if info.Defs[id] == nil {
			value = nil
		}
		d.bindings[obj] = value
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.AssignStmt:
			for i, x := range e.Lhs {
				var value ast.Expr
				if len(e.Lhs) == len(e.Rhs) {
					value = e.Rhs[i]
				}
				bind(x, value)
			}
		case *ast.ValueSpec:
			for i, x := range e.Names {
				var value ast.Expr
				if len(e.Names) == len(e.Values) {
					value = e.Values[i]
				}
				bind(x, value)
			}
		case *ast.RangeStmt:
			bind(e.Key, nil)
			bind(e.Value, nil)
		case *ast.UnaryExpr:
			if e.Op == token.AND {
				bind(e.X, nil)
			}
		}
		return true
	})
}

func (d *relationshipDecl) origin(x ast.Expr) ast.Expr {
	for range 16 {
		if x == nil {
			return nil
		}
		x = ast.Unparen(x)
		id, ok := x.(*ast.Ident)
		if !ok {
			return x
		}
		next, bound := d.bindings[d.pkg.info.ObjectOf(id)]
		if !bound {
			return x
		}
		x = next
	}
	return nil
}

type flowParam struct {
	decl  *relationshipDecl
	index int
}
type flowEdge struct {
	call  relationshipCall
	to    flowParam
	index int
}

func (c relationshipCall) offset() int {
	if e, ok := ast.Unparen(c.node.Fun).(*ast.SelectorExpr); ok {
		if sel := c.caller.pkg.info.Selections[e]; sel != nil && sel.Kind() == types.MethodExpr {
			return 1
		}
	}
	return 0
}

func (d *relationshipDecl) parameter(x ast.Expr) int {
	id, ok := d.origin(x).(*ast.Ident)
	if !ok {
		return -1
	}
	params := d.obj.(*types.Func).Signature().Params()
	for i := 0; i < params.Len(); i++ {
		if d.pkg.info.ObjectOf(id) == params.At(i) {
			return i
		}
	}
	return -1
}

// Resolve a constructor returning an interface only when the body has a
// single explicit return, with a concrete expression or a forwarded input.
func (b *relationshipScan) argument(c relationshipCall, x ast.Expr) (types.Type, *relationshipDecl) {
	info := c.caller.pkg.info
	t := info.TypeOf(x)
	if t == nil {
		return nil, nil
	}
	if _, ok := t.Underlying().(*types.Interface); !ok {
		return t, nil
	}
	x = c.caller.origin(x)
	if x == nil {
		return nil, nil
	}
	if call, ok := x.(*ast.CallExpr); ok {
		if info.Types[call.Fun].IsType() && len(call.Args) == 1 {
			return info.TypeOf(call.Args[0]), nil
		}
		fn, _ := typeutil.Callee(info, call).(*types.Func)
		if fn != nil {
			ctor := b.objects[fn.Origin()]
			if ctor != nil && ctor.Kind == "constructor" && fn.Signature().Recv() == nil {
				body := ctor.node.(*ast.FuncDecl).Body
				if body != nil && len(body.List) == 1 {
					if ret, ok := body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
						result := ret.Results[0]
						if i := ctor.parameter(result); i >= 0 && i < len(call.Args) {
							return info.TypeOf(call.Args[i]), ctor
						}
						return ctor.pkg.info.TypeOf(result), ctor
					}
				}
			}
		}
	}
	return info.TypeOf(x), nil
}

type stubTrace struct {
	scan      *relationshipScan
	forward   map[flowParam][]flowEdge
	remaining int
}

func (b *relationshipScan) stubPaths() {
	tr := stubTrace{b, make(map[flowParam][]flowEdge), 100000}
	var starts []flowEdge
	for _, c := range b.calls {
		params := c.target.obj.(*types.Func).Signature().Params()
		offset := c.offset()
		for i := 0; i < params.Len() && i+offset < len(c.node.Args); i++ {
			if _, ok := params.At(i).Type().Underlying().(*types.Interface); !ok {
				continue
			}
			edge := flowEdge{c, flowParam{c.target, i}, i + offset}
			arg := c.node.Args[edge.index]
			if j := c.caller.parameter(arg); j >= 0 {
				src := flowParam{c.caller, j}
				tr.forward[src] = append(tr.forward[src], edge)
			}
			starts = append(starts, edge)
		}
	}
	for _, e := range starts {
		t, ctor := b.argument(e.call, e.call.node.Args[e.index])
		if t == nil {
			b.limit("Reassigned or unresolved interface arguments are not followed.")
			continue
		}
		if _, unknown := t.Underlying().(*types.Interface); unknown {
			b.limit("Forwarded interfaces without a known concrete caller remain unresolved.")
			continue
		}
		tr.walk(t, ctor, []flowEdge{e})
	}
}

func (tr *stubTrace) walk(t types.Type, ctor *relationshipDecl, path []flowEdge) {
	if tr.remaining <= 0 || len(path) > 8 {
		tr.scan.limit("Interface flow truncated at eight calls or 100000 visited edges.")
		return
	}
	tr.remaining--
	last := path[len(path)-1].to
	for _, u := range last.decl.uses {
		if u.parameter != last.index {
			continue
		}
		stub := tr.scan.stubFor(t, u.method)
		if stub != nil && tr.scan.stubs[stub] != "" {
			tr.scan.recordStub(t, ctor, path, u, stub)
		}
	}
	for _, next := range tr.forward[last] {
		if slices.ContainsFunc(path, func(e flowEdge) bool { return e.to == next.to }) {
			continue
		}
		tr.walk(t, ctor, append(path, next))
		if tr.remaining <= 0 {
			break
		}
	}
}

func (b *relationshipScan) recordStub(t types.Type, ctor *relationshipDecl, path []flowEdge, u interfaceUse, stub *relationshipDecl) {
	fp := b.stubs[stub]
	caller := path[0].call.caller
	names := []string{caller.Qualified}
	decls := []*relationshipDecl{caller, u.contract, stub.owner}
	var sites []RelationshipSite
	if ctor != nil {
		names = append(names, ctor.Qualified)
		decls = append(decls, ctor)
		sites = append(sites, ctor.Location)
	}
	for _, edge := range path {
		names = append(names, fmt.Sprintf("%s[%d]", edge.to.decl.Qualified, edge.index))
		sites = append(sites, edge.call.site)
		decls = append(decls, edge.to.decl)
	}
	concrete := types.TypeString(t, nil)
	chain := strings.Join(names, " -> ")
	identity := fmt.Sprintf("%s -> %s -> %s.%s", chain, concrete, stub.Qualified, types.TypeString(u.method.Type(), nil))
	summary := fmt.Sprintf("%s passes %s to %s, which calls %s. The selected stub %s. Runtime execution is unknown.", caller.Qualified, concrete, strings.Join(names[1:], " -> "), u.method.Name(), stub.stubSite().Symbol)
	sites = append(sites, u.site, stub.stubSite())
	b.risk("stub-call", identity, summary, fp, sites...)
	if g := stub.stubGroup; g != nil {
		g.include(u.contract, fp)
		g.include(path[len(path)-1].to.decl, fp)
		g.Evidence = append(g.Evidence, sites...)
		for _, e := range path {
			g.Symbols = append(g.Symbols, e.call.caller.Qualified)
		}
	}
	u.contract.Evidence = append(u.contract.Evidence, stub.stubSite())
	for _, d := range decls {
		if d != nil {
			d.Fingerprints = append(d.Fingerprints, fp)
		}
	}
}
