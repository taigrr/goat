package eval

import (
	"strings"

	"github.com/taigrr/goat/tla/ast"
	"github.com/taigrr/goat/tla/value"
)

// gen enumerates the assignments that satisfy an initial predicate or a next-state action.
// The target slots are c.Cur (init) or c.Next (action); nil means unassigned.
type gen struct {
	c      *Ctx
	init   bool
	target []value.Value
	stop   bool
	leaf   func()
	succFn func([]value.Value) bool
	noCopy bool
	slab   [][]cont
	used   int // conts handed out in the current chunk
	chunk  int
}

// cont is a continuation: what remains to be enumerated after the current conjunct.
type cont struct {
	n    Node
	env  *Env
	fn   func(next *cont)
	next *cont
}

const contChunk = 256

func (g *gen) reset() {
	g.used, g.chunk, g.stop = 0, 0, false
}

func (g *gen) newCont(n Node, env *Env, fn func(*cont), next *cont) *cont {
	if g.chunk == len(g.slab) {
		g.slab = append(g.slab, make([]cont, contChunk))
	}
	k := &g.slab[g.chunk][g.used]
	*k = cont{n: n, env: env, fn: fn, next: next}
	g.used++
	if g.used == contChunk {
		g.chunk++
		g.used = 0
	}
	return k
}

// k resumes a continuation.
func (g *gen) k(c *cont) {
	if g.stop {
		return
	}
	if c == nil {
		if g.leaf != nil {
			g.leaf()
		} else {
			g.successor()
		}
		return
	}
	if c.fn != nil {
		c.fn(c.next)
		return
	}
	g.run(c.n, c.env, c.next)
}

func (g *gen) targetVar(n Node, env *Env) (int, bool) {
	if g.init {
		if v, ok := n.(*nVar); ok {
			return v.idx, true
		}
		return 0, false
	}
	p, ok := n.(*nPrime)
	if !ok {
		return 0, false
	}
	// v' where v is a variable, or a parameter or definition that stands for one
	x, e := p.x, env
	for i := 0; i < 8; i++ {
		switch y := x.(type) {
		case *nVar:
			return y.idx, true
		case *nLocal:
			t, ok := e.at(y.up, y.idx).(*thunk)
			if !ok {
				return 0, false
			}
			x, e = t.n, t.env
		case *nLetRef:
			x, e = y.def.body, e.frame(y.up)
		case *nDef:
			if y.d.builtin != nil || len(y.d.Params) > 0 {
				return 0, false
			}
			x, e = y.d.Body(), emptyEnv
		default:
			return 0, false
		}
	}
	return 0, false
}

