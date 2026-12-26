// Package run checks a specification as the command line does, writing TLC-style text or the
// -json result, and returns the exit status.
package run

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/taigrr/goat/check"
	"github.com/taigrr/goat/conform"
	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/parser"
	"github.com/taigrr/goat/tla/value"
	"github.com/taigrr/goat/trace"
)

// Version is the engine version printed in banners; release builds set it with -ldflags.
var Version = "dev"

// Exit statuses.
const (
	exitOK         = 0
	exitAssumption = 10
	exitDeadlock   = 11
	exitSafety     = 12
	exitLiveness   = 13
	exitIncomplete = 75
	exitParse      = 150
	exitConfig     = 151
	exitError      = 255
	// exitPredEval is the text output's status for an error evaluating an invariant or
	// another predicate checked on states (the -json output reports exitError).
	exitPredEval = 76
)

// Options are the options of one check.
type Options struct {
	// Sandbox disables the IOUtils/CSV/Json operators that run commands or write files.
	Sandbox bool
	// MaxStates, if positive, stops the search at this many distinct states.
	MaxStates  int64
	Spec       string // path of the root module (.tla optional)
	Config     string // path of the configuration file (default: SPEC.cfg)
	NoDeadlock bool
	JSON       bool
	Workers    int
	// DumpFile receives the state graph (-dump); DumpDot writes GraphViz.
	DumpFile            string
	DumpDot, DumpLabels bool
	// Tool frames the output as TLC's -tool mode does.
	Tool bool
	// LnCheck is when temporal properties are checked: default, final or off.
	LnCheck string
	// Simulate generates random behaviours instead of exploring all states.
	Simulate   bool
	Num        int64
	Depth      int
	Seed, Aril int64
	SeedSet    bool
	// Progress, if set, receives statistics during the search.
	Progress func(check.Stats)
}

// Outcome is what a check produced besides its output.
type Outcome struct {
	Exit   int
	Result *check.Result // nil when the check stopped before the search (parse/config errors)
	Spec   *eval.Spec
	// SetupKind and SetupMessage describe a parse, semantic or configuration error.
	SetupKind, SetupMessage string
	// AssumeMessage describes a failed assumption.
	AssumeMessage string
}

// The value package interns strings in one table, so checks run one at a time.
var mu sync.Mutex

// Run checks a specification and writes the command line's output to w.
func Run(ctx context.Context, o Options, w io.Writer) Outcome {
	mu.Lock()
	defer mu.Unlock()
	if o.Tool && !o.JSON {
		var buf strings.Builder
		trace.ToolMode = true
		defer func() { trace.ToolMode = false }()
		bw := bufio.NewWriter(&buf)
		oc := check1(ctx, o, bw)
		bw.Flush()
		var depth int64
		if oc.Result != nil {
			depth = oc.Result.Depth
		}
		out := bufio.NewWriter(w)
		toTool(out, buf.String(), depth)
		out.Flush()
		return oc
	}
	out := bufio.NewWriterSize(w, 1<<16)
	defer out.Flush()
	return check1(ctx, o, out)
}

func now() string { return time.Now().Format("2006-01-02 15:04:05") }

