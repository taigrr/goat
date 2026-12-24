package eval

import (
	"strings"

	"github.com/taigrr/goat/tla/value"
)

// More community-module natives, following the behaviour of TLC's Java overrides.

func seqArg(v value.Value, which, op string) []value.Value {
	v = value.Strict(v)
	if t, ok := v.(*value.Tuple); ok {
		return t.Elems
	}
	value.Fail("The %sargument of %s should be a sequence, but instead it is:\n%s", which, op, value.String(v))
	return nil
}

func ord(i int) string { return ordinals[i] + " " }

func natArg(v value.Value, which, op, kind string) int64 {
	n, ok := v.(value.Int)
	if !ok || (kind == "natural number" && n < 0) {
		value.Fail("The %sargument of %s should be a %s, but instead it is:\n%s", which, op, kind, value.String(v))
	}
	return int64(n)
}

func call1(c *Ctx, op *value.OpVal, a value.Value) value.Value { return op.Call(c, []value.Value{a}) }

func truth(v value.Value) bool {
	b, ok := v.(value.Bool)
	if !ok {
		value.Fail("A predicate argument evaluated to a non-boolean: %s", value.String(v))
	}
	return bool(b)
}

func init() {
	// ---- FiniteSetsExt ----
	override("FiniteSetsExt", "FoldSet", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "FoldSet")
		acc := eval(args[1], env, c)
		s := argSet(eval(args[2], env, c), 2, "FoldSet")
		for _, e := range value.Enumerate(s).Elems {
			acc = op.Call(c, []value.Value{e, acc})
		}
		return acc
	}})
	override("FiniteSetsExt", "Quantify", builtin{arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		s := eval(args[0], env, c)
		if !value.IsSet(s) {
			value.Fail("The first argument of Quantify should be a set, but instead it is:\n%s", value.String(s))
		}
		p := opArg(c, env, args[1], 1, "Quantify")
		n := 0
		for _, e := range value.Enumerate(s).Elems {
			if truth(call1(c, p, e)) {
				n++
			}
		}
		return value.Int(n)
	}})
	override("FiniteSetsExt", "kSubset", fn2(func(_ *Ctx, kv, s value.Value) value.Value {
		kn, ok := kv.(value.Int)
		if !ok {
			value.Fail("The first argument of kSubset should be a natural number, but instead it is:\n%s", value.String(kv))
		}
		k := int64(kn)
		if k < 0 {
			return value.EmptySet
		}
		if !value.IsSet(s) {
			value.Fail("The second argument of kSubset should be a set, but instead it is:\n%s", value.String(s))
		}
		if !isEnumerable(s) {
			return &value.LazySet{Member: func(x value.Value) bool {
				return value.IsSet(x) && value.Cardinality(x) == k && value.Member(x, &value.Subset{Base: s})
			}, Print: func() string { return "kSubset(" + value.String(kv) + ", " + value.String(s) + ")" }}
		}
		es := value.Enumerate(s).Elems
		var out []value.Value
		var rec func(start int, cur []value.Value)
		rec = func(start int, cur []value.Value) {
			if int64(len(cur)) == k {
				out = append(out, &value.Set{Elems: append([]value.Value(nil), cur...)})
				return
			}
			for i := start; i < len(es); i++ {
				rec(i+1, append(cur, es[i]))
			}
		}
		if k <= int64(len(es)) {
			rec(0, nil)
		}
		return value.NewSet(out)
	}))

	// ---- Combinatorics ----
	override("Combinatorics", "choose", fn2(func(_ *Ctx, a, b value.Value) value.Value {
		n := natArg(a, ord(0), "choose", "natural number")
		k := natArg(b, ord(1), "choose", "natural number")
		if k > n {
			return value.Int(0)
		}
		kk := min(k, n-k)
		r := int64(1)
		for i := int64(1); i <= kk; i++ {
			r = r * (n - kk + i) / i
			if r > 1<<31-1 {
				value.Fail("Overflow when computing %dchoose%d", n, k)
			}
		}
		return value.Int(r)
	}))

	// ---- SequencesExt ----
	override("SequencesExt", "FoldLeftDomain", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "FoldLeftDomain")
		acc := eval(args[1], env, c)
		seq := seqArg(eval(args[2], env, c), ord(2), "FoldLeftDomain")
		for i := range seq {
			acc = op.Call(c, []value.Value{acc, value.Int(i + 1)})
		}
		return acc
	}})
	override("SequencesExt", "FoldRightDomain", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		op := opArg(c, env, args[0], 0, "FoldRightDomain")
		seq := seqArg(eval(args[1], env, c), ord(1), "FoldRightDomain")
		acc := eval(args[2], env, c)
		for i := len(seq) - 1; i >= 0; i-- {
			acc = op.Call(c, []value.Value{value.Int(i + 1), acc})
		}
		return acc
	}})
	override("SequencesExt", "Contains", fn2(func(_ *Ctx, s, e value.Value) value.Value {
		for _, x := range seqArg(s, "", "Contains") {
			if equalNoFail(x, e) {
				return value.Bool(true)
			}
		}
		return value.Bool(false)
	}))
	override("SequencesExt", "IsPrefix", fn2(func(_ *Ctx, a, b value.Value) value.Value {
		if sa, ok := a.(value.Str); ok {
			if sb, ok := b.(value.Str); ok {
				return value.Bool(strings.HasPrefix(sb.Text(), sa.Text()))
			}
		}
		x, y := seqArg(a, ord(0), "IsPrefix"), seqArg(b, ord(1), "IsPrefix")
		return value.Bool(len(x) <= len(y) && seqEqual(x, y[:len(x)]))
	}))
	override("SequencesExt", "LongestCommonPrefix", fn1(func(_ *Ctx, s value.Value) value.Value {
		if !value.IsSet(s) || value.Cardinality(s) == 0 {
			value.Fail("The argument of LongestCommonPrefix should be a non-empty set, but instead it is:\n%s", value.String(s))
		}
		es := value.Enumerate(s).Elems
		if _, ok := es[0].(value.Str); ok {
			p := es[0].(value.Str).Text()
			for _, e := range es[1:] {
				t := e.(value.Str).Text()
				for !strings.HasPrefix(t, p) {
					p = p[:len(p)-1]
				}
			}
			return value.Intern(p)
		}
		p := seqArg(es[0], "", "LongestCommonPrefix")
		for _, e := range es[1:] {
			t := seqArg(e, "", "LongestCommonPrefix")
			n := 0
			for n < len(p) && n < len(t) && value.Equal(p[n], t[n]) {
				n++
			}
			p = p[:n]
		}
		return &value.Tuple{Elems: append([]value.Value(nil), p...)}
	}))
	selectIn := func(name string, last bool) builtin {
		return builtin{arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			seq := seqArg(eval(args[0], env, c), ord(0), name)
			p := opArg(c, env, args[1], 1, name)
			for k := range seq {
				i := k
				if last {
					i = len(seq) - 1 - k
				}
				if truth(call1(c, p, seq[i])) {
					return value.Int(i + 1)
				}
			}
			return value.Int(0)
		}}
	}
	override("SequencesExt", "SelectInSeq", selectIn("SelectInSeq", false))
	override("SequencesExt", "SelectLastInSeq", selectIn("SelectLastInSeq", true))
	selectInSub := func(name string, last bool) builtin {
		return builtin{arity: 4, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			sv := eval(args[0], env, c)
			seq := seqArg(sv, ord(0), name)
			from := natArg(eval(args[1], env, c), ord(1), name, "natural")
			to := natArg(eval(args[2], env, c), ord(2), name, "natural")
			p := opArg(c, env, args[3], 3, name)
			if from > to {
				return value.Int(0)
			}
			if from < 1 || from > int64(len(seq)) {
				value.Fail("The second argument of %s must be in the domain of its first argument:\n%s\n, but instead it is\n%d", name, value.String(sv), from)
			}
			if to > int64(len(seq)) {
				value.Fail("The third argument of %s must be in the domain of its first argument:\n%s\n, but instead it is\n%d", name, value.String(sv), to)
			}
			for k := from; k <= to; k++ {
				i := k
				if last {
					i = to - (k - from)
				}
				if truth(call1(c, p, seq[i-1])) {
					return value.Int(i)
				}
			}
			return value.Int(0)
		}}
	}
	override("SequencesExt", "SelectInSubSeq", selectInSub("SelectInSubSeq", false))
	override("SequencesExt", "SelectLastInSubSeq", selectInSub("SelectLastInSubSeq", true))
	override("SequencesExt", "RemoveFirst", fn2(func(_ *Ctx, s, e value.Value) value.Value {
		seq := seqArg(s, ord(0), "RemoveFirst")
		for i, x := range seq {
			if equalNoFail(x, e) {
				return &value.Tuple{Elems: append(append([]value.Value(nil), seq[:i]...), seq[i+1:]...)}
			}
		}
		return s
	}))
	override("SequencesExt", "RemoveFirstMatch", builtin{arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		sv := eval(args[0], env, c)
		seq := seqArg(sv, ord(0), "RemoveFirstMatch")
		p := opArg(c, env, args[1], 1, "RemoveFirstMatch")
		for i, x := range seq {
			if truth(call1(c, p, x)) {
				return &value.Tuple{Elems: append(append([]value.Value(nil), seq[:i]...), seq[i+1:]...)}
			}
		}
		return sv
	}})
	override("SequencesExt", "SetToSeq", fn1(func(_ *Ctx, s value.Value) value.Value {
		return &value.Tuple{Elems: append([]value.Value(nil), value.Enumerate(argSet(s, 0, "SetToSeq")).Elems...)}
	}))
	override("SequencesExt", "SetToSeqs", fn1(func(_ *Ctx, s value.Value) value.Value {
		es := value.Enumerate(argSet(s, 0, "SetToSeqs")).Elems
		var out []value.Value
		perm := make([]value.Value, 0, len(es))
		used := make([]bool, len(es))
		var rec func()
		rec = func() {
			if len(perm) == len(es) {
				out = append(out, &value.Tuple{Elems: append([]value.Value(nil), perm...)})
				return
			}
			for i, e := range es {
				if !used[i] {
					used[i] = true
					perm = append(perm, e)
					rec()
					perm = perm[:len(perm)-1]
					used[i] = false
				}
			}
		}
		rec()
		return value.NewSet(out)
	}))
	override("SequencesExt", "Suffixes", fn1(func(_ *Ctx, s value.Value) value.Value {
		seq := seqArg(s, "", "Suffixes")
		out := make([]value.Value, 0, len(seq)+1)
		for i := 0; i <= len(seq); i++ {
			out = append(out, &value.Tuple{Elems: append([]value.Value(nil), seq[i:]...)})
		}
		return value.NewSet(out)
	}))
	override("SequencesExt", "AllSubSeqs", fn1(func(_ *Ctx, s value.Value) value.Value {
		seq := seqArg(s, "", "AllSubSeqs")
		var out []value.Value
		for mask := 0; mask < 1<<len(seq); mask++ {
			var t []value.Value
			for i := range seq {
				if mask&(1<<i) != 0 {
					t = append(t, seq[i])
				}
			}
			out = append(out, &value.Tuple{Elems: t})
		}
		return value.NewSet(out)
	}))
	override("SequencesExt", "ReplaceFirstSubSeq", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		r, sv, t := eval(args[0], env, c), eval(args[1], env, c), eval(args[2], env, c)
		rs, ok1 := r.(value.Str)
		ss, ok2 := sv.(value.Str)
		ts, ok3 := t.(value.Str)
		if ok1 && ok2 && ok3 {
			return value.Intern(strings.Replace(ts.Text(), ss.Text(), rs.Text(), 1))
		}
		rq, sq, tq := seqArg(r, ord(0), "ReplaceFirstSubSeq"), seqArg(sv, ord(1), "ReplaceFirstSubSeq"), seqArg(t, ord(2), "ReplaceFirstSubSeq")
		for i := 0; i+len(sq) <= len(tq); i++ {
			if seqEqual(tq[i:i+len(sq)], sq) {
				out := append(append(append([]value.Value(nil), tq[:i]...), rq...), tq[i+len(sq):]...)
				return &value.Tuple{Elems: out}
			}
		}
		return t
	}})

	// ---- Graphs (directed, edges as pairs) ----
	graph := func(g value.Value, which, op, kind string) ([]value.Value, []value.Value) {
		g = value.Strict(g)
		n, ok1 := applyNoFail(g, value.Intern("node"))
		e, ok2 := applyNoFail(g, value.Intern("edge"))
		if !ok1 || !ok2 {
			value.Fail("The %sargument of %s should be a %s record with a node and an edge field, but instead it is:\n%s", which, op, kind, value.String(g))
		}
		if !value.IsSet(n) {
			value.Fail("The %sargument of %s should be a %s record whose node field is a set, but instead it is:\n%s", which, op, kind, value.String(g))
		}
		if !value.IsSet(e) {
			value.Fail("The %sargument of %s should be a %s record whose edge field is a set, but instead it is:\n%s", which, op, kind, value.String(g))
		}
		return value.Enumerate(n).Elems, value.Enumerate(e).Elems
	}
	// directed adjacency: edges <<a, b>> between nodes
	adj := func(nodes, edges []value.Value) func(a, b value.Value) bool {
		return func(a, b value.Value) bool {
			for _, e := range edges {
				t, ok := e.(*value.Tuple)
				if ok && len(t.Elems) == 2 && equalNoFail(t.Elems[0], a) && equalNoFail(t.Elems[1], b) {
					return true
				}
			}
			return false
		}
	}
	// undirected adjacency: edges {a, b} (or {a} for a self-loop)
	uadj := func(nodes, edges []value.Value) func(a, b value.Value) bool {
		return func(a, b value.Value) bool {
			for _, e := range edges {
				if !value.IsSet(e) {
					continue
				}
				es := value.Enumerate(e).Elems
				switch len(es) {
				case 1:
					if equalNoFail(es[0], a) && equalNoFail(es[0], b) {
						return true
					}
				case 2:
					if equalNoFail(es[0], a) && equalNoFail(es[1], b) || equalNoFail(es[1], a) && equalNoFail(es[0], b) {
						return true
					}
				}
			}
			return false
		}
	}
	simplePaths := func(nodes []value.Value, conn func(a, b value.Value) bool) value.Value {
		var out []value.Value
		var rec func(path []value.Value)
		rec = func(path []value.Value) {
			out = append(out, &value.Tuple{Elems: append([]value.Value(nil), path...)})
			last := path[len(path)-1]
			for _, n := range nodes {
				if !inPath(path, n) && conn(last, n) {
					rec(append(path, n))
				}
			}
		}
		for _, n := range nodes {
			rec([]value.Value{n})
		}
		return value.NewSet(out)
	}
	reach := func(m value.Value, nodes []value.Value, conn func(a, b value.Value) bool) []value.Value {
		seen := []value.Value{m}
		for i := 0; i < len(seen); i++ {
			for _, n := range nodes {
				if !inPath(seen, n) && conn(seen[i], n) {
					seen = append(seen, n)
				}
			}
		}
		return seen
	}
	override("Graphs", "SimplePath", fn1(func(_ *Ctx, g value.Value) value.Value {
		nodes, edges := graph(g, ord(0), "SimplePath", "graph")
		return simplePaths(nodes, adj(nodes, edges))
	}))
	override("Graphs", "AreConnectedIn", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		m, n := eval(args[0], env, c), eval(args[1], env, c)
		nodes, edges := graph(eval(args[2], env, c), ord(2), "AreConnectedIn", "graph")
		if !inPathNoFail(nodes, m) || !inPathNoFail(nodes, n) {
			return value.Bool(false)
		}
		return value.Bool(inPath(reach(m, nodes, adj(nodes, edges)), n))
	}})
	override("Graphs", "IsStronglyConnected", fn1(func(_ *Ctx, g value.Value) value.Value {
		nodes, edges := graph(g, ord(0), "IsStronglyConnected", "graph")
		conn := adj(nodes, edges)
		for _, m := range nodes {
			if len(reach(m, nodes, conn)) != len(nodes) {
				return value.Bool(false)
			}
		}
		return value.Bool(true)
	}))
	override("UndirectedGraphs", "SimplePath", fn1(func(_ *Ctx, g value.Value) value.Value {
		nodes, edges := graph(g, ord(0), "SimplePath", "undirected graph")
		return simplePaths(nodes, uadj(nodes, edges))
	}))
	override("UndirectedGraphs", "AreConnectedIn", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		m, n := eval(args[0], env, c), eval(args[1], env, c)
		nodes, edges := graph(eval(args[2], env, c), ord(2), "AreConnectedIn", "undirected graph")
		if !inPathNoFail(nodes, m) || !inPathNoFail(nodes, n) {
			return value.Bool(false)
		}
		return value.Bool(inPath(reach(m, nodes, uadj(nodes, edges)), n))
	}})
	ucc := func(g value.Value, op string) []value.Value {
		nodes, edges := graph(g, ord(0), op, "undirected graph")
		conn := uadj(nodes, edges)
		var comps, done []value.Value
		for _, n := range nodes {
			if inPath(done, n) {
				continue
			}
			r := reach(n, nodes, conn)
			done = append(done, r...)
			comps = append(comps, value.NewSet(append([]value.Value(nil), r...)))
		}
		return comps
	}
	override("UndirectedGraphs", "ConnectedComponents", fn1(func(_ *Ctx, g value.Value) value.Value {
		return value.NewSet(ucc(g, "ConnectedComponents"))
	}))
	override("UndirectedGraphs", "IsStronglyConnected", fn1(func(_ *Ctx, g value.Value) value.Value {
		return value.Bool(len(ucc(g, "IsStronglyConnected")) <= 1)
	}))

	// ---- VectorClocks ----
	override("VectorClocks", "CausalOrder", builtin{arity: 4, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		log := seqArg(eval(args[0], env, c), ord(0), "CausalOrder")
		clock := opArg(c, env, args[1], 1, "CausalOrder")
		clocks := make([]value.Value, len(log))
		for i, l := range log {
			clocks[i] = call1(c, clock, l)
		}
		vcs := make([]vclock, len(clocks))
		for i, cl := range clocks {
			vcs[i] = newVClock(cl)
		}
		// preds[i] counts the entries that happened before entry i and are not yet output.
		preds := make([]int, len(log))
		succs := make([][]int, len(log))
		for i := range log {
			for j := range log {
				if j != i && vcs[j].before(vcs[i]) {
					preds[i]++
					succs[j] = append(succs[j], i)
				}
			}
		}
		done := make([]bool, len(log))
		out := make([]value.Value, 0, len(log))
		for len(out) < len(log) {
			next := -1
			for i := range log {
				if !done[i] && preds[i] == 0 {
					next = i
					break
				}
			}
			if next < 0 { // a cycle: output the first remaining entry, as the search did
				for i := range log {
					if !done[i] {
						next = i
						break
					}
				}
			}
			done[next] = true
			out = append(out, log[next])
			for _, k := range succs[next] {
				preds[k]--
			}
		}
		return &value.Tuple{Elems: out}
	}})
}

