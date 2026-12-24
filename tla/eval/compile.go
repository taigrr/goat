package eval

import (
	"fmt"
	"sync/atomic"

	"github.com/taigrr/goat/tla/ast"
	"github.com/taigrr/goat/tla/value"
)

// Def is a global operator or function definition (user-defined or built in).
type Def struct {
	Name   string
	Module string
	Params []ast.OpDecl
	// Span of the definition's body (TLC locates actions by it).
	BodySpan ast.Span
	Local    bool

	opDef   *ast.OpDef
	funcDef *ast.FuncDef
	scope   *modScope

	body      Node
	compiled  bool
	compiling bool
	lvl       int

	builtin      builtinFn
	builtinLevel int

	isFunc bool
	bounds []cBound

	orderDep bool

	cache atomic.Pointer[value.Value]
	// substituted constant: CONSTANT C <- Def
}

// Arity is the number of parameters.
func (d *Def) Arity() int { return len(d.Params) }

// Body returns the compiled body.
func (d *Def) Body() Node { d.compile(); return d.body }

// Level returns the definition's level.
func (d *Def) Level() int {
	if d.builtin != nil {
		return d.builtinLevel
	}
	d.compile()
	return d.lvl
}

func (d *Def) compile() {
	if d.compiled || d.compiling || d.builtin != nil {
		return
	}
	d.compiling = true
	cs := &compScope{mod: d.scope, def: d}
	if d.funcDef != nil {
		var names []string
		bounds := make([]cBound, len(d.funcDef.Bounds))
		for i, b := range d.funcDef.Bounds {
			bounds[i] = cBound{names: b.Names, tuple: b.Tuple, set: cs.expr(b.Set)}
			names = append(names, b.Names...)
		}
		d.bounds = bounds
		cs.frames = append(cs.frames, frame{names: []string{d.Name}, kinds: []slotKind{slotValue}})
		cs.frames = append(cs.frames, frame{names: names, kinds: make([]slotKind, len(names))})
		d.body = cs.expr(d.funcDef.Body)
		d.isFunc = true
	} else {
		names := make([]string, len(d.Params))
		kinds := make([]slotKind, len(d.Params))
		for i, p := range d.Params {
			names[i] = p.Name
			if p.Arity > 0 {
				kinds[i] = slotOp
			}
		}
		cs.frames = append(cs.frames, frame{names: names, kinds: kinds})
		d.body = cs.expr(d.opDef.Body)
	}
	d.lvl = d.body.level()
	if d.isFunc {
		for _, b := range d.bounds {
			d.lvl = max(d.lvl, b.set.level())
		}
	}
	d.compiled = true
	d.compiling = false
}

// --- scopes ---

type symKind int

const (
	symDef symKind = iota
	symVar
	symConst
	symInstance
	symSubst
)

type sym struct {
	kind  symKind
	def   *Def
	vidx  int
	val   value.Value
	inst  *modScope
	node  Node // symSubst: an expression of the instantiating module
	name  string
	cname string // constant name, for errors
}

// modScope is the namespace of a module (or of one instance of a module).
type modScope struct {
	// instID and nparams identify a parameterized instance (P(x) == INSTANCE ...)
	instID, nparams int
	name            string
	syms            map[string]*sym
	spec            *Spec
	order           []string
}

func (m *modScope) add(name string, s *sym) {
	if _, ok := m.syms[name]; !ok {
		m.order = append(m.order, name)
	}
	m.syms[name] = s
}

type slotKind int

const (
	slotValue slotKind = iota
	slotOp             // operator (parameter with arity, LAMBDA)
	slotLet            // LET definition without parameters
	slotLetOp          // LET definition with parameters
)

type frame struct {
	names []string
	kinds []slotKind
	lets  []*letDef
}

type compScope struct {
	mod    *modScope
	frames []frame
	insts  map[string]*modScope
	def    *Def
	// locals counts references to bound identifiers, impure uses of order-dependent operators
	locals, impure int
}

// CompileError is a semantic error found while compiling.
type CompileError struct {
	Msg  string
	Span ast.Span
}

func (e *CompileError) Error() string { return e.Msg }

