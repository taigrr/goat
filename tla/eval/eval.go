package eval

import (
	"sync/atomic"

	"github.com/taigrr/goat/tla/value"
)

// Ctx is the state an expression is evaluated in.
type Ctx struct {
	// Cur is the current state; in an initial predicate it is the partial assignment.
	Cur []value.Value
	// Next is the next state (partially assigned while a next-state action is enumerated).
	Next []value.Value
	S    *Spec
	// W is the worker evaluating (for TLCGet/TLCSet registers and statistics).
	W *Worker
	// insts holds the arguments of the parameterized instances being evaluated.
	insts *map[int][][]value.Value
}

func (c *Ctx) primed() *Ctx {
	return &Ctx{Cur: c.Next, S: c.S, W: c.W, insts: c.insts}
}

func boolOf(v value.Value, what string, n Node) bool {
	b, ok := v.(value.Bool)
	if !ok {
		value.Fail("%s should be a boolean, but instead it is:\n%s", what, value.String(v))
	}
	return bool(b)
}

func evalBool(n Node, env *Env, c *Ctx) bool {
	v := eval(n, env, c)
	b, ok := v.(value.Bool)
	if !ok {
		failAt(n, "Attempted to evaluate an expression as a boolean, but it was the non-boolean value:\n%s", value.String(v))
	}
	return bool(b)
}

func eval(n Node, env *Env, c *Ctx) value.Value { return n.eval(env, c) }

// closure is the body and environment of a LET operator or LAMBDA.
type closure struct {
	body Node
	env  *Env
}

// nLetFunc is a function defined in a LET: f[x \in S] == e.
type nLetFunc struct {
	base
	ld *letDef
}

func letFunc(x *nLetFunc, env *Env, c *Ctx) value.Value {
	// env is the LET frame; the function sees itself through it.
	if len(x.ld.bounds) == 1 && len(x.ld.bounds[0].names) == 1 && !x.ld.bounds[0].tuple {
		dom := eval(x.ld.bounds[0].set, env, c)
		lf := &value.LazyFunc{Dom: dom}
		lf.Fn = func(k value.Value) value.Value { return eval(x.ld.body, push(env, k), c) }
		return lf
	}
	return funcCons(x.ld.bounds, x.ld.body, env, c)
}

func letFrame(x *nLet, env *Env) *Env {
	fr := &Env{vals: make([]value.Value, len(x.defs)), up: env}
	for i, d := range x.defs {
		switch {
		case d.isFunc:
			fr.vals[i] = &thunk{n: &nLetFunc{base{d.body.span(), d.body.level(), ""}, d}, env: fr}
		case len(d.params) > 0:
			ld := d
			fr.vals[i] = &value.OpVal{Name: d.name, Arity: len(d.params), Call: func(cc any, args []value.Value) value.Value {
				return eval(ld.body, push(fr, args...), cc.(*Ctx))
			}, Impl: &closure{body: ld.body, env: fr}}
		default:
			fr.vals[i] = &thunk{n: d.body, env: fr}
		}
	}
	return fr
}

func evalDef(d *Def, c *Ctx) value.Value {
	if d.builtin != nil {
		return d.builtin(c, nil, nil)
	}
	body := d.Body()
	if d.lvl == LConst {
		if v := d.cache.Load(); v != nil {
			return *v
		}
		v := eval(body, emptyEnv, c)
		d.cache.Store(&v)
		return v
	}
	return eval(body, emptyEnv, c)
}

func argValue(a Node, env *Env, c *Ctx) value.Value {
	if d, ok := a.(*nDef); ok && d.d.builtin == nil {
		if fc, ok := d.d.Body().(*nFuncCons); ok && len(fc.bounds) == 1 && len(fc.bounds[0].names) == 1 && !fc.bounds[0].tuple {
			// a function passed as an argument stays lazy: only the applied points are computed
			dom := eval(fc.bounds[0].set, emptyEnv, c)
			lf := &value.LazyFunc{Dom: dom}
			lf.Fn = func(k value.Value) value.Value { return eval(fc.body, push(emptyEnv, k), c) }
			return lf
		}
	}
	switch a.(type) {
	case *nLit, *nLocal, *nOpRef, *nLambda:
		return eval(a, env, c)
	}
	if a.level() == LConst {
		return eval(a, env, c)
	}
	return &thunk{n: a, env: env}
}

