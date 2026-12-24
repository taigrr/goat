package check

import (
	"sort"
	"strconv"
	"strings"

	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/value"
)

// Liveness checking: the negation of each temporal property, conjoined with the fairness of
// the specification, is split into conditions checked directly on strongly connected components
// ("[]<>g" and "<>[]g" with g free of temporal operators) and a remainder translated to a
// tableau. A violation is a reachable cycle of the product of the state graph (with stuttering
// steps) and the tableau that satisfies every condition.

type liveEdge struct {
	to     int32
	action int32
}

// edge recording (only when there are temporal properties)
func (c *checker) recordEdge(from, to int32, action int32) {
	if !c.live {
		return
	}
	for int(from) >= len(c.edgeStart) {
		c.edgeStart = append(c.edgeStart, -1)
		c.edgeCnt = append(c.edgeCnt, 0)
	}
	if c.edgeStart[from] < 0 {
		c.edgeStart[from] = int64(len(c.edges))
	}
	c.edges = append(c.edges, liveEdge{to, action})
	c.edgeCnt[from]++
}

func (c *checker) succEdges(i int32) []liveEdge {
	if int(i) >= len(c.edgeStart) || c.edgeStart[i] < 0 {
		return nil
	}
	return c.edges[c.edgeStart[i] : c.edgeStart[i]+int64(c.edgeCnt[i])]
}

// --- conditions ---

func temporalFree(f *eval.LTL) bool {
	switch f.Op {
	case "box", "dia":
		return false
	case "and", "or":
		for _, k := range f.Kids {
			if !temporalFree(k) {
				return false
			}
		}
	}
	return true
}

type branch struct {
	ae, ea []*eval.LTL
	tab    []*eval.LTL
}

func flattenAnd(f *eval.LTL, out *[]*eval.LTL) {
	if f.Op == "and" {
		for _, k := range f.Kids {
			flattenAnd(k, out)
		}
		return
	}
	if f.Op == "true" {
		return
	}
	*out = append(*out, f)
}

func aeOf(f *eval.LTL) (*eval.LTL, bool) {
	if f.Op == "box" && f.Kids[0].Op == "dia" && temporalFree(f.Kids[0].Kids[0]) {
		return f.Kids[0].Kids[0], true
	}
	return nil, false
}

func eaOf(f *eval.LTL) (*eval.LTL, bool) {
	if f.Op == "dia" && f.Kids[0].Op == "box" && temporalFree(f.Kids[0].Kids[0]) {
		return f.Kids[0].Kids[0], true
	}
	return nil, false
}

func makeBranch(f *eval.LTL) branch {
	var conj []*eval.LTL
	flattenAnd(f, &conj)
	var b branch
	for _, k := range conj {
		if g, ok := aeOf(k); ok {
			b.ae = append(b.ae, g)
			continue
		}
		if g, ok := eaOf(k); ok {
			b.ea = append(b.ea, g)
			continue
		}
		if k.Op == "or" {
			// []<>p \/ []<>q is []<>(p \/ q)
			var gs []*eval.LTL
			all := true
			for _, d := range k.Kids {
				g, ok := aeOf(d)
				if !ok {
					all = false
					break
				}
				gs = append(gs, g)
			}
			if all {
				b.ae = append(b.ae, &eval.LTL{Op: "or", Kids: gs, ID: k.ID})
				continue
			}
		}
		b.tab = append(b.tab, k)
	}
	return b
}

// --- tableau ---

type tnode struct {
	lits      []*eval.LTL // atoms that hold now (state atoms on the state, action atoms on the step)
	next      []*eval.LTL // obligations for the successor
	fulfilled []bool      // per promise
	succ      []int
	key       string
}

type tableau struct {
	nodes    []*tnode
	byKey    map[string]int
	promises []*eval.LTL
	init     []int
}

func collectPromises(f *eval.LTL, seen map[int]bool, out *[]*eval.LTL) {
	if f.Op == "dia" && !seen[f.ID] {
		seen[f.ID] = true
		*out = append(*out, f)
	}
	for _, k := range f.Kids {
		collectPromises(k, seen, out)
	}
}

