package check

import (
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/value"
)

// Parallel liveness: atoms are evaluated ahead of the (sequential) SCC search by a pool of
// workers, and the temporal properties are checked concurrently. A cell whose evaluation fails
// for any reason stays unknown and is evaluated again lazily, in the sequential order, so
// errors and results are those of the sequential search.

const (
	cellUnknown uint8 = iota
	cellTrue
	cellFalse
)

// atomChunk is the number of states a worker claims at a time.
const atomChunk = 256

type atomCache struct {
	idx map[*eval.LTL]int
	// cells[a] holds a state atom per state, or an action atom per edge followed by its
	// stuttering step per state.
	cells [][]uint8
	nEdge int
}

func cellOf(b bool) uint8 {
	if b {
		return cellTrue
	}
	return cellFalse
}

func collectAtoms(f *eval.LTL, idx map[*eval.LTL]int, out *[]*eval.LTL) {
	if f == nil {
		return
	}
	if f.Op == "atom" {
		if _, ok := idx[f]; !ok {
			idx[f] = len(*out)
			*out = append(*out, f)
		}
		return
	}
	for _, k := range f.Kids {
		collectAtoms(k, idx, out)
	}
}

func (l *liveness) atomList() (map[*eval.LTL]int, []*eval.LTL) {
	idx := map[*eval.LTL]int{}
	var atoms []*eval.LTL
	for _, n := range l.t.nodes {
		for _, a := range n.lits {
			collectAtoms(a, idx, &atoms)
		}
	}
	for _, g := range l.b.ae {
		collectAtoms(g, idx, &atoms)
	}
	for _, g := range l.b.ea {
		collectAtoms(g, idx, &atoms)
	}
	return idx, atoms
}

func tryAtom(s *eval.Spec, a *eval.LTL, w *eval.Worker, st, next []value.Value) (cell uint8) {
	defer func() {
		if recover() != nil {
			cell = cellUnknown
		}
	}()
	return cellOf(s.EvalAtom(a, w, st, next))
}

func tryLoad(c *checker, i int32) (st []value.Value) {
	defer func() {
		if recover() != nil {
			st = nil
		}
	}()
	return c.load(i)
}

// precompute fills the atom cache with the given number of workers (strings must be frozen).
func (l *liveness) precompute(workers int) {
	idx, atoms := l.atomList()
	if len(atoms) == 0 {
		return
	}
	c := l.c
	nStates := int32(len(c.states))
	nEdge := len(c.edges)
	cache := &atomCache{idx: idx, cells: make([][]uint8, len(atoms)), nEdge: nEdge}
	for i, a := range atoms {
		if a.Action {
			cache.cells[i] = make([]uint8, nEdge+int(nStates))
		} else {
			cache.cells[i] = make([]uint8, nStates)
		}
	}
	var next atomic.Int32
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := &eval.Worker{}
			for {
				lo := next.Add(atomChunk) - atomChunk
				if lo >= nStates {
					return
				}
				hi := min(lo+atomChunk, nStates)
				for s := lo; s < hi; s++ {
					l.precomputeState(cache, atoms, w, s)
				}
			}
		}()
	}
	wg.Wait()
	l.cache = cache
}

func (l *liveness) precomputeState(cache *atomCache, atoms []*eval.LTL, w *eval.Worker, s int32) {
	c := l.c
	st := tryLoad(c, s)
	if st == nil {
		return
	}
	var start int64 = -1
	var edges []liveEdge
	if int(s) < len(c.edgeStart) && c.edgeStart[s] >= 0 {
		start = c.edgeStart[s]
		edges = c.succEdges(s)
	}
	var targets [][]value.Value
	for i, a := range atoms {
		if !a.Action {
			cache.cells[i][s] = tryAtom(c.s, a, w, st, nil)
			continue
		}
		cache.cells[i][cache.nEdge+int(s)] = tryAtom(c.s, a, w, st, st)
		if targets == nil && len(edges) > 0 {
			targets = make([][]value.Value, len(edges))
			for k, e := range edges {
				targets[k] = tryLoad(c, e.to)
			}
		}
		for k := range edges {
			if targets[k] != nil {
				cache.cells[i][start+int64(k)] = tryAtom(c.s, a, w, st, targets[k])
			}
		}
	}
}

// cached returns a precomputed atom value on the step s -> t.
func (l *liveness) cached(a *eval.LTL, s, t int32) (bool, bool) {
	if l.cache == nil {
		return false, false
	}
	i, ok := l.cache.idx[a]
	if !ok {
		return false, false
	}
	cells := l.cache.cells[i]
	var cell uint8
	switch {
	case !a.Action:
		cell = cells[s]
	case s == t:
		cell = cells[l.cache.nEdge+int(s)]
	default:
		if int(s) >= len(l.c.edgeStart) || l.c.edgeStart[s] < 0 {
			return false, false
		}
		start := l.c.edgeStart[s]
		for k, e := range l.c.succEdges(s) {
			if e.to == t {
				cell = cells[start+int64(k)]
				break
			}
		}
	}
	if cell == cellUnknown {
		return false, false
	}
	return cell == cellTrue, true
}

// propResult is the outcome of checking one temporal property.
type propResult struct {
	res    *Result
	failed bool
}

func (c *checker) liveWorkers() int {
	return min(max(c.opts.Workers, 1), runtime.GOMAXPROCS(0)*4)
}

func (c *checker) checkProperty(p eval.Pred, partial bool, workers int) *Result {
	fair := c.s.FairnessLTL()
	neg := c.s.ToLTL(p.Node, true)
	phi := c.s.LTLAnd(append(append([]*eval.LTL(nil), fair...), neg)...)
	l := &liveness{c: c, b: makeBranch(phi), ids: map[pnode]int32{}, vals: map[int32][]value.Value{}, w: &eval.Worker{}, partial: partial}
	l.t = buildTableau(l.b.tab)
	if workers > 1 && !partial {
		l.precompute(workers)
	}
	v := l.find()
	if v == nil {
		return nil
	}
	tr, loop := l.toResult(l.counterexample(v))
	return &Result{Status: StatusLiveness, Name: p.Name, Trace: tr, LoopTo: loop}
}

// temporalParallel checks the properties concurrently with frozen strings; the first property
// (in order) that fails or panics is checked again sequentially to report exactly what the
// sequential search reports.
func (c *checker) temporalParallel(workers int) *Result {
	props := c.s.Temporal
	out := make([]propResult, len(props))
	per := max(workers/len(props), 1)
	sem := make(chan struct{}, workers)
	value.SetFrozen(true)
	var wg sync.WaitGroup
	for i := range props {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			defer func() {
				if recover() != nil {
					out[i].failed = true
				}
			}()
			out[i].res = c.checkProperty(props[i], false, per)
		}()
	}
	wg.Wait()
	value.SetFrozen(false)
	for i, r := range out {
		if r.failed {
			if res := c.checkProperty(props[i], false, 1); res != nil {
				return res
			}
			continue
		}
		if r.res != nil {
			return r.res
		}
	}
	return nil
}
