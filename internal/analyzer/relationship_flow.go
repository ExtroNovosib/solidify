package analyzer

import (
	"go/ast"
	"go/token"
	"go/types"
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

const (
	maxFlowCalls        = 8
	maxFlowVisits       = 100000
	maxFlowAlternatives = 8
)

// Frames are call-site specific. In particular, fields are state on a value,
// never global facts indexed by a field's declaration or receiver type.
type dependencyTrace struct {
	scan      *relationshipScan
	remaining int
	methods   map[string]bool
	stubs     []*relationshipDecl
}

type flowStep struct {
	decl  *relationshipDecl
	site  RelationshipSite
	order int
	slot  int
}

type flowFrame struct {
	trace       *dependencyTrace
	root, decl  *relationshipDecl
	path        []flowStep
	locals      map[types.Object]*flowValue
	sig         *types.Signature
	conditional bool
	returns     []flowValue
}

func (b *relationshipScan) stubPaths() {
	if len(b.stubs) == 0 {
		return
	}
	tr := &dependencyTrace{scan: b, remaining: maxFlowVisits, methods: map[string]bool{}}
	for _, d := range b.decls {
		if b.stubs[d] != "" {
			tr.methods[d.Name] = true
			tr.stubs = append(tr.stubs, d)
		}
	}
	for _, d := range b.decls {
		n, ok := d.node.(*ast.FuncDecl)
		if !ok || d.obj == nil || n.Body == nil {
			continue
		}
		f := flowFrame{trace: tr, root: d, decl: d, locals: map[types.Object]*flowValue{}, sig: d.obj.(*types.Func).Signature()}
		f.walk(n.Body)
		if tr.remaining <= 0 {
			break
		}
	}
}

func (f *flowFrame) site(n ast.Node, kind, symbol string) RelationshipSite {
	return f.trace.scan.site(f.decl.pkg.fset.Position(n.Pos()), kind, symbol)
}

func (f *flowFrame) visit() bool {
	if f.trace.remaining <= 0 {
		return false
	}
	f.trace.remaining--
	if f.trace.remaining == 0 {
		f.gap(f.decl.Location, "truncated", "100000 dependency flow visits exhausted")
		return false
	}
	return true
}

// Execute assignments in source order. Nested function bodies are entered
// only by an invocation. Writes in a branch are alternatives to prior values.
func (f *flowFrame) walk(n ast.Node) {
	ast.Inspect(n, func(node ast.Node) bool {
		if node == nil || !f.visit() {
			return false
		}
		switch v := node.(type) {
		case *ast.BlockStmt:
			for _, stmt := range v.List {
				f.walk(stmt)
				if _, done := stmt.(*ast.ReturnStmt); done || f.trace.remaining <= 0 {
					break
				}
			}
			return false
		case *ast.IfStmt:
			if v.Init != nil {
				f.walk(v.Init)
			}
			f.eval(v.Cond)
			f.branch(v.Body)
			if v.Else != nil {
				f.branch(v.Else)
			}
		case *ast.RangeStmt:
			f.eval(v.X)
			for _, lhs := range []ast.Expr{v.Key, v.Value} {
				if lhs != nil {
					f.assign(lhs, flowValue{reason: "range assignment"})
				}
			}
			f.branch(v.Body)
		case *ast.ForStmt:
			if v.Init != nil {
				f.walk(v.Init)
			}
			if v.Cond != nil {
				f.eval(v.Cond)
			}
			f.branch(v.Body)
			if v.Post != nil {
				f.branch(v.Post)
			}
		case *ast.CaseClause:
			for _, stmt := range v.Body {
				f.branch(stmt)
			}
		case *ast.CommClause:
			if v.Comm != nil {
				f.branch(v.Comm)
			}
			for _, stmt := range v.Body {
				f.branch(stmt)
			}
		case *ast.AssignStmt:
			values := f.values(v.Rhs)
			for i, x := range v.Lhs {
				f.assign(x, flowAt(values, i))
			}
		case *ast.ValueSpec:
			values := f.values(v.Values)
			for i, id := range v.Names {
				f.assign(id, flowAt(values, i))
			}
		case *ast.ReturnStmt:
			values := f.values(v.Results)
			for i := 0; i < f.sig.Results().Len(); i++ {
				val := flowAt(values, i)
				if len(v.Results) == 0 {
					if x := f.locals[f.sig.Results().At(i)]; x != nil {
						val = *x
					}
				}
				if i >= len(f.returns) {
					f.returns = append(f.returns, val)
				} else {
					f.returns[i] = f.merge(f.returns[i], val, "multiple return paths")
				}
			}
		case *ast.GoStmt:
			f.branch(v.Call)
		case *ast.DeferStmt:
			f.branch(v.Call)
		case ast.Expr:
			f.eval(v)
		default:
			return true
		}
		return false
	})
}

func (f *flowFrame) branch(n ast.Node) {
	prev := f.conditional
	f.conditional = true
	f.walk(n)
	f.conditional = prev
}

func flowAt(values []flowValue, i int) flowValue {
	if i < len(values) {
		return values[i]
	}
	return flowValue{}
}

func (f *flowFrame) values(xs []ast.Expr) []flowValue {
	if len(xs) == 1 {
		if call, ok := ast.Unparen(xs[0]).(*ast.CallExpr); ok {
			return f.call(call)
		}
	}
	var out []flowValue
	for _, x := range xs {
		out = append(out, f.eval(x))
	}
	return out
}
