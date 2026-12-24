// Package compat runs model-checker binaries over a corpus of cases and compares
// their normalized outputs. It is the acceptance gate for drop-in compatibility
// with everystate.
package compat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Case is one model-checking run: a directory with its modules and a case.json.
type Case struct {
	Name string            `json:"-"`
	Dir  string            `json:"-"`
	Spec string            `json:"spec"`
	Cfg  string            `json:"cfg"`
	Args []string          `json:"args"`
	Env  map[string]string `json:"env,omitempty"`
}

// Supports reports whether the case can be run in mode m: conformance cases (goat conform)
// have no -workers, -tool or -dump options and are compared in text and json only.
func (c Case) Supports(m Mode) bool {
	if len(c.Args) > 0 && c.Args[0] == "conform" {
		return m.Name == "text" || m.Name == "json"
	}
	return true
}

// Mode is an output flavour a case is run in.
type Mode struct {
	Name  string
	Flags []string
	// DumpFile, when set, is written by the run (via its flags) and appended to the output,
	// with fingerprints renumbered by first appearance.
	DumpFile string
	// Golden names the recorded mode this one is compared with ("" = Name).
	Golden string
}

// Modes are the output flavours that can be compared.
var Modes = []Mode{{"text", nil, "", ""}, {"json", []string{"-json"}, "", ""},
	{"text-w8", []string{"-workers", "8"}, "", "text"}, {"json-w8", []string{"-json", "-workers", "8"}, "", "json"},
	{"json-w32", []string{"-json", "-workers", "32"}, "", "json"},
	{"tool", []string{"-tool"}, "", ""}, {"tool-json", []string{"-tool", "-json"}, "", ""},
	{"dot", []string{"-dump", "dot,actionlabels", "__graph.dot"}, "__graph.dot", ""},
	{"dump", []string{"-dump", "__states"}, "__states.dump", ""}}

var fingerprint = regexp.MustCompile(`-?\d{8,}`)

// renumber replaces fingerprints (node names of a dot graph) by their order of appearance.
func renumber(s string) string {
	ids := map[string]string{}
	return fingerprint.ReplaceAllStringFunc(s, func(k string) string {
		if v, ok := ids[k]; ok {
			return v
		}
		v := fmt.Sprintf("N%d", len(ids))
		ids[k] = v
		return v
	})
}

// Output is the normalized result of one run.
type Output struct {
	Exit   int    `json:"exit"`
	Stdout string `json:"stdout"`
}

// Discover finds every case.json below root. Case names are slash paths relative to root.
func Discover(root string) ([]Case, error) {
	var cases []Case
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "case.json" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var c Case
		if err := json.Unmarshal(b, &c); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		c.Dir = filepath.Dir(p)
		rel, _ := filepath.Rel(root, c.Dir)
		c.Name = filepath.ToSlash(rel)
		cases = append(cases, c)
		return nil
	})
	sort.Slice(cases, func(i, j int) bool { return cases[i].Name < cases[j].Name })
	return cases, err
}

// Run executes bin on c in mode m inside a scratch copy of the case directory.
func Run(ctx context.Context, bin string, c Case, m Mode, timeout time.Duration) (Output, error) {
	tmp, err := os.MkdirTemp("", "compat-")
	if err != nil {
		return Output{}, err
	}
	defer os.RemoveAll(tmp)
	if err := os.CopyFS(tmp, os.DirFS(c.Dir)); err != nil {
		return Output{}, err
	}
	args := append([]string{}, c.Args...)
	args = append(args, m.Flags...)
	if c.Cfg != "" {
		args = append(args, "-config", c.Cfg)
	}
	args = append(args, c.Spec)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = tmp
	cmd.Env = os.Environ()
	for k, v := range c.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err = cmd.Run()
	out := Output{Stdout: Normalize(buf.String(), tmp)}
	if m.DumpFile != "" {
		b, _ := os.ReadFile(filepath.Join(tmp, m.DumpFile))
		out.Stdout += "\n--- " + m.DumpFile + "\n" + renumber(string(b))
	}
	var ee *exec.ExitError
	switch {
	case ctx.Err() != nil:
		out.Exit = -2
		out.Stdout += "\n<timeout>"
	case errors.As(err, &ee):
		out.Exit = ee.ExitCode()
	case err != nil:
		return out, err
	}
	return out, nil
}

var normalizers = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`), "T"},
	{regexp.MustCompile(`(?m)^TLC2 Version .*$`), "TLC2 Version V"},
	{regexp.MustCompile(`(?m)^Running (breadth-first search|Random Simulation|.*?) (.*)$`), "Running $1 B"},
	{regexp.MustCompile(`Finished in [^\n]*`), "Finished in D"},
	{regexp.MustCompile(`\(([\d,]+) s/min\)|\(([\d,]+) ds/min\)`), "(R)"},
	{regexp.MustCompile(`(?m)^The search continues with 1 worker instead of \d+: .*\n`), ""},
	{regexp.MustCompile(`(?m)^par(?: cpu| times)?: .*\n`), ""},
	{regexp.MustCompile(`"(elapsed|time|duration)(Ms|Seconds)?":\s*[\d.]+`), `"$1$2":0`},
}

// Normalize removes run-dependent text: times, banners, rates and the scratch directory.
func Normalize(s, dir string) string {
	if dir != "" {
		// The resolved path may contain dir (macOS: /private/tmp/x contains /tmp/x), so it
		// is replaced first.
		if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
			s = strings.ReplaceAll(s, real+string(filepath.Separator), "")
			s = strings.ReplaceAll(s, real, ".")
		}
		s = strings.ReplaceAll(s, dir+string(filepath.Separator), "")
		s = strings.ReplaceAll(s, dir, ".")
	}
	for _, n := range normalizers {
		s = n.re.ReplaceAllString(s, n.repl)
	}
	return s
}

// GoldenPath is where the recorded oracle output of a case/mode lives.
func GoldenPath(goldenDir string, c Case, m Mode) string {
	name := m.Name
	if m.Golden != "" {
		name = m.Golden
	}
	return filepath.Join(goldenDir, filepath.FromSlash(c.Name), name+".json")
}

// SaveGolden writes o as the expected output.
func SaveGolden(path string, o Output) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(o, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// LoadGolden reads an expected output.
func LoadGolden(path string) (Output, error) {
	var o Output
	b, err := os.ReadFile(path)
	if err != nil {
		return o, err
	}
	return o, json.Unmarshal(b, &o)
}

// Diff returns a short unified-style description of the first differing lines, or "".
func Diff(want, got Output) string {
	var sb strings.Builder
	if want.Exit != got.Exit {
		fmt.Fprintf(&sb, "exit: want %d, got %d\n", want.Exit, got.Exit)
	}
	if want.Stdout != got.Stdout {
		wl, gl := strings.Split(want.Stdout, "\n"), strings.Split(got.Stdout, "\n")
		shown := 0
		for i := 0; i < max(len(wl), len(gl)) && shown < 6; i++ {
			var w, g string
			if i < len(wl) {
				w = wl[i]
			}
			if i < len(gl) {
				g = gl[i]
			}
			if w != g {
				fmt.Fprintf(&sb, "line %d:\n  - %s\n  + %s\n", i+1, w, g)
				shown++
			}
		}
	}
	return sb.String()
}
