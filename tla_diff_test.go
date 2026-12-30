package goat_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taigrr/goat"
)

// TestWorkersDifferential checks every testdata model with 1 and 4 workers, in both parallel
// search modes (level-synchronous and committer, GOAT_COMMITTER), with liveness checking on
// (the default), and requires the same status and violated name. Results do not depend on
// Workers. It is slow; run it with GOAT_DIFF=1 (and -race).
func TestWorkersDifferential(t *testing.T) {
	if os.Getenv("GOAT_DIFF") == "" {
		t.Skip("set GOAT_DIFF=1")
	}
	var cfgs []string
	for _, root := range []string{"testdata/local", "testdata/upstream", "testdata/sim"} {
		filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err == nil && strings.HasSuffix(p, ".cfg") {
				cfgs = append(cfgs, p)
			}
			return nil
		})
	}
	filter := os.Getenv("GOAT_DIFF_FILTER")
	for _, cfg := range cfgs {
		if filter != "" && !strings.Contains(cfg, filter) {
			continue
		}
		spec := strings.TrimSuffix(cfg, ".cfg") + ".tla"
		if _, err := os.Stat(spec); err != nil {
			continue
		}
		for _, mode := range []string{"levels", "committer"} {
			t.Run(mode+"/"+cfg, func(t *testing.T) {
				if mode == "committer" {
					t.Setenv("GOAT_COMMITTER", "1")
				} else {
					t.Setenv("GOAT_COMMITTER", "")
				}
				run := func(workers int) (*goat.Result, bool) {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					res, err := goat.Check(ctx, goat.Options{Spec: spec, Config: cfg, Workers: workers, MaxStates: 200000, Sandbox: true})
					if err != nil {
						return nil, false
					}
					return res, true
				}
				seq, ok := run(1)
				if !ok {
					t.Skip("sequential run timed out")
				}
				par, ok := run(4)
				if !ok {
					t.Fatalf("parallel run failed or timed out, sequential: %s", seq.Status)
				}
				if seq.Status == goat.StatusStateLimit {
					return
				}
				if seq.Status != par.Status || seq.Name != par.Name {
					t.Errorf("seq %s %s d=%d g=%d tr=%d; par %s %s d=%d g=%d tr=%d; msg %q / %q",
						seq.Status, seq.Name, seq.Distinct, seq.Generated, len(seq.Trace),
						par.Status, par.Name, par.Distinct, par.Generated, len(par.Trace), seq.Message, par.Message)
				}
			})
		}
	}
}
