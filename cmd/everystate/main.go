// Command everystate is a TLC-compatible TLA+ model checker, a drop-in replacement for the
// everystate 0.4.2 command line.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"

	"github.com/taigrr/everystate-go/check"
	"github.com/taigrr/everystate-go/tla/eval"
	"github.com/taigrr/everystate-go/tla/parser"
	"github.com/taigrr/everystate-go/tla/value"
	"github.com/taigrr/everystate-go/trace"
)

const version = "0.1.0"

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
)

type options struct {
	spec       string
	config     string
	noDeadlock bool
	json       bool
	workers    int
}

func usage(w *bufio.Writer) {
	fmt.Fprintf(w, "everystate-go %s - a TLA+ model checker (TLC-compatible command line)\n\n", version)
	fmt.Fprintln(w, "Usage: everystate [options] SPEC[.tla]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "  -config FILE        configuration file (default: SPEC.cfg)")
	fmt.Fprintln(w, "  -deadlock           do not check for deadlock")
	fmt.Fprintln(w, "  -json               print a single JSON result object instead of TLC-style output")
	fmt.Fprintln(w, "  -workers N|auto     search with N threads (auto: one per core); the result is the same as with 1")
	fmt.Fprintln(w, "  -fp N, -metadir DIR, ...   accepted for compatibility")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Exit status: 0 success, 10 assumption, 11 deadlock, 12 safety, 13 liveness, 150 parse error, 151 config error.")
}

// options of TLC that take a value and do not change the result
var ignoredWithArg = map[string]bool{"-fp": true, "-metadir": true, "-seed": true, "-aril": true, "-coverage": true,
	"-checkpoint": true, "-maxSetSize": true, "-fpmem": true, "-fpbits": true, "-recover": true, "-userFile": true,
	"-dfid": true, "-lncheck": true, "-depth": true}
var ignored = map[string]bool{"-cleanup": true, "-terse": true, "-nowarning": true, "-tool": true, "-gzip": true,
	"-modelcheck": true, "-noTE": true, "-debug": true, "-generateSpecTE": true}

func main() {
	if pf := os.Getenv("EVERYSTATE_GO_CPUPROFILE"); pf != "" {
		f, err := os.Create(pf)
		if err == nil {
			pprof.StartCPUProfile(f)
			defer pprof.StopCPUProfile()
		}
	}
	out := bufio.NewWriterSize(os.Stdout, 1<<16)
	code := run(os.Args[1:], out)
	out.Flush()
	pprof.StopCPUProfile()
	if pf := os.Getenv("EVERYSTATE_GO_MEMPROFILE"); pf != "" {
		if f, err := os.Create(pf); err == nil {
			pprof.Lookup("allocs").WriteTo(f, 0)
			f.Close()
		}
	}
	os.Exit(code)
}

func run(args []string, out *bufio.Writer) int {
	var o options
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-help" || a == "-h" || a == "--help":
			usage(out)
			return 0
		case a == "-config":
			if i+1 >= len(args) {
				fmt.Fprintln(out, "Error: Error: expect a file name for -config option.")
				return 1
			}
			i++
			o.config = args[i]
		case a == "-deadlock":
			o.noDeadlock = true
		case a == "-json":
			o.json = true
		case a == "-workers":
			if i+1 >= len(args) {
				fmt.Fprintln(out, "Error: Error: expect an integer or 'auto' for -workers option.")
				return 1
			}
			i++
			if args[i] == "auto" {
				o.workers = runtime.NumCPU()
			} else {
				n, err := strconv.Atoi(args[i])
				if err != nil || n < 1 {
					fmt.Fprintln(out, "Error: Error: worker number must be a positive integer.")
					return 1
				}
				o.workers = n
			}
		case ignoredWithArg[a]:
			i++
		case ignored[a] || strings.HasPrefix(a, "-D") || strings.HasPrefix(a, "-XX") || strings.HasPrefix(a, "-Xm"):
		case a == "-continue":
			fmt.Fprintln(out, "Warning: the option -continue is not supported by everystate: the check stops at the first violation.")
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(out, "Error: Error: unrecognized option: %s\n", a)
			return 1
		default:
			if o.spec != "" {
				fmt.Fprintf(out, "Error: Error: more than one specification given: %s\n", a)
				return 1
			}
			o.spec = a
		}
	}
	if o.spec == "" {
		usage(out)
		return 1
	}
	return check1(o, out)
}

func now() string { return time.Now().Format("2006-01-02 15:04:05") }