func check1(ctx context.Context, o Options, out *bufio.Writer) (oc Outcome) {
	start := time.Now()
	spec := o.Spec
	if !strings.HasSuffix(spec, ".tla") {
		spec += ".tla"
	}
	abs, err := filepath.Abs(spec)
	if err != nil {
		abs = spec
	}
	cfgPath := o.Config
	if cfgPath == "" {
		cfgPath = strings.TrimSuffix(spec, ".tla") + ".cfg"
	}
	text := !o.JSON
	workers := max(o.Workers, 1)
	finish := func() {
		if text {
			d := time.Since(start)
			fmt.Fprintf(out, "Finished in %s at (%s)\n", duration(d), now())
		}
	}
	if text {
		fmt.Fprintln(out, "TLC2 Version 2.19 of 08 August 2024 (goat "+Version+")")
		w := "worker"
		if workers != 1 {
			w = "workers"
		}
		if o.Simulate {
			if !o.SeedSet {
				o.Seed = time.Now().UnixNano() & (1<<53 - 1)
				o.SeedSet = true
			}
			fmt.Fprintf(out, "Running Random Simulation with seed %d with %d %s on %d cores with 0MB heap and 0MB offheap memory (goat %s).\n", o.Seed, workers, w, runtime.NumCPU(), Version)
		} else {
			fmt.Fprintf(out, "Running breadth-first search Model-Checking with fp 0 and seed 0 with %d %s on %d cores with 0MB heap and 0MB offheap memory (goat %s, Go, ShardedFPSet, MemStateQueue).\n", workers, w, runtime.NumCPU(), Version)
		}
		fmt.Fprintf(out, "Parsing file %s\n", abs)
	}
	cfgText, err := os.ReadFile(cfgPath)
	if err != nil {
		msg := fmt.Sprintf("Error: The file %s does not exist.", cfgPath)
		if o.JSON {
			out.Write(trace.SetupError("config", msg))
			out.WriteByte('\n')
		} else {
			fmt.Fprintln(out, msg)
			finish()
		}
		return Outcome{Exit: exitConfig, SetupKind: "config", SetupMessage: msg}
	}
	value.ResetIntern()
	s, err := eval.Load(spec, string(cfgText))
	if err != nil {
		return loadError(o, out, err, finish)
	}
	s.Sandbox = o.Sandbox
	if text {
		for _, m := range s.ModuleOrder() {
			if m != s.Name {
				fmt.Fprintf(out, "Parsing file %s\n", filepath.Join(filepath.Dir(abs), m+".tla"))
			}
		}
		for _, m := range s.SemanticOrder() {
			fmt.Fprintf(out, "Semantic processing of module %s\n", m)
		}
		fmt.Fprintf(out, "Starting... (%s)\n", now())
	}
	s.SetOutput(func(line string) {
		fmt.Fprintln(out, line)
	})
	var dump *check.Dump
	if o.DumpFile != "" {
		name := o.DumpFile
		if !o.DumpDot && !strings.HasSuffix(name, ".dump") {
			name += ".dump"
		}
		f, err := os.Create(name)
		if err != nil {
			fmt.Fprintf(out, "Error: %v\n", err)
			return Outcome{Exit: exitError, Spec: s}
		}
		defer f.Close()
		dump = &check.Dump{W: f, Dot: o.DumpDot, ActionLabels: o.DumpLabels}
	}
	for _, a := range s.Assumes {
		t0 := time.Now()
		res := checkAssume(s, a)
		if os.Getenv("GOAT_ASSUMETIME") != "" {
			fmt.Fprintf(os.Stderr, "%v %s\n", time.Since(t0), eval.SpanString(a.Span, a.Mod))
		}
		if res == nil {
			continue
		}
		if os.Getenv("GOAT_ALLASSUME") != "" {
			fmt.Fprintln(out, "ASSUME FAILED: "+res.Message)
			continue
		}
		if o.JSON {
			out.Write(trace.JSON(s, res))
			out.WriteByte('\n')
		} else {
			fmt.Fprintln(out, "Computing initial states...")
			if res.ErrorKind == "assert" {
				trace.Banner(out, res.Message)
			} else {
				fmt.Fprintln(out, "Error: "+res.Message)
			}
			finish()
		}
		if dump != nil && dump.Dot {
			io.WriteString(dump.W, "strict digraph DiskGraph {\nnodesep=0.35;\nsubgraph cluster_graph {\ncolor=\"white\";\n}\n}\n")
		}
		return Outcome{Exit: ExitCode(res), Spec: s, AssumeMessage: res.Message, Result: res}
	}
	branches := 0
	if len(s.Temporal) > 0 {
		var err error
		if branches, err = s.TemporalBranches(); err != nil {
			res := &check.Result{Status: check.StatusError, ErrorKind: "assert", Message: err.Error()}
			if o.JSON {
				out.Write(trace.JSON(s, res))
				out.WriteByte('\n')
			} else {
				fmt.Fprintln(out, "Computing initial states...")
				trace.Banner(out, res.Message)
				finish()
			}
			if dump != nil && dump.Dot {
				io.WriteString(dump.W, "strict digraph DiskGraph {\nnodesep=0.35;\nsubgraph cluster_graph {\ncolor=\"white\";\n}\n}\n")
			}
			return Outcome{Exit: exitError, Spec: s, Result: res}
		}
	}
	if text && branches > 0 {
		fmt.Fprintf(out, "Implied-temporal checking--satisfiability problem has %d branches.\n", branches)
	}
	if o.Simulate {
		return simulate(ctx, o, s, out, finish)
	}
	computing := false
	printComputing := func() {
		if text && !computing {
			computing = true
			fmt.Fprintln(out, "Computing initial states...")
		}
	}
	opts := check.Options{Workers: o.Workers, NoDeadlock: o.NoDeadlock, Progress: o.Progress, LnCheck: o.LnCheck, Dump: dump, MaxStates: o.MaxStates}
	for _, k := range []string{"GOAT_LNCHECK_FIRST", "EVERYSTATE_LNCHECK_FIRST"} {
		if v, err := strconv.ParseInt(os.Getenv(k), 10, 64); err == nil && v > 0 {
			opts.LnFirst = v
		}
	}
	if text {
		opts.OnInitDone = func(n int64) { printComputing(); fmt.Fprintln(out, trace.InitLine(n)) }
		opts.OnTemporalProgress = func(st check.Stats) {
			if o.Tool {
				return
			}
			fmt.Fprintf(out, "Progress(%d) at %s: %s states generated, %s distinct states found, %s states left on queue.\n",
				st.Depth, now(), commas(st.Generated), commas(st.Distinct), commas(st.Queue))
		}
		opts.OnLiveness = func(st check.Stats) {
			fmt.Fprintf(out, "Checking %stemporal properties for the complete state space with %d total distinct states at (%s)\n", branchWord(branches), st.Distinct*int64(max(branches, 1)), now())
		}
		opts.OnPartialLiveness = func(n int64) {
			fmt.Fprintf(out, "Checking %stemporal properties for the current state space with %d total distinct states at (%s)\n", branchWord(branches), n*int64(max(branches, 1)), now())
		}
		opts.OnLivenessDone = func() {
			fmt.Fprintf(out, "Finished checking temporal properties in 00s at %s\n", now())
		}
	}
	res, err := check.Check(ctx, s, opts)
	if err != nil {
		fmt.Fprintf(out, "Error: %v\n", err)
		return Outcome{Exit: exitError, Spec: s, SetupKind: "error", SetupMessage: err.Error()}
	}
	if o.JSON {
		out.Write(trace.JSON(s, res))
		out.WriteByte('\n')
	} else {
		printComputing()
		trace.Text(out, s, res)
		finish()
	}
	exit := ExitCode(res)
	if !o.JSON && res.Status == check.StatusError && res.ErrorKind == "pred-eval" {
		exit = exitPredEval
	}
	return Outcome{Exit: exit, Result: res, Spec: s}
}

