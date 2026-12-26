// Command goat-mcp serves the model checker over the Model Context Protocol (stdio).
//
// Tools:
//   - check_spec: model-check a TLA+ specification given as text, returning the -json result
//   - parse_spec: parse a module and list its constants, variables and definitions
//   - validate_spec: parse a specification and bind its configuration, without checking it
//   - conform_trace: check that a recorded trace (JSON Lines) is a behaviour of the spec
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/taigrr/goat"
	"github.com/taigrr/goat/internal/run"
)

type checkInput struct {
	Spec       string            `json:"spec" jsonschema:"the root TLA+ module source (---- MODULE Name ---- ... ====)"`
	Cfg        string            `json:"cfg" jsonschema:"the TLC model configuration (.cfg) text, e.g. INIT Init NEXT Next INVARIANT TypeOK"`
	Modules    map[string]string `json:"modules,omitempty" jsonschema:"further modules the spec EXTENDS or INSTANCEs, by module name"`
	Workers    int               `json:"workers,omitempty" jsonschema:"search threads (default: all cores); the result does not depend on it"`
	NoDeadlock bool              `json:"no_deadlock,omitempty" jsonschema:"do not report deadlocks (like -deadlock)"`
	Text       bool              `json:"text,omitempty" jsonschema:"also return TLC's text output"`
}

type checkOutput struct {
	*goat.Result
	Text string `json:"text,omitempty" jsonschema:"TLC-style output (when requested)"`
}

type parseInput struct {
	Spec string `json:"spec" jsonschema:"a TLA+ module source"`
}

type validateInput struct {
	Spec    string            `json:"spec" jsonschema:"the root TLA+ module source"`
	Cfg     string            `json:"cfg" jsonschema:"the TLC model configuration text"`
	Modules map[string]string `json:"modules,omitempty" jsonschema:"further modules by name"`
}

func checkSpec(ctx context.Context, _ *mcp.CallToolRequest, in checkInput) (*mcp.CallToolResult, checkOutput, error) {
	workers := in.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	res, err := goat.CheckSource(ctx, goat.Source{Module: in.Spec, Config: in.Cfg, Modules: in.Modules},
		goat.Options{Workers: workers, NoDeadlock: in.NoDeadlock, Text: in.Text, Sandbox: true})
	if err != nil {
		return nil, checkOutput{}, err
	}
	out := checkOutput{Result: res}
	if in.Text {
		out.Text = res.Output
	}
	return nil, out, nil
}

func parseSpec(_ context.Context, _ *mcp.CallToolRequest, in parseInput) (*mcp.CallToolResult, *goat.ModuleInfo, error) {
	info, err := goat.Parse(in.Spec)
	if err != nil {
		var se *goat.SyntaxError
		if errors.As(err, &se) {
			return nil, nil, fmt.Errorf("syntax error at line %d, col %d: %s", se.Line, se.Col, se.Message)
		}
		return nil, nil, err
	}
	return nil, info, nil
}

func validateSpec(_ context.Context, _ *mcp.CallToolRequest, in validateInput) (*mcp.CallToolResult, *goat.Validation, error) {
	v, err := goat.Validate(goat.Source{Module: in.Spec, Config: in.Cfg, Modules: in.Modules})
	return nil, v, err
}

type conformInput struct {
	Spec          string            `json:"spec" jsonschema:"the root TLA+ module source"`
	Cfg           string            `json:"cfg" jsonschema:"the TLC model configuration text"`
	Modules       map[string]string `json:"modules,omitempty" jsonschema:"further modules by name"`
	Trace         string            `json:"trace" jsonschema:"the recorded run: JSON Lines, one observation per line (objects with optional action, params and state keys), or one JSON array"`
	Hidden        int               `json:"hidden,omitempty" jsonschema:"up to this many unlogged steps may happen before each observation"`
	Stutter       bool              `json:"stutter,omitempty" jsonschema:"an observation without an action may be a snapshot of an unchanged state"`
	Behavior      bool              `json:"behavior,omitempty" jsonschema:"return one full-state behaviour of the spec that matches the trace"`
	Limit         int               `json:"limit,omitempty" jsonschema:"stop when more spec states than this are consistent with the trace (default 100000)"`
	NoConstraints bool              `json:"no_constraints,omitempty" jsonschema:"ignore CONSTRAINT and ACTION_CONSTRAINT"`
	Text          bool              `json:"text,omitempty" jsonschema:"also return the command line's text report"`
}

type conformOutput struct {
	*goat.ConformResult
	Text string `json:"text,omitempty" jsonschema:"text report (when requested)"`
}

func conformTrace(ctx context.Context, _ *mcp.CallToolRequest, in conformInput) (*mcp.CallToolResult, conformOutput, error) {
	res, err := goat.ConformSource(ctx, goat.Source{Module: in.Spec, Config: in.Cfg, Modules: in.Modules}, goat.ConformOptions{Sandbox: true,
		Trace: in.Trace, Hidden: in.Hidden, Stutter: in.Stutter, Behavior: in.Behavior, Limit: in.Limit,
		NoConstraints: in.NoConstraints, Text: in.Text})
	if err != nil {
		return nil, conformOutput{}, err
	}
	out := conformOutput{ConformResult: res}
	if in.Text {
		out.Text = res.Output
	}
	return nil, out, nil
}

func newServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "goat", Version: run.Version}, &mcp.ServerOptions{
		Instructions: "A TLC-compatible TLA+ model checker. Write a TLA+ module and a .cfg, call check_spec, " +
			"and read the status (ok, invariant, deadlock, liveness, ...) and the counterexample trace.",
	})
	mcp.AddTool(s, &mcp.Tool{Name: "check_spec", Description: "Model-check a TLA+ specification (breadth-first, TLC-compatible). " +
		"Returns status, the violated invariant or property, state counts and the counterexample trace."}, checkSpec)
	mcp.AddTool(s, &mcp.Tool{Name: "parse_spec", Description: "Parse a TLA+ module; list its constants, variables and definitions or report the syntax error."}, parseSpec)
	mcp.AddTool(s, &mcp.Tool{Name: "validate_spec", Description: "Parse a specification and bind its configuration without checking it; " +
		"reports semantic and configuration errors and lists the actions."}, validateSpec)
	mcp.AddTool(s, &mcp.Tool{Name: "conform_trace", Description: "Check that a recorded run of the real system (a JSON Lines trace of actions and observed variables) " +
		"is a behaviour of the spec. Returns conforms, or the first unmatched line with the closest step the spec allows."}, conformTrace)
	return s
}

func main() {
	version := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *version {
		fmt.Println("goat-mcp", run.Version)
		return
	}
	if _, err := os.Stat(os.TempDir()); err != nil {
		os.Setenv("TMPDIR", "/tmp")
	}
	if err := newServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
