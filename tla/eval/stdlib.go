package eval

import (
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/taigrr/everystate-go/tla/value"
)

type builtinFn func(c *Ctx, env *Env, args []Node) value.Value

type builtin struct {
	fn    builtinFn
	arity int
	level int
}

// Standard modules, with the operators each one exports.
var stdModules = map[string]map[string]builtin{}

// StdModuleExports returns the exported symbol names of a standard module (for TLC's
// symbol-table sizing) and whether the module exists.
func StdModuleExports(name string) ([]string, bool) {
	m, ok := stdModules[name]
	if !ok {
		return nil, false
	}
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, true
}

func vals(c *Ctx, env *Env, args []Node) []value.Value {
	out := make([]value.Value, len(args))
	for i, a := range args {
		out[i] = eval(a, env, c)
	}
	return out
}

var ordinals = []string{"first", "second", "third", "fourth", "fifth"}

func argInt(v value.Value, i int, op string) int64 {
	n, ok := v.(value.Int)
	if !ok {
		value.Fail("The %s argument of %s should be an integer, but instead it is:\n%s", ordinals[i], op, value.String(v))
	}
	return int64(n)
}

func argSet(v value.Value, i int, op string) value.Value {
	if !value.IsSet(v) {
		value.Fail("The %s argument of %s should be a set, but instead it is:\n%s", ordinals[i], op, value.String(v))
	}
	return v
}

func argSeq(v value.Value, i int, op string) []value.Value {
	switch t := v.(type) {
	case *value.Tuple:
		return t.Elems
	case *value.LazyFunc:
		return argSeq(t.Force(), i, op)
	}
	value.Fail("The %s argument of %s should be a sequence, but instead it is:\n%s", ordinals[i], op, value.String(v))
	return nil
}

func argOp(v value.Value, i int, op string) *value.OpVal {
	o, ok := v.(*value.OpVal)
	if !ok {
		value.Fail("The %s argument of %s should be an operator, but instead it is:\n%s", ordinals[i], op, value.String(v))
	}
	return o
}

func intOp2(op string, f func(a, b int64) int64) builtin {
	return builtin{arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		a := argInt(eval(args[0], env, c), 0, op)
		b := argInt(eval(args[1], env, c), 1, op)
		return value.Int(f(a, b))
	}}
}

