// Package check explores the state space of a specification.
package check

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/value"
)

// Status values, as everystate's -json output names them.
const (
	StatusOK             = "ok"
	StatusInvariant      = "invariant"
	StatusInvariantInit  = "invariant-init"
	StatusDeadlock       = "deadlock"
	StatusError          = "error"
	StatusIncomplete     = "incomplete"
	StatusLiveness       = "liveness"
	StatusAssumption     = "assumption"
	StatusActionProperty = "action-property"
	// StatusStateLimit is goat's own: the search stopped at Options.MaxStates distinct states.
	StatusStateLimit = "state-limit"
)

// Options control a check.
type Options struct {
	// Workers is the number of search threads (0 or 1: sequential).
	Workers int
	// NoDeadlock disables deadlock checking (the -deadlock flag).
	NoDeadlock bool
	// Progress, if set, is called periodically with the statistics so far.
	Progress func(Stats)
	// OnLiveness, if set, is called before temporal properties are checked on the complete
	// state graph.
	OnLiveness func(Stats)
	// OnTemporalProgress, if set, is called at the end of a search of a specification with
	// temporal properties (TLC prints a progress line there).
	OnTemporalProgress func(Stats)
	// OnPartialLiveness, if set, is called before temporal properties are checked on the part of
	// the state graph explored so far (expanded is the number of expanded states).
	OnPartialLiveness func(expanded int64)
	// OnLivenessDone, if set, is called when a temporal check finishes without a violation.
	OnLivenessDone func()
	// LnCheck is when temporal properties are checked: "default" (periodically and at the end),
	// "final" or "off".
	LnCheck string
	// LnFirst is the number of expanded states at the first periodic check (default 65536).
	LnFirst int64
	// Dump, if set, receives the state graph (the search is then sequential).
	Dump *Dump
	// OnInitDone, if set, is called when the initial states have been computed.
	OnInitDone func(distinct int64)
	// MaxStates, if positive, stops the search once this many distinct states are found.
	MaxStates int64
}

// checkLimit stops the search when it has found Options.MaxStates distinct states.
func (c *checker) checkLimit() {
	if c.opts.MaxStates > 0 && int64(len(c.states)) >= c.opts.MaxStates {
		c.stop(&Result{Status: StatusStateLimit, Message: fmt.Sprintf("The search stopped at the limit of %d distinct states.", c.opts.MaxStates)})
	}
}

// Stats are search statistics.
type Stats struct {
	Generated int64
	Distinct  int64
	Queue     int64
	Depth     int64
}

// Step is one state of a trace and the action that led to it (nil for an initial state).
type Step struct {
	Action *eval.Action
	State  []value.Value
	// Loop marks the closing step of a liveness counterexample (back to Result.LoopTo).
	Loop bool
}

// Result is the outcome of a check.
type Result struct {
	Status string
	// Name is the violated invariant or property.
	Name string
	// Message describes an error.
	Message string
	// ErrorKind distinguishes errors: "eval" (evaluation error in a state), "assert",
	// "invariant-eval" (an invariant could not be evaluated), "init-eval".
	ErrorKind string
	// Where names what was being evaluated when an evaluation error happened.
	Where string
	Stats
	Trace []Step
	// LoopTo is the index (1-based) of the state a liveness counterexample loops back to.
	LoopTo int
	// Outdegree statistics of the complete state graph.
	OutAvg, OutMin, OutMax, OutP95 int64
	// InitStates is the number of distinct initial states.
	InitStates int64
	// InitDone reports whether initial states were computed completely.
	InitDone bool
	// LiveChecked reports that temporal properties were checked on the state graph.
	LiveChecked bool
	// OutDegKnown reports that the outdegree statistics cover at least one expanded state.
	OutDegKnown bool
	// Mode is "simulate" for a random simulation; Sim holds its statistics.
	Mode string
	Sim  *SimStats
}

type stateRec struct {
	off    int64
	n      int32
	parent int32
	action int32
	level  int32
}