func callDef(d *Def, args []Node, env *Env, c *Ctx) value.Value {
	vals := make([]value.Value, len(args))
	for i, a := range args {
		vals[i] = argValue(a, env, c)
	}
	return eval(d.Body(), &Env{vals: vals}, c)
}

func callDefValues(d *Def, args []value.Value, c *Ctx) value.Value {
	if d.builtin != nil {
		nodes := make([]Node, len(args))
		for i, a := range args {
			nodes[i] = &nLit{v: a}
		}
		return d.builtin(c, nil, nodes)
	}
	return eval(d.Body(), &Env{vals: args}, c)
}

func recFunc(d *Def, c *Ctx) value.Value {
	d.compile()
	if v := d.cache.Load(); v != nil {
		return *v
	}
	selfFrame := &Env{vals: make([]value.Value, 1)}
	var v value.Value
	if len(d.bounds) == 1 && len(d.bounds[0].names) == 1 && !d.bounds[0].tuple {
		dom := eval(d.bounds[0].set, emptyEnv, c)
		lf := &value.LazyFunc{Dom: dom}
		lf.Fn = func(k value.Value) value.Value { return eval(d.body, push(selfFrame, k), c) }
		v = lf
	} else {
		selfFrame.vals[0] = &value.OpVal{Name: d.Name}
		v = funcCons(d.bounds, d.body, selfFrame, c)
	}
	selfFrame.vals[0] = v
	if d.lvl == LConst {
		d.cache.Store(&v)
	}
	return v
}

func applyFcn(f value.Value, arg value.Value) value.Value {
	if ov, ok := f.(*value.OpVal); ok {
		value.Fail("Attempted to apply the operator %s as a function.", ov.Name)
	}
	if !value.IsFcn(f) {
		value.Fail("A non-function (%s) was applied as a function.", value.String(f))
	}
	v, ok := value.Apply(f, arg)
	if !ok {
		value.Fail("Attempted to apply function:\n%s\nto argument %s, which is not in the domain of the function.", value.String(f), value.String(arg))
	}
	return v
}

// forBindings calls fn with each binding of the bounds, in TLC's order (the first bound varies
// slowest); fn returns false to stop.
func forBindings(bs []cBound, env *Env, c *Ctx, fn func(*Env) bool) {
	n := 0
	for _, b := range bs {
		n += len(b.names)
	}
	sets := make([][]value.Value, len(bs))
	for i, b := range bs {
		if b.set == nil {
			value.Fail("TLC cannot handle an unbounded quantifier.")
		}
		sets[i] = enumAt(eval(b.set, env, c), b.set).Elems
		if len(sets[i]) == 0 {
			return
		}
	}
	var rec func(i, slot int, vals []value.Value) bool
	rec = func(i, slot int, vals []value.Value) bool {
		if i == len(bs) {
			fr := &Env{vals: append([]value.Value(nil), vals...), up: env}
			return fn(fr)
		}
		b := bs[i]
		for _, e := range sets[i] {
			if b.tuple {
				t, ok := e.(*value.Tuple)
				if !ok || len(t.Elems) != len(b.names) {
					value.Fail("A tuple pattern <<%d names>> was bound to %s.", len(b.names), value.String(e))
				}
				copy(vals[slot:], t.Elems)
				if !rec(i+1, slot+len(b.names), vals) {
					return false
				}
				continue
			}
			if len(b.names) == 1 {
				vals[slot] = e
				if !rec(i+1, slot+1, vals) {
					return false
				}
				continue
			}
			// x, y \in S: each name ranges over S
			ok := forEachName(b.names, sets[i], vals, slot, func() bool { return rec(i+1, slot+len(b.names), vals) })
			if !ok {
				return false
			}
			break
		}
		return true
	}
	rec(0, 0, make([]value.Value, n))
}

func forEachName(names []string, set []value.Value, vals []value.Value, slot int, k func() bool) bool {
	var rec func(j int) bool
	rec = func(j int) bool {
		if j == len(names) {
			return k()
		}
		for _, e := range set {
			vals[slot+j] = e
			if !rec(j + 1) {
				return false
			}
		}
		return true
	}
	return rec(0)
}