func cfail(sp ast.Span, f string, a ...any) {
	panic(&CompileError{Msg: fmt.Sprintf(f, a...), Span: sp})
}

func (cs *compScope) lookupLocal(name string) (up, idx int, kind slotKind, ld *letDef, ok bool) {
	for i := len(cs.frames) - 1; i >= 0; i-- {
		f := cs.frames[i]
		for j := len(f.names) - 1; j >= 0; j-- {
			if f.names[j] == name {
				cs.locals++
				var l *letDef
				if f.lets != nil {
					l = f.lets[j]
				}
				return len(cs.frames) - 1 - i, j, f.kinds[j], l, true
			}
		}
	}
	return 0, 0, 0, nil, false
}

func (cs *compScope) push(names []string) {
	cs.frames = append(cs.frames, frame{names: names, kinds: make([]slotKind, len(names))})
}

func (cs *compScope) pop() { cs.frames = cs.frames[:len(cs.frames)-1] }

func maxLevel(ns ...Node) int {
	l := LConst
	for _, n := range ns {
		if n != nil && n.level() > l {
			l = n.level()
		}
	}
	return l
}

func (cs *compScope) bounds(bs []ast.Bound) ([]cBound, []string, int) {
	out := make([]cBound, len(bs))
	var names []string
	lvl := LConst
	for i, b := range bs {
		var set Node
		if b.Set != nil {
			set = cs.expr(b.Set)
			lvl = max(lvl, set.level())
		}
		out[i] = cBound{names: b.Names, tuple: b.Tuple, set: set}
		names = append(names, b.Names...)
	}
	return out, names, lvl
}

func strip(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.Paren)
		if !ok {
			return e
		}
		e = p.X
	}
}

// expr compiles an expression.
// expr compiles an expression; closed constant subexpressions are evaluated once.
func (cs *compScope) expr(e ast.Expr) Node {
	locals, impure := cs.locals, cs.impure
	n := cs.exprInner(e)
	cs.setModule(n)
	if cs.locals == locals && cs.impure == impure && n.level() == LConst {
		switch n.(type) {
		case *nBuiltin, *nSetEnum, *nTuple, *nRecord, *nRecordSet, *nFuncCons, *nSetFilter, *nSetMap,
			*nIf, *nCase, *nQuant, *nChoose, *nFuncApp, *nDot, *nCall, *nFuncSet, *nEq, *nIn, *nAnd, *nOr, *nNot:
			c := &nConst{base: base{n.span(), LConst, ""}, x: n}
			cs.setModule(c)
			return c
		}
	}
	return n
}

func (cs *compScope) setModule(n Node) {
	m, ok := n.(moduled)
	if !ok || m.module() != "" {
		return
	}
	switch {
	case cs.def != nil && cs.def.Module != "":
		m.setModule(cs.def.Module)
	case cs.mod != nil:
		m.setModule(cs.mod.name)
	}
}

