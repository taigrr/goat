package eval

import (
	"strings"

	"github.com/taigrr/everystate-go/tla/value"
)

// overrides are native implementations of community-module operators (TLC overrides them with
// Java methods); they replace the TLA+ definitions of the embedded modules.
var overrides = map[string]map[string]builtin{}

func override(mod, name string, b builtin) {
	if overrides[mod] == nil {
		overrides[mod] = map[string]builtin{}
	}
	overrides[mod][name] = b
}

func fn1(f func(c *Ctx, a value.Value) value.Value) builtin {
	return builtin{arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value { return f(c, eval(args[0], env, c)) }}
}

func fn2(f func(c *Ctx, a, b value.Value) value.Value) builtin {
	return builtin{arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		return f(c, eval(args[0], env, c), eval(args[1], env, c))
	}}
}

func init() {
	override("Combinatorics", "choose", fn2(func(_ *Ctx, a, b value.Value) value.Value {
		n, k := argInt(a, 0, "choose"), argInt(b, 1, "choose")
		if k < 0 || k > n {
			return value.Int(0)
		}
		if k > n-k {
			k = n - k
		}
		r := int64(1)
		for i := int64(1); i <= k; i++ {
			r = r * (n - k + i) / i
		}
		return value.Int(r)
	}))
}

func opArg(c *Ctx, env *Env, n Node, i int, op string) *value.OpVal {
	return argOp(eval(n, env, c), i, op)
}

func argFcn(v value.Value, i int, op string) value.Value {
	v = value.Strict(v)
	if !value.IsFcn(v) {
		value.Fail("The %s argument of %s should be a function, but instead it is:\n%s", ordinals[i], op, value.String(v))
	}
	return v
}

// firstElement is CHOOSE x \in s : TRUE.
func firstElement(s value.Value) value.Value {
	es := value.Enumerate(s).Elems
	return es[0]
}

// mapThenFold implements MapThenFoldSet: op(f(x1), op(f(x2), ... op(f(xn), base))) where
// x1 = choose(S), x2 = choose(S \ {x1}), ...
func mapThenFold(c *Ctx, op *value.OpVal, base value.Value, f func(value.Value) value.Value, choose func(value.Value) value.Value, s value.Value) value.Value {
	var xs []value.Value
	cur := value.Enumerate(s)
	for len(cur.Elems) > 0 {
		x := choose(cur)
		xs = append(xs, x)
		cur = value.DiffSorted(cur, &value.Set{Elems: []value.Value{x}})
	}
	acc := base
	for i := len(xs) - 1; i >= 0; i-- {
		acc = op.Call(c, []value.Value{f(xs[i]), acc})
	}
	return acc
}