func boundValue(b cBound, e *Env) value.Value {
	if b.tuple {
		return &value.Tuple{Elems: append([]value.Value(nil), e.vals[:len(b.names)]...)}
	}
	return e.vals[0]
}

func funcCons(bs []cBound, body Node, env *Env, c *Ctx) value.Value {
	var keys, vals []value.Value
	single := len(bs) == 1 && len(bs[0].names) == 1 && !bs[0].tuple
	if single && bs[0].set != nil {
		if dom := eval(bs[0].set, env, c); !isEnumerable(dom) {
			// a function over an infinite domain stays lazy
			lf := &value.LazyFunc{Dom: dom}
			lf.Fn = func(k value.Value) value.Value { return eval(body, push(env, k), c) }
			return lf
		}
	}
	forBindings(bs, env, c, func(e *Env) bool {
		if single {
			keys = append(keys, e.vals[0])
		} else if len(bs) == 1 && bs[0].tuple {
			keys = append(keys, &value.Tuple{Elems: append([]value.Value(nil), e.vals...)})
		} else {
			keys = append(keys, &value.Tuple{Elems: append([]value.Value(nil), e.vals...)})
		}
		vals = append(vals, eval(body, e, c))
		return true
	})
	if single {
		return value.MakeFunc(keys, vals)
	}
	return value.MakeFuncUnsorted(keys, vals)
}

func exceptUpdate(f value.Value, path []exceptPath, newVal func(old value.Value) value.Value, env *Env, c *Ctx) value.Value {
	f = value.Strict(f)
	p := path[0]
	var key value.Value
	if p.isRec {
		key = p.field
	} else if len(p.args) == 1 {
		key = eval(p.args[0], env, c)
	} else {
		t := make([]value.Value, len(p.args))
		for i, a := range p.args {
			t[i] = eval(a, env, c)
		}
		key = &value.Tuple{Elems: t}
	}
	if !value.IsFcn(f) {
		value.Fail("Attempted to apply EXCEPT to a non-function %s", value.String(f))
	}
	old, ok := value.Apply(f, key)
	if !ok {
		// TLC leaves the function unchanged when the argument is outside the domain
		return f
	}
	var nv value.Value
	if len(path) == 1 {
		nv = newVal(old)
	} else {
		nv = exceptUpdate(old, path[1:], newVal, env, c)
	}
	return replaceAt(f, key, nv)
}

func replaceAt(f value.Value, key, nv value.Value) value.Value {
	switch x := f.(type) {
	case *value.Tuple:
		i := int(key.(value.Int)) - 1
		elems := append([]value.Value(nil), x.Elems...)
		elems[i] = nv
		return &value.Tuple{Elems: elems}
	case *value.Record:
		vals := append([]value.Value(nil), x.Vals...)
		for i, n := range x.Names {
			if n == key.(value.Str) {
				vals[i] = nv
			}
		}
		return &value.Record{Names: x.Names, Vals: vals}
	case *value.Func:
		vals := append([]value.Value(nil), x.Vals...)
		for i, k := range x.Keys {
			if value.Equal(k, key) {
				vals[i] = nv
				break
			}
		}
		return &value.Func{Keys: x.Keys, Vals: vals}
	}
	return f
}

func (x *nLit) eval(env *Env, c *Ctx) value.Value {
	return x.v
}

func (x *nVar) eval(env *Env, c *Ctx) value.Value {
	v := c.Cur[x.idx]
	if v == nil {
		failAt(x, "In evaluation, the identifier %s is either undefined or not an operator.", x.name)
	}
	return v
}

func (x *nPrime) eval(env *Env, c *Ctx) value.Value {
	if v, ok := x.x.(*nVar); ok {
		if c.Next == nil {
			value.Fail("In evaluation, the identifier %s' is either undefined or not an operator.", v.name)
		}
		r := c.Next[v.idx]
		if r == nil {
			failAt(v, "In evaluation, the identifier %s is either undefined or not an operator.", v.name)
		}
		return r
	}
	if c.Next == nil {
		value.Fail("Attempted to evaluate a primed expression in a state context.")
	}
	return eval(x.x, env, c.primed())
}

func (x *nLocal) eval(env *Env, c *Ctx) value.Value {
	v := env.at(x.up, x.idx)
	if t, ok := v.(*thunk); ok {
		return t.force(c)
	}
	return v
}