func (cs *compScope) exprInner(e ast.Expr) Node {
	sp := e.GetSpan()
	switch x := e.(type) {
	case *ast.Paren:
		return cs.expr(x.X)
	case *ast.Num:
		return &nLit{base{sp, LConst, ""}, parseNum(x)}
	case *ast.Str:
		return &nLit{base{sp, LConst, ""}, value.Intern(x.Value)}
	case *ast.Bool:
		return &nLit{base{sp, LConst, ""}, value.Bool(x.Value)}
	case *ast.Builtin:
		if x.Name == "BOOLEAN" {
			return &nLit{base{sp, LConst, ""}, value.NewSet([]value.Value{value.Bool(false), value.Bool(true)})}
		}
		return &nLit{base{sp, LConst, ""}, value.StringSet}
	case *ast.Name:
		return cs.name(x.Name, sp)
	case *ast.At:
		up, idx, _, _, ok := cs.lookupLocal("@")
		if !ok {
			cfail(sp, "@ used outside EXCEPT")
		}
		return &nLocal{base{sp, LConst, ""}, up, idx, "@"}
	case *ast.Apply:
		return cs.apply(x)
	case *ast.Qualified:
		return cs.qualified(x)
	case *ast.Tuple:
		n := &nTuple{elems: cs.list(x.Elems)}
		n.sp, n.lvl = sp, maxLevel(n.elems...)
		return n
	case *ast.SetEnum:
		n := &nSetEnum{elems: cs.list(x.Elems)}
		n.sp, n.lvl = sp, maxLevel(n.elems...)
		return n
	case *ast.SetFilter:
		bs, names, lvl := cs.bounds([]ast.Bound{x.Bound})
		cs.push(names)
		pred := cs.expr(x.Pred)
		cs.pop()
		n := &nSetFilter{bound: bs[0], pred: pred}
		n.sp, n.lvl = sp, max(lvl, pred.level())
		return n
	case *ast.SetMap:
		bs, names, lvl := cs.bounds(x.Bounds)
		cs.push(names)
		el := cs.expr(x.Elem)
		cs.pop()
		n := &nSetMap{elem: el, bounds: bs}
		n.sp, n.lvl = sp, max(lvl, el.level())
		return n
	case *ast.FuncCons:
		bs, names, lvl := cs.bounds(x.Bounds)
		cs.push(names)
		body := cs.expr(x.Body)
		cs.pop()
		n := &nFuncCons{bounds: bs, body: body}
		n.sp, n.lvl = sp, max(lvl, body.level())
		return n
	case *ast.FuncSet:
		n := &nFuncSet{dom: cs.expr(x.Dom), rng: cs.expr(x.Rng)}
		n.sp, n.lvl = sp, maxLevel(n.dom, n.rng)
		return n
	case *ast.Record:
		n := &nRecord{}
		for _, f := range x.Fields {
			n.names = append(n.names, value.Intern(f.Name))
			n.vals = append(n.vals, cs.expr(f.Expr))
		}
		n.sp, n.lvl = sp, maxLevel(n.vals...)
		return n
	case *ast.RecordSet:
		n := &nRecordSet{}
		for _, f := range x.Fields {
			n.names = append(n.names, value.Intern(f.Name))
			n.sets = append(n.sets, cs.expr(f.Expr))
		}
		n.sp, n.lvl = sp, maxLevel(n.sets...)
		return n
	case *ast.Except:
		n := &nExcept{fn: cs.expr(x.Fn)}
		lvl := n.fn.level()
		for _, u := range x.Updates {
			var path []exceptPath
			for _, p := range u.Path {
				if p.Field != "" {
					path = append(path, exceptPath{field: value.Intern(p.Field), isRec: true})
				} else {
					args := cs.list(p.Args)
					lvl = max(lvl, maxLevel(args...))
					path = append(path, exceptPath{args: args})
				}
			}
			n.paths = append(n.paths, path)
			cs.push([]string{"@"})
			v := cs.expr(u.Val)
			cs.pop()
			lvl = max(lvl, v.level())
			n.vals = append(n.vals, v)
		}
		n.sp, n.lvl = sp, lvl
		return n
	case *ast.FuncApp:
		n := &nFuncApp{fn: cs.expr(x.Fn), args: cs.list(x.Args)}
		n.sp, n.lvl = sp, max(n.fn.level(), maxLevel(n.args...))
		return n
	case *ast.Dot:
		n := &nDot{rec: cs.expr(x.Rec), field: value.Intern(x.Field)}
		n.sp, n.lvl = sp, n.rec.level()
		return n
	case *ast.If:
		n := &nIf{c: cs.expr(x.Cond), a: cs.expr(x.Then), b: cs.expr(x.Else)}
		n.sp, n.lvl = sp, maxLevel(n.c, n.a, n.b)
		return n
	case *ast.Case:
		n := &nCase{}
		lvl := LConst
		for _, a := range x.Arms {
			g, b := cs.expr(a.Guard), cs.expr(a.Body)
			n.guards = append(n.guards, g)
			n.bodies = append(n.bodies, b)
			lvl = max(lvl, g.level(), b.level())
		}
		if x.Other != nil {
			n.other = cs.expr(x.Other)
			lvl = max(lvl, n.other.level())
		}
		n.sp, n.lvl = sp, lvl
		return n
	case *ast.Let:
		return cs.let(x)
	case *ast.Quant:
		bs, names, lvl := cs.bounds(x.Bounds)
		cs.push(names)
		body := cs.expr(x.Body)
		cs.pop()
		if x.Op == `\AA` || x.Op == `\EE` {
			n := &nTemporal{op: x.Op, args: []Node{body}}
			n.sp, n.lvl = sp, LTemporal
			return n
		}
		n := &nQuant{exists: x.Op == `\E`, bounds: bs, body: body}
		n.sp, n.lvl = sp, max(lvl, body.level())
		return n
	case *ast.Choose:
		bs, names, lvl := cs.bounds([]ast.Bound{x.Bound})
		cs.push(names)
		body := cs.expr(x.Body)
		cs.pop()
		n := &nChoose{bound: bs[0], body: body}
		n.sp, n.lvl = sp, max(lvl, body.level())
		return n
	case *ast.Junction:
		items := cs.list(x.Items)
		if len(items) == 1 {
			return items[0]
		}
		if x.Op == `/\` {
			n := &nAnd{items: items}
			n.sp, n.lvl = sp, maxLevel(items...)
			return n
		}
		n := &nOr{items: items}
		n.sp, n.lvl = sp, maxLevel(items...)
		return n
	case *ast.ActionSub:
		n := &nActionSub{box: x.Box, action: cs.expr(x.Action), sub: cs.expr(x.Sub), subSource: x.Sub}
		n.sp, n.lvl = sp, LAction
		return n
	case *ast.Fair:
		n := &nFair{strong: x.Strong, sub: cs.expr(x.Sub), action: cs.expr(x.Action)}
		n.sp, n.lvl = sp, LTemporal
		return n
	case *ast.Lambda:
		cs.push(x.Params)
		body := cs.expr(x.Body)
		cs.pop()
		n := &nLambda{params: x.Params, body: body}
		n.sp, n.lvl = sp, body.level()
		return n
	case *ast.Label:
		inner := cs.expr(x.Body)
		n := &nLabel{x: inner}
		n.sp, n.lvl = sp, inner.level()
		return n
	case *ast.OpRef:
		return cs.opRef(x.Op, sp)
	}
	cfail(sp, "unsupported expression %T", e)
	return nil
}

func (cs *compScope) list(es []ast.Expr) []Node {
	out := make([]Node, len(es))
	for i, e := range es {
		out[i] = cs.expr(e)
	}
	return out
}

func parseNum(x *ast.Num) value.Value {
	var n int64
	t := x.Text
	base := int64(10)
	if len(t) > 1 && t[0] == '\\' {
		switch t[1] {
		case 'b', 'B':
			base = 2
		case 'o', 'O':
			base = 8
		case 'h', 'H':
			base = 16
		}
		t = t[2:]
	}
	for _, c := range t {
		var d int64
		switch {
		case c >= '0' && c <= '9':
			d = int64(c - '0')
		case c >= 'a' && c <= 'f':
			d = int64(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = int64(c-'A') + 10
		case c == '.':
			cfail(x.Span, "real numbers are not supported")
		}
		n = n*base + d
	}
	return value.Int(n)
}

func (cs *compScope) name(name string, sp ast.Span) Node {
	if up, idx, kind, ld, ok := cs.lookupLocal(name); ok {
		switch kind {
		case slotLet:
			return &nLetRef{base{sp, ld.body.level(), ""}, up, idx, ld}
		case slotOp, slotLetOp:
			return &nLocal{base{sp, LConst, ""}, up, idx, name}
		}
		lvl := LConst
		return &nLocal{base{sp, lvl, ""}, up, idx, name}
	}
	s := cs.mod.lookup(name)
	if s == nil {
		cfail(sp, "Unknown operator: `%s'.", name)
	}
	return cs.symRef(s, name, sp, nil)
}

