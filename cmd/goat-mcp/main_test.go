package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const counter = "---- MODULE Counter ----\nEXTENDS Naturals\nVARIABLE n\nInit == n = 0\nNext == n < 3 /\\ n' = n + 1\nSmall == n < 2\n===="

func session(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := newServer().Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		json.Unmarshal(b, &out)
	}
	return out, res.IsError
}

func TestTools(t *testing.T) {
	cs := session(t)
	out, isErr := call(t, cs, "check_spec", map[string]any{"spec": counter, "cfg": "INIT Init\nNEXT Next\nINVARIANT Small\n", "text": true})
	if isErr || out["status"] != "invariant" || out["name"] != "Small" || out["exitCode"].(float64) != 12 {
		t.Fatalf("check_spec: %v", out)
	}
	if tr := out["trace"].([]any); len(tr) != 3 || !strings.Contains(out["text"].(string), "Invariant Small is violated") {
		t.Fatalf("trace/text: %v", out)
	}
	out, isErr = call(t, cs, "parse_spec", map[string]any{"spec": counter})
	if isErr || out["name"] != "Counter" || len(out["definitions"].([]any)) != 3 {
		t.Fatalf("parse_spec: %v", out)
	}
	_, isErr = call(t, cs, "parse_spec", map[string]any{"spec": "---- MODULE M ----\nA == (\n===="})
	if !isErr {
		t.Fatal("parse_spec: expected a tool error")
	}
	out, isErr = call(t, cs, "validate_spec", map[string]any{"spec": counter, "cfg": "INIT Init\nNEXT Next\nINVARIANT Missing\n"})
	if isErr || out["ok"] != false || out["kind"] != "config" {
		t.Fatalf("validate_spec: %v", out)
	}
	out, _ = call(t, cs, "validate_spec", map[string]any{"spec": counter, "cfg": "INIT Init\nNEXT Next\n"})
	if out["ok"] != true || out["actions"].([]any)[0] != "Next" {
		t.Fatalf("validate_spec ok: %v", out)
	}
}

func TestConformTrace(t *testing.T) {
	cs := session(t)
	cfg := "INIT Init\nNEXT Next\n"
	out, isErr := call(t, cs, "conform_trace", map[string]any{"spec": counter, "cfg": cfg, "trace": "{\"state\":{\"n\":0}}\n{\"state\":{\"n\":1}}\n"})
	if isErr || out["status"] != "conforms" || out["exitCode"].(float64) != 0 {
		t.Fatalf("conform_trace: %v", out)
	}
	out, isErr = call(t, cs, "conform_trace", map[string]any{"spec": counter, "cfg": cfg, "trace": "{\"state\":{\"n\":0}}\n{\"state\":{\"n\":2}}\n", "text": true})
	if isErr || out["status"] != "mismatch" || out["exitCode"].(float64) != 20 || out["line"].(float64) != 2 ||
		!strings.Contains(out["text"].(string), "Trace does not conform to Counter") {
		t.Fatalf("conform_trace mismatch: %v", out)
	}
}