func (x *nLetRef) eval(env *Env, c *Ctx) value.Value {
	v := env.at(x.up, x.idx)
	if t, ok := v.(*thunk); ok {
		return t.force(c)
	}
	return v
}

func (x *nDef) eval(env *Env, c *Ctx) value.Value {
	return evalDef(x.d, c)
}

func (x *nCall) eval(env *Env, c *Ctx) value.Value {
	return callDef(x.d, x.args, env, c)
}

func (x *nCallLocal) eval(env *Env, c *Ctx) value.Value {
	op := env.at(x.up, x.idx)
	if t, ok := op.(*thunk); ok {
		op = t.force(c)
	}
	ov, ok := op.(*value.OpVal)
	if !ok {
		value.Fail("%s is not an operator", x.name)
	}
	args := make([]value.Value, len(x.args))
	for i, a := range x.args {
		args[i] = eval(a, env, c)
	}
	return ov.Call(c, args)
}

func (x *nBuiltin) eval(env *Env, c *Ctx) value.Value {
	return x.fn(c, env, x.args)
}

func (x *nIf) eval(env *Env, c *Ctx) value.Value {
	if evalBool(x.c, env, c) {
		return eval(x.a, env, c)
	}
	return eval(x.b, env, c)
}

func (x *nCase) eval(env *Env, c *Ctx) value.Value {
	for i, g := range x.guards {
		if evalBool(g, env, c) {
			return eval(x.bodies[i], env, c)
		}
	}
	if x.other != nil {
		return eval(x.other, env, c)
	}
	failAt(x, "Attempted to evaluate a CASE expression in which none of the conditions were true.")
	return nil
}

func (x *nLet) eval(env *Env, c *Ctx) value.Value {
	return eval(x.body, letFrame(x, env), c)
}

func (x *nQuant) eval(env *Env, c *Ctx) value.Value {
	result := !x.exists
	forBindings(x.bounds, env, c, func(e *Env) bool {
		b := evalBool(x.body, e, c)
		if b == x.exists {
			result = x.exists
			return false
		}
		return true
	})
	return value.Bool(result)
}

func (x *nChoose) eval(env *Env, c *Ctx) value.Value {
	if x.bound.set == nil {
		value.Fail("Attempted to compute the value of an expression of form\nCHOOSE x : P, but TLC does not support unbounded CHOOSE.")
	}
	var found value.Value
	forBindings([]cBound{x.bound}, env, c, func(e *Env) bool {
		if evalBool(x.body, e, c) {
			found = boundValue(x.bound, e)
			return false
		}
		return true
	})
	if found == nil {
		failAt(x, "Attempted to compute the value of an expression of form\nCHOOSE x \\in S: P, but no element of S satisfied P.")
	}
	return found
}

func (x *nSetEnum) eval(env *Env, c *Ctx) value.Value {
	elems := make([]value.Value, len(x.elems))
	for i, e := range x.elems {
		elems[i] = eval(e, env, c)
	}
	return value.NewSet(elems)
}

func (x *nSetFilter) eval(env *Env, c *Ctx) value.Value {
	if x.bound.set != nil {
		if base := eval(x.bound.set, env, c); !isEnumerable(base) {
			// a filter of an infinite set: only membership can be decided
			pred, b := x.pred, x.bound
			return &value.LazySet{
				Member: func(v value.Value) bool {
					if !value.Member(v, base) {
						return false
					}
					var vals []value.Value
					if b.tuple {
						t, ok := v.(*value.Tuple)
						if !ok || len(t.Elems) != len(b.names) {
							return false
						}
						vals = t.Elems
					} else {
						vals = []value.Value{v}
					}
					return evalBool(pred, push(env, vals...), c)
				},
				Print: func() string { return "{x \\in " + value.String(base) + " : ...}" },
			}
		}
	}
	var out []value.Value
	forBindings([]cBound{x.bound}, env, c, func(e *Env) bool {
		if evalBool(x.pred, e, c) {
			out = append(out, boundValue(x.bound, e))
		}
		return true
	})
	return &value.Set{Elems: out}
}

func (x *nSetMap) eval(env *Env, c *Ctx) value.Value {
	var out []value.Value
	forBindings(x.bounds, env, c, func(e *Env) bool {
		out = append(out, eval(x.elem, e, c))
		return true
	})
	return value.NewSet(out)
}

