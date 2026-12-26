// Command goat is a TLC-compatible TLA+ model checker, a drop-in replacement for the
// everystate 0.4.2 command line.
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"

	"github.com/taigrr/goat/conform"
	"github.com/taigrr/goat/internal/run"
)

func usage(w *bufio.Writer) {
	fmt.Fprintf(w, "goat %s - a TLA+ model checker (TLC-compatible command line)\n\n", run.Version)
	fmt.Fprintln(w, "Usage: goat [options] SPEC[.tla]")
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
var ignoredWithArg = map[string]bool{"-fp": true, "-metadir": true, "-coverage": true,
	"-checkpoint": true, "-maxSetSize": true, "-fpmem": true, "-fpbits": true, "-recover": true, "-userFile": true,
	"-dfid": true}
var ignored = map[string]bool{"-cleanup": true, "-terse": true, "-nowarning": true, "-gzip": true,
	"-modelcheck": true, "-noTE": true, "-debug": true, "-generateSpecTE": true}

func main() {
	if pf := os.Getenv("GOAT_CPUPROFILE"); pf != "" {
		f, err := os.Create(pf)
		if err == nil {
			pprof.StartCPUProfile(f)
			defer pprof.StopCPUProfile()
		}
	}
	out := bufio.NewWriterSize(os.Stdout, 1<<16)
	code := runCLI(os.Args[1:], out)
	out.Flush()
	pprof.StopCPUProfile()
	if pf := os.Getenv("GOAT_MEMPROFILE"); pf != "" {
		if f, err := os.Create(pf); err == nil {
			pprof.Lookup("allocs").WriteTo(f, 0)
			f.Close()
		}
	}
	os.Exit(code)
}

func runCLI(args []string, out *bufio.Writer) int {
	if len(args) > 0 && args[0] == "conform" {
		return conformCLI(args[1:], out)
	}
	var o run.Options
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-help" || a == "-h" || a == "--help":
			usage(out)
			return 0
		case a == "-version" || a == "--version":
			fmt.Fprintln(out, "goat", run.Version)
			return 0
		case a == "-config":
			if i+1 >= len(args) {
				fmt.Fprintln(out, "Error: Error: expect a file name for -config option.")
				return 1
			}
			i++
			o.Config = args[i]
		case a == "-deadlock":
			o.NoDeadlock = true
		case a == "-dump":
			if i+1 < len(args) && strings.HasPrefix(args[i+1], "dot") {
				i++
				o.DumpDot = true
				o.DumpLabels = strings.Contains(args[i], "actionlabels")
			}
			if i+1 >= len(args) {
				fmt.Fprintln(out, "Error: Error: A file name for dumping states required.")
				return 1
			}
			i++
			o.DumpFile = args[i]
		case a == "-lncheck":
			if i+1 >= len(args) {
				fmt.Fprintln(out, "Error: Error: expect a strategy such as final for -lncheck option.")
				return 1
			}
			i++
			switch v := strings.ToLower(args[i]); {
			case strings.Contains(v, "final"):
				o.LnCheck = "final"
			case v == "off":
				o.LnCheck = "off"
			default:
				o.LnCheck = "default"
			}
		case a == "-simulate":
			o.Simulate = true
			if i+1 < len(args) && (strings.HasPrefix(args[i+1], "num=") || strings.HasPrefix(args[i+1], "file=")) {
				i++
				for _, kv := range strings.Split(args[i], ",") {
					if v, ok := strings.CutPrefix(kv, "num="); ok {
						n, err := strconv.ParseInt(v, 10, 64)
						if err != nil || n < 1 {
							fmt.Fprintln(out, "Error: Error: num= expects a positive integer.")
							return 1
						}
						o.Num = n
					}
				}
			}
		case a == "-depth" || a == "-seed" || a == "-aril":
			if i+1 >= len(args) {
				fmt.Fprintf(out, "Error: Error: expect an integer for %s option.\n", a)
				return 1
			}
			i++
			n, err := strconv.ParseInt(args[i], 10, 64)
			if err != nil {
				fmt.Fprintf(out, "Error: Error: expect an integer for %s option.\n", a)
				return 1
			}
			switch a {
			case "-depth":
				o.Depth = int(n)
			case "-seed":
				o.Seed, o.SeedSet = n, true
			case "-aril":
				o.Aril = n
			}
		case a == "-json":
			o.JSON = true
		case a == "-tool":
			o.Tool = true
		case a == "-workers":
			if i+1 >= len(args) {
				fmt.Fprintln(out, "Error: Error: expect an integer or 'auto' for -workers option.")
				return 1
			}
			i++
			if args[i] == "auto" {
				o.Workers = runtime.NumCPU()
			} else {
				n, err := strconv.Atoi(args[i])
				if err != nil || n < 1 {
					fmt.Fprintln(out, "Error: Error: worker number must be a positive integer.")
					return 1
				}
				o.Workers = n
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
			if o.Spec != "" {
				fmt.Fprintf(out, "Error: Error: more than one specification given: %s\n", a)
				return 1
			}
			o.Spec = a
		}
	}
	if o.Spec == "" {
		usage(out)
		return 1
	}
	out.Flush()
	return run.Run(context.Background(), o, os.Stdout).Exit
}