func check1(o options, out *bufio.Writer) int {
	start := time.Now()
	spec := o.spec
	if !strings.HasSuffix(spec, ".tla") {
		spec += ".tla"
	}
	abs, err := filepath.Abs(spec)
	if err != nil {
		abs = spec
	}
	cfgPath := o.config
	if cfgPath == "" {
		cfgPath = strings.TrimSuffix(spec, ".tla") + ".cfg"
	}
	text := !o.json
	workers := max(o.workers, 1)
	finish := func() {
		if text {
			d := time.Since(start)
			fmt.Fprintf(out, "Finished in %s at (%s)\n", duration(d), now())
		}
	}
	if text {
		fmt.Fprintln(out, "TLC2 Version 2.19 of 08 August 2024 (everystate-go "+version+")")
		w := "worker"
		if workers != 1 {
			w = "workers"
		}
		fmt.Fprintf(out, "Running breadth-first search Model-Checking with fp 0 and seed 0 with %d %s on %d cores with 0MB heap and 0MB offheap memory (everystate-go %s, Go, ShardedFPSet, MemStateQueue).\n", workers, w, runtime.NumCPU(), version)
		fmt.Fprintf(out, "Parsing file %s\n", abs)
	}
	cfgText, err := os.ReadFile(cfgPath)
	if err != nil {
		msg := fmt.Sprintf("Error: The file %s does not exist.", cfgPath)
		if o.json {
			out.Write(trace.SetupError("config", msg))
			out.WriteByte('\n')
		} else {
			fmt.Fprintln(out, msg)
			finish()
		}
		return exitConfig
	}
	value.ResetIntern()
	s, err := eval.Load(spec, string(cfgText))
	if err != nil {
		return loadError(o, out, err, finish)
	}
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
	for _, a := range s.Assumes {
		res := checkAssume(s, a)
		if res == "" {
			continue
		}
		if o.json {
			out.Write(trace.JSON(s, &check.Result{Status: check.StatusAssumption, Message: res}))
			out.WriteByte('\n')
		} else {
			fmt.Fprintln(out, "Computing initial states...")
			fmt.Fprintln(out, "Error: "+res)
			finish()
		}
		return exitAssumption
	}
	if text {
		for range s.Temporal {
			fmt.Fprintln(out, "Implied-temporal checking--satisfiability problem has 1 branches.")
		}
	}
	computing := false
	printComputing := func() {
		if text && !computing {
			computing = true
			fmt.Fprintln(out, "Computing initial states...")
		}
	}
	opts := check.Options{Workers: o.workers, NoDeadlock: o.noDeadlock}
	if text {
		opts.OnInitDone = func(n int64) { printComputing(); fmt.Fprintln(out, trace.InitLine(n)) }
		opts.OnLiveness = func(st check.Stats) {
			fmt.Fprintf(out, "Progress(%d) at %s: %s states generated, %s distinct states found, %s states left on queue.\n",
				st.Depth, now(), commas(st.Generated), commas(st.Distinct), commas(st.Queue))
			fmt.Fprintf(out, "Checking temporal properties for the complete state space with %d total distinct states at (%s)\n", st.Distinct, now())
		}
	}
	res, err := check.Check(context.Background(), s, opts)
	if err != nil {
		fmt.Fprintf(out, "Error: %v\n", err)
		return exitError
	}
	if o.json {
		out.Write(trace.JSON(s, res))
		out.WriteByte('\n')
	} else {
		printComputing()
		trace.Text(out, s, res)
		finish()
	}
	return exitCode(res)
}

func checkAssume(s *eval.Spec, a eval.AssumeInfo) (msg string) {
	loc := eval.SpanString(a.Span, a.Mod)
	defer func() {
		if r := recover(); r != nil {
			if ve, ok := r.(*value.Error); ok {
				msg = "Evaluating assumption " + loc + " failed.\n" + ve.Msg
				return
			}
			if ae, ok := r.(*eval.AssertError); ok {
				msg = "Evaluating assumption " + loc + " failed.\n" + ae.Msg
				return
			}
			panic(r)
		}
	}()
	v := s.EvalConst(a.Node)
	if b, ok := v.(value.Bool); ok && bool(b) {
		return ""
	}
	return "Assumption " + loc + " is false."
}

func exitCode(r *check.Result) int {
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

func loadError(o options, out *bufio.Writer, err error, finish func()) int {
	var le *eval.LoadError
	if !errors.As(err, &le) {
		fmt.Fprintf(out, "Error: %v\n", err)
		return exitError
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
		if o.json {
			out.Write(trace.SetupError("config", "Error: "+msg))
			out.WriteByte('\n')
		} else {
			fmt.Fprintln(out, "Error: "+msg)
			finish()
		}
		return exitConfig
	}
	if o.json {
		out.Write(trace.SetupError(kind, msg))
		out.WriteByte('\n')
	} else {
		fmt.Fprintln(out, msg)
		fmt.Fprintln(out, "Error: Parsing or semantic analysis failed.")
		finish()
	}
	return exitParse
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