func (x *nFuncCons) eval(env *Env, c *Ctx) value.Value {
	return funcCons(x.bounds, x.body, env, c)
}

func (x *nFuncSet) eval(env *Env, c *Ctx) value.Value {
	fs := &value.FuncSet{Dom: eval(x.dom, env, c), Rng: eval(x.rng, env, c)}
	fs.Bad = nonSetErr(fs.Dom, x.dom)
	if fs.Bad == nil {
		fs.Bad = nonSetErr(fs.Rng, x.rng)
	}
	return fs
}

func (x *nRecord) eval(env *Env, c *Ctx) value.Value {
	vals := make([]value.Value, len(x.vals))
	for i, v := range x.vals {
		vals[i] = eval(v, env, c)
	}
	return value.MakeRecord(x.names, vals)
}

func (x *nRecordSet) eval(env *Env, c *Ctx) value.Value {
	sets := make([]value.Value, len(x.sets))
	for i, v := range x.sets {
		sets[i] = eval(v, env, c)
	}
	r := value.MakeRecord(x.names, sets)
	rs := &value.RecordSet{Names: r.Names, Sets: r.Vals}
	for i, v := range x.sets {
		if rs.Bad = nonSetErr(sets[i], v); rs.Bad != nil {
			break
		}
	}
	return rs
}

func (x *nExcept) eval(env *Env, c *Ctx) value.Value {
	f := value.Strict(eval(x.fn, env, c))
	for i, path := range x.paths {
		f = exceptUpdate(f, path, func(old value.Value) value.Value {
			return eval(x.vals[i], push(env, old), c)
		}, env, c)
	}
	return f
}

func (x *nFuncApp) eval(env *Env, c *Ctx) value.Value {
	f := eval(x.fn, env, c)
	var arg value.Value
	if len(x.args) == 1 {
		arg = eval(x.args[0], env, c)
	} else {
		t := make([]value.Value, len(x.args))
		for i, a := range x.args {
			t[i] = eval(a, env, c)
		}
		arg = &value.Tuple{Elems: t}
	}
	if fc, ok := x.fn.(*nFuncCons); ok {
		return applyCons(fc, f, arg)
	}
	return applyAt(x, f, arg)
}

// applyAt applies f to arg, failing as TLC does at the application x.
func applyAt(x Node, f, arg value.Value) value.Value {
	switch fv := f.(type) {
	case *value.Tuple:
		n, ok := arg.(value.Int)
		if !ok {
			failAt(x, "Attempted to apply tuple\n%s\nto non-integer argument %s", value.String(fv), value.String(arg))
		}
		if n < 1 || int(n) > len(fv.Elems) {
			failAt(x, "Attempted to apply tuple\n%s\nto integer %d which is out of domain.", value.String(fv), int64(n))
		}
		return fv.Elems[n-1]
	case *value.Func:
		if i, ok := lookupAt(x, fv.Keys, arg); ok {
			return fv.Vals[i]
		}
		failAt(x, "Attempted to apply function:\n%s\nto argument %s, which is not in the domain of the function.", value.String(fv), value.String(arg))
	case *value.OpVal:
		failAt(x, "Attempted to apply the operator %s as a function.", fv.Name)
	}
	if !value.IsFcn(f) {
		failAt(x, "A non-function (%s) was applied as a function.", value.String(f))
	}
	v, ok := value.Apply(f, arg)
	if !ok {
		failAt(x, "Attempted to apply function:\n%s\nto argument %s, which is not in the domain of the function.", value.String(f), value.String(arg))
	}
	return v
}

// lookupAt is LookupStrict with comparison errors located at x.
func lookupAt(x Node, keys []value.Value, arg value.Value) (i int, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if e, isErr := r.(*value.Error); isErr && e.Loc == "" {
				e.Loc = nodeLoc(x)
			}
			panic(r)
		}
	}()
	return value.LookupStrict(keys, arg)
}

