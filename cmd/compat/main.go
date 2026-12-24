// Command compat runs model-checker binaries over the corpus and diffs their
// normalized outputs.
//
//	compat -record -oracle everystate            record golden outputs from the oracle
//	compat -bin ./everystate                     compare a binary with the golden outputs
//	compat -bin ./everystate -oracle everystate  compare two binaries live
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/taigrr/goat/internal/compat"
)

func main() {
	var (
		corpus  = flag.String("corpus", "testdata", "corpus root (directories with case.json)")
		golden  = flag.String("golden", "testdata/golden", "golden output directory")
		bin     = flag.String("bin", "", "binary under test")
		oracle  = flag.String("oracle", "", "oracle binary (live comparison, or the source for -record)")
		record  = flag.Bool("record", false, "record the oracle's outputs as golden files")
		match   = flag.String("run", "", "only cases whose name contains this")
		modes   = flag.String("modes", "text,json", "output modes to compare")
		timeout = flag.Duration("timeout", 60*time.Second, "per-run timeout")
		jobs    = flag.Int("j", runtime.NumCPU(), "parallel runs")
		verbose = flag.Bool("v", false, "print diffs of failing cases")
		report  = flag.String("report", "", "write a JSON report here")
	)
	flag.Parse()
	if _, err := os.Stat(os.TempDir()); err != nil {
		os.Setenv("TMPDIR", "/tmp")
	}
	cases, err := compat.Discover(*corpus)
	if err != nil {
		fatal(err)
	}
	var sel []compat.Mode
	for _, m := range compat.Modes {
		if strings.Contains(","+*modes+",", ","+m.Name+",") {
			sel = append(sel, m)
		}
	}
	type job struct {
		c compat.Case
		m compat.Mode
	}
	type result struct {
		Case string `json:"case"`
		Mode string `json:"mode"`
		Pass bool   `json:"pass"`
		Diff string `json:"diff,omitempty"`
	}
	var todo []job
	for _, c := range cases {
		if *match != "" && !strings.Contains(c.Name, *match) {
			continue
		}
		if strings.HasPrefix(c.Name, "golden/") {
			continue
		}
		for _, m := range sel {
			if c.Supports(m) {
				todo = append(todo, job{c, m})
			}
		}
	}
	ctx := context.Background()
	results := make([]result, len(todo))
	var wg sync.WaitGroup
	sem := make(chan struct{}, *jobs)
	for i, j := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			r := result{Case: j.c.Name, Mode: j.m.Name}
			gp := compat.GoldenPath(*golden, j.c, j.m)
			if *record {
				o, err := compat.Run(ctx, abs(*oracle), j.c, j.m, *timeout)
				if err == nil {
					err = compat.SaveGolden(gp, o)
				}
				r.Pass, r.Diff = err == nil, errString(err)
				results[i] = r
				return
			}
			var want compat.Output
			if *oracle != "" {
				want, err = compat.Run(ctx, abs(*oracle), j.c, j.m, *timeout)
			} else {
				want, err = compat.LoadGolden(gp)
			}
			if err != nil {
				if os.IsNotExist(err) && (j.m.DumpFile != "") {
					r.Pass, r.Diff = true, "skipped: no golden"
					results[i] = r
					return
				}
				r.Diff = "oracle: " + err.Error()
				results[i] = r
				return
			}
			got, err := compat.Run(ctx, abs(*bin), j.c, j.m, *timeout)
			if err != nil {
				r.Diff = "run: " + err.Error()
			} else {
				r.Diff = compat.Diff(want, got)
				r.Pass = r.Diff == ""
			}
			results[i] = r
		}()
	}
	wg.Wait()
	pass := 0
	perMode := map[string][2]int{}
	for _, r := range results {
		pm := perMode[r.Mode]
		pm[1]++
		if r.Pass {
			pass++
			pm[0]++
		} else {
			fmt.Printf("FAIL %s [%s]\n", r.Case, r.Mode)
			if *verbose {
				fmt.Print(indent(r.Diff))
			}
		}
		perMode[r.Mode] = pm
	}
	verb := "pass"
	if *record {
		verb = "recorded"
	}
	for _, m := range sel {
		pm := perMode[m.Name]
		fmt.Printf("%-5s %d/%d %s\n", m.Name, pm[0], pm[1], verb)
	}
	fmt.Printf("total %d/%d %s (%.1f%%)\n", pass, len(results), verb, 100*float64(pass)/float64(max(1, len(results))))
	if *report != "" {
		b, _ := json.MarshalIndent(results, "", " ")
		if err := os.WriteFile(*report, b, 0o644); err != nil {
			fatal(err)
		}
	}
	if pass != len(results) {
		os.Exit(1)
	}
}

func abs(p string) string {
	if p == "" {
		fatal(fmt.Errorf("no binary given"))
	}
	if strings.ContainsRune(p, filepath.Separator) {
		a, err := filepath.Abs(p)
		if err == nil {
			return a
		}
	}
	return p
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func indent(s string) string {
	var sb strings.Builder
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		sb.WriteString("     " + l + "\n")
	}
	return sb.String()
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "compat:", err)
	os.Exit(2)
}