// checkAssume evaluates an assumption: nil when it holds, a StatusAssumption result when it
// is false, a StatusError result when it cannot be evaluated or is not a boolean.
func checkAssume(s *eval.Spec, a eval.AssumeInfo) (res *check.Result) {
	loc := eval.SpanString(a.Span, a.Mod)
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case *value.Error:
				res = &check.Result{Status: check.StatusError, Message: "Evaluating assumption " + loc + " failed.\n" + e.Msg}
			case *eval.AssertError:
				res = &check.Result{Status: check.StatusError, Message: "Evaluating assumption " + loc + " failed.\n" + e.Msg}
			default:
				panic(r)
			}
		}
	}()
	v := s.EvalConst(a.Node)
	b, ok := v.(value.Bool)
	switch {
	case !ok:
		return &check.Result{Status: check.StatusError, ErrorKind: "assert", Message: "The assumption " + loc + " was not a boolean."}
	case !bool(b):
		return &check.Result{Status: check.StatusAssumption, Message: "Assumption " + loc + " is false."}
	}
	return nil
}

// ExitCode is the exit status of a result.
func ExitCode(r *check.Result) int {
	switch r.Status {
	case check.StatusOK:
		return exitOK
	case check.StatusInvariant, check.StatusInvariantInit:
		return exitSafety
	case check.StatusDeadlock:
		return exitDeadlock
	case check.StatusLiveness:
		if !r.LiveChecked {
			return exitSafety
		}
		return exitLiveness
	case check.StatusActionProperty:
		return exitLiveness
	case check.StatusIncomplete:
		return exitIncomplete
	case check.StatusAssumption:
		return exitAssumption
	}
	return exitError
}