// applyCons applies a function written as a constructor, [x \in S |-> e][a]: TLC checks a
// against the constructor's domain and reports a miss without a location.
func applyCons(fc *nFuncCons, f, arg value.Value) value.Value {
	if !value.IsFcn(f) || !explicitValue(f) {
		return applyFcn(f, arg)
	}
	if len(fc.bounds) > 1 || len(fc.bounds[0].names) > 1 {
		if v, ok := value.Apply(f, arg); ok {
			return v
		}
		value.Fail("Attempted to apply function to argument %s, which is not in the domain of the function.", value.String(arg))
	}
	keys, vals := value.FcnParts(f)
	if _, lazy := f.(*value.LazyFunc); !lazy {
		if i, ok := value.LookupStrict(keys, arg); ok {
			return vals[i]
		}
	} else if v, ok := value.Apply(f, arg); ok {
		return v
	}
	value.Fail("In applying the function\n%s,\nthe first argument is:\n%s\nwhich is not in its domain.\n", value.String(f), value.String(arg))
	return nil
}

func (x *nDot) eval(env *Env, c *Ctx) value.Value {
	r := eval(x.rec, env, c)
	if !value.IsFcn(r) {
		value.Fail("Attempted to apply the operator . to a non-record %s", value.String(r))
	}
	v, ok := value.Apply(r, x.field)
	if !ok {
		failAt(x, "Attempted to access nonexistent field '%s' of record\n%s", x.field.Text(), value.String(r))
	}
	return v
}

func (x *nTuple) eval(env *Env, c *Ctx) value.Value {
	elems := make([]value.Value, len(x.elems))
	for i, e := range x.elems {
		elems[i] = eval(e, env, c)
	}
	return &value.Tuple{Elems: elems}
}

func (x *nAnd) eval(env *Env, c *Ctx) value.Value {
	for _, it := range x.items {
		if !evalBool(it, env, c) {
			return value.Bool(false)
		}
	}
	return value.Bool(true)
}

func (x *nOr) eval(env *Env, c *Ctx) value.Value {
	for _, it := range x.items {
		if evalBool(it, env, c) {
			return value.Bool(true)
		}
	}
	return value.Bool(false)
}

func (x *nNot) eval(env *Env, c *Ctx) value.Value {
	return value.Bool(!evalBool(x.x, env, c))
}

func (x *nImplies) eval(env *Env, c *Ctx) value.Value {
	if !evalBool(x.a, env, c) {
		return value.Bool(true)
	}
	return value.Bool(evalBool(x.b, env, c))
}

func (x *nEquiv) eval(env *Env, c *Ctx) value.Value {
	return value.Bool(evalBool(x.a, env, c) == evalBool(x.b, env, c))
}

func (x *nEq) eval(env *Env, c *Ctx) value.Value {
	eq := value.Equal(eval(x.a, env, c), eval(x.b, env, c))
	return value.Bool(eq != x.neg)
}

func (x *nIn) eval(env *Env, c *Ctx) value.Value {
	m := value.Member(eval(x.x, env, c), setAt(eval(x.s, env, c), x.s))
	return value.Bool(m != x.neg)
}

func (x *nUnchanged) eval(env *Env, c *Ctx) value.Value {
	if c.Next == nil {
		value.Fail("UNCHANGED evaluated in a state context.")
	}
	a := eval(x.x, env, c)
	b := eval(x.x, env, c.primed())
	return value.Bool(value.Equal(a, b))
}

func (x *nEnabled) eval(env *Env, c *Ctx) value.Value {
	return value.Bool(enabled(x.x, env, c))
}

func (x *nActionSub) eval(env *Env, c *Ctx) value.Value {
	if c.Next == nil {
		value.Fail("An action was evaluated in a state context.")
	}
	unch := value.Equal(eval(x.sub, env, c), eval(x.sub, env, c.primed()))
	if x.box {
		return value.Bool(unch || evalBool(x.action, env, c))
	}
	return value.Bool(!unch && evalBool(x.action, env, c))
}

func (x *nLambda) eval(env *Env, c *Ctx) value.Value {
	return &value.OpVal{Name: "LAMBDA", Arity: len(x.params), Call: func(cc any, args []value.Value) value.Value {
		return eval(x.body, push(env, args...), cc.(*Ctx))
	}, Impl: &closure{body: x.body, env: env}}
}

func (x *nLabel) eval(env *Env, c *Ctx) value.Value {
	return eval(x.x, env, c)
}

func (x *nOpRef) eval(env *Env, c *Ctx) value.Value {
	return x.op(env)
}

