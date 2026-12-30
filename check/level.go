package check

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/value"
)

// Level-synchronous parallel search. Every level is expanded by all workers at once; a state
// first generated in the level is claimed in a concurrent set by the generator that comes first
// in the sequential order (smallest (parent position, successor index)), so the next level, the
// state numbering and every reported statistic are those of the one-worker search.

// A claim key orders the generators of a state as the sequential search meets them: level,
// position of the parent in its level, index of the successor.
func claimKey(level int32, pos int64, succ int) uint64 {
	return uint64(level)<<48 | uint64(pos)<<20 | uint64(succ)
}

// keyed states that were already there before the level-synchronous search started
const committedKey = 0

// minSet maps fingerprints to a committed state index or, during a level, the smallest claim.
type minSet struct {
	shards [1024]struct {
		mu sync.Mutex
		m  map[uint64]uint64
		_  [40]byte
	}
}

func newMinSet() *minSet {
	s := &minSet{}
	for i := range s.shards {
		s.shards[i].m = map[uint64]uint64{}
	}
	return s
}

func (s *minSet) shard(fp uint64) *struct {
	mu sync.Mutex
	m  map[uint64]uint64
	_  [40]byte
} {
	return &s.shards[fp>>54]
}

// claim records key for fp if it is new or smaller than the current claim; it reports whether
// key is (for now) the smallest.
func (s *minSet) claim(fp, key uint64) bool {
	sh := s.shard(fp)
	sh.mu.Lock()
	old, ok := sh.m[fp]
	win := !ok || key < old
	if win {
		sh.m[fp] = key
	}
	sh.mu.Unlock()
	return win
}

func (s *minSet) get(fp uint64) (uint64, bool) {
	sh := s.shard(fp)
	sh.mu.Lock()
	v, ok := sh.m[fp]
	sh.mu.Unlock()
	return v, ok
}

func (s *minSet) set(fp, v uint64) {
	sh := s.shard(fp)
	sh.mu.Lock()
	sh.m[fp] = v
	sh.mu.Unlock()
}

// event is the first thing that stops the search inside one parent's expansion.
type event struct {
	succ int // index in the expansion, or -1 for an event after all successors
}

type parentResult struct {
	exp     *expansion
	winners []int // indices of succs that are new states
	ev      *event
}