func applyNoFail(f, x value.Value) (v value.Value, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, isErr := r.(*value.Error); !isErr {
				panic(r)
			}
			v, ok = nil, false
		}
	}()
	if !value.IsFcn(f) {
		return nil, false
	}
	return value.Apply(f, x)
}

func inPathNoFail(path []value.Value, n value.Value) bool {
	for _, p := range path {
		if equalNoFail(p, n) {
			return true
		}
	}
	return false
}

func init() {
	override("VectorClocks", "IsCausalOrder", builtin{arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		log := seqArg(eval(args[0], env, c), ord(0), "IsCausalOrder")
		clock := opArg(c, env, args[1], 1, "IsCausalOrder")
		type vc map[uint64]int64
		clocks := make([]vc, len(log))
		for i, l := range log {
			keys, vals := value.FcnParts(value.Strict(call1(c, clock, l)))
			m := vc{}
			for k, key := range keys {
				m[value.FP(key)] = int64(argInt(vals[k], 0, "IsCausalOrder"))
			}
			clocks[i] = m
		}
		for i := range log {
			for j := 0; j < i; j++ {
				vi, vj := clocks[i], clocks[j]
				// over the union of the domains, missing entries are 0
				less, greater := 0, 0
				for k, x := range vj {
					y := vi[k]
					if x < y {
						less++
					} else if x > y {
						greater++
					}
				}
				for k, y := range vi {
					if _, ok := vj[k]; !ok && y > 0 {
						less++
					}
				}
				hb := greater == 0 && less > 0
				conc := less > 0 && greater > 0
				if !hb && !conc {
					return value.Bool(false)
				}
			}
		}
		return value.Bool(true)
	}})
}

