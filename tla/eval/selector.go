package eval

import (
	"fmt"
	"strconv"

	"github.com/taigrr/goat/tla/ast"
	"github.com/taigrr/goat/tla/value"
)

// Subexpression selectors (TLA+ version 2): D(args)!lab(args)!1!<<!:!LetDef(args)!(args)!@.
//
// A selector path walks the syntax tree of D's body. Each step that enters a binder, a label,
// a LET definition or D itself binds identifiers; the selected subexpression is compiled
// wrapped in LET definitions that give those identifiers their argument values (or, when
// arguments are missing, as an operator over them).

type selState struct {
	expr     ast.Expr
	argNodes []Node
	missing  int
	hidden   []string
	hArity   []int
}

func selFail(sp ast.Span, f string, a ...any) { cfail(sp, f, a...) }

// operands lists the operands of an expression, as numeric selectors count them.
func operands(e ast.Expr) []ast.Expr {
	switch x := e.(type) {
	case *ast.Paren:
		return operands(x.X)
	case *ast.Label:
		return operands(x.Body)
	case *ast.Apply:
		return x.Args
	case *ast.Junction:
		return x.Items
	case *ast.Tuple:
		return x.Elems
	case *ast.SetEnum:
		return x.Elems
	case *ast.If:
		return []ast.Expr{x.Cond, x.Then, x.Else}
	case *ast.Case:
		var out []ast.Expr
		for _, a := range x.Arms {
			out = append(out, &ast.Apply{Span: a.Span, Op: "->", Args: []ast.Expr{a.Guard, a.Body}})
		}
		if x.Other != nil {
			out = append(out, &ast.Apply{Span: x.Other.GetSpan(), Op: "->", Args: []ast.Expr{&ast.Name{Name: "OTHER"}, x.Other}})
		}
		return out
	case *ast.Record:
		var out []ast.Expr
		for _, f := range x.Fields {
			out = append(out, f.Expr)
		}
		return out
	case *ast.RecordSet:
		var out []ast.Expr
		for _, f := range x.Fields {
			out = append(out, f.Expr)
		}
		return out
	case *ast.Except:
		out := []ast.Expr{x.Fn}
		for _, u := range x.Updates {
			out = append(out, u.Val)
		}
		return out
	case *ast.Dot:
		return []ast.Expr{x.Rec, &ast.Str{Span: x.Span, Value: x.Field}}
	case *ast.FuncApp:
		return append([]ast.Expr{x.Fn}, x.Args...)
	case *ast.FuncSet:
		return []ast.Expr{x.Dom, x.Rng}
	case *ast.Let:
		return []ast.Expr{x.Body}
	case *ast.ActionSub:
		return []ast.Expr{x.Action, x.Sub}
	}
	if bs, _ := binderParts(e); bs != nil {
		var out []ast.Expr
		for _, b := range bs {
			if b.Set != nil {
				out = append(out, b.Set)
			}
		}
		return out
	}
	return nil
}

// binderParts returns the bounds and body of a binder expression.
func binderParts(e ast.Expr) ([]ast.Bound, ast.Expr) {
	switch x := e.(type) {
	case *ast.Paren:
		return binderParts(x.X)
	case *ast.Quant:
		return x.Bounds, x.Body
	case *ast.Choose:
		return []ast.Bound{x.Bound}, x.Body
	case *ast.SetFilter:
		return []ast.Bound{x.Bound}, x.Pred
	case *ast.SetMap:
		return x.Bounds, x.Elem
	case *ast.FuncCons:
		return x.Bounds, x.Body
	case *ast.Lambda:
		return []ast.Bound{{Names: x.Params}}, x.Body
	}
	return nil, nil
}

func boundNames(bs []ast.Bound) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Names...)
	}
	return out
}