func intCmp(op string, f func(a, b int64) bool) builtin {
	return builtin{arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		a := argInt(eval(args[0], env, c), 0, op)
		b := argInt(eval(args[1], env, c), 1, op)
		return value.Bool(f(a, b))
	}}
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func init() {
	naturals := map[string]builtin{
		"Nat": {arity: 0, fn: func(*Ctx, *Env, []Node) value.Value { return value.Nat }},
		"+":   intOp2("+", func(a, b int64) int64 { return a + b }),
		"-":   intOp2("-", func(a, b int64) int64 { return a - b }),
		"*":   intOp2("*", func(a, b int64) int64 { return a * b }),
		"^": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			a := argInt(eval(args[0], env, c), 0, "^")
			b := argInt(eval(args[1], env, c), 1, "^")
			if b < 0 {
				value.Fail("The second argument of ^ should be a natural number, but instead it is:\n%d", b)
			}
			r := int64(1)
			for i := int64(0); i < b; i++ {
				r *= a
			}
			return value.Int(r)
		}},
		"<":  intCmp("<", func(a, b int64) bool { return a < b }),
		">":  intCmp(">", func(a, b int64) bool { return a > b }),
		"<=": intCmp("\\leq", func(a, b int64) bool { return a <= b }),
		">=": intCmp("\\geq", func(a, b int64) bool { return a >= b }),
		"%": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			a := argInt(eval(args[0], env, c), 0, "%")
			b := argInt(eval(args[1], env, c), 1, "%")
			if b <= 0 {
				value.Fail("The second argument of %% should be a positive number, but instead it is:\n%d", b)
			}
			r := a % b
			if r < 0 {
				r += b
			}
			return value.Int(r)
		}},
		`\div`: {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			a := argInt(eval(args[0], env, c), 0, `\div`)
			b := argInt(eval(args[1], env, c), 1, `\div`)
			if b == 0 {
				value.Fail("The second argument of \\div is 0.")
			}
			return value.Int(floorDiv(a, b))
		}},
		"..": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			a := argInt(eval(args[0], env, c), 0, "..")
			b := argInt(eval(args[1], env, c), 1, "..")
			return &value.Interval{Lo: a, Hi: b}
		}},
	}
	stdModules["Naturals"] = naturals
	integers := map[string]builtin{
		"Int": {arity: 0, fn: func(*Ctx, *Env, []Node) value.Value { return value.IntSet }},
		"-.": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			return value.Int(-argInt(eval(args[0], env, c), 0, "-"))
		}},
	}
	for k, v := range naturals {
		integers[k] = v
	}
	stdModules["Integers"] = integers
	reals := map[string]builtin{
		"Real":     {arity: 0, fn: func(*Ctx, *Env, []Node) value.Value { return value.Real }},
		"/":        {arity: 2, fn: func(*Ctx, *Env, []Node) value.Value { value.Fail("TLC does not support real numbers."); return nil }},
		"Infinity": {arity: 0, fn: func(*Ctx, *Env, []Node) value.Value { value.Fail("TLC does not support Infinity."); return nil }},
	}
	for k, v := range integers {
		reals[k] = v
	}
	stdModules["Reals"] = reals

	stdModules["FiniteSets"] = map[string]builtin{
		"IsFiniteSet": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := argSet(eval(args[0], env, c), 0, "IsFiniteSet")
			switch s.(type) {
			case *value.NamedSet, *value.SeqSet:
				return value.Bool(false)
			}
			return value.Bool(true)
		}},
		"Cardinality": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := argSet(eval(args[0], env, c), 0, "Cardinality")
			return value.Int(value.Cardinality(s))
		}},
	}

	stdModules["Sequences"] = map[string]builtin{
		"Seq": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			return &value.SeqSet{Base: argSet(eval(args[0], env, c), 0, "Seq")}
		}},
		"Len": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			v := eval(args[0], env, c)
			if s, ok := v.(value.Str); ok {
				return value.Int(len([]rune(s.Text())))
			}
			return value.Int(len(argSeq(v, 0, "Len")))
		}},
		`\o`: {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := eval(args[0], env, c), eval(args[1], env, c)
			if sa, ok := a.(value.Str); ok {
				if sb, ok := b.(value.Str); ok {
					return value.Intern(sa.Text() + sb.Text())
				}
			}
			x, y := argSeq(a, 0, `\o`), argSeq(b, 1, `\o`)
			out := make([]value.Value, 0, len(x)+len(y))
			out = append(append(out, x...), y...)
			return &value.Tuple{Elems: out}
		}},
		"Append": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := argSeq(eval(args[0], env, c), 0, "Append")
			e := eval(args[1], env, c)
			out := make([]value.Value, len(s), len(s)+1)
			copy(out, s)
			return &value.Tuple{Elems: append(out, e)}
		}},
		"Head": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := argSeq(eval(args[0], env, c), 0, "Head")
			if len(s) == 0 {
				value.Fail("Attempted to apply Head to the empty sequence.")
			}
			return s[0]
		}},
		"Tail": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := argSeq(eval(args[0], env, c), 0, "Tail")
			if len(s) == 0 {
				value.Fail("Attempted to apply Tail to the empty sequence.")
			}
			return &value.Tuple{Elems: s[1:]}
		}},
		"SubSeq": {arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			v := eval(args[0], env, c)
			m := argInt(eval(args[1], env, c), 1, "SubSeq")
			n := argInt(eval(args[2], env, c), 2, "SubSeq")
			if str, ok := v.(value.Str); ok {
				r := []rune(str.Text())
				if m > n {
					return value.Intern("")
				}
				return value.Intern(string(r[m-1 : n]))
			}
			s := argSeq(v, 0, "SubSeq")
			if m > n {
				return &value.Tuple{}
			}
			if m < 1 || n > int64(len(s)) {
				value.Fail("The second argument of SubSeq must be in the domain of its first argument:\n%s\n, but instead it is\n%d", value.String(v), m)
			}
			return &value.Tuple{Elems: append([]value.Value(nil), s[m-1:n]...)}
		}},
		"SelectSeq": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := argSeq(eval(args[0], env, c), 0, "SelectSeq")
			op := argOp(eval(args[1], env, c), 1, "SelectSeq")
			var out []value.Value
			for _, e := range s {
				if boolOf(op.Call(c, []value.Value{e}), "The result of the test in SelectSeq", nil) {
					out = append(out, e)
				}
			}
			return &value.Tuple{Elems: out}
		}},
	}

	stdModules["TLC"] = map[string]builtin{
		"Print": {arity: 2, level: LConst, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			out := eval(args[0], env, c)
			v := eval(args[1], env, c)
			c.S.print(value.String(out) + "  " + value.String(v))
			return v
		}},
		"PrintT": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			c.S.print(value.String(eval(args[0], env, c)))
			return value.Bool(true)
		}},
		"Assert": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			v := eval(args[0], env, c)
			b, ok := v.(value.Bool)
			if !ok {
				value.Fail("The first argument of Assert should be a boolean, but instead it is:\n%s", value.String(v))
			}
			if !b {
				out := eval(args[1], env, c)
				panic(&AssertError{Msg: "The first argument of Assert evaluated to FALSE; the second argument was:\n" + value.String(out)})
			}
			return value.Bool(true)
		}},
		"JavaTime": {arity: 0, level: LState, fn: func(*Ctx, *Env, []Node) value.Value {
			return value.Int(time.Now().Unix())
		}},
		"TLCGet": {arity: 1, level: LState, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			return c.S.tlcGet(c, eval(args[0], env, c))
		}},
		"TLCSet": {arity: 2, level: LState, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			c.S.tlcSet(c, eval(args[0], env, c), eval(args[1], env, c))
			return value.Bool(true)
		}},
		":>": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			return value.MakeFunc([]value.Value{eval(args[0], env, c)}, []value.Value{eval(args[1], env, c)})
		}},
		"@@": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			f, g := eval(args[0], env, c), eval(args[1], env, c)
			fk, fv := value.FcnParts(f)
			gk, gv := value.FcnParts(g)
			keys := append([]value.Value(nil), fk...)
			vs := append([]value.Value(nil), fv...)
			for i, k := range gk {
				found := false
				for _, k2 := range fk {
					if value.Equal(k, k2) {
						found = true
						break
					}
				}
				if !found {
					keys = append(keys, k)
					vs = append(vs, gv[i])
				}
			}
			return value.MakeFuncUnsorted(keys, vs)
		}},
		"Permutations": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := value.Enumerate(argSet(eval(args[0], env, c), 0, "Permutations")).Elems
			var out []value.Value
			perm := make([]value.Value, len(s))
			used := make([]bool, len(s))
			var rec func(i int)
			rec = func(i int) {
				if i == len(s) {
					out = append(out, value.MakeFunc(s, append([]value.Value(nil), perm...)))
					return
				}
				for j := range s {
					if !used[j] {
						used[j] = true
						perm[i] = s[j]
						rec(i + 1)
						used[j] = false
					}
				}
			}
			rec(0)
			return value.NewSet(out)
		}},
		"SortSeq": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := append([]value.Value(nil), argSeq(eval(args[0], env, c), 0, "SortSeq")...)
			op := argOp(eval(args[1], env, c), 1, "SortSeq")
			sort.SliceStable(s, func(i, j int) bool {
				return boolOf(op.Call(c, []value.Value{s[i], s[j]}), "SortSeq comparator", nil)
			})
			return &value.Tuple{Elems: s}
		}},
		"RandomElement": {arity: 1, level: LState, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			s := value.Enumerate(argSet(eval(args[0], env, c), 0, "RandomElement")).Elems
			if len(s) == 0 {
				value.Fail("Attempted to apply RandomElement to the empty set.")
			}
			return s[c.S.rand(len(s))]
		}},
		"Any": {arity: 0, fn: func(*Ctx, *Env, []Node) value.Value { return anySet }},
		"ToString": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			return value.Intern(value.String(eval(args[0], env, c)))
		}},
		"TLCEval": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			return eval(args[0], env, c)
		}},
	}
	stdModules["Bags"] = bagsModule()
}

