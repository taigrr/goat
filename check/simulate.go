package check

import (
	"context"
	"math"
	"math/rand/v2"

	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/value"
)

// SimOptions configure a random simulation (-simulate).
type SimOptions struct {
	// Num is the number of behaviours to generate (0: until a violation is found).
	Num int64
	// Depth is the maximal number of states of a behaviour.
	Depth int
	// Seed and Aril select the random choices; the same pair repeats the run.
	Seed, Aril int64
	NoDeadlock bool
	// Workers is the number of goroutines generating behaviours (0 or 1: sequential).
	Workers int
	// OnInitDone is called when the initial states have been computed.
	OnInitDone func(distinct int64)
}

// SimStats are the statistics of a simulation.
type SimStats struct {
	Traces     int64
	States     int64 // states checked (initial states once, then every state of every behaviour)
	MaxDepth   int64
	MeanLen    int64
	VarLen     int64
	StdDevLen  int64
	Seed, Aril int64
}

// Simulate generates random behaviours of the specification and checks them. Behaviour i draws
// its choices from its own stream, derived from (Seed, Aril, i), so the behaviours, the reported
// violation (the one of the lowest index) and the statistics do not depend on Workers.
func Simulate(ctx context.Context, s *eval.Spec, opts SimOptions) (res *Result, sim *SimStats, err error) {
	c := newSimChecker(s)
	sim = &SimStats{Seed: opts.Seed, Aril: opts.Aril}
	var lens []float64
	defer func() {
		if r := recover(); r != nil {
			es, ok := r.(*errStop)
			if !ok {
				panic(r)
			}
			res = es.r
		}
		finishSim(sim, lens)
		if res != nil {
			res.Mode = "simulate"
			res.Generated, res.Distinct, res.Queue = sim.States, -1, -1
			res.Depth = sim.MaxDepth
			if n := int64(len(res.Trace)); n > res.Depth {
				res.Depth = n
			}
			res.Sim = sim
			res.InitDone = true
		}
	}()
	var inits [][]value.Value
	catchEval(c, nil, func() {
		s.InitStates(c.w, func(st []value.Value) bool {
			for _, p := range s.Constraints {
				if !c.holds(p, st, func() []Step { return nil }, "constraint") {
					return true
				}
			}
			inits = append(inits, st)
			return true
		})
	})
	sim.States = int64(len(inits))
	if opts.OnInitDone != nil {
		opts.OnInitDone(int64(len(inits)))
	}
	if len(inits) == 0 {
		return &Result{Status: StatusOK}, sim, nil
	}
	g := &simGen{s: s, inits: inits, opts: opts, deadlock: s.CheckDeadlock && !opts.NoDeadlock, depth: opts.Depth}
	if g.depth <= 0 {
		g.depth = defaultSimDepth
	}
	commit := func(b behaviour) bool {
		sim.States += b.states
		if b.res != nil {
			panic(&errStop{b.res})
		}
		lens = append(lens, float64(b.length-1))
		sim.MaxDepth = max(sim.MaxDepth, int64(b.length))
		return true
	}
	if opts.Workers > 1 && !s.OrderDependent() {
		err = g.runParallel(ctx, commit)
	} else {
		for n := int64(0); opts.Num == 0 || n < opts.Num; n++ {
			if ctx.Err() != nil {
				return nil, sim, ctx.Err()
			}
			commit(g.behaviour(c, n))
		}
	}
	if err != nil {
		return nil, sim, err
	}
	return &Result{Status: StatusOK}, sim, nil
}

const defaultSimDepth = 100

func newSimChecker(s *eval.Spec) *checker {
	c := &checker{s: s, seen: map[uint64]int32{}, w: &eval.Worker{}}
	c.invs = append(append([]eval.Pred(nil), s.Invariants...), s.ImpliedInvariants...)
	return c
}

// simGen generates the behaviours of a simulation.
type simGen struct {
	s        *eval.Spec
	inits    [][]value.Value
	opts     SimOptions
	deadlock bool
	depth    int
}

// behaviour is the outcome of one random behaviour.
type behaviour struct {
	length int   // states of the behaviour
	states int64 // steps taken (states checked)
	res    *Result
}

func (g *simGen) stream(idx int64) *rand.Rand {
	return rand.New(rand.NewPCG(uint64(g.opts.Seed), uint64(g.opts.Aril)^simMix(uint64(idx))))
}

