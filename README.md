# goat

goat is a TLA+ model checker written in Go, compatible with
[TLC](https://github.com/tlaplus/tlaplus) and a clean-room reimplementation of
[everystate](https://github.com/mattzcarey/everystate) 0.4.2. It ships as:

- `goat`: a command line compatible with everystate's (flags, `.cfg` handling, TLC-style text,
  `-json` result object, `-tool` framing, exit codes); install or link it as `everystate` where
  a tool expects that name;
- a Go library, `github.com/taigrr/goat`;
- `goat-mcp`: a Model Context Protocol server.

Static binaries, no runtime dependencies. License: 0BSD.

## Install

Download a binary from the [releases](https://github.com/taigrr/goat/releases), or:

```sh
go install github.com/taigrr/goat/cmd/goat@latest
go install github.com/taigrr/goat/cmd/goat-mcp@latest
```

## Command line

```sh
goat [options] SPEC[.tla]

  -config FILE                      configuration file (default: SPEC.cfg)
  -deadlock                         do not check for deadlock
  -json                             print one JSON result object
  -tool                             TLC's -tool message framing
  -workers N|auto                   search with N threads (the result is the same as with 1)
  -lncheck default|final|off        when temporal properties are checked
  -dump [dot[,actionlabels]] FILE   write the reachable state graph
  -simulate [num=N]                 random behaviours instead of all states
  -depth N, -seed N, -aril N        simulation: steps per behaviour, random choices
  -version                          print the version
  -fp N, -metadir DIR, ...          accepted for compatibility
```

| Exit | Meaning |
|---|---|
| 0 | no error |
| 10 | an ASSUME is false |
| 11 | deadlock |
| 12 | invariant (or safety-shaped temporal property) violated |
| 13 | liveness or action property violated |
| 75 | successor state not completely specified |
| 76 | error evaluating an invariant (text output; `-json` reports 255) |
| 150 | parse or semantic error |
| 151 | configuration error |
| 255 | evaluation error |

`-json` prints one object:

```json
{"status":"invariant","name":"NoOrphanText","generated":700,"distinct":416,"queue":160,"depth":9,
 "trace":[{"action":null,"state":{"fails":"0","text":"FALSE"}},{"action":"Find","state":{"fails":"0","text":"FALSE"}}]}
```

Statuses: `ok`, `invariant`, `invariant-init`, `deadlock`, `action-property`, `liveness` (with
`loopTo`, the index of the state the behaviour returns to, `-1` for stuttering), `assumption`,
`error`, `incomplete`, `setup-error` (with `kind`: parse, semantic or config).

`-workers N` gives the same output (counts, traces, everything but the banner) as one worker.
Temporal properties are checked periodically during the search (at 65536 expanded states, then
at every fourfold growth) and on the complete graph; `-lncheck final` checks once at the end.

## Trace conformance

```sh
goat conform -trace run.jsonl [-hidden N] [-stutter] [-behavior] [-limit N] [-json] Spec.tla
```

Each line of the trace is an observation, `{"action": ..., "state": {...}}`. goat reports whether
some behaviour of the spec explains the trace, or the first line that cannot be matched and why.

## Library

```go
res, err := goat.CheckSource(ctx, goat.Source{Module: tla, Config: cfg},
	goat.Options{Workers: 8})
if err != nil {
	return err
}
if res.Status != goat.StatusOK {
	for _, step := range res.Trace {
		fmt.Println(step.Action, step.State)
	}
}
```

- `goat.Check` checks files on disk; `CheckSource` checks text.
- `goat.Conform` / `ConformSource` check a recorded trace against a spec.
- `goat.Parse` and `goat.Validate` parse a module or bind a configuration without checking.
- `Options.Sandbox` disables the operators that run commands, write files or read the
  environment (`IOExec`, `IOSerialize`, `Serialize`, `JsonSerialize`, `CSVWrite`, `IOEnv`);
  use it for untrusted specs. `Options.MaxStates` stops the search with `state-limit`.
- Checks run one at a time within a process (the string table is shared); each uses
  `Options.Workers` threads. The context cancels a running check.

See [examples/library](examples/library/main.go).


## MCP server

Specs run sandboxed (see `Options.Sandbox`).

```json
{"mcpServers": {"goat": {"command": "goat-mcp"}}}
```

| Tool | Input | Output |
|---|---|---|
| `check_spec` | `spec`, `cfg`, optional `modules`, `workers`, `no_deadlock`, `text` | the `-json` result plus `exitCode` (and the TLC text) |
| `parse_spec` | `spec` | module name, extends, constants, variables, definitions, or the syntax error |
| `validate_spec` | `spec`, `cfg`, optional `modules` | `ok`, or the error kind and message; actions, invariants, properties |
| `conform_trace` | `spec`, `cfg`, `trace` (JSON Lines), optional `modules`, `hidden`, `stutter`, `behavior`, `limit`, `text` | `status` (conforms, mismatch, ...), `line`, the full `report` |

## How it works

- `tla/lexer`, `tla/parser`, `tla/ast`: hand-written lexer and precedence parser (layout-sensitive
  `/\` and `\/` lists, SANY's precedence-conflict rules, proofs skipped).
- `tla/value`: TLC's values and their order (strings by interning order, model values first), the
  pretty printer TLC uses in traces, fingerprints, a compact pointer-free state encoding.
- `tla/eval`: compiles definitions and evaluates expressions; enumerates initial states and
  successors, splitting the next-state relation into actions as TLC names them; the standard
  modules and the TLA+ CommunityModules (`stdlib/community`), with native versions of the
  operators TLC implements in Java.
- `check`: breadth-first search, invariants, constraints, VIEW, SYMMETRY, ALIAS, deadlock,
  implied invariants and actions, liveness (tableau x state graph with stuttering, Tarjan,
  fairness expanded as TLC does), random simulation. The parallel search is level-synchronous:
  workers expand a level and claim new states in a sharded set keyed by (level, parent
  position, successor index); the smallest key wins, so numbering and every statistic are those
  of the one-worker search. Temporal properties are checked concurrently and their atoms are
  precomputed by workers; simulation draws each behaviour from its own random stream, so its
  output too is independent of the worker count.
- `trace`: TLC-style text and the `-json` object. `cfg`: the `.cfg` parser.
- `conform`: trace conformance.

## Compatibility

`cmd/compat` runs a binary over a corpus of 462 cases and compares its normalized output (dates,
durations and the banner removed) with outputs recorded from the everystate 0.4.2 binary, in
text, JSON, `-workers 8`, `-tool`, `-dump` and `-dump dot` modes; every run matches. The corpus
holds everystate's test inputs (`testdata/upstream`, MIT), the TLA+ CommunityModules tests,
trace-conformance cases (`testdata/conform`) and goat's own cases (`testdata/local`, including
an evaluation-error matrix).

```sh
make compat                                  # compare bin/goat with the recorded outputs
make golden ORACLE=/path/to/everystate       # re-record them
bin/compat -bin bin/goat -modes text,json,text-w8 -run liveness
```

Differences from everystate: `-dump dot` names nodes with goat's fingerprints (the harness
renumbers them), `-simulate` makes its own random choices (as everystate's differ from TLC's),
and the banner names goat. PlusCal is not translated.

## Performance

`bench/bench.py` compares wall time and peak memory with everystate (16 cores, 32 threads):

| spec (distinct states) | 1 worker goat / everystate | 32 workers goat / everystate |
|---|---|---|
| workers-ok (340k) | 0.66 / 0.64 s | 0.145 / 0.170 s |
| constraints-ok (231k) | 0.60 / 0.64 s | 0.131 / 0.146 s |
| big N=90 (761k) | 1.45 / 1.46 s | 0.286 / 0.296 s |
| many-init (46k) | 0.11 / 0.08 s | 0.040 / 0.086 s |
| DocQueue-Stuck (25k) | 0.14 / 0.10 s | 0.041 / 0.080 s |

## License

0BSD (see LICENSE), except `stdlib/community/` (the TLA+ CommunityModules, MIT, see
`stdlib/community/LICENSE`). This is a clean-room reimplementation, written from the TLA+ language
definition and the observed behaviour of the everystate and TLC binaries; everystate's source
code was not used. The test inputs under `testdata/upstream/` come from everystate and remain under
their MIT license (`testdata/upstream/LICENSE`).

Dependencies: only `goat-mcp` links the official MCP Go SDK
(`github.com/modelcontextprotocol/go-sdk`, MIT/Apache-2.0) and its dependencies. The library and
the command line use the Go standard library only.
