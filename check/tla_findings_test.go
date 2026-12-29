package check_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/taigrr/goat/check"
	"github.com/taigrr/goat/tla/eval"
)

func loadSrc(t *testing.T, name, tla, cfg string) *eval.Spec {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, name+".tla")
	if err := os.WriteFile(p, []byte(tla), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := eval.Load(p, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const freshStrings = `---- MODULE Fresh ----
EXTENDS Naturals, TLC
VARIABLES x, y
Init == x = 0 /\ y = 0
Inc == x < 40 /\ x' = x + 1 /\ UNCHANGED y
Flip == y' = 1 - y /\ UNCHANGED x
Next == Inc \/ Flip
Spec == Init /\ [][Next]_<<x, y>> /\ WF_<<x, y>>(Flip)
Live == <>(ToString(x + 1000) = "1040")
====`

// GOAT-1: the periodic liveness check of the committer-based parallel search runs while
// value interning is frozen; a temporal atom that builds a new string panics with
// ErrNewString out of check.Check instead of giving the sequential result.
func TestFindingGOAT1PartialLivenessFrozen(t *testing.T) {
	t.Skip("TLA finding GOAT-1: not fixed")
	for _, workers := range []int{4, 1} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("workers %d: panic %v", workers, r)
				}
			}()
			s := loadSrc(t, "Fresh", freshStrings, "SPECIFICATION Spec\nPROPERTY Live\n")
			r, err := check.Check(context.Background(), s, check.Options{Workers: workers, LnFirst: 4, NoDeadlock: true})
			if err != nil {
				t.Fatal(err)
			}
			if r.Status != check.StatusLiveness {
				t.Errorf("workers %d: status %s %s", workers, r.Status, r.Message)
			}
		}()
	}
}

const wide = `---- MODULE Wide ----
EXTENDS Naturals
VARIABLES x, y
Init == x = 0 /\ y = 0
Next == \/ x < 30 /\ x' = x + 1 /\ UNCHANGED y
        \/ y < 30 /\ y' = y + 1 /\ UNCHANGED x
Inv == x + y # 32 \/ x # 3
====`

// GOAT-2: the level-synchronous search checks MaxStates only between levels, so with more
// than one worker it overshoots the limit and can report a violation the sequential search
// never reaches (the documentation says results do not depend on Workers).
func TestFindingGOAT2LevelsMaxStates(t *testing.T) {
	t.Skip("TLA finding GOAT-2: not fixed")
	var got [2]*check.Result
	for i, workers := range []int{1, 4} {
		s := loadSrc(t, "Wide", wide, "INIT Init\nNEXT Next\nINVARIANT Inv\n")
		r, err := check.Check(context.Background(), s, check.Options{Workers: workers, MaxStates: 528})
		if err != nil {
			t.Fatal(err)
		}
		got[i] = r
	}
	if got[0].Status != got[1].Status || got[0].Distinct != got[1].Distinct {
		t.Errorf("sequential %s distinct %d, parallel %s distinct %d",
			got[0].Status, got[0].Distinct, got[1].Status, got[1].Distinct)
	}
}

const twoProps = `---- MODULE TwoProps ----
EXTENDS Naturals, TLC
VARIABLES x, y
Init == x = 0 /\ y = 0
Inc == x < 3 /\ x' = x + 1 /\ UNCHANGED y
Flip == y' = 1 - y /\ UNCHANGED x
Next == Inc \/ Flip
Spec == Init /\ [][Next]_<<x, y>> /\ WF_<<x, y>>(Flip)
Holds == []<>(ToString(x + 2000) # "a")
Fails == <>(x = 3)
====`

// GOAT-3: temporalParallel returns the sequential recheck of the first property whose
// parallel check panicked even when that property holds, so the properties after it are
// never looked at: a violated property is reported as ok.
func TestFindingGOAT3TemporalMergeSkipsProperties(t *testing.T) {
	t.Skip("TLA finding GOAT-3: not fixed")
	for _, workers := range []int{4, 1} {
		s := loadSrc(t, "TwoProps", twoProps, "SPECIFICATION Spec\nPROPERTIES Holds Fails\n")
		r, err := check.Check(context.Background(), s, check.Options{Workers: workers, LnCheck: "final"})
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != check.StatusLiveness || r.Name != "Fails" {
			t.Errorf("workers %d: status %s %s, want liveness Fails", workers, r.Status, r.Name)
		}
	}
}
