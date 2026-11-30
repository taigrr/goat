package goat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/taigrr/goat/conform"
	"github.com/taigrr/goat/internal/run"
)

// ConformOptions configure a trace conformance check (goat conform).
type ConformOptions struct {
	// Spec is the path of the root module; Config the configuration (default: SPEC.cfg).
	Spec, Config string
	// Trace is the recorded run itself: JSON Lines or one JSON array of observations.
	Trace string
	// Hidden allows up to Hidden unlogged steps before each observation.
	Hidden int
	// Stutter lets an observation without an action be a snapshot of an unchanged state.
	Stutter bool
	// Behavior asks for one full-state behaviour of the spec matching the trace.
	Behavior bool
	// Limit stops when more spec states than this are consistent with the trace (0: 100000).
	Limit int
	// NoConstraints ignores CONSTRAINT and ACTION_CONSTRAINT.
	NoConstraints bool
	// Text asks for ConformResult.Output in the command line's text format.
	Text bool
}

// ConformResult is the outcome of a conformance check.
type ConformResult struct {
	// Status: conforms, mismatch, invariant, limit, trace-error, setup-error, ...
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	// Line is the trace line the verdict refers to.
	Line int `json:"line,omitempty"`
	// Report is the command line's full -json object.
	Report map[string]any `json:"report"`
	// ExitCode is the command line's exit status (0 conforms, 20 mismatch, ...).
	ExitCode int `json:"exitCode"`
	// Output is what the command line prints.
	Output string `json:"-"`
}

// Conform checks whether a recorded trace is a behaviour of the specification.
func Conform(ctx context.Context, opts ConformOptions) (*ConformResult, error) {
	if opts.Spec == "" {
		return nil, errors.New("goat: no specification given")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 100000
	}
	ro := run.ConformOptions{Spec: opts.Spec, Config: opts.Config, Trace: "trace", TraceText: opts.Trace,
		Opts: conform.Options{Hidden: opts.Hidden, Stutter: opts.Stutter, Behavior: opts.Behavior, Limit: limit, NoConstraints: opts.NoConstraints}}
	if opts.Trace == "" {
		ro.TraceText = "\n"
	}
	ro.JSON = true
	var js bytes.Buffer
	exit := run.Conform(ro, &js)
	raw := bytes.TrimSpace(js.Bytes())
	if i := bytes.LastIndexByte(raw, '\n'); i >= 0 {
		raw = raw[i+1:]
	}
	res := &ConformResult{}
	if err := json.Unmarshal(raw, res); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &res.Report); err != nil {
		return nil, err
	}
	res.ExitCode = exit
	res.Output = js.String()
	if opts.Text {
		ro.JSON = false
		var tb bytes.Buffer
		run.Conform(ro, &tb)
		res.Output = tb.String()
	}
	return res, nil
}

// ConformSource is Conform for a specification given as text.
func ConformSource(ctx context.Context, src Source, opts ConformOptions) (*ConformResult, error) {
	m := moduleName.FindStringSubmatch(src.Module)
	if m == nil {
		return nil, errors.New("goat: the module has no ---- MODULE Name ---- header")
	}
	dir, err := os.MkdirTemp("", "goat-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := writeSource(dir, m[1], src); err != nil {
		return nil, err
	}
	opts.Spec = filepath.Join(dir, m[1]+".tla")
	opts.Config = filepath.Join(dir, m[1]+".cfg")
	return Conform(ctx, opts)
}
