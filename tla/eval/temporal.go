package eval

import (
	"sync/atomic"

	"github.com/taigrr/goat/tla/ast"
	"github.com/taigrr/goat/tla/value"
)

// LTL is a temporal formula in negation normal form over state and action atoms.
type LTL struct {
	Op   string // "true", "false", "atom", "and", "or", "box", "dia"
	Kids []*LTL
	// Atom: a state- or action-level expression, negated if Neg.
	Atom   Node
	Env    *Env
	Neg    bool
	Action bool // the atom is action-level (evaluated on a step)
	ID     int
}

var ltlTrue = &LTL{Op: "true", ID: -1}
var ltlFalse = &LTL{Op: "false", ID: -2}

// TemporalError is a temporal formula TLC cannot check.
type TemporalError struct{ Msg string }

func (e *TemporalError) Error() string { return e.Msg }

func tfail(f string) { panic(&TemporalError{Msg: f}) }

type ltlBuilder struct {
	s *Spec
}

var ltlIDs atomic.Int64

func (b *ltlBuilder) mk(l *LTL) *LTL {
	l.ID = int(ltlIDs.Add(1))
	return l
}

func (b *ltlBuilder) atom(n Node, env *Env, neg bool) *LTL {
	return b.mk(&LTL{Op: "atom", Atom: n, Env: env, Neg: neg, Action: n.level() >= LAction})
}

func (b *ltlBuilder) and(neg bool, kids ...*LTL) *LTL {
	op := "and"
	if neg {
		op = "or"
	}
	return b.mk(&LTL{Op: op, Kids: kids})
}

// Temporal converts a temporal formula to NNF (negated if neg).
func (s *Spec) ToLTL(n Node, neg bool) *LTL {
	b := &ltlBuilder{s: s}
	return b.conv(n, emptyEnv, neg)
}

func (b *ltlBuilder) conv(n Node, env *Env, neg bool) *LTL {
	if n.level() < LTemporal {
		if _, isFair := n.(*nFair); !isFair {
			return b.atom(n, env, neg)
		}
	}
	switch x := n.(type) {
	case *nDef:
		if x.d.builtin == nil {
			return b.conv(x.d.Body(), emptyEnv, neg)
		}
	case *nCall:
		vals := make([]value.Value, len(x.args))
		for i, a := range x.args {
			vals[i] = argValue(a, env, &Ctx{S: b.s})
		}
		return b.conv(x.d.Body(), &Env{vals: vals}, neg)
	case *nLetRef:
		return b.conv(x.def.body, env.frame(x.up), neg)
	case *nLet:
		return b.conv(x.body, letFrame(x, env), neg)
	case *nLabel:
		return b.conv(x.x, env, neg)
	case *nAnd:
		kids := make([]*LTL, len(x.items))
		for i, it := range x.items {
			kids[i] = b.conv(it, env, neg)
		}
		return b.and(neg, kids...)
	case *nOr:
		kids := make([]*LTL, len(x.items))
		for i, it := range x.items {
			kids[i] = b.conv(it, env, neg)
		}
		return b.and(!neg, kids...)
	case *nNot:
		return b.conv(x.x, env, !neg)
	case *nImplies:
		return b.and(!neg, b.conv(x.a, env, !neg), b.conv(x.b, env, neg))
	case *nEquiv:
		// (a => b) /\ (b => a)
		ab := b.and(true, b.conv(x.a, env, true), b.conv(x.b, env, false))
		ba := b.and(true, b.conv(x.b, env, true), b.conv(x.a, env, false))
		if !neg {
			return b.and(false, ab, ba)
		}
		// ~((a=>b) /\ (b=>a))
		nab := b.and(false, b.conv(x.a, env, false), b.conv(x.b, env, true))
		nba := b.and(false, b.conv(x.b, env, false), b.conv(x.a, env, true))
		return b.and(true, nab, nba)
	case *nQuant:
		if !boundsConst(x.bounds) {
			tfail("TLC cannot handle a quantifier with a non-constant bound in a temporal formula.")
		}
		var kids []*LTL
		forBindings(x.bounds, env, &Ctx{S: b.s}, func(e *Env) bool {
			kids = append(kids, b.conv(x.body, e, neg))
			return true
		})
		if len(kids) == 0 {
			if x.exists != neg {
				return ltlFalse
			}
			return ltlTrue
		}
		// \E is a disjunction, \A a conjunction; negation swaps them
		return b.and(x.exists != neg, kids...)
	case *nTemporal:
		switch x.op {
		case "[]":
			op := "box"
			if neg {
				op = "dia"
			}
			return b.mk(&LTL{Op: op, Kids: []*LTL{b.conv(x.args[0], env, neg)}})
		case "<>":
			op := "dia"
			if neg {
				op = "box"
			}
			return b.mk(&LTL{Op: op, Kids: []*LTL{b.conv(x.args[0], env, neg)}})
		case "~>":
			// p ~> q == [](p => <>q)
			p, q := x.args[0], x.args[1]
			if !neg {
				return b.mk(&LTL{Op: "box", Kids: []*LTL{b.and(true, b.conv(p, env, true), b.mk(&LTL{Op: "dia", Kids: []*LTL{b.conv(q, env, false)}}))}})
			}
			return b.mk(&LTL{Op: "dia", Kids: []*LTL{b.and(false, b.conv(p, env, false), b.mk(&LTL{Op: "box", Kids: []*LTL{b.conv(q, env, true)}}))}})
		}
	case *nFair:
		// WF_v(A) == []<>~ENABLED <<A>>_v \/ []<><<A>>_v
		// SF_v(A) == <>[]~ENABLED <<A>>_v \/ []<><<A>>_v
		sub := &nActionSub{box: false, action: x.action, sub: x.sub}
		sub.sp, sub.lvl = x.sp, LAction
		en := &nEnabled{x: sub}
		en.sp, en.lvl = x.sp, LState
		var first, second *LTL
		if !x.strong {
			first = b.mk(&LTL{Op: "box", Kids: []*LTL{b.mk(&LTL{Op: "dia", Kids: []*LTL{b.atom(en, env, true)}})}})
		} else {
			first = b.mk(&LTL{Op: "dia", Kids: []*LTL{b.mk(&LTL{Op: "box", Kids: []*LTL{b.atom(en, env, true)}})}})
		}
		second = b.mk(&LTL{Op: "box", Kids: []*LTL{b.mk(&LTL{Op: "dia", Kids: []*LTL{b.atom(sub, env, false)}})}})
		f := b.and(true, first, second)
		if neg {
			return b.negate(f)
		}
		return f
	case *nActionSub:
		if x.box {
			// [A]_v as a temporal formula of a property: [][A]_v appears as box(atom)
			return b.atom(x, env, neg)
		}
	}
	if n.level() <= LAction {
		return b.atom(n, env, neg)
	}
	tfail("TLC cannot handle the temporal formula at " + nodeLoc(n))
	return nil
}