func idsKey(fs []*eval.LTL) string {
	ids := make([]int, len(fs))
	for i, f := range fs {
		ids[i] = f.ID
	}
	sort.Ints(ids)
	var sb strings.Builder
	for _, id := range ids {
		sb.WriteString(strconv.Itoa(id))
		sb.WriteByte(',')
	}
	return sb.String()
}

type expState struct {
	todo []*eval.LTL
	old  map[int]bool
	lits []*eval.LTL
	next []*eval.LTL
}

func (t *tableau) expand(todo []*eval.LTL) []*tnode {
	var out []*tnode
	var rec func(st expState)
	rec = func(st expState) {
		if len(st.todo) == 0 {
			n := &tnode{lits: st.lits, next: dedupe(st.next), fulfilled: make([]bool, len(t.promises))}
			for i, p := range t.promises {
				n.fulfilled[i] = !st.old[p.ID] || st.old[p.Kids[0].ID]
			}
			var fb strings.Builder
			for _, f := range n.fulfilled {
				if f {
					fb.WriteByte('1')
				} else {
					fb.WriteByte('0')
				}
			}
			n.key = idsKey(n.lits) + "|" + idsKey(n.next) + "|" + fb.String()
			out = append(out, n)
			return
		}
		f := st.todo[0]
		rest := st.todo[1:]
		if st.old[f.ID] {
			st.todo = rest
			rec(st)
			return
		}
		old := copyOld(st.old)
		old[f.ID] = true
		switch f.Op {
		case "true":
			rec(expState{rest, old, st.lits, st.next})
		case "false":
		case "atom":
			for _, l := range st.lits {
				if l.Atom == f.Atom && l.Env == f.Env && l.Neg != f.Neg {
					return // contradiction
				}
			}
			rec(expState{rest, old, append(append([]*eval.LTL(nil), st.lits...), f), st.next})
		case "and":
			rec(expState{append(append([]*eval.LTL(nil), f.Kids...), rest...), old, st.lits, st.next})
		case "or":
			for _, k := range f.Kids {
				rec(expState{append([]*eval.LTL{k}, rest...), copyOld(old), st.lits, st.next})
			}
		case "box":
			rec(expState{append([]*eval.LTL{f.Kids[0]}, rest...), old, st.lits, append(append([]*eval.LTL(nil), st.next...), f)})
		case "dia":
			rec(expState{append([]*eval.LTL{f.Kids[0]}, rest...), copyOld(old), st.lits, st.next})
			rec(expState{rest, copyOld(old), st.lits, append(append([]*eval.LTL(nil), st.next...), f)})
		}
	}
	rec(expState{todo: todo, old: map[int]bool{}})
	return out
}

func copyOld(m map[int]bool) map[int]bool {
	o := make(map[int]bool, len(m)+2)
	for k, v := range m {
		o[k] = v
	}
	return o
}

func dedupe(fs []*eval.LTL) []*eval.LTL {
	seen := map[int]bool{}
	var out []*eval.LTL
	for _, f := range fs {
		if !seen[f.ID] {
			seen[f.ID] = true
			out = append(out, f)
		}
	}
	return out
}

func (t *tableau) intern(ns []*tnode) []int {
	var ids []int
	for _, n := range ns {
		id, ok := t.byKey[n.key]
		if !ok {
			id = len(t.nodes)
			t.byKey[n.key] = id
			t.nodes = append(t.nodes, n)
			n.succ = nil
		}
		ids = append(ids, id)
	}
	return ids
}

func buildTableau(fs []*eval.LTL) *tableau {
	t := &tableau{byKey: map[string]int{}}
	seen := map[int]bool{}
	for _, f := range fs {
		collectPromises(f, seen, &t.promises)
	}
	t.init = t.intern(t.expand(fs))
	for i := 0; i < len(t.nodes); i++ {
		n := t.nodes[i]
		n.succ = t.intern(t.expand(n.next))
	}
	return t
}

// --- product graph ---

type pnode struct {
	s int32 // state index
	n int32 // tableau node
}

type liveness struct {
	c     *checker
	b     branch
	t     *tableau
	ids   map[pnode]int32
	nodes []pnode
	succ  [][]pedge // computed lazily
	done  []bool
	vals  map[int32][]value.Value
	w     *eval.Worker
	// partial restricts the graph to the expanded states (periodic checks)
	partial bool
	// disc is the discovery order of the last Tarjan search that ran.
	disc map[int32]int
}