// findLabel finds the label named name in e, not inside another label, and the binders
// passed on the way.
func findLabel(e ast.Expr, name string) (*ast.Label, [][]ast.Bound, []*ast.Let, bool) {
	var found *ast.Label
	var binders [][]ast.Bound
	var lets []*ast.Let
	var walk func(e ast.Expr, bs [][]ast.Bound, ls []*ast.Let) bool
	walk = func(e ast.Expr, bs [][]ast.Bound, ls []*ast.Let) bool {
		if e == nil {
			return false
		}
		if l, ok := e.(*ast.Label); ok {
			if l.Name == name {
				found, binders, lets = l, bs, ls
				return true
			}
			return false
		}
		if b, body := binderParts(e); b != nil {
			for _, x := range b {
				if x.Set != nil && walk(x.Set, bs, ls) {
					return true
				}
			}
			return walk(body, append(append([][]ast.Bound(nil), bs...), b), ls)
		}
		if l, ok := e.(*ast.Let); ok {
			for _, u := range l.Defs {
				if d, ok := u.(*ast.OpDef); ok && len(d.Params) == 0 && walk(d.Body, bs, append(ls, l)) {
					return true
				}
			}
			return walk(l.Body, bs, append(append([]*ast.Let(nil), ls...), l))
		}
		for _, k := range childExprs(e) {
			if walk(k, bs, ls) {
				return true
			}
		}
		return false
	}
	ok := walk(e, nil, nil)
	return found, binders, lets, ok
}

func childExprs(e ast.Expr) []ast.Expr {
	switch x := e.(type) {
	case *ast.Paren:
		return []ast.Expr{x.X}
	case *ast.Case:
		var out []ast.Expr
		for _, a := range x.Arms {
			out = append(out, a.Guard, a.Body)
		}
		if x.Other != nil {
			out = append(out, x.Other)
		}
		return out
	}
	return operands(e)
}

// selLetDef finds a LET definition named name directly in e (through labels and parentheses).
func selLetDef(e ast.Expr, name string) (*ast.Let, *ast.OpDef) {
	for {
		switch x := e.(type) {
		case *ast.Paren:
			e = x.X
			continue
		case *ast.Label:
			e = x.Body
			continue
		case *ast.Let:
			for _, u := range x.Defs {
				if d, ok := u.(*ast.OpDef); ok && d.Name == name {
					return x, d
				}
			}
		}
		return nil, nil
	}
}