// run enumerates n and then the continuation k.
func (g *gen) run(n Node, env *Env, k *cont) {
	if g.stop {
		return
	}
	switch x := n.(type) {
	case *nAnd:
		c := k
		for i := len(x.items) - 1; i >= 1; i-- {
			c = g.newCont(x.items[i], env, nil, c)
		}
		g.run(x.items[0], env, c)
		return
	case *nOr:
		for _, it := range x.items {
			g.run(it, env, k)
			if g.stop {
				return
			}
		}
		return
	case *nQuant:
		if x.exists {
			forBindings(x.bounds, env, g.c, func(e *Env) bool {
				g.run(x.body, e, k)
				return !g.stop
			})
			return
		}
		if x.level() >= LAction || g.init {
			// \A over a finite set is a conjunction, one conjunct per element
			var envs []*Env
			forBindings(x.bounds, env, g.c, func(e *Env) bool {
				envs = append(envs, e)
				return true
			})
			c := k
			for i := len(envs) - 1; i >= 0; i-- {
				c = g.newCont(x.body, envs[i], nil, c)
			}
			g.k(c)
			return
		}
	case *nDef:
		if x.d.builtin == nil && x.d.Level() >= LState {
			g.run(x.d.Body(), emptyEnv, k)
			return
		}
	case *nCall:
		if x.level() >= LState || g.init {
			vals := make([]value.Value, len(x.args))
			for i, a := range x.args {
				vals[i] = argValue(a, env, g.c)
			}
			g.run(x.d.Body(), &Env{vals: vals}, k)
			return
		}
	case *nLetRef:
		if x.def.body.level() >= LState {
			g.run(x.def.body, env.frame(x.up), k)
			return
		}
	case *nCallLocal:
		// LET operators with parameters
		op := env.at(x.up, x.idx)
		if ov, ok := op.(*value.OpVal); ok {
			if cl, ok := ov.Impl.(*closure); ok && cl.body.level() >= LState {
				vals := make([]value.Value, len(x.args))
				for i, a := range x.args {
					vals[i] = argValue(a, env, g.c)
				}
				g.run(cl.body, push(cl.env, vals...), k)
				return
			}
		}
	case *nIf:
		if evalBool(x.c, env, g.c) {
			g.run(x.a, env, k)
		} else {
			g.run(x.b, env, k)
		}
		return
	case *nCase:
		for i, gd := range x.guards {
			if evalBool(gd, env, g.c) {
				g.run(x.bodies[i], env, k)
				return
			}
		}
		if x.other != nil {
			g.run(x.other, env, k)
			return
		}
		failAt(x, "Attempted to evaluate a CASE expression in which none of the conditions were true.")
	case *nLet:
		g.run(x.body, letFrame(x, env), k)
		return
	case *nSelect:
		if x.missing == 0 {
			vals := make([]value.Value, len(x.args))
			for i, a := range x.args {
				vals[i] = argValue(a, env, g.c)
			}
			g.run(x.body, &Env{vals: vals}, k)
			return
		}
	case *nLabel:
		g.run(x.x, env, k)
		return
	case *nImplies:
		if x.b.level() >= LAction || g.init {
			if !evalBool(x.a, env, g.c) {
				g.k(k)
				return
			}
			g.run(x.b, env, k)
			return
		}
	case *nEq:
		if !x.neg {
			if idx, ok := g.targetVar(x.a, env); ok && g.target[idx] == nil {
				v := eval(x.b, env, g.c)
				g.target[idx] = v
				g.k(k)
				g.target[idx] = nil
				return
			}
		}
	case *nIn:
		if !x.neg {
			if idx, ok := g.targetVar(x.x, env); ok && g.target[idx] == nil {
				if se, ok := x.s.(*nSetEnum); ok && len(se.elems) <= 8 {
					// v' \in {a, b, ...}: the elements in set order, without building the set
					var buf [8]value.Value
					es := buf[:0]
					for _, n := range se.elems {
						es = append(es, eval(n, env, g.c))
					}
					es = sortDedupe(es)
					for _, e := range es {
						g.target[idx] = e
						g.k(k)
						g.target[idx] = nil
						if g.stop {
							return
						}
					}
					return
				}
				s := eval(x.s, env, g.c)
				for _, e := range value.Enumerate(s).Elems {
					g.target[idx] = e
					g.k(k)
					g.target[idx] = nil
					if g.stop {
						return
					}
				}
				return
			}
		}
	case *nUnchanged:
		if !g.init {
			g.unchangedC(&x.uc, x.x, env, k)
			return
		}
	case *nActionSub:
		if !g.init && x.box {
			g.run(x.action, env, k)
			g.unchangedC(&x.uc, x.sub, env, k)
			return
		}
		if !g.init {
			g.run(x.action, env, g.newCont(nil, nil, func(next *cont) {
				if subChanged(x.sub, env, g.c) {
					g.k(next)
				}
			}, k))
			return
		}
	}
	if evalBool(n, env, g.c) {
		g.k(k)
	}
}

// unchanged treats UNCHANGED e as e' = e for each variable of e.
func (g *gen) unchangedC(u *uc, n Node, env *Env, k *cont) {
	switch u.state.Load() {
	case 1:
		g.unchangedVars(*u.vars.Load(), k)
		return
	case 0:
		if vs, ok := unchangedVars(n, env); ok {
			u.vars.Store(&vs)
			u.state.Store(1)
			g.unchangedVars(vs, k)
			return
		}
		if _, local := n.(*nLocal); !local {
			u.state.Store(2)
		}
	}
	if evalBool(&nUnchanged{base: base{n.span(), LAction, ""}, x: n}, env, g.c) {
		g.k(k)
	}
}