func (cs *compScope) symRef(s *sym, name string, sp ast.Span, args []Node) Node {
	switch s.kind {
	case symVar:
		if args != nil {
			cfail(sp, "variable %s applied to arguments", name)
		}
		return &nVar{base{sp, LState, ""}, s.vidx, name}
	case symConst:
		if args != nil {
			cfail(sp, "constant %s applied to arguments", name)
		}
		return &nLit{base{sp, LConst, ""}, s.val}
	case symSubst:
		return s.node
	case symDef:
		d := s.def
		if d.builtin != nil {
			if orderDependentOps[name] && d.Module == "TLC" {
				cs.impure++
				if cs.def != nil {
					cs.def.orderDep = true
				}
			}
			if d.Module == "TLC" || d.Module == "TLCExt" || d.Module == "Json" || d.Module == "CSV" || d.Module == "IOUtils" {
				cs.impure++
			}
			n := &nBuiltin{name: name, fn: d.builtin, args: args}
			n.sp, n.lvl = sp, max(d.builtinLevel, maxLevel(args...))
			return n
		}
		if len(args) != len(d.Params) {
			if args == nil && len(d.Params) > 0 {
				return cs.opRefDef(d, sp)
			}
			cfail(sp, "The operator %s requires %d arguments, but is applied to %d.", name, len(d.Params), len(args))
		}
		if cs.def != nil {
			d.compile()
			if d.orderDep {
				cs.def.orderDep = true
			}
		}
		if args == nil {
			if d.funcDef != nil {
				n := &nRecFunc{d: d}
				n.sp, n.lvl = sp, d.Level()
				return n
			}
			n := &nDef{d: d}
			n.sp, n.lvl = sp, d.Level()
			return n
		}
		n := &nCall{d: d, args: args}
		n.sp, n.lvl = sp, max(d.Level(), maxLevel(args...))
		return n
	case symInstance:
		cfail(sp, "instance %s used as a value", name)
	}
	return nil
}