type checker struct {
	s        *eval.Spec
	store    store
	opts     Options
	states   []stateRec
	seen     map[uint64]int32
	queue    []int32
	qhead    int
	gen      int64
	depth    int64
	outdeg   []int32
	w        *eval.Worker
	initCnt  int64
	initDone bool
	invs     []eval.Pred

	scratch   []byte
	dump      *dumper
	ids       []uint64 // fingerprints by state index (for -dump)
	live      bool
	nextLive  int64
	expanded  []bool
	otf       []*onTheFly
	edges     []liveEdge
	edgeStart []int64
	edgeCnt   []int32
	// exclusive, if set, runs f with the parallel workers paused and strings thawed.
	exclusive func(f func())
}

// checkActions checks the implied actions ([][A]_v properties) on a step.
func (c *checker) checkActions(cur, next []value.Value, from int32, action int) {
	for _, p := range c.s.ImpliedActions {
		ok := func() (ok bool) {
			defer func() {
				if r := recover(); r != nil {
					ve, isVE := r.(*value.Error)
					if !isVE {
						panic(r)
					}
					c.stop(evalError(ve, "pred-eval", "property "+p.Name, c.trace(from)))
				}
			}()
			return boolVal(c.s.EvalAction(p.Node, c.w, cur, next))
		}()
		if !ok {
			tr := append(c.trace(from), Step{Action: c.s.Actions[action], State: next})
			c.stop(&Result{Status: StatusActionProperty, Name: p.Name, Trace: tr})
		}
	}
}

func (c *checker) fp(st []value.Value) uint64 { return c.fpWith(c.w, st) }

func (c *checker) fpWith(w *eval.Worker, st []value.Value) uint64 {
	if c.s.View != nil {
		return value.FP(c.s.Eval(c.s.View, w, st))
	}
	if len(c.s.Perms) > 0 {
		st = c.canonical(st)
	}
	h := value.Seed
	for _, v := range st {
		h = value.Fingerprint(h, v)
	}
	return h
}

// canonical returns the smallest of the states symmetric to st.
func (c *checker) canonical(st []value.Value) []value.Value {
	best := st
	for _, p := range c.s.Perms {
		cand := make([]value.Value, len(st))
		for i, v := range st {
			cand[i] = value.Permute(v, p)
		}
		for i := range cand {
			if d := value.Compare(cand[i], best[i]); d != 0 {
				if d < 0 {
					best = cand
				}
				break
			}
		}
	}
	return best
}

func (c *checker) stats() Stats {
	return Stats{Generated: c.gen, Distinct: int64(len(c.states)), Queue: int64(len(c.queue) - c.qhead), Depth: c.depth}
}

func (c *checker) trace(i int32) []Step {
	var out []Step
	for i >= 0 {
		r := c.states[i]
		var a *eval.Action
		if r.action >= 0 {
			a = c.s.Actions[r.action]
		}
		out = append(out, Step{Action: a, State: c.load(i)})
		i = r.parent
	}
	for l, r := 0, len(out)-1; l < r; l, r = l+1, r-1 {
		out[l], out[r] = out[r], out[l]
	}
	return out
}

// errStop ends the search with a result.
type errStop struct{ r *Result }

func (e *errStop) Error() string { return e.r.Status }

func (c *checker) stop(r *Result) {
	r.Stats = c.stats()
	if len(c.outdeg) > 0 {
		r.OutAvg, r.OutMin, r.OutMax, r.OutP95 = outdegree(c.outdeg)
		r.OutDegKnown = true
	}
	panic(&errStop{r})
}

// evalError is the result of an evaluation error: in a predicate checked on states
// (kind "pred-eval"), in computing states ("init-eval", "eval"), or in simulation.
func evalError(e *value.Error, kind, where string, tr []Step) *Result {
	msg := e.Located()
	if kind == "pred-eval" {
		msg = "Evaluating " + where + " failed.\n" + msg
	}
	return &Result{Status: StatusError, Message: msg, ErrorKind: kind, Where: where, Trace: tr}
}