func spanText(sp ast.Span) string { return sp.Start.String() }

// negate negates an NNF formula.
func (b *ltlBuilder) negate(f *LTL) *LTL {
	switch f.Op {
	case "true":
		return ltlFalse
	case "false":
		return ltlTrue
	case "atom":
		return b.mk(&LTL{Op: "atom", Atom: f.Atom, Env: f.Env, Neg: !f.Neg, Action: f.Action})
	case "and", "or":
		kids := make([]*LTL, len(f.Kids))
		for i, k := range f.Kids {
			kids[i] = b.negate(k)
		}
		op := "or"
		if f.Op == "or" {
			op = "and"
		}
		return b.mk(&LTL{Op: op, Kids: kids})
	case "box":
		return b.mk(&LTL{Op: "dia", Kids: []*LTL{b.negate(f.Kids[0])}})
	case "dia":
		return b.mk(&LTL{Op: "box", Kids: []*LTL{b.negate(f.Kids[0])}})
	}
	return f
}

// And builds a conjunction (for combining fairness with a negated property).
func (s *Spec) LTLAnd(kids ...*LTL) *LTL {
	return (&ltlBuilder{s: s}).mk(&LTL{Op: "and", Kids: kids})
}

// Fairness formulas of the specification, converted.
func (s *Spec) FairnessLTL() []*LTL {
	var out []*LTL
	for _, f := range s.Fairness {
		out = append(out, s.ToLTL(f, false))
	}
	return out
}

// EvalAtom evaluates an atom on a state (and its successor for action atoms).
func (s *Spec) EvalAtom(a *LTL, w *Worker, st, next []value.Value) bool {
	c := &Ctx{Cur: st, Next: next, S: s, W: w}
	v := eval(a.Atom, a.Env, c)
	b, ok := v.(value.Bool)
	if !ok {
		value.Fail("A temporal formula's predicate is not a boolean: %s", value.String(v))
	}
	return bool(b) != a.Neg
}

// TemporalBranches is the number of branches TLC splits the negated temporal properties
// into: the disjuncts of their disjunctive normal form over temporal subformulas.
// It fails with a *TemporalError when TLC cannot handle a property.
func (s *Spec) TemporalBranches() (n int, err error) {
	defer func() {
		if r := recover(); r != nil {
			te, ok := r.(*TemporalError)
			if !ok {
				panic(r)
			}
			err = te
		}
	}()
	for _, p := range s.Temporal {
		n += ltlBranches(s.ToLTL(p.Node, true))
	}
	return n, nil
}

func ltlBranches(f *LTL) int {
	switch f.Op {
	case "and":
		n := 1
		for _, k := range f.Kids {
			n *= ltlBranches(k)
		}
		return n
	case "or":
		// a disjunction of state formulas and []<> formulas is one fairness-shaped condition
		temporal := false
		for _, k := range f.Kids {
			infOften := k.Op == "box" && len(k.Kids) == 1 && k.Kids[0].Op == "dia"
			if k.Op != "atom" && k.Op != "true" && k.Op != "false" && !infOften {
				temporal = true
			}
		}
		if !temporal {
			return 1
		}
		n := 0
		for _, k := range f.Kids {
			n += ltlBranches(k)
		}
		return n
	}
	return 1
}