func loadError(o Options, out *bufio.Writer, err error, finish func()) Outcome {
	var le *eval.LoadError
	if !errors.As(err, &le) {
		fmt.Fprintf(out, "Error: %v\n", err)
		return Outcome{Exit: exitError, SetupKind: "error", SetupMessage: err.Error()}
	}
	var msg string
	kind := le.Kind
	switch le.Kind {
	case "parse":
		var pe *parser.Error
		if errors.As(le.Err, &pe) && pe.Kind == "precedence" {
			msg = fmt.Sprintf("***Parse Error***\n  Precedence conflict between ops %s in block %s and %s.", pe.Op1, eval.SpanString(pe.Op1Span, le.Mod), pe.Op2)
		} else if errors.As(le.Err, &pe) {
			msg = fmt.Sprintf("***Parse Error***\n  %s at line %d, col %d of module %s", pe.Msg, pe.Pos.Line, pe.Pos.Col, le.Mod)
		} else {
			msg = le.Msg
		}
	case "semantic":
		msg = le.Msg
		var ce *eval.CompileError
		if errors.As(le.Err, &ce) && ce.Span.Start.Line > 0 && !strings.HasPrefix(ce.Msg, "Unknown operator") {
			msg = eval.SpanString(ce.Span, le.Mod) + "\n\n" + ce.Msg
		}
	case "config":
		msg = le.Msg
		if o.JSON {
			out.Write(trace.SetupError("config", "Error: "+msg))
			out.WriteByte('\n')
		} else {
			fmt.Fprintln(out, "Error: "+msg)
			finish()
		}
		return Outcome{Exit: exitConfig, SetupKind: "config", SetupMessage: "Error: " + msg}
	}
	if o.JSON {
		out.Write(trace.SetupError(kind, msg))
		out.WriteByte('\n')
	} else {
		fmt.Fprintln(out, msg)
		fmt.Fprintln(out, "Error: Parsing or semantic analysis failed.")
		finish()
	}
	return Outcome{Exit: exitParse, SetupKind: kind, SetupMessage: msg}
}

func duration(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s < 60:
		return fmt.Sprintf("%02ds", s)
	case s < 3600:
		return fmt.Sprintf("%02dmin %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%02dh %02dmin", s/3600, (s%3600)/60)
}

// commas formats n as Java's %,d.
func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// Locked runs f while no check is running (the string table is shared).
func Locked(f func()) {
	mu.Lock()
	defer mu.Unlock()
	value.ResetIntern()
	f()
}

