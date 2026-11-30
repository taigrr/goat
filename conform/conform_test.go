package conform

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/value"
)

func load(t *testing.T, dir, name string) (*eval.Spec, string) {
	t.Helper()
	d := filepath.Join("..", "testdata", "conform", dir)
	cfg, err := os.ReadFile(filepath.Join(d, name+".cfg"))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := os.ReadFile(filepath.Join(d, "t.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	value.ResetIntern()
	s, err := eval.Load(filepath.Join(d, name+".tla"), string(cfg))
	if err != nil {
		t.Fatal(err)
	}
	return s, string(tr)
}

func TestMismatchBehavior(t *testing.T) {
	s, tr := load(t, "charge-double", "Charge")
	r := Check(s, tr, Options{Limit: 1000, Behavior: true})
	if r.Status != "mismatch" || r.Exit != ExitMismatch {
		t.Fatalf("status %q exit %d", r.Status, r.Exit)
	}
	if len(r.Behavior) != 4 {
		t.Fatalf("behavior length %d, want 4", len(r.Behavior))
	}
	r = Check(s, tr, Options{Limit: 1000})
	if r.Behavior != nil {
		t.Fatal("behavior set without -behavior")
	}
}
