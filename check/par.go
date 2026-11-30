package check

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/taigrr/everystate-go/tla/eval"
	"github.com/taigrr/everystate-go/tla/value"
)

// The parallel search is speculative: worker goroutines expand the states of the queue ahead of
// a single committer, which replays exactly the sequential algorithm over their results (dedupe,
// numbering, invariant verdicts, stop conditions). The committer's order is the sequential
// order, so results, traces and statistics do not depend on the number of workers.

// failure is an evaluation error caught while precomputing, replayed by the committer.
type failure struct {
	val any // *value.Error, *eval.AssertError or *eval.Incomplete
}

type succ struct {
	enc      []byte
	fp       uint64
	ai       int32
	excluded bool // an action constraint or constraint is false
	known    bool // the fingerprint was already seen when the worker expanded the state
	// invariant verdict, computed only for states not yet seen: -2 not computed, -1 holds,
	// otherwise the index of the first invariant that is false.
	inv int16
	// implied action verdict (the step): -1 holds, otherwise the index of the failing one
	act int16
	err *succErr
}

// succErr holds the evaluation errors of a successor (rare).
type succErr struct {
	consErr  *failure // a constraint could not be evaluated
	consName string
	invErr   *failure
	invName  string
	actErr   *failure
	actName  string
}

var noErr = &succErr{}

func (sc *succ) rare() *succErr {
	if sc.err == nil {
		return noErr
	}
	return sc.err
}

func (sc *succ) errs() *succErr {
	if sc.err == nil {
		sc.err = &succErr{}
	}
	return sc.err
}

type expansion struct {
	succs []succ
	// err ends the expansion: an error in the next-state relation, after succs.
	err    *failure
	errAct string
	// fallback asks the committer to expand the state itself (order-dependent evaluation).
	fallback bool
}

type slot struct {
	it    qitem
	exp   *expansion
	ready atomic.Bool
}

type qitem struct {
	idx   int32
	pos   int64 // position in its level (level-synchronous search)
	level int32
	off   int64
	n     int32
}

const slotChunk = 1 << 14

// slots is an append-only array readable without locks while one goroutine appends.
type slots struct {
	chunks [1 << 17]atomic.Pointer[[slotChunk]slot]
	n      atomic.Int64
}

func (q *slots) at(i int64) *slot {
	return &q.chunks[i/slotChunk].Load()[i%slotChunk]
}

func (q *slots) push(it qitem) {
	i := q.n.Load()
	c := q.chunks[i/slotChunk].Load()
	if c == nil {
		c = new([slotChunk]slot)
		q.chunks[i/slotChunk].Store(c)
	}
	c[i%slotChunk].it = it
	q.n.Store(i + 1)
}

// free drops a consumed chunk.
func (q *slots) free(i int64) {
	if i%slotChunk == slotChunk-1 {
		q.chunks[i/slotChunk].Store(nil)
	}
}

type par struct {
	c       *checker
	q       slots
	next    atomic.Int64 // next queue position for workers to claim
	stop    atomic.Bool
	evalMu  sync.RWMutex // workers hold it shared; the committer exclusively for fallbacks
	seen    *fpSet
	levels  *minSet // level-synchronous search: claims of new states
	workers int
}

// fpSet is a sharded concurrent fingerprint set mapping to state indices.
type fpSet struct {
	shards [256]struct {
		mu sync.RWMutex
		m  map[uint64]int32
	}
}

func newFPSet() *fpSet {
	s := &fpSet{}
	for i := range s.shards {
		s.shards[i].m = map[uint64]int32{}
	}
	return s
}

func (s *fpSet) get(fp uint64) (int32, bool) {
	sh := &s.shards[fp>>56]
	sh.mu.RLock()
	v, ok := sh.m[fp]
	sh.mu.RUnlock()
	return v, ok
}

func (s *fpSet) has(fp uint64) bool {
	sh := &s.shards[fp>>56]
	sh.mu.RLock()
	_, ok := sh.m[fp]
	sh.mu.RUnlock()
	return ok
}

func (s *fpSet) put(fp uint64, idx int32) {
	sh := &s.shards[fp>>56]
	sh.mu.Lock()
	sh.m[fp] = idx
	sh.mu.Unlock()
}

func catch(f func()) (fl *failure) {
	defer func() {
		if r := recover(); r != nil {
			if r == value.ErrNewString {
				panic(r)
			}
			switch r.(type) {
			case *value.Error, *eval.AssertError, *eval.Incomplete:
				fl = &failure{val: r}
			default:
				panic(r)
			}
		}
	}()
	f()
	return nil
}