// selectFrom compiles def(args)!path.
func (cs *compScope) selectFrom(d *Def, args []Node, path []ast.PathElem, sp ast.Span) Node {
	if d.opDef == nil {
		selFail(sp, "subexpression selectors apply to operator definitions")
	}
	st := &selState{expr: d.opDef.Body}
	type lvl struct {
		units []ast.Unit
	}
	var wraps []lvl
	bindNames := func(names []string, arity []int, nodes []Node) {
		var units []ast.Unit
		for i, n := range names {
			h := "__sel" + strconv.Itoa(len(st.hidden))
			st.hidden = append(st.hidden, h)
			ar := 0
			if arity != nil {
				ar = arity[i]
			}
			st.hArity = append(st.hArity, ar)
			if i < len(nodes) {
				st.argNodes = append(st.argNodes, nodes[i])
			} else {
				st.missing++
			}
			if ar > 0 {
				ps := make([]ast.OpDecl, ar)
				as := make([]ast.Expr, ar)
				for k := range ps {
					ps[k] = ast.OpDecl{Name: fmt.Sprintf("__p%d", k)}
					as[k] = &ast.Name{Name: ps[k].Name}
				}
				units = append(units, &ast.OpDef{Name: n, Params: ps, Body: &ast.Apply{Op: h, Args: as}})
			} else {
				units = append(units, &ast.OpDef{Name: n, Body: &ast.Name{Name: h}})
			}
		}
		if len(units) > 0 {
			wraps = append(wraps, lvl{units})
		}
	}
	pn := make([]string, len(d.Params))
	pa := make([]int, len(d.Params))
	for i, p := range d.Params {
		pn[i], pa[i] = p.Name, p.Arity
	}
	bindNames(pn, pa, args)
	enterLet := func() {
		e := st.expr
		for {
			switch x := e.(type) {
			case *ast.Paren:
				e = x.X
				continue
			case *ast.Label:
				e = x.Body
				continue
			case *ast.Let:
				wraps = append(wraps, lvl{x.Defs})
			}
			return
		}
	}
	for _, el := range path {
		if n, err := strconv.Atoi(el.Name); err == nil && n > 0 || el.Name == "<<" || el.Name == ">>" {
			enterLet()
		}
		switch el.Name {
		case "<<", ">>":
			ops := operands(st.expr)
			if len(ops) == 0 {
				selFail(sp, "Nonexistent operand specified by `%s'.", el.Name)
			}
			if el.Name == "<<" {
				st.expr = ops[0]
			} else {
				st.expr = ops[len(ops)-1]
			}
		case ":":
			if l, ok := st.expr.(*ast.Label); ok {
				st.expr = l.Body
			}
			// a following name selects a definition of the LET
		case "@":
			bs, body := binderParts(st.expr)
			if bs == nil {
				selFail(sp, "`@' applied to an expression that binds no identifiers.")
			}
			bindNames(boundNames(bs), nil, nil)
			st.expr = body
		case "":
			bs, body := binderParts(st.expr)
			if bs == nil {
				selFail(sp, "Arguments given to an expression that binds no identifiers.")
			}
			names := boundNames(bs)
			if len(el.Args) != len(names) {
				selFail(sp, "Wrong number of arguments for the bound identifiers.")
			}
			bindNames(names, nil, cs.list(el.Args))
			st.expr = body
		default:
			if n, err := strconv.Atoi(el.Name); err == nil {
				ops := operands(st.expr)
				if n < 1 || n > len(ops) {
					selFail(sp, "Nonexistent operand specified by `%s'.", el.Name)
				}
				st.expr = ops[n-1]
				continue
			}
			if let, def := selLetDef(st.expr, el.Name); def != nil {
				wraps = append(wraps, lvl{let.Defs})
				dn := make([]string, len(def.Params))
				da := make([]int, len(def.Params))
				for i, p := range def.Params {
					dn[i], da[i] = p.Name, p.Arity
				}
				var nodes []Node
				if el.Args != nil {
					nodes = cs.args(el.Args)
				}
				bindNames(dn, da, nodes)
				st.expr = def.Body
				continue
			}
			lab, binders, lets, ok := findLabel(st.expr, el.Name)
			if !ok {
				selFail(sp, "Cannot find label `%s'.", el.Name)
			}
			for _, l := range lets {
				wraps = append(wraps, lvl{l.Defs})
			}
			var bound []string
			for _, b := range binders {
				bound = append(bound, boundNames(b)...)
			}
			for _, b := range bound {
				has := false
				for _, p := range lab.Params {
					if p == b {
						has = true
					}
				}
				if !has {
					cfail(ast.Span{}, "Label %s must contain formal parameter `%s'.", lab.Name, b)
				}
			}
			var nodes []Node
			if el.Args != nil {
				nodes = cs.list(el.Args)
			}
			bindNames(lab.Params, nil, nodes)
			st.expr = lab.Body
		}
	}
	// wrap the selected expression in the bindings, innermost last
	e := st.expr
	for i := len(wraps) - 1; i >= 0; i-- {
		e = &ast.Let{Span: e.GetSpan(), Defs: wraps[i].units, Body: e}
	}
	inner := &compScope{mod: d.scope}
	kinds := make([]slotKind, len(st.hidden))
	for i, a := range st.hArity {
		if a > 0 {
			kinds[i] = slotOp
		}
	}
	inner.frames = append(inner.frames, frame{names: st.hidden, kinds: kinds})
	body := inner.expr(e)
	n := &nSelect{args: st.argNodes, missing: st.missing, body: body}
	n.sp, n.lvl = sp, max(body.level(), maxLevel(st.argNodes...))
	return n
}

// nSelect evaluates a selected subexpression with its bound identifiers.
type nSelect struct {
	base
	args    []Node
	missing int
	body    Node
}

func evalSelect(x *nSelect, env *Env, c *Ctx) value.Value {
	vals := make([]value.Value, len(x.args))
	for i, a := range x.args {
		vals[i] = argValue(a, env, c)
	}
	if x.missing == 0 {
		return eval(x.body, &Env{vals: vals}, c)
	}
	return &value.OpVal{Name: "selector", Arity: x.missing, Call: func(cc any, more []value.Value) value.Value {
		all := append(append([]value.Value(nil), vals...), more...)
		return eval(x.body, &Env{vals: all}, cc.(*Ctx))
	}}
}