type pedge struct {
	to     int32 // product node
	action int32 // -1: stuttering
}

func (l *liveness) state(i int32) []value.Value {
	if v, ok := l.vals[i]; ok {
		return v
	}
	v := l.c.load(i)
	l.vals[i] = v
	return v
}

func (l *liveness) atom(a *eval.LTL, s, t int32) bool {
	if a.Action {
		return l.c.s.EvalAtom(a, l.w, l.state(s), l.state(t))
	}
	return l.c.s.EvalAtom(a, l.w, l.state(s), nil)
}

// holds evaluates a temporal-free formula on the step s -> t (state atoms on s).
func (l *liveness) holds(f *eval.LTL, s, t int32) bool {
	switch f.Op {
	case "true":
		return true
	case "false":
		return false
	case "atom":
		return l.atom(f, s, t)
	case "and":
		for _, k := range f.Kids {
			if !l.holds(k, s, t) {
				return false
			}
		}
		return true
	case "or":
		for _, k := range f.Kids {
			if l.holds(k, s, t) {
				return true
			}
		}
		return false
	}
	return false
}

func (l *liveness) stateLits(n int, s int32) bool {
	for _, a := range l.t.nodes[n].lits {
		if !a.Action && !l.atom(a, s, s) {
			return false
		}
	}
	return true
}

func (l *liveness) actionLits(n int, s, t int32) bool {
	for _, a := range l.t.nodes[n].lits {
		if a.Action && !l.atom(a, s, t) {
			return false
		}
	}
	return true
}

func (l *liveness) id(p pnode) int32 {
	if i, ok := l.ids[p]; ok {
		return i
	}
	i := int32(len(l.nodes))
	l.ids[p] = i
	l.nodes = append(l.nodes, p)
	l.succ = append(l.succ, nil)
	l.done = append(l.done, false)
	return i
}

// stutterFirst decides where the stuttering step sorts among a state's successors.
const stutterFirst = false

func (l *liveness) successors(i int32) []pedge {
	if l.done[i] {
		return l.succ[i]
	}
	p := l.nodes[i]
	if l.partial && (int(p.s) >= len(l.c.expanded) || !l.c.expanded[p.s]) {
		l.done[i] = true
		return nil
	}
	var out []pedge
	add := func(t int32, action int32) {
		if !l.actionLits(int(p.n), p.s, t) {
			return
		}
		for _, m := range l.t.nodes[p.n].succ {
			if l.stateLits(m, t) {
				out = append(out, pedge{l.id(pnode{t, int32(m)}), action})
			}
		}
	}
	if stutterFirst {
		add(p.s, -1)
	}
	for _, e := range l.c.succEdges(p.s) {
		add(e.to, e.action)
	}
	if !stutterFirst {
		add(p.s, -1)
	}
	l.succ[i] = out
	l.done[i] = true
	return out
}

func (l *liveness) initial() []int32 {
	var out []int32
	for i := int32(0); i < int32(l.c.initCnt); i++ {
		for _, n := range l.t.init {
			if l.stateLits(n, i) {
				out = append(out, l.id(pnode{i, int32(n)}))
			}
		}
	}
	return out
}

// tarjan visits the product graph from the roots and calls found for each SCC in completion
// order (restricted to edges accepted by keep); found returns true to stop.
func (l *liveness) tarjan(roots []int32, members map[int32]bool, keep func(from int32, e pedge) bool, found func(scc []int32) bool) bool {
	index := map[int32]int{}
	l.disc = index
	low := map[int32]int{}
	onStack := map[int32]bool{}
	var stack []int32
	counter := 0
	type frame struct {
		v    int32
		succ []pedge
		i    int
	}
	for _, r := range roots {
		if _, seen := index[r]; seen {
			continue
		}
		if members != nil && !members[r] {
			continue
		}
		work := []frame{{v: r}}
		index[r], low[r] = counter, counter
		counter++
		stack = append(stack, r)
		onStack[r] = true
		work[0].succ = l.successors(r)
		for len(work) > 0 {
			f := &work[len(work)-1]
			if f.i < len(f.succ) {
				e := f.succ[f.i]
				f.i++
				if members != nil && !members[e.to] {
					continue
				}
				if keep != nil && !keep(f.v, e) {
					continue
				}
				if _, seen := index[e.to]; !seen {
					index[e.to], low[e.to] = counter, counter
					counter++
					stack = append(stack, e.to)
					onStack[e.to] = true
					work = append(work, frame{v: e.to, succ: l.successors(e.to)})
				} else if onStack[e.to] && index[e.to] < low[f.v] {
					low[f.v] = index[e.to]
				}
				continue
			}
			v := f.v
			work = work[:len(work)-1]
			if len(work) > 0 {
				u := work[len(work)-1].v
				if low[v] < low[u] {
					low[u] = low[v]
				}
			}
			if low[v] == index[v] {
				var scc []int32
				for {
					x := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[x] = false
					scc = append(scc, x)
					if x == v {
						break
					}
				}
				if found(scc) {
					return true
				}
			}
		}
	}
	return false
}