func init() {
	override("Folds", "MapThenFoldSet", builtin{arity: 5, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "MapThenFoldSet")
		base := eval(args[1], env, c)
		f := opArg(c, env, args[2], 2, "MapThenFoldSet")
		choose := opArg(c, env, args[3], 3, "MapThenFoldSet")
		s := eval(args[4], env, c)
		if !value.IsSet(s) {
			value.Fail("Attempted to check if the non-enumerable value\n%s\nis element of\nSUBSET %s", value.String(s), value.String(s))
		}
		return mapThenFold(c, op, base, func(x value.Value) value.Value { return f.Call(c, []value.Value{x}) },
			func(s value.Value) value.Value { return choose.Call(c, []value.Value{s}) }, s)
	}})
	foldFunctionOnSet := func(c *Ctx, name string, op *value.OpVal, base, fun, idx value.Value, funArg, setArg int) value.Value {
		fun = argFcn(fun, funArg, name)
		idx = argSet(idx, setArg, name)
		acc := base
		for _, i := range value.Enumerate(idx).Elems {
			acc = op.Call(c, []value.Value{applyFcn(fun, i), acc})
		}
		return acc
	}
	override("Functions", "FoldFunction", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "FoldFunction")
		base := eval(args[1], env, c)
		fun := argFcn(eval(args[2], env, c), 2, "FoldFunction")
		keys, _ := value.FcnParts(fun)
		return foldFunctionOnSet(c, "FoldFunction", op, base, fun, value.NewSet(append([]value.Value(nil), keys...)), 2, 3)
	}})
	override("Functions", "FoldFunctionOnSet", builtin{arity: 4, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "FoldFunctionOnSet")
		return foldFunctionOnSet(c, "FoldFunctionOnSet", op, eval(args[1], env, c), eval(args[2], env, c), eval(args[3], env, c), 2, 3)
	}})
	override("Functions", "IsInjective", fn1(func(_ *Ctx, f value.Value) value.Value {
		f = value.Strict(f)
		if rs, ok := f.(*value.RecordSet); ok {
			f = &value.Record{Names: rs.Names, Vals: rs.Sets}
		}
		if !value.IsFcn(f) {
			value.Fail("The argument of IsInjective should be a function, but instead it is:\n%s", value.String(f))
		}
		_, vals := value.FcnParts(f)
		for i := range vals {
			for j := i + 1; j < len(vals); j++ {
				if value.Equal(vals[i], vals[j]) {
					return value.Bool(false)
				}
			}
		}
		return value.Bool(true)
	}))
	override("BagsExt", "FoldBag", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "FoldBag")
		base := eval(args[1], env, c)
		b := value.Strict(eval(args[2], env, c))
		if !value.IsFcn(b) {
			value.Fail("The third argument of FoldBag should be a bag, but instead it is:\n%s", value.String(b))
		}
		keys, counts := value.FcnParts(b)
		for i, n := range counts {
			if k, ok := n.(value.Int); !ok || k < 0 {
				value.Fail("Applying FoldBag to the following value,\nwhich is not an element of Nat:\n%s (in: %s:>%s)", value.String(n), value.String(keys[i]), value.String(n))
			}
		}
		acc := base
		for i := range keys {
			for k := int64(0); k < int64(counts[i].(value.Int)); k++ {
				acc = op.Call(c, []value.Value{acc, keys[i]})
			}
		}
		return acc
	}})
	override("SequencesExt", "FoldLeft", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "FoldLeft")
		acc := eval(args[1], env, c)
		seq := argSeq(eval(args[2], env, c), 2, "FoldLeft")
		for _, e := range seq {
			acc = op.Call(c, []value.Value{acc, e})
		}
		return acc
	}})
	override("SequencesExt", "FoldRight", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "FoldRight")
		seq := argSeq(eval(args[1], env, c), 1, "FoldRight")
		acc := eval(args[2], env, c)
		for i := len(seq) - 1; i >= 0; i-- {
			acc = op.Call(c, []value.Value{seq[i], acc})
		}
		return acc
	}})
}

func init() {
	override("SequencesExt", "ReplaceAllSubSeqs", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		r, sv, t := eval(args[0], env, c), eval(args[1], env, c), eval(args[2], env, c)
		rs, ok1 := r.(value.Str)
		ss, ok2 := sv.(value.Str)
		ts, ok3 := t.(value.Str)
		if ok1 && ok2 && ok3 {
			return value.Intern(replaceAll(ts.Text(), ss.Text(), rs.Text()))
		}
		rq, sq, tq := argSeq(r, 0, "ReplaceAllSubSeqs"), argSeq(sv, 1, "ReplaceAllSubSeqs"), argSeq(t, 2, "ReplaceAllSubSeqs")
		return &value.Tuple{Elems: replaceAllSeq(tq, sq, rq)}
	}})
}

func replaceAll(t, s, r string) string {
	if s == "" {
		if t == "" {
			return r
		}
		var sb strings.Builder
		for _, ch := range t {
			sb.WriteString(r)
			sb.WriteRune(ch)
		}
		return sb.String()
	}
	return strings.ReplaceAll(t, s, r)
}

func replaceAllSeq(t, s, r []value.Value) []value.Value {
	if len(s) == 0 {
		if len(t) == 0 {
			return r
		}
		var out []value.Value
		for _, e := range t {
			out = append(append(out, r...), e)
		}
		return out
	}
	var out []value.Value
	for i := 0; i < len(t); {
		if i+len(s) <= len(t) && seqEqual(t[i:i+len(s)], s) {
			out = append(out, r...)
			i += len(s)
			continue
		}
		out = append(out, t[i])
		i++
	}
	return out
}

func seqEqual(a, b []value.Value) bool {
	for i := range a {
		if !value.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}