func simulate(ctx context.Context, o Options, s *eval.Spec, out *bufio.Writer, finish func()) Outcome {
	text := !o.JSON
	if !o.SeedSet {
		o.Seed = time.Now().UnixNano() & (1<<53 - 1)
	}
	num := o.Num
	if num == 0 && o.JSON {
		num = 1000
	}
	opts := check.SimOptions{Num: num, Depth: o.Depth, Seed: o.Seed, Aril: o.Aril, NoDeadlock: o.NoDeadlock, Workers: o.Workers}
	if text {
		opts.OnInitDone = func(n int64) {
			fmt.Fprintf(out, "Computed %d initial states...\n", n)
			fmt.Fprintln(out, trace.InitLine(n))
		}
	}
	res, sim, err := check.Simulate(ctx, s, opts)
	if err != nil {
		fmt.Fprintf(out, "Error: %v\n", err)
		return Outcome{Exit: exitError, Spec: s}
	}
	if o.JSON {
		out.Write(trace.JSON(s, res))
		out.WriteByte('\n')
		return Outcome{Exit: ExitCode(res), Result: res, Spec: s}
	}
	stats := func() {
		fmt.Fprintf(out, "Progress: %d states checked, %d traces generated (trace length: mean=%d, var(x)=%d, sd=%d)\n",
			sim.States, sim.Traces, sim.MeanLen, sim.VarLen, sim.StdDevLen)
	}
	tail := func() {
		fmt.Fprintf(out, "The number of states generated: %d\n", sim.States)
		fmt.Fprintf(out, "Simulation using seed %d and aril %d\n", sim.Seed, sim.Aril)
	}
	if res.Status == check.StatusOK {
		stats()
		tail()
	} else {
		initLabel := "Initial predicate"
		if name, sp, ok := s.InitLocation(); ok {
			initLabel = name + " " + eval.SpanString(sp, s.Name)
		}
		r := *res
		trace.SimText(out, s, &r, initLabel)
		tail()
		stats()
	}
	finish()
	return Outcome{Exit: ExitCode(res), Result: res, Spec: s}
}

// ConformOptions are the options of `goat conform`.
type ConformOptions struct {
	Spec, Config, Trace string
	// TraceText, if set, is the trace itself and Trace only names it.
	TraceText string
	JSON      bool
	Opts      conform.Options
	Sandbox   bool
}

// Conform checks a recorded trace against a specification, as `everystate conform` does.
func Conform(o ConformOptions, w io.Writer) int {
	mu.Lock()
	defer mu.Unlock()
	out := bufio.NewWriter(w)
	defer out.Flush()
	spec := o.Spec
	if !strings.HasSuffix(spec, ".tla") {
		spec += ".tla"
	}
	cfgPath := o.Config
	if cfgPath == "" {
		cfgPath = strings.TrimSuffix(spec, ".tla") + ".cfg"
	}
	fail := func(code int, kind, msg string) int {
		if o.JSON {
			out.Write(trace.SetupError(kind, msg))
			out.WriteByte('\n')
		} else {
			fmt.Fprintln(out, "Error: "+msg)
		}
		return code
	}
	text, err := []byte(o.TraceText), error(nil)
	if o.TraceText == "" {
		text, err = os.ReadFile(o.Trace)
	}
	if err != nil {
		return fail(conform.ExitTrace, "trace", fmt.Sprintf("cannot read the trace %s", o.Trace))
	}
	cfgText, err := os.ReadFile(cfgPath)
	if err != nil {
		return fail(exitConfig, "config", fmt.Sprintf("The file %s does not exist.", cfgPath))
	}
	value.ResetIntern()
	s, err := eval.Load(spec, string(cfgText))
	if err != nil {
		var le *eval.LoadError
		if errors.As(err, &le) && le.Kind == "config" {
			return fail(exitConfig, "config", le.Msg)
		}
		return fail(exitParse, "parse", err.Error())
	}
	s.Sandbox = o.Sandbox
	r := conform.Check(s, string(text), o.Opts)
	if o.JSON {
		out.WriteString(r.JSON() + "\n")
	} else {
		r.Text(out)
	}
	return r.Exit
}

func branchWord(n int) string {
	if n > 1 {
		return fmt.Sprintf("%d branches of ", n)
	}
	return ""
}