// violation is an accepting SCC with the edges allowed in it.
type violation struct {
	members map[int32]bool
	keep    func(from int32, e pedge) bool
	// last is the member the search that found the SCC discovered last.
	last int32
}

func (l *liveness) eaKeep(from int32, e pedge) bool {
	s, t := l.nodes[from].s, l.nodes[e.to].s
	for _, g := range l.b.ea {
		if hasAction(g) {
			if !l.holds(g, s, t) {
				return false
			}
		} else if !l.holds(g, s, s) || !l.holds(g, t, t) {
			return false
		}
	}
	return true
}

func hasAction(f *eval.LTL) bool {
	if f.Op == "atom" {
		return f.Action
	}
	for _, k := range f.Kids {
		if hasAction(k) {
			return true
		}
	}
	return false
}

// accepting checks the AE conditions and promises on an SCC (with its allowed edges).
func (l *liveness) accepting(scc []int32, keep func(int32, pedge) bool) bool {
	members := map[int32]bool{}
	for _, v := range scc {
		members[v] = true
	}
	aeOK := make([]bool, len(l.b.ae))
	prOK := make([]bool, len(l.t.promises))
	hasEdge := false
	for _, v := range scc {
		for i, f := range l.t.nodes[l.nodes[v].n].fulfilled {
			if f {
				prOK[i] = true
			}
		}
		for _, e := range l.successors(v) {
			if !members[e.to] || (keep != nil && !keep(v, e)) {
				continue
			}
			hasEdge = true
			for i, g := range l.b.ae {
				if !aeOK[i] && l.holds(g, l.nodes[v].s, l.nodes[e.to].s) {
					aeOK[i] = true
				}
			}
		}
	}
	if !hasEdge {
		return false
	}
	for _, ok := range aeOK {
		if !ok {
			return false
		}
	}
	for _, ok := range prOK {
		if !ok {
			return false
		}
	}
	return true
}

// find returns an accepting SCC, or nil.
func (l *liveness) find() *violation {
	var res *violation
	roots := l.initial()
	l.tarjan(roots, nil, nil, func(scc []int32) bool {
		if len(l.b.ea) == 0 {
			if l.accepting(scc, nil) {
				res = &violation{members: setOf(scc), last: l.lastDiscovered(scc)}
				return true
			}
			return false
		}
		members := setOf(scc)
		return l.tarjan(scc, members, l.eaKeep, func(sub []int32) bool {
			if l.accepting(sub, l.eaKeep) {
				res = &violation{members: setOf(sub), keep: l.eaKeep, last: l.lastDiscovered(sub)}
				return true
			}
			return false
		})
	})
	return res
}

func (l *liveness) lastDiscovered(scc []int32) int32 {
	last := scc[0]
	for _, v := range scc {
		if l.disc[v] > l.disc[last] {
			last = v
		}
	}
	return last
}