// expand precomputes the successors of one queue item.
func (p *par) expand(w *eval.Worker, it qitem) (exp *expansion) {
	c := p.c
	s := c.s
	exp = &expansion{succs: make([]succ, 0, 8)}
	w.NoCopy = true
	defer func() { w.NoCopy = false }()
	vals := value.DecodeState(c.store.get(it.off, it.n), len(s.Vars))
	defer func() {
		if r := recover(); r != nil {
			if r == value.ErrNewString {
				exp = &expansion{fallback: true}
				return
			}
			panic(r)
		}
	}()
	var ai int
	var act *eval.Action
	cb := func(next []value.Value) bool {
		defer func() { w.Level = int64(it.level) }()
		sc := succ{ai: int32(ai), inv: -2, act: -1}
		for _, pr := range s.ActionConstraints {
			if !boolVal(s.EvalAction(pr.Node, w, vals, next)) {
				sc.excluded = true
				exp.succs = append(exp.succs, sc)
				return true
			}
		}
		w.Level = int64(it.level + 1)
		for _, pr := range s.Constraints {
			ok, f := safeEval(s, pr.Node, w, next, nil)
			if f != nil {
				sc.errs().consErr, sc.errs().consName = f, pr.Name
				exp.succs = append(exp.succs, sc)
				panic(errHalt)
			}
			if !ok {
				sc.excluded = true
				exp.succs = append(exp.succs, sc)
				return true
			}
		}
		w.Scratch = value.EncodeState(w.Scratch[:0], next)
		if s.View == nil && len(s.Perms) == 0 {
			sc.fp = value.HashBytes(w.Scratch)
		} else {
			sc.fp = c.fpWith(w, next)
		}
		var known bool
		if p.levels != nil {
			known = !p.levels.claim(sc.fp, claimKey(it.level, it.pos, len(exp.succs)))
		} else {
			known = p.seen.has(sc.fp)
		}
		if known {
			sc.known = true
		} else {
			sc.inv = -1
			for k, pr := range c.invs {
				ok, f := safeEval(s, pr.Node, w, next, nil)
				if f != nil {
					sc.errs().invErr, sc.errs().invName, sc.inv = f, pr.Name, int16(k)
					break
				}
				if !ok {
					sc.inv = int16(k)
					break
				}
			}
		}
		for k, pr := range s.ImpliedActions {
			ok, f := safeEval(s, pr.Node, w, vals, next)
			if f != nil {
				sc.errs().actErr, sc.errs().actName, sc.act = f, pr.Name, int16(k)
				break
			}
			if !ok {
				sc.act = int16(k)
				break
			}
		}
		if !sc.known || sc.act >= 0 {
			sc.enc = append([]byte(nil), w.Scratch...)
		}
		exp.succs = append(exp.succs, sc)
		return true
	}
	run := func() { s.Successors(w, act, vals, cb) }
	for ai, act = range s.Actions {
		a := act
		w.Level = int64(it.level)
		fl := catch(run)
		if fl != nil {
			if fl.val == errHaltVal {
				return exp
			}
			exp.err, exp.errAct = fl, a.Name
			return exp
		}
	}
	return exp
}

var errHaltVal any = &value.Error{Msg: "halt"}
var errHalt = errHaltVal

func predBool(v value.Value) bool {
	b, ok := v.(value.Bool)
	if !ok {
		value.Fail("not a boolean")
	}
	return bool(b)
}

const batch = 8

func (p *par) worker(id int) {
	w := &eval.Worker{}
	idle := 0
	for !p.stop.Load() {
		pos := p.next.Load()
		n := p.q.n.Load()
		if pos >= n {
			idle++
			if idle < 64 {
				runtime.Gosched()
			} else {
				time.Sleep(20 * time.Microsecond)
			}
			continue
		}
		end := min(pos+batch, n)
		if !p.next.CompareAndSwap(pos, end) {
			continue
		}
		idle = 0
		p.evalMu.RLock()
		for i := pos; i < end; i++ {
			sl := p.q.at(i)
			sl.exp = p.expand(w, sl.it)
			sl.ready.Store(true)
		}
		p.evalMu.RUnlock()
	}
}

func (p *par) push(it qitem) { p.q.push(it) }

// usesOrderDependentOps reports whether parallel speculation would change results.
func orderDependent(s *eval.Spec) bool { return s.OrderDependent() }

// defaultWorkers is used when Options.Workers asks for all cores.
func defaultWorkers() int { return runtime.GOMAXPROCS(0) }

func (c *checker) stopFailure(f *failure, kind, where string, tr []Step) {
	switch e := f.val.(type) {
	case *value.Error:
		c.stop(&Result{Status: StatusError, Message: e.Msg, ErrorKind: kind, Where: where, Trace: tr})
	case *eval.AssertError:
		c.stop(&Result{Status: StatusError, Message: e.Msg, ErrorKind: "assert", Trace: tr})
	case *eval.Incomplete:
		c.stop(&Result{Status: StatusIncomplete, Message: e.Error(), Trace: tr})
	}
}