func (cs *compScope) apply(x *ast.Apply) Node {
	sp := x.Span
	switch x.Op {
	case `/\`, `\/`:
		var items []Node
		var flat func(e ast.Expr)
		flat = func(e ast.Expr) {
			e = strip(e)
			if a, ok := e.(*ast.Apply); ok && a.Op == x.Op && len(a.Args) == 2 {
				flat(a.Args[0])
				flat(a.Args[1])
				return
			}
			items = append(items, cs.expr(e))
		}
		flat(x)
		if x.Op == `/\` {
			n := &nAnd{items: items}
			n.sp, n.lvl = sp, maxLevel(items...)
			return n
		}
		n := &nOr{items: items}
		n.sp, n.lvl = sp, maxLevel(items...)
		return n
	case "~":
		a := cs.expr(x.Args[0])
		return &nNot{base{sp, a.level(), ""}, a}
	case "=>":
		a, b := cs.expr(x.Args[0]), cs.expr(x.Args[1])
		return &nImplies{base{sp, maxLevel(a, b), ""}, a, b}
	case "<=>":
		a, b := cs.expr(x.Args[0]), cs.expr(x.Args[1])
		return &nEquiv{base{sp, maxLevel(a, b), ""}, a, b}
	case "=", "#":
		a, b := cs.expr(x.Args[0]), cs.expr(x.Args[1])
		return &nEq{base{sp, maxLevel(a, b), ""}, a, b, x.Op == "#"}
	case `\in`, `\notin`:
		a, b := cs.expr(x.Args[0]), cs.expr(x.Args[1])
		return &nIn{base{sp, maxLevel(a, b), ""}, a, b, x.Op == `\notin`}
	case "'":
		a := cs.expr(x.Args[0])
		return &nPrime{base{sp, max(LAction, a.level()), ""}, a}
	case "UNCHANGED":
		a := cs.expr(x.Args[0])
		return &nUnchanged{base: base{sp, LAction, ""}, x: a}
	case "ENABLED":
		a := cs.expr(x.Args[0])
		return &nEnabled{base{sp, LState, ""}, a}
	case "[]", "<>", "~>", "-+->":
		args := cs.list(x.Args)
		return &nTemporal{base{sp, LTemporal, ""}, x.Op, args}
	}
	// user-defined or library operator
	if up, idx, kind, _, ok := cs.lookupLocal(x.Op); ok {
		args := cs.args(x.Args)
		if kind == slotValue {
			cfail(sp, "%s is not an operator", x.Op)
		}
		n := &nCallLocal{up: up, idx: idx, name: x.Op, args: args}
		n.sp, n.lvl = sp, max(LState, maxLevel(args...))
		return n
	}
	s := cs.mod.lookup(x.Op)
	if s == nil {
		if fn, ok := coreOps[x.Op]; ok {
			args := cs.list(x.Args)
			if x.Op == "DOMAIN" && len(args) == 1 {
				d := &nDomain{arg: args[0]}
				d.sp, d.lvl = sp, maxLevel(args...)
				return d
			}
			n := &nBuiltin{name: x.Op, fn: fn, args: args}
			n.sp, n.lvl = sp, maxLevel(args...)
			return n
		}
		cfail(sp, "Unknown operator: `%s'.", x.Op)
	}
	return cs.symRef(s, x.Op, sp, cs.args(x.Args))
}

