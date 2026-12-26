package check_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/taigrr/goat/check"
	"github.com/taigrr/goat/tla/eval"
)

func load(t *testing.T, name string) *eval.Spec {
	t.Helper()
	dir := "../testdata/sim"
	cfg, err := os.ReadFile(filepath.Join(dir, name+".cfg"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := eval.Load(filepath.Join(dir, name+".tla"), string(cfg))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSimulate(t *testing.T) {
	cases := []struct {
		spec, status string
		num          int64
		depth        int
	}{
		{"DieHard", check.StatusInvariant, 50000, 0},
		{"Mono", check.StatusActionProperty, 200, 0},
		{"Live", check.StatusLiveness, 200, 0},
		{"Bounded", check.StatusOK, 7, 3},
		{"Stuck", check.StatusDeadlock, 50, 0},
	}
	for _, c := range cases {
		for seed := int64(1); seed <= 4; seed++ {
			r, sim, err := check.Simulate(context.Background(), load(t, c.spec), check.SimOptions{Num: c.num, Depth: c.depth, Seed: seed})
			if err != nil {
				t.Fatal(err)
			}
			if r.Status != c.status {
				t.Errorf("%s seed %d: status %s, want %s", c.spec, seed, r.Status, c.status)
			}
			if c.spec == "Bounded" && (r.Generated != 1+7*3 || r.Depth != 4 || sim.Traces != 7) {
				t.Errorf("Bounded: %+v %+v", r.Stats, sim)
			}
			if c.status != check.StatusOK && len(r.Trace) == 0 {
				t.Errorf("%s: no trace", c.spec)
			}
		}
	}
}

func TestSimulateWorkers(t *testing.T) {
	cases := []struct {
		spec  string
		num   int64
		depth int
	}{
		{"DieHard", 2000, 0},
		{"Mono", 200, 0},
		{"Live", 200, 0},
		{"Bounded", 7, 3},
		{"Stuck", 50, 0},
		{"DieHard", 0, 0},
	}
	for _, c := range cases {
		for seed := int64(1); seed <= 3; seed++ {
			var want string
			for _, workers := range []int{1, 4, 16} {
				r, sim, err := check.Simulate(context.Background(), load(t, c.spec), check.SimOptions{Num: c.num, Depth: c.depth, Seed: seed, Aril: 5, Workers: workers})
				if err != nil {
					t.Fatal(err)
				}
				got := fmt.Sprintf("%s %s %+v %+v", r.Status, r.Name, r.Stats, *sim)
				for _, st := range r.Trace {
					if st.Action != nil {
						got += " " + st.Action.Name
					}
					got += fmt.Sprint(st.State)
				}
				if workers == 1 {
					want = got
				} else if got != want {
					t.Errorf("%s seed %d workers %d:\n%s\nwant\n%s", c.spec, seed, workers, got, want)
				}
			}
		}
	}
}