// runParallel is the committer of the parallel search.
func (c *checker) runParallel(ctx context.Context, deadlock bool) (*Result, error) {
	c.s.CompileAll()
	p := &par{c: c, seen: newFPSet(), workers: c.opts.Workers}
	value.SetFrozen(true)
	for f, idx := range c.seen {
		p.seen.put(f, idx)
	}
	for _, idx := range c.queue[c.qhead:] {
		r := c.states[idx]
		p.push(qitem{idx: idx, level: r.level, off: r.off, n: r.n})
	}
	var wg sync.WaitGroup
	for i := 0; i < p.workers; i++ {
		wg.Add(1)
		go func(id int) { defer wg.Done(); p.worker(id) }(i)
	}
	defer func() {
		p.stop.Store(true)
		wg.Wait()
		value.SetFrozen(false)
	}()
	var waited time.Duration
	fallbacks := 0
	start := time.Now()
	for pos := int64(0); ; pos++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if pos >= p.q.n.Load() {
			break
		}
		sl := p.q.at(pos)
		it := sl.it
		c.qhead++
		t0 := time.Now()
		for spins := 0; !sl.ready.Load(); spins++ {
			if spins > 100 {
				runtime.Gosched()
			}
		}
		waited += time.Since(t0)
		exp := sl.exp
		sl.exp = nil
		p.q.free(pos)
		if exp.fallback {
			fallbacks++
			exp = c.expandHere(p, it)
		}
		i := it.idx
		var newCount int32
		for _, sc := range exp.succs {
			c.gen++
			if sc.rare().consErr != nil {
				c.stopFailure(sc.rare().consErr, "pred-eval", "constraint "+sc.rare().consName, c.trace(i))
			}
			if sc.excluded {
				continue
			}
			if old, dup := p.seen.get(sc.fp); dup {
				c.recordEdge(i, old, sc.ai)
				c.replayAction(sc, i)
				continue
			}
			idx := c.addState(sc.enc, i, sc.ai, it.level+1)
			c.recordEdge(i, idx, sc.ai)
			p.seen.put(sc.fp, idx)
			newCount++
			if int64(it.level+1) > c.depth {
				c.depth = int64(it.level + 1)
			}
			if sc.rare().invErr != nil {
				c.stopFailure(sc.rare().invErr, "pred-eval", "invariant "+sc.rare().invName, c.trace(idx))
			}
			if sc.inv >= 0 {
				c.stop(&Result{Status: StatusInvariant, Name: c.invs[sc.inv].Name, Trace: c.trace(idx)})
			}
			c.replayAction(sc, i)
			c.queue = append(c.queue, idx)
			r := &c.states[idx]
			p.push(qitem{idx: idx, level: it.level + 1, off: r.off, n: r.n})
		}
		if exp.err != nil {
			c.stopFailure(exp.err, "eval", exp.errAct, c.trace(i))
		}
		c.outdeg = append(c.outdeg, newCount)
		if len(exp.succs) == 0 && deadlock {
			c.stop(&Result{Status: StatusDeadlock, Trace: c.trace(i)})
		}
	}
	if os.Getenv("EVERYSTATE_GO_PARDEBUG") != "" {
		fmt.Fprintf(os.Stderr, "par: waited %v, fallbacks %d, total %v\n", waited, fallbacks, time.Since(start))
	}
	return c.finish(), nil
}

func (c *checker) replayAction(sc succ, from int32) {
	if sc.rare().actErr != nil {
		c.stopFailure(sc.rare().actErr, "pred-eval", "property "+sc.rare().actName, c.trace(from))
	}
	if sc.act >= 0 {
		tr := append(c.trace(from), Step{Action: c.s.Actions[sc.ai], State: value.DecodeState(sc.enc, len(c.s.Vars))})
		c.stop(&Result{Status: StatusActionProperty, Name: c.s.ImpliedActions[sc.act].Name, Trace: tr})
	}
}

// expandHere expands a state on the committer, with the workers paused and new strings allowed.
func (c *checker) expandHere(p *par, it qitem) *expansion {
	p.evalMu.Lock()
	value.SetFrozen(false)
	exp := p.expand(c.w, it)
	value.SetFrozen(true)
	p.evalMu.Unlock()
	return exp
}

// safeEval evaluates a predicate on a state (next == nil) or a step, catching evaluation errors.
func safeEval(s *eval.Spec, n eval.Node, w *eval.Worker, st, next []value.Value) (ok bool, fl *failure) {
	defer func() {
		if r := recover(); r != nil {
			if r == value.ErrNewString {
				panic(r)
			}
			switch r.(type) {
			case *value.Error, *eval.AssertError, *eval.Incomplete:
				fl = &failure{val: r}
			default:
				panic(r)
			}
		}
	}()
	var v value.Value
	if next == nil {
		v = s.Eval(n, w, st)
	} else {
		v = s.EvalAction(n, w, st, next)
	}
	b, isB := v.(value.Bool)
	if !isB {
		value.Fail("A predicate is not a boolean: %s", value.String(v))
	}
	return bool(b), nil
}