func setOf(xs []int32) map[int32]bool {
	m := make(map[int32]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// --- counterexamples ---

// bfsPath finds a shortest path from any of the sources to a node satisfying goal, using only
// the allowed edges; it returns the edges taken (and the start node).
func (l *liveness) bfsPath(sources []int32, allowed func(from int32, e pedge) bool, goal func(from int32, e pedge) bool) (int32, []pedge) {
	type prev struct {
		from int32
		e    pedge
	}
	seen := map[int32]bool{}
	back := map[int32]prev{}
	q := append([]int32(nil), sources...)
	for _, s := range sources {
		seen[s] = true
	}
	for h := 0; h < len(q); h++ {
		v := q[h]
		for _, e := range l.successors(v) {
			if allowed != nil && !allowed(v, e) {
				continue
			}
			if goal(v, e) {
				var path []pedge
				path = append(path, e)
				for cur := v; ; {
					p, ok := back[cur]
					if !ok {
						break
					}
					path = append(path, p.e)
					cur = p.from
				}
				for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
					path[i], path[j] = path[j], path[i]
				}
				start := v
				for cur := v; ; {
					p, ok := back[cur]
					if !ok {
						start = cur
						break
					}
					cur = p.from
				}
				return start, path
			}
			if !seen[e.to] {
				seen[e.to] = true
				back[e.to] = prev{v, e}
				q = append(q, e.to)
			}
		}
	}
	return -1, nil
}

type lasso struct {
	prefix []int32 // product nodes, ending with the loop entry
	acts   []int32 // action of the step into prefix[i] (i >= 1), -1 for stuttering
	cycle  []pedge // from the entry back to it
}

func (l *liveness) counterexample(v *violation) lasso {
	in := func(from int32, e pedge) bool {
		return v.members[from] && v.members[e.to] && (v.keep == nil || v.keep(from, e))
	}
	// the entry: the member whose state is nearest to an initial state
	var entry int32 = -1
	for m := range v.members {
		if entry < 0 {
			entry = m
			continue
		}
		a, b := l.nodes[m], l.nodes[entry]
		la, lb := l.c.states[a.s].level, l.c.states[b.s].level
		if la < lb || la == lb && (a.s < b.s || a.s == b.s && m < entry) {
			entry = m
		}
	}
	var lz lasso
	roots := l.initial()
	isRoot := false
	for _, r := range roots {
		if r == entry {
			isRoot = true
		}
	}
	if isRoot {
		lz.prefix = []int32{entry}
	} else {
		start, path := l.bfsPath(roots, nil, func(_ int32, e pedge) bool { return e.to == entry })
		lz.prefix = []int32{start}
		lz.acts = []int32{-1}
		for _, e := range path {
			lz.prefix = append(lz.prefix, e.to)
			lz.acts = append(lz.acts, e.action)
		}
	}
	if len(lz.acts) == 0 {
		lz.acts = []int32{-1}
	}
	// the cycle: visit what the conditions require, then return
	aeOK := make([]bool, len(l.b.ae))
	prOK := make([]bool, len(l.t.promises))
	markNode := func(n int32) {
		for i, f := range l.t.nodes[l.nodes[n].n].fulfilled {
			if f {
				prOK[i] = true
			}
		}
	}
	markEdge := func(from int32, e pedge) {
		for i, g := range l.b.ae {
			if !aeOK[i] && l.holds(g, l.nodes[from].s, l.nodes[e.to].s) {
				aeOK[i] = true
			}
		}
		markNode(e.to)
	}
	pending := func() bool {
		for _, ok := range aeOK {
			if !ok {
				return true
			}
		}
		for _, ok := range prOK {
			if !ok {
				return true
			}
		}
		return false
	}
	markNode(entry)
	cur := entry
	// TLC's cycle first runs to the member its search discovered last and takes that
	// member's first edge, then fulfils what is left and returns.
	if v.last != entry {
		if _, path := l.bfsPath([]int32{cur}, in, func(_ int32, e pedge) bool { return e.to == v.last }); path != nil {
			for _, e := range path {
				markEdge(cur, e)
				cur = e.to
			}
			lz.cycle = append(lz.cycle, path...)
		}
	}
	for _, e := range l.successors(cur) {
		if in(cur, e) {
			markEdge(cur, e)
			lz.cycle = append(lz.cycle, e)
			cur = e.to
			break
		}
	}
	for pending() {
		_, path := l.bfsPath([]int32{cur}, in, func(from int32, e pedge) bool {
			for i, g := range l.b.ae {
				if !aeOK[i] && l.holds(g, l.nodes[from].s, l.nodes[e.to].s) {
					return true
				}
			}
			for i, f := range l.t.nodes[l.nodes[e.to].n].fulfilled {
				if f && !prOK[i] {
					return true
				}
			}
			return false
		})
		if path == nil {
			break
		}
		from := cur
		for _, e := range path {
			markEdge(from, e)
			from = e.to
		}
		lz.cycle = append(lz.cycle, path...)
		cur = from
	}
	if cur != entry || len(lz.cycle) == 0 {
		_, path := l.bfsPath([]int32{cur}, in, func(_ int32, e pedge) bool { return e.to == entry })
		lz.cycle = append(lz.cycle, path...)
	}
	return lz
}

// toResult renders a lasso as trace steps.
func (l *liveness) toResult(lz lasso) ([]Step, int) {
	var tr []Step
	act := func(a int32) *eval.Action {
		if a < 0 {
			return nil
		}
		return l.c.s.Actions[a]
	}
	for i, p := range lz.prefix {
		if i > 0 && lz.acts[i] < 0 && l.nodes[p].s == l.nodes[lz.prefix[i-1]].s {
			continue // a stuttering step only changes the tableau node
		}
		st := Step{State: l.state(l.nodes[p].s)}
		if i > 0 {
			st.Action = act(lz.acts[i])
		}
		tr = append(tr, st)
	}
	entryIdx := len(tr) - 1
	// drop stuttering steps of the cycle (they change only the tableau node)
	entryState := l.nodes[lz.prefix[len(lz.prefix)-1]].s
	var cyc []pedge
	prev := entryState
	for _, e := range lz.cycle {
		if e.action < 0 && l.nodes[e.to].s == prev {
			continue
		}
		cyc = append(cyc, e)
		prev = l.nodes[e.to].s
	}
	if len(cyc) == 0 {
		return tr, -1
	}
	for _, e := range cyc[:len(cyc)-1] {
		tr = append(tr, Step{Action: act(e.action), State: l.state(l.nodes[e.to].s)})
	}
	lz.cycle = cyc
	last := lz.cycle[len(lz.cycle)-1]
	tr = append(tr, Step{Action: act(last.action), Loop: true})
	return tr, entryIdx
}

// finish ends a complete search: temporal properties are checked on the state graph.
func (c *checker) finish() (res *Result) {
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case *value.Error:
				res = &Result{Status: StatusError, Message: e.Msg, Stats: c.stats(), InitStates: c.initCnt, InitDone: true}
			case *eval.TemporalError:
				res = &Result{Status: StatusError, Message: e.Msg, Stats: c.stats(), InitStates: c.initCnt, InitDone: true}
			default:
				panic(r)
			}
		}
	}()
	res = &Result{Status: StatusOK, Stats: c.stats(), InitStates: c.initCnt, InitDone: true}
	res.OutAvg, res.OutMin, res.OutMax, res.OutP95 = outdegree(c.outdeg)
	if len(c.s.Temporal) > 0 && c.opts.OnTemporalProgress != nil {
		c.opts.OnTemporalProgress(res.Stats)
	}
	if !c.live {
		return res
	}
	if c.opts.OnLiveness != nil {
		c.opts.OnLiveness(res.Stats)
	}
	res.LiveChecked = true
	if v := c.temporalViolation(false); v != nil {
		res.Status, res.Name, res.Trace, res.LoopTo = v.Status, v.Name, v.Trace, v.LoopTo
		return res
	}
	return res
}