var anySet = &value.LazySet{Member: func(value.Value) bool { return true }, Print: func() string { return "Any" }}

// AssertError is a failed Assert.
type AssertError struct{ Msg string }

func (e *AssertError) Error() string { return e.Msg }

// --- core operators (always available) ---

var coreOps map[string]builtinFn

func init() { coreOps = coreOpTable() }

func coreOpTable() map[string]builtinFn {
	return map[string]builtinFn{
		`\cup`: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := argSet(eval(args[0], env, c), 0, `\cup`), argSet(eval(args[1], env, c), 1, `\cup`)
			return union(a, b)
		},
		`\cap`: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := argSet(eval(args[0], env, c), 0, `\cap`), argSet(eval(args[1], env, c), 1, `\cap`)
			var out []value.Value
			if !isEnumerable(a) && isEnumerable(b) {
				a, b = b, a
			}
			for _, e := range value.Enumerate(a).Elems {
				if value.Member(e, b) {
					out = append(out, e)
				}
			}
			return &value.Set{Elems: out}
		},
		`\`: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := argSet(eval(args[0], env, c), 0, `\`), argSet(eval(args[1], env, c), 1, `\`)
			if sa, ok := a.(*value.Set); ok {
				if sb, ok := b.(*value.Set); ok && homogeneous(sa) && homogeneous(sb) &&
					(len(sa.Elems) == 0 || len(sb.Elems) == 0 || value.KindClass(sa.Elems[0]) == value.KindClass(sb.Elems[0])) {
					return value.DiffSorted(sa, sb)
				}
			}
			var out []value.Value
			for _, e := range value.Enumerate(a).Elems {
				if !value.Member(e, b) {
					out = append(out, e)
				}
			}
			return &value.Set{Elems: out}
		},
		`\subseteq`: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := argSet(eval(args[0], env, c), 0, `\subseteq`), argSet(eval(args[1], env, c), 1, `\subseteq`)
			return value.Bool(subseteq(a, b))
		},
		`\supseteq`: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := argSet(eval(args[0], env, c), 0, `\supseteq`), argSet(eval(args[1], env, c), 1, `\supseteq`)
			return value.Bool(subseteq(b, a))
		},
		`\subset`: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := argSet(eval(args[0], env, c), 0, `\subset`), argSet(eval(args[1], env, c), 1, `\subset`)
			return value.Bool(subseteq(a, b) && !value.Equal(a, b))
		},
		`\supset`: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := argSet(eval(args[0], env, c), 0, `\supset`), argSet(eval(args[1], env, c), 1, `\supset`)
			return value.Bool(subseteq(b, a) && !value.Equal(a, b))
		},
		"SUBSET": func(c *Ctx, env *Env, args []Node) value.Value {
			return &value.Subset{Base: argSet(eval(args[0], env, c), 0, "SUBSET")}
		},
		"UNION": func(c *Ctx, env *Env, args []Node) value.Value {
			s := argSet(eval(args[0], env, c), 0, "UNION")
			var all []value.Value
			members := value.Enumerate(s).Elems
			for _, e := range members {
				if !isEnumerable(argSet(e, 0, "UNION")) || isBig(e) {
					return &value.UnionSet{Sets: members}
				}
			}
			for _, e := range members {
				all = append(all, value.Enumerate(e).Elems...)
			}
			return value.NewSet(all)
		},
		"DOMAIN": func(c *Ctx, env *Env, args []Node) value.Value {
			f := eval(args[0], env, c)
			switch x := f.(type) {
			case *value.Tuple:
				return &value.Interval{Lo: 1, Hi: int64(len(x.Elems))}
			case *value.LazyFunc:
				return x.Dom
			}
			if !value.IsFcn(f) {
				value.Fail("Attempted to apply DOMAIN to a non-function: %s", value.String(f))
			}
			keys, _ := value.FcnParts(f)
			return &value.Set{Elems: keys}
		},
		`\X`: func(c *Ctx, env *Env, args []Node) value.Value {
			sets := make([]value.Value, len(args))
			for i, a := range args {
				sets[i] = argSet(eval(a, env, c), i, `\X`)
			}
			return &value.Product{Sets: sets}
		},
	}
}

func coreBinary(op string) builtinFn {
	return func(c *Ctx, env *Env, args []Node) value.Value {
		a, b := eval(args[0], env, c), eval(args[1], env, c)
		switch op {
		case "=":
			return value.Bool(value.Equal(a, b))
		case "#":
			return value.Bool(!value.Equal(a, b))
		case `\in`:
			return value.Bool(value.Member(a, b))
		case `/\`:
			return value.Bool(boolOf(a, "", nil) && boolOf(b, "", nil))
		case `\/`:
			return value.Bool(boolOf(a, "", nil) || boolOf(b, "", nil))
		}
		return nil
	}
}

func isEnumerable(v value.Value) bool {
	switch x := v.(type) {
	case *value.NamedSet, *value.SeqSet:
		return false
	case *value.FuncSet:
		return isEnumerable(x.Dom) && isEnumerable(x.Rng)
	case *value.Subset:
		return isEnumerable(x.Base)
	case *value.Product:
		for _, e := range x.Sets {
			if !isEnumerable(e) {
				return false
			}
		}
	case *value.RecordSet:
		for _, e := range x.Sets {
			if !isEnumerable(e) {
				return false
			}
		}
	case *value.UnionSet:
		for _, e := range x.Sets {
			if !isEnumerable(e) {
				return false
			}
		}
	}
	return true
}

// isBig reports whether a lazily represented set is too large to enumerate casually.
func isBig(v value.Value) bool {
	switch x := v.(type) {
	case *value.Subset:
		return value.Cardinality(x.Base) > 16
	case *value.UnionSet:
		return true
	}
	return false
}

func union(a, b value.Value) value.Value {
	if !isEnumerable(a) || !isEnumerable(b) || isBig(a) || isBig(b) {
		return &value.UnionSet{Sets: []value.Value{a, b}}
	}
	sa, sb := value.Enumerate(a), value.Enumerate(b)
	if homogeneous(sa) && homogeneous(sb) && (len(sa.Elems) == 0 || len(sb.Elems) == 0 || value.KindClass(sa.Elems[0]) == value.KindClass(sb.Elems[0])) {
		return value.UnionSorted(sa, sb)
	}
	all := make([]value.Value, 0, len(sa.Elems)+len(sb.Elems))
	all = append(append(all, sa.Elems...), sb.Elems...)
	return value.NewSet(all)
}

func subseteq(a, b value.Value) bool {
	if sa, ok := a.(*value.Interval); ok {
		if sb, ok := b.(*value.Interval); ok {
			return sa.Hi < sa.Lo || (sa.Lo >= sb.Lo && sa.Hi <= sb.Hi)
		}
	}
	for _, e := range value.Enumerate(a).Elems {
		if !value.Member(e, b) {
			return false
		}
	}
	return true
}

// --- bags ---

func bagsModule() map[string]builtin {
	stub := func(name string, arity int) builtin {
		return builtin{arity: arity, fn: func(*Ctx, *Env, []Node) value.Value {
			value.Fail("The operator %s of module Bags is not implemented.", name)
			return nil
		}}
	}
	m := map[string]builtin{}
	for _, n := range []struct {
		name  string
		arity int
	}{{"IsABag", 1}, {"BagToSet", 1}, {"SetToBag", 1}, {"BagIn", 2}, {"EmptyBag", 0}, {"(+)", 2}, {"(-)", 2},
		{"BagUnion", 1}, {`\sqsubseteq`, 2}, {"SubBag", 1}, {"BagOfAll", 2}, {"BagCardinality", 1}, {"CopiesIn", 2}} {
		m[n.name] = stub(n.name, n.arity)
	}
	// TLC counts only the exported operators of Bags; keep the set at its size.
	delete(m, "BagIn")
	return m
}

// --- printing and registers ---

type printer struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *Spec) print(line string) {
	p := s.out
	if p == nil {
		p = &printer{w: os.Stdout}
		s.out = p
	}
	p.mu.Lock()
	fmt.Fprintln(p.w, line)
	p.mu.Unlock()
}

// homogeneous reports whether all elements of s have the same kind (so it is totally ordered).
func homogeneous(s *value.Set) bool {
	if len(s.Elems) == 0 {
		return true
	}
	k := value.KindClass(s.Elems[0])
	return k != 0 && value.KindClass(s.Elems[len(s.Elems)-1]) == k
}
