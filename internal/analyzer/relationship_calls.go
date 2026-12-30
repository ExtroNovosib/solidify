package analyzer

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"slices"
)

type flowTarget struct {
	fn        *types.Func
	selection *types.Selection
	receiver  flowValue
	closure   *ast.FuncLit
	frame     *flowFrame
}

func (f *flowFrame) method(e *ast.SelectorExpr, sel *types.Selection) flowValue {
	target := &flowTarget{fn: sel.Obj().(*types.Func), selection: sel}
	if sel.Kind() == types.MethodVal {
		_, ptr := target.fn.Signature().Recv().Type().Underlying().(*types.Pointer)
		if ptr {
			if cell := f.cell(e.X); cell != nil {
				target.receiver = *cell
				if _, already := sel.Recv().Underlying().(*types.Pointer); !already {
					target.receiver = flowValue{typ: types.NewPointer(sel.Recv()), addr: cell}
				}
			} else {
				target.receiver = f.eval(e.X)
			}
		} else {
			v := f.eval(e.X)
			if v.addr != nil && !types.IsInterface(sel.Recv()) {
				v = inheritedFlowValue(v, v.addr)
			}
			target.receiver = f.copyValue(v)
		}
	}
	return flowValue{target: target}
}

func (f *flowFrame) call(call *ast.CallExpr) []flowValue {
	if !f.visit() {
		return nil
	}
	info := f.decl.pkg.info
	if info.Types[call.Fun].IsType() && len(call.Args) == 1 {
		value := f.eval(call.Args[0])
		if t := info.TypeOf(call); t != nil && !types.IsInterface(t) {
			value.typ = t
		}
		return []flowValue{value}
	}
	target := f.eval(call.Fun).target
	args := f.values(call.Args)
	if info.Types[call.Fun].IsBuiltin() {
		if id, ok := call.Fun.(*ast.Ident); ok && info.ObjectOf(id) == types.Universe.Lookup("new") && len(args) == 1 {
			return []flowValue{{typ: info.TypeOf(call), addr: &args[0]}}
		}
		return []flowValue{{typ: info.TypeOf(call)}}
	}
	if target == nil {
		f.unknownCall(call, args)
		return []flowValue{{typ: info.TypeOf(call), reason: "unresolved function value"}}
	}
	child := flowFrame{trace: f.trace, root: f.root, locals: map[types.Object]*flowValue{}, conditional: f.conditional}
	var body *ast.BlockStmt
	var site RelationshipSite
	var receiver flowValue
	offset := 0
	if target.closure != nil {
		child.decl = target.frame.decl
		if len(target.frame.locals) >= f.trace.remaining {
			f.trace.remaining = 1
			f.visit()
			return nil
		}
		f.trace.remaining -= len(target.frame.locals)
		child.locals = maps.Clone(target.frame.locals)
		body = target.closure.Body
		child.sig = child.decl.pkg.info.TypeOf(target.closure).(*types.Signature)
		site = f.site(call, "callback", f.decl.Qualified+" invokes closure in "+child.decl.Qualified)
	} else {
		fn := target.fn
		site = f.site(call, "call", f.decl.Qualified+" calls "+fn.FullName())
		if sel := target.selection; sel != nil {
			receiver = target.receiver
			if sel.Kind() == types.MethodExpr {
				receiver = flowAt(args, 0)
				offset = 1
			}
			path := sel.Index()
			receiver = f.field(receiver, path[:len(path)-1])
			contract := sel.Recv()
			if !types.IsInterface(contract) {
				contract = fn.Signature().Recv().Type()
			}
			if types.IsInterface(contract) {
				fn, receiver = f.dynamicTarget(site, fn, contract, receiver)
				if fn == nil {
					return []flowValue{{typ: info.TypeOf(call)}}
				}
			}
		}
		child.decl = f.trace.scan.objects[fn.Origin()]
		if child.decl == nil {
			f.escape(args)
			return []flowValue{{typ: info.TypeOf(call)}}
		}
		child.sig = child.decl.obj.(*types.Func).Signature()
		body = child.decl.node.(*ast.FuncDecl).Body
	}
	if body == nil {
		f.escape(args)
		return []flowValue{{typ: info.TypeOf(call)}}
	}
	if len(f.path) >= maxFlowCalls {
		f.gap(site, "truncated", "dependency flow exceeds eight calls")
		return nil
	}
	for _, p := range f.path {
		if p.decl == child.decl && target.closure == nil {
			if f.candidate(args) != nil || f.candidate([]flowValue{receiver}) != nil {
				f.gap(site, "truncated", "recursive call to "+child.decl.Qualified)
			}
			return nil
		}
	}
	child.path = append(slices.Clip(f.path), flowStep{decl: child.decl, site: site, order: maxFlowVisits - f.trace.remaining})
	if recv := child.sig.Recv(); recv != nil {
		if _, ptr := recv.Type().Underlying().(*types.Pointer); !ptr && receiver.addr != nil {
			receiver = inheritedFlowValue(receiver, receiver.addr)
		}
		r := f.copyValue(receiver)
		child.locals[recv] = &r
	}
	for i := 0; i < child.sig.Params().Len(); i++ {
		v := f.copyValue(flowAt(args, i+offset))
		v.slots[len(f.path)] = i + offset + 1
		child.locals[child.sig.Params().At(i)] = &v
	}
	child.walk(body)
	for i, v := range child.returns {
		result := site
		result.Kind = "return"
		result.Symbol = fmt.Sprintf("%s result %d", child.decl.Qualified, i)
		child.returns[i] = f.mark(v, flowStep{decl: child.decl, site: result})
	}
	return child.returns
}

func (f *flowFrame) escape(args []flowValue) {
	for _, arg := range args {
		if arg.addr != nil {
			arg.addr.reason = "address escapes the selected code"
		}
	}
}

func (f *flowFrame) unknownCall(call *ast.CallExpr, args []flowValue) {
	f.escape(args)
	site := f.site(call, "call", f.decl.Qualified+" calls an indirect function")
	if stub := f.candidate(args); stub != nil {
		f.gap(site, "possible", "unresolved function receives a candidate for "+stub.Qualified)
		return
	}
	for _, arg := range args {
		if arg.target != nil {
			f.gap(site, "unresolved", "callback invocation is unknown")
			return
		}
	}
}

// Inspect only values actually supplied to an unresolved call. Matching
// methods on unrelated construction sites never enter the candidate set.
func (f *flowFrame) candidate(values []flowValue) *relationshipDecl {
	seen := map[*flowValue]bool{}
	values = slices.Clone(values)
	for len(values) > 0 && f.visit() {
		arg := values[0]
		values = values[1:]
		if arg.typ != nil && !types.IsInterface(arg.typ) {
			for _, stub := range f.trace.stubs {
				if !f.visit() {
					return nil
				}
				if f.trace.scan.stubFor(arg.typ, stub.obj.(*types.Func)) == stub {
					return stub
				}
			}
		}
		if arg.target != nil {
			values = append(values, arg.target.receiver)
		}
		values = append(values, arg.choices...)
		if arg.addr != nil && !seen[arg.addr] {
			seen[arg.addr] = true
			values = append(values, *arg.addr)
		}
		for _, i := range slices.Sorted(maps.Keys(arg.fields)) {
			if !f.visit() {
				return nil
			}
			field := arg.fields[i]
			if !seen[field] {
				seen[field] = true
				values = append(values, *field)
			}
		}
	}
	return nil
}