// vclock is a vector clock (a function from nodes to counters) indexed by key fingerprint.
type vclock struct {
	keys []value.Value
	vals []int64
	idx  map[uint64][]int
}

func newVClock(v value.Value) vclock {
	ks, vs := value.FcnParts(value.Strict(v))
	vc := vclock{keys: ks, vals: make([]int64, len(vs)), idx: make(map[uint64][]int, len(ks))}
	for i, k := range ks {
		vc.vals[i] = int64(vs[i].(value.Int))
		h := value.Fingerprint(0, k)
		vc.idx[h] = append(vc.idx[h], i)
	}
	return vc
}

func (vc vclock) get(k value.Value) int64 {
	for _, i := range vc.idx[value.Fingerprint(0, k)] {
		if equalNoFail(vc.keys[i], k) {
			return vc.vals[i]
		}
	}
	return 0
}

// before reports whether vc happened before other: no counter larger, and one smaller.
func (vc vclock) before(other vclock) bool {
	strict := false
	for i, k := range vc.keys {
		x, y := vc.vals[i], other.get(k)
		if x > y {
			return false
		}
		if x < y {
			strict = true
		}
	}
	for i, k := range other.keys {
		x, y := vc.get(k), other.vals[i]
		if x > y {
			return false
		}
		if x < y {
			strict = true
		}
	}
	return strict
}