func (c *checker) runLevels(ctx context.Context, deadlock bool) (*Result, error) {
	s := c.s
	s.CompileAll()
	ms := newMinSet()
	for f := range c.seen {
		ms.set(f, committedKey)
	}
	c.seen = nil
	p := &par{c: c, levels: ms, workers: c.opts.Workers}
	value.SetFrozen(true)
	defer value.SetFrozen(false)

	writers := make([]*storeWriter, p.workers)
	for i := range writers {
		writers[i] = &storeWriter{}
	}
	evalWorkers := make([]*eval.Worker, p.workers)
	for i := range evalWorkers {
		evalWorkers[i] = &eval.Worker{}
	}
	frontier := make([]qitem, 0, len(c.queue)-c.qhead)
	for i, idx := range c.queue[c.qhead:] {
		r := c.states[idx]
		frontier = append(frontier, qitem{idx: idx, pos: int64(i), level: r.level, off: r.off, n: r.n})
	}
	var phase [4]time.Duration
	for len(frontier) > 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c.checkLimit()
		if frontier[0].level >= 1<<15 || len(frontier) >= 1<<27 {
			return c.levelFallback(ctx, deadlock, ms, frontier)
		}
		results := make([]parentResult, len(frontier))
		var fallback atomic.Bool
		var next atomic.Int64
		var wg sync.WaitGroup
		const chunk = 32
		work := func(fn func(w, i int)) {
			next.Store(0)
			for w := 0; w < p.workers; w++ {
				wg.Add(1)
				go func(w int) {
					defer wg.Done()
					for {
						start := int(next.Add(chunk)) - chunk
						if start >= len(frontier) || ctx.Err() != nil {
							return
						}
						for i := start; i < min(start+chunk, len(frontier)); i++ {
							fn(w, i)
						}
					}
				}(w)
			}
			wg.Wait()
		}
		t0 := time.Now()
		// phase 1: expand and claim
		work(func(w, i int) {
			exp := p.expand(evalWorkers[w], frontier[i])
			if exp.fallback {
				fallback.Store(true)
			}
			results[i].exp = exp
		})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if fallback.Load() {
			// a new string would be interned: undo this level's claims and continue with the
			// committer-based search, which handles that deterministically
			return c.levelFallback(ctx, deadlock, ms, frontier)
		}
		t1 := time.Now()
		// phase 2: winners and events (in sequential order inside each parent)
		work(func(_, i int) {
			r := &results[i]
			for k, sc := range r.exp.succs {
				if sc.rare().consErr != nil {
					r.ev = &event{succ: k}
					return
				}
				if sc.excluded {
					continue
				}
				win := false
				if !sc.known {
					v, _ := ms.get(sc.fp)
					win = v == claimKey(frontier[i].level, frontier[i].pos, k)
				}
				if win {
					r.winners = append(r.winners, k)
					if sc.rare().invErr != nil || sc.inv >= 0 {
						r.ev = &event{succ: k}
						return
					}
				}
				if sc.rare().actErr != nil || sc.act >= 0 {
					r.ev = &event{succ: k}
					return
				}
			}
			if r.exp.err != nil || (len(r.exp.succs) == 0 && deadlock) {
				r.ev = &event{succ: -1}
			}
		})
		t2 := time.Now()
		// phase 3 (sequential): numbering, up to the first event
		stopAt := -1
		for i := range results {
			if results[i].ev != nil {
				stopAt = i
				break
			}
		}
		last := len(frontier)
		if stopAt >= 0 {
			last = stopAt + 1
		}
		base := int32(len(c.states))
		count := 0
		for i := 0; i < last; i++ {
			count += len(results[i].winners)
		}
		c.states = append(c.states, make([]stateRec, count)...)
		offs := make([]int32, last+1)
		for i := 0; i < last; i++ {
			offs[i+1] = offs[i] + int32(len(results[i].winners))
		}
		// phase 4: store the new states (parallel), mark them committed
		nextLevel := make([]qitem, count)
		var wg2 sync.WaitGroup
		var nexti atomic.Int64
		for w := 0; w < p.workers; w++ {
			wg2.Add(1)
			go func(sw *storeWriter) {
				defer wg2.Done()
				var local []byte
				for {
					start := int(nexti.Add(64)) - 64
					if start >= last {
						return
					}
					for i := start; i < min(start+64, last); i++ {
						r := &results[i]
						par := frontier[i]
						local = local[:0]
						for _, k := range r.winners {
							local = append(local, r.exp.succs[k].enc...)
						}
						var off0 int64
						if len(local) > 0 {
							off0 = c.store.addW(sw, local)
						}
						pos := int64(0)
						for j, k := range r.winners {
							sc := &r.exp.succs[k]
							idx := base + offs[i] + int32(j)
							off := off0 + pos
							pos += int64(len(sc.enc))
							c.states[idx] = stateRec{off: off, n: int32(len(sc.enc)), parent: par.idx, action: sc.ai, level: par.level + 1}
							nextLevel[offs[i]+int32(j)] = qitem{idx: idx, pos: int64(offs[i] + int32(j)), level: par.level + 1, off: off, n: int32(len(sc.enc))}
						}
					}
				}
			}(writers[w])
		}
		wg2.Wait()
		t3 := time.Now()
		phase[0] += t1.Sub(t0)
		phase[1] += t2.Sub(t1)
		phase[2] += t3.Sub(t2)
		// statistics
		for i := 0; i < last; i++ {
			r := &results[i]
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if c.opts.MaxStates > 0 && int64(base+offs[i]) >= c.opts.MaxStates {
				// the sequential search stops before expanding frontier[i]
				c.states = c.states[:base+offs[i]]
				for _, it := range nextLevel[:offs[i]] {
					c.queue = append(c.queue, it.idx)
				}
				c.checkLimit()
			}
			c.qhead++
			if i == stopAt {
				return c.levelEvent(r, frontier, i, base+offs[i], nextLevel[:offs[i+1]]), nil
			}
			c.gen += int64(len(r.exp.succs))
			c.outdeg = append(c.outdeg, int32(len(r.winners)))
			if len(r.winners) > 0 && int64(frontier[i].level+1) > c.depth {
				c.depth = int64(frontier[i].level + 1)
			}
		}
		for _, it := range nextLevel {
			c.queue = append(c.queue, it.idx)
		}
		frontier = nextLevel
		phase[3] += time.Since(t3)
	}
	if os.Getenv("GOAT_PARDEBUG") != "" {
		fmt.Fprintf(os.Stderr, "levels: expand %v, winners %v, store %v, rest %v\n", phase[0], phase[1], phase[2], phase[3])
	}
	return c.finish(), nil
}