func (g *gen) unchangedVars(vars []int, k *cont) {
	var buf [16]int
	assigned := buf[:0]
	for _, idx := range vars {
		if g.target[idx] == nil {
			g.target[idx] = g.c.Cur[idx]
			assigned = append(assigned, idx)
		} else if !value.Equal(g.target[idx], g.c.Cur[idx]) {
			for _, a := range assigned {
				g.target[a] = nil
			}
			return
		}
	}
	g.k(k)
	for _, a := range assigned {
		g.target[a] = nil
	}
}

// unchangedVars lists the variables of a tuple of variables (through definitions).
func unchangedVars(n Node, env *Env) ([]int, bool) {
	switch x := n.(type) {
	case *nVar:
		return []int{x.idx}, true
	case *nTuple:
		var out []int
		for _, e := range x.elems {
			vs, ok := unchangedVars(e, env)
			if !ok {
				return nil, false
			}
			out = append(out, vs...)
		}
		return out, true
	case *nDef:
		if x.d.builtin == nil {
			return unchangedVars(x.d.Body(), emptyEnv)
		}
	case *nLabel:
		return unchangedVars(x.x, env)
	}
	return nil, false
}

// --- initial states and actions ---

// InitStates enumerates the initial states in TLC's order; fn returns false to stop.
func (s *Spec) InitStates(w *Worker, fn func(st []value.Value) bool) {
	if s.Init == nil {
		return
	}
	c := &Ctx{Cur: make([]value.Value, len(s.Vars)), S: s, W: w}
	g := &gen{c: c, init: true, target: c.Cur}
	g.leaf = func() {
		for i, v := range c.Cur {
			if v == nil {
				value.Fail("The variable %s was not initialized.", s.Vars[i])
			}
		}
		st := append([]value.Value(nil), c.Cur...)
		if !fn(st) {
			g.stop = true
		}
	}
	g.run(s.Init, emptyEnv, nil)
}

// Action is one disjunct of the next-state relation, as TLC splits it.
type Action struct {
	Name string // operator name, with arguments: Find(d1)
	Op   string // operator name alone
	// Args and Params are the arguments the operator was split with, and its parameter names.
	Args   []value.Value
	Params []string
	Span   ast.Span
	Mod    string
	node   Node
	env    *Env
}

// Location renders the action as TLC does in traces: "Name line 1, col 2 to line 3, col 4 of module M".
func (a *Action) Location() string {
	return a.Name + " " + SpanString(a.Span, a.Mod)
}

// SpanString renders a span as TLC does.
func SpanString(sp ast.Span, mod string) string {
	var sb strings.Builder
	sb.WriteString("line ")
	sb.WriteString(itoa(sp.Start.Line))
	sb.WriteString(", col ")
	sb.WriteString(itoa(sp.Start.Col))
	sb.WriteString(" to line ")
	sb.WriteString(itoa(sp.End.Line))
	sb.WriteString(", col ")
	sb.WriteString(itoa(sp.End.Col))
	sb.WriteString(" of module ")
	sb.WriteString(mod)
	return sb.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// splitActions splits the next-state relation into actions, as TLC does.
func (s *Spec) splitActions(n Node, env *Env, name, op, mod string, c *Ctx, out *[]*Action) {
	switch x := n.(type) {
	case *nOr:
		for _, it := range x.items {
			s.splitActions(it, env, name, op, mod, c, out)
		}
		return
	case *nLabel:
		s.splitActions(x.x, env, name, op, mod, c, out)
		return
	case *nDef:
		if x.d.builtin == nil && x.d.Level() >= LAction {
			s.splitActions(x.d.Body(), emptyEnv, x.d.Name, x.d.Name, x.d.Module, c, out)
			return
		}
	case *nCall:
		if x.d.Level() >= LAction {
			vals, ok := constArgs(x.args, env, c)
			if ok {
				strs := make([]string, len(vals))
				for i, v := range vals {
					strs[i] = value.String(v)
				}
				before := len(*out)
				s.splitActions(x.d.Body(), &Env{vals: vals}, x.d.Name+"("+strings.Join(strs, ", ")+")", x.d.Name, x.d.Module, c, out)
				names := make([]string, len(x.d.Params))
				for i, p := range x.d.Params {
					names[i] = p.Name
				}
				for _, a := range (*out)[before:] {
					if a.Args == nil {
						a.Args, a.Params = vals, names
					}
				}
				return
			}
		}
	case *nQuant:
		if x.exists && boundsConst(x.bounds) {
			ok := true
			var subs []*Action
			func() {
				defer func() {
					if r := recover(); r != nil {
						if _, isErr := r.(*value.Error); !isErr {
							panic(r)
						}
						ok = false
					}
				}()
				forBindings(x.bounds, env, c, func(e *Env) bool {
					s.splitActions(x.body, e, name, op, mod, c, &subs)
					return true
				})
			}()
			if ok {
				*out = append(*out, subs...)
				return
			}
		}
	}
	*out = append(*out, &Action{Name: name, Op: op, Span: n.span(), Mod: mod, node: n, env: env})
}

func boundsConst(bs []cBound) bool {
	for _, b := range bs {
		if b.set == nil || b.set.level() != LConst {
			return false
		}
	}
	return true
}

func constArgs(args []Node, env *Env, c *Ctx) (vals []value.Value, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, isErr := r.(*value.Error); !isErr {
				panic(r)
			}
			ok = false
		}
	}()
	vals = make([]value.Value, len(args))
	for i, a := range args {
		if a.level() != LConst {
			if _, isLocal := a.(*nLocal); !isLocal {
				return nil, false
			}
		}
		v := eval(a, env, c)
		if t, isThunk := v.(*thunk); isThunk {
			v = t.force(c)
		}
		vals[i] = v
	}
	return vals, true
}

