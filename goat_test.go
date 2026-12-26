package goat_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/taigrr/goat"
)

func TestCheckDocQueue(t *testing.T) {
	res, err := goat.Check(context.Background(), goat.Options{Spec: "testdata/local/DocQueue-DocQueue/DocQueue.tla"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "invariant" || res.Name != "NoOrphanText" || len(res.Trace) != 9 || res.ExitCode != 12 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Trace[1].Action != "Find" || res.Trace[0].State["mark"] != `"none"` {
		t.Errorf("trace: %+v", res.Trace[:2])
	}
}

func TestCheckSource(t *testing.T) {
	tla := "---- MODULE Counter ----\nEXTENDS Naturals\nVARIABLE n\nInit == n = 0\nNext == n < 3 /\\ n' = n + 1\nSmall == n < 2\n===="
	for _, workers := range []int{1, 4} {
		res, err := goat.CheckSource(context.Background(), goat.Source{Module: tla, Config: "INIT Init\nNEXT Next\nINVARIANT Small\n"},
			goat.Options{Workers: workers, Text: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "invariant" || res.Distinct != 3 || !strings.Contains(res.Output, "Error: Invariant Small is violated.") {
			t.Fatalf("workers %d: %+v\n%s", workers, res, res.Output)
		}
	}
}

func TestSetupError(t *testing.T) {
	res, err := goat.CheckSource(context.Background(), goat.Source{Module: "---- MODULE M ----\nFoo == Bar\n====", Config: "INIT Foo\nNEXT Foo\n"}, goat.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "setup-error" || res.ExitCode != 150 {
		t.Fatalf("%+v", res)
	}
}

func ExampleCheck() {
	res, err := goat.Check(context.Background(), goat.Options{Spec: "testdata/upstream/examples/Counter/Counter.tla"})
	if err != nil {
		panic(err)
	}
	os.Stdout.WriteString(res.Status + "\n")
	// Output: invariant
}

func TestConform(t *testing.T) {
	trace, err := os.ReadFile("testdata/conform/charge-double/t.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	res, err := goat.Conform(context.Background(), goat.ConformOptions{Spec: "testdata/conform/charge-double/Charge.tla", Trace: string(trace), Behavior: true, Text: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "mismatch" || res.ExitCode != 20 || res.Line != 5 || res.Report["behavior"] == nil ||
		!strings.Contains(res.Output, "One behaviour of the spec that matches the trace up to the last matched line:") {
		t.Fatalf("unexpected result: %+v\n%s", res, res.Output)
	}
}

func TestSandbox(t *testing.T) {
	src := goat.Source{Module: `---- MODULE S ----
EXTENDS IOUtils, TLC
ASSUME PrintT(IOExec(<<"echo", "hi">>))
====`, Config: ""}
	res, err := goat.CheckSource(context.Background(), src, goat.Options{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != goat.StatusError || !strings.Contains(res.Message, "IOExec is disabled") {
		t.Fatalf("status %q message %q", res.Status, res.Message)
	}
	env := goat.Source{Module: `---- MODULE E ----
EXTENDS IOUtils
ASSUME DOMAIN IOEnv = {}
====`}
	res, err = goat.CheckSource(context.Background(), env, goat.Options{Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != goat.StatusOK {
		t.Fatalf("IOEnv in a sandbox: status %q message %q", res.Status, res.Message)
	}
}

func TestMaxStates(t *testing.T) {
	src := goat.Source{Module: `---- MODULE M ----
EXTENDS Naturals
VARIABLE x
Init == x = 0
Next == x' = x + 1
====`, Config: "INIT Init\nNEXT Next\n"}
	for _, workers := range []int{1, 4} {
		res, err := goat.CheckSource(context.Background(), src, goat.Options{MaxStates: 1000, Workers: workers})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != goat.StatusStateLimit || res.Distinct < 1000 {
			t.Fatalf("workers %d: status %q distinct %d", workers, res.Status, res.Distinct)
		}
	}
}
