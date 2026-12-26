// Package goat is a TLC-compatible TLA+ model checker.
//
// Check a specification on disk:
//
//	res, err := goat.Check(ctx, goat.Options{Spec: "DocQueue.tla"})
//	if err != nil { ... }
//	if res.Status != "ok" {
//		fmt.Println(res.Name, len(res.Trace))
//	}
//
// or from source text (for example in a tool that receives the spec as a string):
//
//	res, err := goat.CheckSource(ctx, goat.Source{Module: tla, Config: cfg}, goat.Options{})
//
// The Result mirrors the command line's -json object field for field; Output holds the
// TLC-style text the command line prints.
package goat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/taigrr/goat/check"
	"github.com/taigrr/goat/internal/run"
	"github.com/taigrr/goat/trace"
)

// Options configure a check.
type Options struct {
	// Spec is the path of the root module (the .tla suffix is optional). Ignored by CheckSource.
	Spec string
	// Config is the path of the model configuration (default: the spec with .cfg).
	Config string
	// Workers is the number of search threads (0 or 1: one). Results do not depend on it.
	Workers int
	// NoDeadlock disables deadlock checking, like -deadlock.
	NoDeadlock bool
	// Text asks for Result.Output in TLC's text format instead of the JSON line.
	Text bool
	// Progress, if set, is called with search statistics.
	Progress func(Stats)
	// Sandbox disables the operators that run commands or write files (IOExec, IOSerialize,
	// Serialize, JsonSerialize, ndJsonSerialize, CSVWrite) and makes IOEnv empty. Use it
	// when checking specifications you do not trust.
	Sandbox bool
	// MaxStates, if positive, stops the search with StatusStateLimit at this many distinct
	// states, bounding memory.
	MaxStates int64
}

// Stats are search statistics.
type Stats struct {
	Generated int64 `json:"generated"`
	Distinct  int64 `json:"distinct"`
	Queue     int64 `json:"queue"`
	Depth     int64 `json:"depth"`
}

// Step is one state of a counterexample.
type Step struct {
	// Action is the name of the action that led to the state ("" for an initial state).
	Action string `json:"action"`
	// State maps each variable to its value, printed as TLA+.
	State map[string]string `json:"state"`
}

// Result is the outcome of a check, with the fields of the command line's -json object.
type Result struct {
	// Status: ok, invariant, invariant-init, deadlock, action-property, liveness, assumption,
	// error, incomplete, or setup-error.
	Status  string `json:"status"`
	Name    string `json:"name,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Message string `json:"message,omitempty"`
	Stats
	// LoopTo is the index of the state a liveness counterexample returns to (-1: stuttering).
	LoopTo *int   `json:"loopTo,omitempty"`
	Trace  []Step `json:"trace,omitempty"`
	// ExitCode is the command line's exit status for this result.
	ExitCode int `json:"exitCode"`
	// Output is what the command line prints: the JSON line, or TLC's text with Options.Text.
	Output string `json:"-"`
}

// Check checks the specification named by opts.Spec.
func Check(ctx context.Context, opts Options) (*Result, error) {
	if opts.Spec == "" {
		return nil, errors.New("goat: no specification given")
	}
	var buf bytes.Buffer
	ro := run.Options{Spec: opts.Spec, Config: opts.Config, Workers: opts.Workers, NoDeadlock: opts.NoDeadlock, JSON: !opts.Text,
		Sandbox: opts.Sandbox, MaxStates: opts.MaxStates}
	if opts.Progress != nil {
		ro.Progress = func(s check.Stats) { opts.Progress(Stats(s)) }
	}
	oc := run.Run(ctx, ro, &buf)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var js []byte
	if oc.Result != nil {
		js = trace.JSON(oc.Spec, oc.Result)
	} else {
		js = trace.SetupError(oc.SetupKind, oc.SetupMessage)
	}
	res, err := parseJSON(js, oc.Exit)
	if err != nil {
		return nil, err
	}
	res.Output = buf.String()
	return res, nil
}

// Source is a specification given as text.
type Source struct {
	// Module is the root module's source.
	Module string
	// Config is the model configuration's text.
	Config string
	// Modules are further modules it extends or instantiates, by module name.
	Modules map[string]string
}

var moduleName = regexp.MustCompile(`-{4,}\s*MODULE\s+(\w+)`)

// CheckSource checks a specification given as text. The modules are written to a temporary
// directory for the duration of the check.
func CheckSource(ctx context.Context, src Source, opts Options) (*Result, error) {
	var res *Result
	err := withSource(src, func(spec, config string) (err error) {
		opts.Spec, opts.Config = spec, config
		res, err = Check(ctx, opts)
		return err
	})
	return res, err
}

func parseJSON(out []byte, exit int) (*Result, error) {
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	last := lines[len(lines)-1]
	var raw struct {
		Result
		Trace []struct {
			Action *string           `json:"action"`
			State  map[string]string `json:"state"`
		} `json:"trace"`
	}
	if err := json.Unmarshal(last, &raw); err != nil {
		return nil, fmt.Errorf("goat: unexpected output %q: %w", last, err)
	}
	res := raw.Result
	res.Trace = nil
	for _, t := range raw.Trace {
		st := Step{State: t.State}
		if t.Action != nil {
			st.Action = *t.Action
		}
		res.Trace = append(res.Trace, st)
	}
	res.ExitCode = exit
	return &res, nil
}

var errNoHeader = errors.New("goat: the module has no ---- MODULE Name ---- header")

// withSource writes src to a temporary directory and calls fn with the paths of the root
// module and its configuration.
func withSource(src Source, fn func(spec, config string) error) error {
	m := moduleName.FindStringSubmatch(src.Module)
	if m == nil {
		return errNoHeader
	}
	dir, err := os.MkdirTemp("", "goat-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := writeSource(dir, m[1], src); err != nil {
		return err
	}
	return fn(filepath.Join(dir, m[1]+".tla"), filepath.Join(dir, m[1]+".cfg"))
}

func writeSource(dir, root string, src Source) error {
	write := func(name, text string) error {
		return os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
	}
	if err := write(root+".tla", src.Module); err != nil {
		return err
	}
	for name, text := range src.Modules {
		if filepath.Base(name) != name {
			return fmt.Errorf("goat: bad module name %q", name)
		}
		if err := write(name+".tla", text); err != nil {
			return err
		}
	}
	return write(root+".cfg", src.Config)
}