// Successors enumerates the successors of cur under action a; fn returns false to stop.
func (s *Spec) Successors(w *Worker, a *Action, cur []value.Value, fn func(next []value.Value) bool) {
	var g *gen
	if w != nil && w.gen != nil {
		g = w.gen
		g.reset()
	} else {
		g = &gen{c: &Ctx{Next: make([]value.Value, len(s.Vars))}}
		if w != nil {
			w.gen = g
		}
	}
	c := g.c
	*c = Ctx{Cur: cur, Next: c.Next, S: s, W: w}
	for i := range c.Next {
		c.Next[i] = nil
	}
	g.target = c.Next
	g.succFn = fn
	g.noCopy = w != nil && w.NoCopy
	g.leaf = nil
	g.run(a.node, a.env, nil)
}

func (g *gen) successor() {
	next := g.c.Next
	for i, v := range next {
		if v == nil {
			panic(&Incomplete{Var: g.c.S.Vars[i]})
		}
	}
	st := next
	if !g.noCopy {
		st = append([]value.Value(nil), next...)
	}
	if !g.succFn(st) {
		g.stop = true
	}
}

// Incomplete reports a successor state that the action left partly unspecified.
type Incomplete struct{ Var string }

func (e *Incomplete) Error() string {
	return "Successor state is not completely specified by the next-state action. The following variable is not defined: " + e.Var + "."
}

// enabled reports whether action n has a successor from the current state.
func enabled(n Node, env *Env, c *Ctx) bool {
	c2 := &Ctx{Cur: c.Cur, Next: make([]value.Value, len(c.Cur)), S: c.S, W: c.W}
	g := &gen{c: c2, target: c2.Next}
	found := false
	g.leaf = func() {
		found = true
		g.stop = true
	}
	g.run(n, env, nil)
	return found
}

// subChanged reports v' # v for a subscript, treating unassigned primed variables as changed.
func subChanged(sub Node, env *Env, c *Ctx) (changed bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(*value.Error); !ok {
				panic(r)
			}
			changed = true
		}
	}()
	return !value.Equal(eval(sub, env, c), eval(sub, env, c.primed()))
}

// sortDedupe sorts a few values in set order and removes duplicates, in place.
func sortDedupe(es []value.Value) []value.Value {
	for i := 1; i < len(es); i++ {
		for j := i; j > 0 && value.Compare(es[j-1], es[j]) > 0; j-- {
			es[j-1], es[j] = es[j], es[j-1]
		}
	}
	out := es[:0]
	for i, e := range es {
		if i == 0 || value.Compare(out[len(out)-1], e) != 0 {
			out = append(out, e)
		}
	}
	return out
}