// levelEvent reproduces the sequential search's stop inside the expansion of frontier[i].
func (c *checker) levelEvent(r *parentResult, frontier []qitem, i int, firstNew int32, committed []qitem) *Result {
	par := frontier[i]
	// the states of this level committed before frontier[i] are on the queue
	for _, it := range committed[:len(committed)-countWinnersBefore(r, len(r.exp.succs))] {
		c.queue = append(c.queue, it.idx)
	}
	newIdx := firstNew
	var res *Result
	func() {
		defer func() {
			if x := recover(); x != nil {
				es, ok := x.(*errStop)
				if !ok {
					panic(x)
				}
				res = es.r
			}
		}()
		wi := 0
		var newCount int32
		for k, sc := range r.exp.succs {
			c.gen++
			if sc.rare().consErr != nil {
				c.stopFailure(sc.rare().consErr, "pred-eval", "constraint "+sc.rare().consName, c.trace(par.idx))
			}
			if sc.excluded {
				continue
			}
			if wi < len(r.winners) && r.winners[wi] == k {
				idx := newIdx
				newIdx++
				wi++
				newCount++
				if int64(par.level+1) > c.depth {
					c.depth = int64(par.level + 1)
				}
				if sc.rare().invErr != nil {
					c.stopFailure(sc.rare().invErr, "pred-eval", "invariant "+sc.rare().invName, c.trace(idx))
				}
				if sc.inv >= 0 {
					c.stop(&Result{Status: StatusInvariant, Name: c.invs[sc.inv].Name, Trace: c.trace(idx)})
				}
				c.replayAction(sc, par.idx)
				c.queue = append(c.queue, idx)
				continue
			}
			c.replayAction(sc, par.idx)
		}
		if r.exp.err != nil {
			c.stopFailure(r.exp.err, "eval", r.exp.errAct, c.trace(par.idx))
		}
		c.outdeg = append(c.outdeg, newCount)
		c.stop(&Result{Status: StatusDeadlock, Trace: c.trace(par.idx)})
	}()
	// states beyond the event were never discovered by the sequential search
	c.states = c.states[:newIdx]
	res.Stats = c.stats()
	res.InitStates, res.InitDone = c.initCnt, true
	return res
}

func countWinnersBefore(r *parentResult, _ int) int { return len(r.winners) }

// levelFallback undoes the claims of the current level and continues with runParallel.
func (c *checker) levelFallback(ctx context.Context, deadlock bool, ms *minSet, frontier []qitem) (*Result, error) {
	c.seen = make(map[uint64]int32, len(c.states))
	for i := range c.states {
		st := c.load(int32(i))
		_, fp := c.encode(st)
		c.seen[fp] = int32(i)
	}
	_ = ms
	runtime.GC()
	return c.runParallel(ctx, deadlock)
}