func simMix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// behaviour generates and checks behaviour idx.
func (g *simGen) behaviour(c *checker, idx int64) (b behaviour) {
	s := g.s
	rng := g.stream(idx)
	var tr []Step
	defer func() {
		if r := recover(); r != nil {
			es, ok := r.(*errStop)
			if !ok {
				panic(r)
			}
			b.res = es.r
		}
	}()
	init := g.inits[rng.IntN(len(g.inits))]
	tr = append(tr, Step{State: init})
	for _, p := range c.invs {
		if !c.holds(p, init, func() []Step { return tr }, "invariant") {
			c.stop(&Result{Status: StatusInvariant, Name: p.Name, Trace: tr})
		}
	}
	type cand struct {
		st []value.Value
		ai int
	}
	seen := map[uint64]int{c.fp(init): 0}
	for len(tr) <= g.depth {
		cur := tr[len(tr)-1].State
		var cands []cand
		anySucc := false
		for ai, a := range s.Actions {
			catchEval(c, tr, func() {
				s.Successors(c.w, a, cur, func(next []value.Value) bool {
					anySucc = true
					for _, p := range s.ActionConstraints {
						if !boolVal(s.EvalAction(p.Node, c.w, cur, next)) {
							return true
						}
					}
					for _, p := range s.Constraints {
						if !c.holds(p, next, func() []Step { return tr }, "constraint") {
							return true
						}
					}
					cands = append(cands, cand{next, ai})
					return true
				})
			})
		}
		if len(cands) == 0 {
			if !anySucc && g.deadlock {
				c.stop(&Result{Status: StatusDeadlock, Trace: tr})
			}
			break
		}
		pick := cands[rng.IntN(len(cands))]
		b.states++
		for _, p := range s.ImpliedActions {
			if !boolVal(s.EvalAction(p.Node, c.w, cur, pick.st)) {
				c.stop(&Result{Status: StatusActionProperty, Name: p.Name, Trace: append(tr, Step{Action: s.Actions[pick.ai], State: pick.st})})
			}
		}
		if stateEqual(cur, pick.st) {
			continue // a stuttering step is left out of the behaviour
		}
		step := Step{Action: s.Actions[pick.ai], State: pick.st}
		f := c.fp(pick.st)
		if loop, again := seen[f]; again {
			if len(s.Temporal) > 0 {
				checkLasso(s, tr, step, loop)
			}
			break
		}
		tr = append(tr, step)
		seen[f] = len(tr) - 1
		for _, p := range c.invs {
			if !c.holds(p, pick.st, func() []Step { return tr }, "invariant") {
				c.stop(&Result{Status: StatusInvariant, Name: p.Name, Trace: tr})
			}
		}
	}
	b.length = len(tr)
	return b
}

func stateEqual(a, b []value.Value) bool {
	for i := range a {
		if !value.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func catchEval(c *checker, tr []Step, f func()) {
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case *value.Error:
				c.stop(evalError(e, "eval", "", tr))
			case *eval.AssertError:
				c.stop(&Result{Status: StatusError, Message: e.Msg, ErrorKind: "assert", Trace: tr})
			case *eval.Incomplete:
				c.stop(&Result{Status: StatusIncomplete, Message: e.Error(), Trace: tr})
			}
			panic(r)
		}
	}()
	f()
}

func finishSim(sim *SimStats, lens []float64) {
	sim.Traces = int64(len(lens))
	if len(lens) == 0 {
		return
	}
	var sum float64
	for _, l := range lens {
		sum += l
	}
	mean := sum / float64(len(lens))
	var v float64
	for _, l := range lens {
		v += (l - mean) * (l - mean)
	}
	v /= float64(len(lens))
	sim.MeanLen, sim.VarLen, sim.StdDevLen = int64(math.Round(mean)), int64(math.Round(v)), int64(math.Round(math.Sqrt(v)))
}

// checkLasso checks the temporal properties on the behaviour tr followed by step, which returns
// to tr[loop], with a checker whose state graph is just that lasso.
func checkLasso(s *eval.Spec, tr []Step, step Step, loop int) {
	c := &checker{s: s, seen: map[uint64]int32{}, w: &eval.Worker{}, live: true}
	for i, st := range tr {
		enc, _ := c.encode(st.State)
		parent, action := int32(i-1), int32(-1)
		if st.Action != nil {
			action = actionIndex(s, st.Action)
		}
		c.addState(enc, parent, action, int32(i+1))
		if i > 0 {
			c.recordEdge(int32(i-1), int32(i), action)
		}
	}
	c.recordEdge(int32(len(tr)-1), int32(loop), actionIndex(s, step.Action))
	c.initCnt = 1
	r := c.finish()
	if r.Status != StatusOK {
		panic(&errStop{r})
	}
}

func actionIndex(s *eval.Spec, a *eval.Action) int32 {
	for i, x := range s.Actions {
		if x == a {
			return int32(i)
		}
	}
	return -1
}
