package analyzer

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
)

// A pointer refers to a storage cell. Assigning a struct copies its field
// cells, while pointer-valued fields keep their aliases.
type flowValue struct {
	typ     types.Type
	addr    *flowValue
	fields  map[int]*flowValue
	target  *flowTarget
	steps   []flowStep
	slots   [maxFlowCalls]int
	choices []flowValue
	reason  string
}

func (f *flowFrame) mark(v flowValue, step flowStep) flowValue {
	if len(v.steps) >= maxFlowCalls*2 {
		f.gap(step.site, "truncated", "dependency provenance exceeds sixteen selections")
		return flowValue{reason: "provenance truncated"}
	}
	step.order = maxFlowVisits - f.trace.remaining
	v.steps = append(slices.Clip(v.steps), step)
	return v
}

func (f *flowFrame) copyValue(v flowValue) flowValue {
	if len(v.fields) == 0 {
		v.fields = nil
		return v
	}
	fields := v.fields
	v.fields = make(map[int]*flowValue, len(fields))
	for _, i := range slices.Sorted(maps.Keys(fields)) {
		x := fields[i]
		if !f.visit() {
			return flowValue{reason: "field copy truncated"}
		}
		copied := f.copyValue(*x)
		v.fields[i] = &copied
	}
	return v
}

func (f *flowFrame) merge(a, b flowValue, reason string) flowValue {
	out := flowValue{reason: reason}
	for _, v := range []flowValue{a, b} {
		options := v.choices
		if len(options) == 0 {
			options = []flowValue{v}
		}
		for _, opt := range options {
			if len(out.choices) >= maxFlowAlternatives || !f.visit() {
				f.gap(f.decl.Location, "truncated", "more than eight alternative values")
				return out
			}
			out.choices = append(out.choices, opt)
		}
	}
	return out
}

func (f *flowFrame) assign(x ast.Expr, v flowValue) {
	id, _ := x.(*ast.Ident)
	if id != nil && id.Name == "_" {
		return
	}
	dst := f.cell(x)
	if dst == nil {
		return
	}
	if v.typ == nil && v.reason == "" {
		v.typ = f.decl.pkg.info.TypeOf(x)
	}
	v = f.copyValue(v)
	if sel, ok := x.(*ast.SelectorExpr); ok {
		v = f.mark(v, flowStep{decl: f.decl, site: f.site(sel, "assignment", f.decl.Qualified+" sets "+sel.Sel.Name)})
	}
	if f.conditional && f.decl.pkg.info.Defs[id] == nil {
		v = f.merge(*dst, v, "conditional assignment")
	}
	*dst = v
}

func (f *flowFrame) cell(x ast.Expr) *flowValue {
	info := f.decl.pkg.info
	switch e := ast.Unparen(x).(type) {
	case *ast.Ident:
		obj, ok := info.ObjectOf(e).(*types.Var)
		if !ok {
			return nil
		}
		if f.locals[obj] == nil {
			f.locals[obj] = &flowValue{typ: obj.Type()}
		}
		return f.locals[obj]
	case *ast.StarExpr:
		return f.eval(e.X).addr
	case *ast.SelectorExpr:
		sel := info.Selections[e]
		if sel == nil || sel.Kind() != types.FieldVal {
			return nil
		}
		parent := f.cell(e.X)
		if parent == nil {
			value := f.eval(e.X)
			parent = &value
		}
		return f.fieldCell(parent, sel.Index())
	case *ast.CompositeLit:
		value := f.eval(e)
		return &value
	}
	return nil
}

func flowStruct(t types.Type) *types.Struct {
	if t == nil {
		return nil
	}
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	st, _ := t.Underlying().(*types.Struct)
	return st
}

func (f *flowFrame) fieldCell(v *flowValue, path []int) *flowValue {
	for _, i := range path {
		if v == nil || !f.visit() {
			return nil
		}
		if v.addr != nil {
			v = v.addr
		}
		st := flowStruct(v.typ)
		if st == nil || i >= st.NumFields() {
			return nil
		}
		if v.fields == nil {
			v.fields = map[int]*flowValue{}
		}
		if v.fields[i] == nil {
			v.fields[i] = &flowValue{typ: st.Field(i).Type()}
		}
		v = v.fields[i]
	}
	return v
}