// temporalViolation checks the temporal properties on the state graph (partial: only the
// expanded states, as the search goes on).
func (c *checker) temporalViolation(partial bool) *Result {
	fair := c.s.FairnessLTL()
	for _, p := range c.s.Temporal {
		neg := c.s.ToLTL(p.Node, true)
		phi := c.s.LTLAnd(append(append([]*eval.LTL(nil), fair...), neg)...)
		l := &liveness{c: c, b: makeBranch(phi), ids: map[pnode]int32{}, vals: map[int32][]value.Value{}, w: &eval.Worker{}, partial: partial}
		l.t = buildTableau(l.b.tab)
		v := l.find()
		if v == nil {
			continue
		}
		tr, loop := l.toResult(l.counterexample(v))
		return &Result{Status: StatusLiveness, Name: p.Name, Trace: tr, LoopTo: loop}
	}
	return nil
}

// expandedState is called after each expanded state; it runs the periodic temporal check.
func (c *checker) expandedState(i int32) {
	if !c.live {
		return
	}
	for int(i) >= len(c.expanded) {
		c.expanded = append(c.expanded, false)
	}
	c.expanded[i] = true
	if c.nextLive < 0 || int64(c.qhead) != c.nextLive {
		return
	}
	c.nextLive *= 4
	if c.opts.OnPartialLiveness != nil {
		c.opts.OnPartialLiveness(int64(c.qhead))
	}
	if v := c.temporalViolation(true); v != nil {
		v.LiveChecked = true
		c.stop(v)
	}
	if c.opts.OnLivenessDone != nil {
		c.opts.OnLivenessDone()
	}
}