func (x *nRecFunc) eval(env *Env, c *Ctx) value.Value {
	return recFunc(x.d, c)
}

func (x *nLetFunc) eval(env *Env, c *Ctx) value.Value {
	return letFunc(x, env, c)
}

func (x *nSelect) eval(env *Env, c *Ctx) value.Value {
	return evalSelect(x, env, c)
}

func (x *nConst) eval(env *Env, c *Ctx) value.Value {
	if v := x.cache.Load(); v != nil {
		return *v
	}
	v := eval(x.x, env, c)
	x.cache.Store(&v)
	return v
}

func (x *nTemporal) eval(env *Env, c *Ctx) value.Value {
	value.Fail("TLC cannot evaluate the temporal formula here.")
	return nil
}

func (x *nFair) eval(env *Env, c *Ctx) value.Value {
	value.Fail("TLC cannot evaluate the temporal formula here.")
	return nil
}

func (x *nDeferred) eval(env *Env, c *Ctx) value.Value { return x.get().eval(env, c) }

var instCounter atomic.Int64

func (c *Ctx) instArgs(id int) []value.Value {
	if c.insts == nil {
		value.Fail("internal error: instance arguments missing")
	}
	st := (*c.insts)[id]
	if len(st) == 0 {
		value.Fail("internal error: instance arguments missing")
	}
	return st[len(st)-1]
}

func (c *Ctx) pushInst(id int, vals []value.Value) {
	if c.insts == nil {
		m := map[int][][]value.Value{}
		c.insts = &m
	}
	(*c.insts)[id] = append((*c.insts)[id], vals)
}

func (c *Ctx) popInst(id int) {
	st := (*c.insts)[id]
	(*c.insts)[id] = st[:len(st)-1]
}

func (x *nInstArg) eval(env *Env, c *Ctx) value.Value {
	return eval(x.x, &Env{vals: c.instArgs(x.inst)}, c)
}

func (x *nInstCall) eval(env *Env, c *Ctx) value.Value {
	if len(x.args) == 0 {
		// P!Op as an operator: the instance arguments come first
		return &value.OpVal{Name: "instance", Arity: x.nparams, Call: func(cc any, args []value.Value) value.Value {
			ctx := cc.(*Ctx)
			ctx.pushInst(x.inst, args[:x.nparams])
			defer ctx.popInst(x.inst)
			v := eval(x.body, env, ctx)
			if len(args) > x.nparams {
				return argOp(v, 0, "instance").Call(ctx, args[x.nparams:])
			}
			return v
		}}
	}
	vals := make([]value.Value, len(x.args))
	for i, a := range x.args {
		vals[i] = eval(a, env, c)
	}
	c.pushInst(x.inst, vals)
	defer c.popInst(x.inst)
	return eval(x.body, env, c)
}

// enumAt enumerates the set v that the expression n produced, failing at n.
func enumAt(v value.Value, n Node) *value.Set {
	if !value.IsSet(v) {
		failAt(n, "Attempted to use the non-set value:\n%s\nas a set.", value.String(v))
	}
	if !isEnumerable(v) {
		failAt(n, "Attempted to enumerate the non-enumerable set %s.", value.String(v))
	}
	return value.Enumerate(v)
}

func (x *nDomain) eval(env *Env, c *Ctx) value.Value {
	f := eval(x.arg, env, c)
	switch v := f.(type) {
	case *value.Tuple:
		return &value.Interval{Lo: 1, Hi: int64(len(v.Elems))}
	case *value.LazyFunc:
		return v.Dom
	}
	if !value.IsFcn(f) {
		failAt(x, "Attempted to apply the operator DOMAIN to the non-function value\n%s", value.String(f))
	}
	keys, _ := value.FcnParts(f)
	return &value.Set{Elems: keys}
}

func explicitValue(v value.Value) bool {
	switch v.(type) {
	case *value.Tuple, *value.Record, *value.Func:
		return true
	}
	return false
}

// nonSetErr is the error for using v, the value of n, as a set, or nil if v is a set.
func nonSetErr(v value.Value, n Node) *value.Error {
	if value.IsSet(v) {
		return nil
	}
	return &value.Error{Msg: "Attempted to use the non-set value:\n" + value.String(v) + "\nas a set.", Loc: nodeLoc(n)}
}