func (f *flowFrame) field(v flowValue, path []int) flowValue {
	if len(path) == 0 {
		return v
	}
	if len(v.choices) > 0 {
		out := flowValue{reason: v.reason}
		for _, choice := range v.choices {
			if !f.visit() {
				break
			}
			out.choices = append(out.choices, f.field(choice, path))
		}
		return out
	}
	dst := f.fieldCell(&v, path)
	if dst == nil {
		return flowValue{reason: "unresolved field selection"}
	}
	return inheritedFlowValue(v, dst)
}

func (f *flowFrame) literal(lit *ast.CompositeLit, t types.Type) flowValue {
	st := flowStruct(t)
	v := flowValue{typ: t}
	if st != nil {
		v.fields = map[int]*flowValue{}
	}
	for i, elem := range lit.Elts {
		if !f.visit() {
			break
		}
		if kv, ok := elem.(*ast.KeyValueExpr); ok {
			elem = kv.Value
			if st != nil {
				field := f.decl.pkg.info.ObjectOf(kv.Key.(*ast.Ident))
				for j := range st.NumFields() {
					if !f.visit() {
						return flowValue{reason: "field lookup truncated"}
					}
					if st.Field(j) == field || st.Field(j).Origin() == field {
						i = j
						break
					}
				}
			}
		}
		value := f.eval(elem)
		if st != nil && i < st.NumFields() {
			site := f.site(elem, "assignment", f.decl.Qualified+" sets "+st.Field(i).Name())
			copied := f.mark(f.copyValue(value), flowStep{decl: f.decl, site: site})
			v.fields[i] = &copied
		}
	}
	return v
}

func (f *flowFrame) eval(x ast.Expr) flowValue {
	if x == nil || !f.visit() {
		return flowValue{}
	}
	info := f.decl.pkg.info
	t := info.TypeOf(x)
	switch e := ast.Unparen(x).(type) {
	case *ast.Ident:
		obj := info.ObjectOf(e)
		if val := f.locals[obj]; val != nil {
			return *val
		}
		if fn, ok := obj.(*types.Func); ok {
			return flowValue{target: &flowTarget{fn: fn}}
		}
	case *ast.CompositeLit:
		return f.literal(e, t)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return flowValue{typ: t, addr: f.cell(e.X)}
		}
		f.eval(e.X)
	case *ast.StarExpr:
		if v := f.eval(e.X); v.addr != nil {
			return inheritedFlowValue(v, v.addr)
		}
	case *ast.SelectorExpr:
		if sel := info.Selections[e]; sel != nil {
			if sel.Kind() == types.FieldVal {
				v := f.field(f.eval(e.X), sel.Index())
				return f.mark(v, flowStep{decl: f.decl, site: f.site(e, "field", f.decl.Qualified+" reads "+e.Sel.Name)})
			}
			return f.method(e, sel)
		}
		if fn, ok := info.ObjectOf(e.Sel).(*types.Func); ok {
			return flowValue{target: &flowTarget{fn: fn}}
		}
	case *ast.FuncLit:
		return flowValue{target: &flowTarget{closure: e, frame: f}}
	case *ast.CallExpr:
		return flowAt(f.call(e), 0)
	case *ast.BinaryExpr:
		f.eval(e.X)
		f.eval(e.Y)
	case *ast.IndexExpr:
		if _, ok := t.(*types.Signature); ok {
			return f.eval(e.X)
		}
		f.eval(e.X)
		f.eval(e.Index)
	case *ast.IndexListExpr:
		return f.eval(e.X)
	case *ast.TypeAssertExpr:
		v := f.eval(e.X)
		if t != nil && v.typ != nil && types.AssignableTo(v.typ, t) {
			return v
		}
	case *ast.SliceExpr:
		f.eval(e.X)
	}
	return flowValue{typ: t}
}

func inheritedFlowValue(v flowValue, cell *flowValue) flowValue {
	value := *cell
	value.slots = v.slots
	value.steps = append(slices.Clip(v.steps), value.steps...)
	if v.reason != "" {
		value.reason = v.reason
	}
	return value
}