// assertError is the result of a failed Assert.
func assertError(e *eval.AssertError, kind, where string, tr []Step) *Result {
	if kind == "pred-eval" {
		return &Result{Status: StatusError, Message: "Evaluating " + where + " failed.\n" + e.Msg, ErrorKind: kind, Where: where, Trace: tr}
	}
	return &Result{Status: StatusError, Message: e.Msg, ErrorKind: "assert", Trace: tr}
}

// evalPred evaluates a predicate, turning evaluation errors into results.
func (c *checker) holds(p eval.Pred, st []value.Value, trace func() []Step, what string) bool {
	var ok bool
	func() {
		defer func() {
			if r := recover(); r != nil {
				switch e := r.(type) {
				case *value.Error:
					c.stop(evalError(e, "pred-eval", what+" "+p.Name, trace()))
				case *eval.AssertError:
					c.stop(assertError(e, "pred-eval", what+" "+p.Name, trace()))
				}
				panic(r)
			}
		}()
		v := c.s.Eval(p.Node, c.w, st)
		b, isB := v.(value.Bool)
		if !isB {
			p.NotBoolean(v)
		}
		ok = bool(b)
	}()
	return ok
}

// Check runs the model checker.
func Check(ctx context.Context, s *eval.Spec, opts Options) (res *Result, err error) {
	c := &checker{s: s, opts: opts, seen: map[uint64]int32{}, w: &eval.Worker{}}
	s.Stats = func() eval.Stats {
		st := c.stats()
		return eval.Stats{Generated: st.Generated, Distinct: st.Distinct, Queue: st.Queue, Diameter: st.Depth}
	}
	defer func() {
		if r := recover(); r != nil {
			var es *errStop
			if e, ok := r.(error); ok && errors.As(e, &es) {
				res = es.r
				res.InitStates = c.initCnt
				res.InitDone = c.initDone
				return
			}
			panic(r)
		}
	}()
	deadlock := s.CheckDeadlock && !opts.NoDeadlock
	c.dumpStart()
	defer c.dumpEnd()
	c.live = len(s.Temporal) > 0 && opts.LnCheck != "off"
	c.nextLive = opts.LnFirst
	if c.nextLive <= 0 {
		c.nextLive = 65536
	}
	if opts.LnCheck == "final" {
		c.nextLive = -1
	}
	c.setupOnTheFly()
	c.invs = append(append([]eval.Pred(nil), s.Invariants...), s.ImpliedInvariants...)

	// initial states
	c.w.Level = 1
	func() {
		defer func() {
			if r := recover(); r != nil {
				if ve, ok := r.(*value.Error); ok {
					c.stop(evalError(ve, "init-eval", "", nil))
				}
				if ae, ok := r.(*eval.AssertError); ok {
					c.stop(assertError(ae, "init-eval", "", nil))
				}
				panic(r)
			}
		}()
		s.InitStates(c.w, func(st []value.Value) bool {
			c.gen++
			for _, p := range s.Constraints {
				if !c.holds(p, st, func() []Step { return nil }, "constraint") {
					return true
				}
			}
			enc, f := c.encode(st)
			if _, dup := c.seen[f]; dup {
				return true
			}
			idx := c.addState(enc, -1, -1, 1)
			c.seen[f] = idx
			if c.dump != nil {
				c.ids = append(c.ids, f)
				c.dumpNode(idx, st, true)
			}
			c.depth = 1
			c.queue = append(c.queue, idx)
			for _, p := range c.invs {
				if !c.holds(p, st, func() []Step { return c.trace(idx) }, "invariant") {
					c.stop(&Result{Status: StatusInvariantInit, Name: p.Name, Trace: c.trace(idx)})
				}
			}
			return true
		})
	}()
	c.initCnt = int64(len(c.states))
	c.initDone = true
	if opts.OnInitDone != nil {
		opts.OnInitDone(c.initCnt)
	}

	if opts.Workers > 1 && !orderDependent(s) && len(c.otf) == 0 && c.dump == nil {
		if !c.live && os.Getenv("GOAT_COMMITTER") == "" {
			return c.runLevels(ctx, deadlock)
		}
		return c.runParallel(ctx, deadlock)
	}
	c.w.NoCopy = true
	var (
		i, idx   int32
		cur      stateRec
		curVals  []value.Value
		succ     int
		newCount int32
		ai       int
		a        *eval.Action
	)
	useArena := !orderDependent(s)
	if useArena {
		curVals = make([]value.Value, len(s.Vars))
	}
	trI := func() []Step { return c.trace(i) }
	trIdx := func() []Step { return c.trace(idx) }
	cb := func(next []value.Value) bool {
		c.gen++
		succ++
		for _, p := range s.ActionConstraints {
			if !boolVal(s.EvalAction(p.Node, c.w, curVals, next)) {
				return true
			}
		}
		c.w.Level = int64(cur.level + 1)
		defer func() { c.w.Level = int64(cur.level) }()
		for _, p := range s.Constraints {
			if !c.holds(p, next, trI, "constraint") {
				return true
			}
		}
		enc, f := c.encode(next)
		if old, dup := c.seen[f]; dup {
			c.recordEdge(i, old, int32(ai))
			c.dumpEdge(i, old, ai)
			c.checkActions(curVals, next, i, ai)
			return true
		}
		idx = c.addState(enc, i, int32(ai), cur.level+1)
		c.seen[f] = idx
		if c.dump != nil {
			c.ids = append(c.ids, f)
			c.dumpEdge(i, idx, ai)
			c.dumpNode(idx, next, false)
		}
		c.recordEdge(i, idx, int32(ai))
		newCount++
		if int64(cur.level+1) > c.depth {
			c.depth = int64(cur.level + 1)
		}
		for _, p := range c.invs {
			if !c.holds(p, next, trIdx, "invariant") {
				c.stop(&Result{Status: StatusInvariant, Name: p.Name, Trace: c.trace(idx)})
			}
		}
		c.checkActions(curVals, next, i, ai)
		c.queue = append(c.queue, idx)
		return true
	}
	expand := func() {
		defer func() {
			if r := recover(); r != nil {
				switch e := r.(type) {
				case *value.Error:
					c.stop(evalError(e, "eval", a.Name, c.trace(i)))
				case *eval.AssertError:
					c.stop(assertError(e, "eval", "", c.trace(i)))
				case *eval.Incomplete:
					c.stop(&Result{Status: StatusIncomplete, Message: e.Error(), Trace: c.trace(i)})
				}
				panic(r)
			}
		}()
		s.Successors(c.w, a, curVals, cb)
	}
	for c.qhead < len(c.queue) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c.checkLimit()
		i = c.queue[c.qhead]
		c.qhead++
		cur = c.states[i]
		if useArena {
			c.w.Arena.Reset()
			r := &c.states[i]
			c.w.Arena.DecodeStateIn(c.store.get(r.off, r.n), curVals)
		} else {
			curVals = c.load(i)
		}
		c.w.Level = int64(cur.level)
		succ = 0
		newCount = 0
		for ai, a = range s.Actions {
			expand()
		}
		c.outdeg = append(c.outdeg, newCount)
		if succ == 0 && deadlock {
			c.stop(&Result{Status: StatusDeadlock, Trace: c.trace(i)})
		}
		if len(c.otf) > 0 {
			c.otfExpanded(i)
		}
		c.expandedState(i)
	}
	return c.finish(), nil
}

func boolVal(v value.Value) bool {
	b, ok := v.(value.Bool)
	if !ok {
		value.Fail("An action constraint is not a boolean.")
	}
	return bool(b)
}

func outdegree(d []int32) (avg, mn, mx, p95 int64) {
	if len(d) == 0 {
		return 0, 0, 0, 0
	}
	s := append([]int32(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	var sum int64
	for _, x := range s {
		sum += int64(x)
	}
	avg = int64(float64(sum)/float64(len(s)) + 0.5)
	mn, mx = int64(s[0]), int64(s[len(s)-1])
	idx := int(float64(len(s))*0.95+0.5) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(s) {
		idx = len(s) - 1
	}
	p95 = int64(s[idx])
	return
}
