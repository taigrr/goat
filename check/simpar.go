package check

import (
	"context"
	"math"
	"sync"
	"sync/atomic"

	"github.com/taigrr/goat/tla/value"
)

// runParallel generates behaviours on opts.Workers goroutines and commits them in index order,
// so the first violation committed is the one of the lowest index. Value interning is frozen; a
// behaviour that needs a new string is generated again with the other workers paused.
func (g *simGen) runParallel(ctx context.Context, commit func(behaviour) bool) error {
	g.s.CompileAll()
	value.SetFrozen(true)
	defer value.SetFrozen(false)
	limit := atomic.Int64{}
	limit.Store(math.MaxInt64)
	if g.opts.Num > 0 {
		limit.Store(g.opts.Num)
	}
	var next atomic.Int64
	var evalMu sync.RWMutex
	type done struct {
		idx int64
		b   behaviour
	}
	results := make(chan done, g.opts.Workers*2)
	quit := make(chan struct{})
	var wg sync.WaitGroup
	for range g.opts.Workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := newSimChecker(g.s)
			for {
				idx := next.Add(1) - 1
				if idx >= limit.Load() || ctx.Err() != nil {
					return
				}
				b := g.frozenBehaviour(c, idx, &evalMu)
				if b.res != nil {
					for {
						cur := limit.Load()
						if idx+1 >= cur || limit.CompareAndSwap(cur, idx+1) {
							break
						}
					}
				}
				select {
				case results <- done{idx, b}:
				case <-quit:
					return
				}
			}
		}()
	}
	defer func() {
		close(quit)
		wg.Wait()
	}()
	pending := map[int64]behaviour{}
	for want := int64(0); want < limit.Load(); {
		b, ok := pending[want]
		if !ok {
			select {
			case d := <-results:
				pending[d.idx] = d.b
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		delete(pending, want)
		want++
		commit(b)
	}
	return nil
}

func (g *simGen) frozenBehaviour(c *checker, idx int64, evalMu *sync.RWMutex) (b behaviour) {
	attempt := func() (b behaviour, retry bool) {
		evalMu.RLock()
		defer evalMu.RUnlock()
		defer func() {
			if r := recover(); r != nil {
				if r != value.ErrNewString {
					panic(r)
				}
				retry = true
			}
		}()
		return g.behaviour(c, idx), false
	}
	if b, retry := attempt(); !retry {
		return b
	}
	evalMu.Lock()
	defer evalMu.Unlock()
	value.SetFrozen(false)
	defer value.SetFrozen(true)
	return g.behaviour(c, idx)
}
