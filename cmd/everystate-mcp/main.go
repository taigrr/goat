// Command everystate-mcp serves the model checker over the Model Context Protocol (stdio).
//
// Tools:
//   - check_spec: model-check a TLA+ specification given as text, returning the -json result
//   - parse_spec: parse a module and list its constants, variables and definitions
//   - validate_spec: parse a specification and bind its configuration, without checking it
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

	everystate "github.com/taigrr/everystate-go"
	"github.com/taigrr/everystate-go/internal/run"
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
	*everystate.Result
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
	res, err := everystate.CheckSource(ctx, everystate.Source{Module: in.Spec, Config: in.Cfg, Modules: in.Modules},
		everystate.Options{Workers: workers, NoDeadlock: in.NoDeadlock, Text: in.Text})
	if err != nil {
		return nil, checkOutput{}, err
	}
	out := checkOutput{Result: res}
	if in.Text {
		out.Text = res.Output
	}
	return nil, out, nil
}

func parseSpec(_ context.Context, _ *mcp.CallToolRequest, in parseInput) (*mcp.CallToolResult, *everystate.ModuleInfo, error) {
	info, err := everystate.Parse(in.Spec)
	if err != nil {
		var se *everystate.SyntaxError
		if errors.As(err, &se) {
			return nil, nil, fmt.Errorf("syntax error at line %d, col %d: %s", se.Line, se.Col, se.Message)
		}
		return nil, nil, err
	}
	return nil, info, nil
}

func validateSpec(_ context.Context, _ *mcp.CallToolRequest, in validateInput) (*mcp.CallToolResult, *everystate.Validation, error) {
	v, err := everystate.Validate(everystate.Source{Module: in.Spec, Config: in.Cfg, Modules: in.Modules})
	return nil, v, err
}

func newServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "everystate-go", Version: run.Version}, &mcp.ServerOptions{
		Instructions: "A TLC-compatible TLA+ model checker. Write a TLA+ module and a .cfg, call check_spec, " +
			"and read the status (ok, invariant, deadlock, liveness, ...) and the counterexample trace.",
	})
	mcp.AddTool(s, &mcp.Tool{Name: "check_spec", Description: "Model-check a TLA+ specification (breadth-first, TLC-compatible). " +
		"Returns status, the violated invariant or property, state counts and the counterexample trace."}, checkSpec)
	mcp.AddTool(s, &mcp.Tool{Name: "parse_spec", Description: "Parse a TLA+ module; list its constants, variables and definitions or report the syntax error."}, parseSpec)
	mcp.AddTool(s, &mcp.Tool{Name: "validate_spec", Description: "Parse a specification and bind its configuration without checking it; " +
		"reports semantic and configuration errors and lists the actions."}, validateSpec)
	return s
}

func main() {
	version := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *version {
		fmt.Println("everystate-mcp", run.Version)
		return
	}
	if _, err := os.Stat(os.TempDir()); err != nil {
		os.Setenv("TMPDIR", "/tmp")
	}
	if err := newServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