// --- temporal properties whose violations are finite behaviours ---

// onTheFly checks, during the search, temporal properties of a specification without fairness
// whose negation contains no []<> or <>[] condition: a violation is a finite behaviour that
// reaches a tableau node with nothing left to fulfil.
type onTheFly struct {
	l      *liveness
	name   string
	at     map[int32][]int32 // state -> product nodes there
	parent map[int32]pedgeFrom
	exp    map[int32]bool // expanded states
}

type pedgeFrom struct {
	from   int32
	action int32
}

func (o *onTheFly) add(p pnode, from int32, action int32) (int32, bool) {
	if id, ok := o.l.ids[p]; ok {
		return id, false
	}
	id := o.l.id(p)
	o.at[p.s] = append(o.at[p.s], id)
	if from >= 0 {
		o.parent[id] = pedgeFrom{from, action}
	} else {
		o.parent[id] = pedgeFrom{-1, -1}
	}
	return id, true
}

func (c *checker) setupOnTheFly() {
	if len(c.s.Fairness) != 0 || len(c.s.Temporal) == 0 {
		return
	}
	for _, p := range c.s.Temporal {
		b := makeBranch(c.s.ToLTL(p.Node, true))
		if len(b.ae) > 0 || len(b.ea) > 0 {
			continue
		}
		l := &liveness{c: c, b: b, ids: map[pnode]int32{}, vals: map[int32][]value.Value{}, w: &eval.Worker{}}
		l.t = buildTableau(b.tab)
		c.otf = append(c.otf, &onTheFly{l: l, name: p.Name, at: map[int32][]int32{}, parent: map[int32]pedgeFrom{}, exp: map[int32]bool{}})
	}
}

func (o *onTheFly) finalNode(n int32) bool {
	tn := o.l.t.nodes[n]
	if len(tn.next) != 0 {
		return false
	}
	for _, f := range tn.fulfilled {
		if !f {
			return false
		}
	}
	return true
}

// expanded is called when state i has been expanded (its edges are recorded).
func (c *checker) otfExpanded(i int32) {
	for _, o := range c.otf {
		if i < int32(c.initCnt) {
			for _, n := range o.l.t.init {
				if o.l.stateLits(n, i) {
					o.add(pnode{i, int32(n)}, -1, -1)
				}
			}
		}
		o.exp[i] = true
		work := append([]int32(nil), o.at[i]...)
		for len(work) > 0 {
			id := work[0]
			work = work[1:]
			p := o.l.nodes[id]
			if !o.exp[p.s] {
				continue
			}
			tn := o.l.t.nodes[p.n]
			step := func(t int32, action int32) {
				if !o.l.actionLits(int(p.n), p.s, t) {
					return
				}
				for _, m := range tn.succ {
					if o.l.stateLits(m, t) {
						if nid, isNew := o.add(pnode{t, int32(m)}, id, action); isNew {
							work = append(work, nid)
						}
					}
				}
			}
			for _, e := range c.succEdges(p.s) {
				step(e.to, e.action)
			}
			step(p.s, -1)
		}
		for _, id := range o.at[i] {
			if o.finalNode(o.l.nodes[id].n) {
				c.stop(&Result{Status: StatusLiveness, Name: o.name, LoopTo: -1, Trace: o.trace(id)})
			}
		}
	}
}

func (o *onTheFly) trace(id int32) []Step {
	var rev []Step
	for id >= 0 {
		p := o.l.nodes[id]
		par := o.parent[id]
		st := Step{State: o.l.state(p.s)}
		if par.from >= 0 && par.action >= 0 {
			st.Action = o.l.c.s.Actions[par.action]
		}
		if par.from >= 0 && par.action < 0 && o.l.nodes[par.from].s == p.s {
			id = par.from
			continue
		}
		rev = append(rev, st)
		id = par.from
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}