// args compiles operator arguments, which may be operators themselves.
func (cs *compScope) args(es []ast.Expr) []Node {
	out := make([]Node, len(es))
	for i, e := range es {
		e = strip(e)
		switch a := e.(type) {
		case *ast.Name:
			if _, _, kind, _, ok := cs.lookupLocal(a.Name); ok && (kind == slotOp || kind == slotLetOp) {
				out[i] = cs.expr(a)
				continue
			}
			if _, _, _, _, ok := cs.lookupLocal(a.Name); !ok {
				if s := cs.mod.lookup(a.Name); s != nil && s.kind == symDef && s.def.Arity() > 0 {
					out[i] = cs.opRefDef(s.def, a.Span)
					continue
				}
			}
		case *ast.OpRef:
			out[i] = cs.opRef(a.Op, a.Span)
			continue
		}
		out[i] = cs.expr(e)
	}
	return out
}

// opRefDef makes an operator value from a definition.
func (cs *compScope) opRefDef(d *Def, sp ast.Span) Node {
	n := &nOpRef{op: func(env *Env) value.Value {
		return &value.OpVal{Name: d.Name, Arity: d.Arity(), Call: func(c any, args []value.Value) value.Value {
			return callDefValues(d, args, c.(*Ctx))
		}}
	}}
	n.sp, n.lvl = sp, LConst
	return n
}

func (cs *compScope) opRef(op string, sp ast.Span) Node {
	var fn builtinFn
	if s := cs.mod.lookup(op); s != nil && s.kind == symDef {
		if s.def.builtin == nil {
			return cs.opRefDef(s.def, sp)
		}
		fn = s.def.builtin
	} else if f, ok := coreOps[op]; ok {
		fn = f
	} else if op == "=" || op == "#" || op == `\in` || op == `/\` || op == `\/` {
		fn = coreBinary(op)
	} else {
		cfail(sp, "Unknown operator: `%s'.", op)
	}
	n := &nOpRef{op: func(env *Env) value.Value {
		return &value.OpVal{Name: op, Arity: 2, Call: func(c any, args []value.Value) value.Value {
			nodes := make([]Node, len(args))
			for i, a := range args {
				nodes[i] = &nLit{base{sp, LConst, ""}, a}
			}
			return fn(c.(*Ctx), nil, nodes)
		}}
	}}
	n.sp, n.lvl = sp, LConst
	return n
}