func conformCLI(args []string, out *bufio.Writer) int {
	o := run.ConformOptions{Opts: conform.Options{Limit: conform.DefaultLimit}}
	num := func(i int, flag string) (int, bool) {
		if i >= len(args) {
			fmt.Fprintf(out, "Error: Error: expect an integer for %s option.\n", flag)
			return 0, false
		}
		n, err := strconv.Atoi(args[i])
		if err != nil || n < 0 {
			fmt.Fprintf(out, "Error: Error: expect an integer for %s option.\n", flag)
			return 0, false
		}
		return n, true
	}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-trace":
			i++
			if i >= len(args) {
				fmt.Fprintln(out, "Error: Error: expect a file name for -trace option.")
				return 1
			}
			o.Trace = args[i]
		case "-config":
			i++
			if i >= len(args) {
				fmt.Fprintln(out, "Error: Error: expect a file name for -config option.")
				return 1
			}
			o.Config = args[i]
		case "-hidden":
			i++
			n, ok := num(i, a)
			if !ok {
				return 1
			}
			o.Opts.Hidden = n
		case "-limit":
			i++
			n, ok := num(i, a)
			if !ok {
				return 1
			}
			o.Opts.Limit = n
		case "-stutter":
			o.Opts.Stutter = true
		case "-behavior":
			o.Opts.Behavior = true
		case "-noconstraints":
			o.Opts.NoConstraints = true
		case "-json":
			o.JSON = true
		case "-help", "-h", "--help":
			fmt.Fprint(out, conformHelp)
			return 0
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(out, "Error: Error: unrecognized option: %s\n", a)
				return 1
			}
			o.Spec = a
		}
	}
	if o.Spec == "" || o.Trace == "" {
		fmt.Fprintln(out, "Usage: goat conform [options] -trace TRACE SPEC[.tla]")
		return 1
	}
	out.Flush()
	return run.Conform(o, os.Stdout)
}

const conformHelp = `goat conform - check that a recorded run of the real system is a behaviour of the spec

Usage: goat conform [options] -trace TRACE SPEC[.tla]

  -trace FILE      the recorded run: JSON Lines (one observation per line) or one JSON array
  -config FILE     configuration file (default: SPEC.cfg), read as for model checking
  -hidden N        up to N unlogged steps may happen before each observation (default 0)
  -stutter         an observation without an "action" may also be a snapshot of an unchanged state
  -behavior        print one full-state behaviour of the spec that matches the trace
  -limit N         stop when more than N spec states are consistent with the trace (default 100000)
  -noconstraints   ignore CONSTRAINT and ACTION_CONSTRAINT bounds of the configuration
  -json            print a single JSON result object

An observation is a JSON object; every key is optional and other keys are ignored:
  {"action": "Handle", "params": [1], "state": {"charges": 1, "queue": ["a", "b"]}}
  action   name of the spec action that happened (omit it: any action)
  params   the action's arguments, as an array or as an object by parameter name
  state    values of some or all spec variables after the step; variables left out are unconstrained
The first observation describes the initial state; if it names an action, the initial state is
taken as unlogged. JSON is matched against the spec's value: an array is a sequence or a set, an
object a record or a function, a string a string or a model value. {"k": 1, "...": 0} matches a
record or function with at least the key k.

Exit status: 0 the trace conforms, 20 it does not, 21 the trace is unreadable or malformed,
22 too many candidate states (no verdict), 12 the recorded behaviour violates an invariant of the
configuration, 10 assumption, 150 parse error, 151 config error, 255 evaluation error.
`