func (cs *compScope) let(x *ast.Let) Node {
	var names []string
	var kinds []slotKind
	var lets []*letDef
	for _, u := range x.Defs {
		switch d := u.(type) {
		case *ast.OpDef:
			names = append(names, d.Name)
			ld := &letDef{name: d.Name, params: d.Params}
			lets = append(lets, ld)
			if len(d.Params) > 0 {
				kinds = append(kinds, slotLetOp)
			} else {
				kinds = append(kinds, slotLet)
			}
		case *ast.FuncDef:
			names = append(names, d.Name)
			lets = append(lets, &letDef{name: d.Name, isFunc: true})
			kinds = append(kinds, slotLet)
		case *ast.Recursive:
			continue
		case *ast.Instance:
			if cs.insts == nil {
				cs.insts = map[string]*modScope{}
			}
			cs.insts[d.Name] = cs.mod.spec.instantiate(cs.mod, d)
			continue
		default:
			cfail(x.Span, "unsupported LET definition %T", u)
		}
	}
	for _, ld := range lets {
		ld.body = &nLit{base{x.Span, LState, ""}, nil} // placeholder until compiled (recursion)
	}
	cs.frames = append(cs.frames, frame{names: names, kinds: kinds, lets: lets})
	// compile in order; a definition sees all names of the LET (later ones only matter for RECURSIVE)
	i := 0
	lvl := LConst
	for _, u := range x.Defs {
		switch d := u.(type) {
		case *ast.OpDef:
			ld := lets[i]
			pn := make([]string, len(d.Params))
			pk := make([]slotKind, len(d.Params))
			for j, p := range d.Params {
				pn[j] = p.Name
				if p.Arity > 0 {
					pk[j] = slotOp
				}
			}
			ld.body = &nLit{base{d.Span, LState, ""}, nil} // placeholder level for recursion
			if len(pn) > 0 {
				cs.frames = append(cs.frames, frame{names: pn, kinds: pk})
			}
			ld.body = cs.expr(d.Body)
			if len(pn) > 0 {
				cs.pop()
			}
			lvl = max(lvl, ld.body.level())
			i++
		case *ast.FuncDef:
			ld := lets[i]
			bs, bnames, blvl := cs.bounds(d.Bounds)
			ld.bounds = bs
			cs.push(bnames)
			ld.body = cs.expr(d.Body)
			cs.pop()
			lvl = max(lvl, blvl, ld.body.level())
			i++
		}
	}
	body := cs.expr(x.Body)
	cs.pop()
	n := &nLet{defs: lets, body: body}
	n.sp, n.lvl = x.Span, max(lvl, body.level())
	return n
}

func (cs *compScope) qualified(q *ast.Qualified) Node {
	// I!Op(args) through named instances
	scope := cs.mod
	for i, el := range q.Path {
		s := scope.lookup(el.Name)
		if i == 0 {
			if in, ok := cs.insts[el.Name]; ok {
				s = &sym{kind: symInstance, name: el.Name, inst: in}
			}
		}
		if s == nil {
			cfail(q.Span, "Unknown operator: `%s'.", el.Name)
		}
		if i == len(q.Path)-1 {
			var args []Node
			if el.Args != nil {
				args = cs.args(el.Args)
			}
			return cs.symRef(s, el.Name, q.Span, args)
		}
		if s.kind == symDef && s.def.builtin == nil {
			var args []Node
			if el.Args != nil {
				args = cs.args(el.Args)
			}
			return cs.selectFrom(s.def, args, q.Path[i+1:], q.Span)
		}
		if s.kind != symInstance {
			cfail(q.Span, "subexpression selectors are not supported: %s", ast.String(q))
		}
		if s.inst.nparams > 0 {
			var args []Node
			if el.Args != nil {
				args = cs.args(el.Args)
			}
			if len(args) != 0 && len(args) != s.inst.nparams {
				cfail(q.Span, "The instance %s requires %d arguments, but is applied to %d.", el.Name, s.inst.nparams, len(args))
			}
			body := (&compScope{mod: cs.mod, frames: cs.frames, insts: cs.insts, def: cs.def}).qualifiedIn(s.inst, q, i+1)
			n := &nInstCall{inst: s.inst.instID, nparams: s.inst.nparams, args: args, body: body}
			n.sp, n.lvl = q.Span, max(body.level(), maxLevel(args...))
			return n
		}
		scope = s.inst
	}
	return nil
}

// qualifiedIn compiles the rest of a qualified path (from position start) inside scope.
func (cs *compScope) qualifiedIn(scope *modScope, q *ast.Qualified, start int) Node {
	saved := cs.mod
	rest := &ast.Qualified{Span: q.Span, Path: q.Path[start:]}
	if len(rest.Path) == 1 {
		el := rest.Path[0]
		s := scope.lookup(el.Name)
		if s == nil {
			cfail(q.Span, "Unknown operator: `%s'.", el.Name)
		}
		var args []Node
		if el.Args != nil {
			args = cs.args(el.Args)
		}
		return cs.symRef(s, el.Name, q.Span, args)
	}
	cs.mod = scope
	defer func() { cs.mod = saved }()
	return cs.qualified(rest)
}

func (m *modScope) lookup(name string) *sym {
	return m.syms[name]
}
