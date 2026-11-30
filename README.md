# goat

goat is a clean-room Go reimplementation of [everystate](https://github.com/mattzcarey/everystate), a
TLC-compatible TLA+ model checker. It ships as:

- `goat`: a drop-in replacement for the everystate 0.4.2 command line (same flags, `.cfg`
  handling, TLC-style text output, `-json` result object and exit codes); install or link it as
  `everystate` where a tool expects that name;
- a Go library (`github.com/taigrr/goat`);
- `goat-mcp`: a Model Context Protocol server exposing `check_spec`, `parse_spec` and
  `validate_spec`, `conform_trace`.

Static binaries (`CGO_ENABLED=0`), no runtime dependencies. License: 0BSD.

Status: under development; see [PROGRESS.md](PROGRESS.md) for the milestone log and open issues.

## Install

```sh
CGO_ENABLED=0 go install github.com/taigrr/goat/cmd/goat@latest
CGO_ENABLED=0 go install github.com/taigrr/goat/cmd/goat-mcp@latest
```

## Command line

```sh
goat [options] SPEC[.tla]

  -config FILE                  configuration file (default: SPEC.cfg)
  -deadlock                     do not check for deadlock
  -json                         print one JSON result object
  -tool                         TLC's -tool message framing
  -workers N|auto               search with N threads (the result is the same as with 1)
  -lncheck default|final|off    when temporal properties are checked
  -dump [dot[,actionlabels]] FILE   write the reachable state graph
  -simulate [num=N]             random behaviours instead of all states
  -depth N, -seed N, -aril N    simulation: steps per behaviour, random choices
  -fp N, -metadir DIR, ...      accepted for compatibility
```

| Exit | Meaning |
|---|---|
| 0 | no error |
| 10 | an ASSUME is false |
| 11 | deadlock |
| 12 | invariant (or safety-shaped temporal property) violated |
| 13 | liveness or action property violated |
| 75 | successor state not completely specified |
| 150 | parse or semantic error |
| 151 | configuration error |
| 255 | evaluation error |

`-json` prints one object:

```json
{"status":"invariant","name":"NoOrphanText","generated":700,"distinct":416,"queue":160,"depth":9,
 "trace":[{"action":null,"state":{"fails":"0","text":"FALSE"}},{"action":"Find","state":{"fails":"0","text":"FALSE"}}]}
```

Statuses: `ok`, `invariant`, `invariant-init`, `deadlock`, `action-property`, `liveness` (with
`loopTo`: the index of the state the behaviour returns to, `-1` for stuttering), `assumption`,
`error`, `incomplete`, `setup-error` (with `kind`: parse, semantic or config). TLC options without
an effect on the result (`-fp`, `-metadir`, `-cleanup`, `-terse`, `-D...`, ...) are accepted.

`-workers N` searches in parallel; the output (counts, traces, everything but the banner) is the
same as with one worker. Temporal properties are checked periodically during the search (at
65536 expanded states, then at every fourfold growth) and on the complete graph, as everystate
does; `-lncheck final` checks once at the end.

## Trace conformance

```
goat conform -trace run.jsonl [-hidden N] [-stutter] [-behavior] [-limit N] [-json] Spec.tla
```

Each line of the trace is an observation (`{"action":..,"state":{..}}`); goat reports whether
some behaviour of the spec explains it, or the first line that cannot be matched and why.

## Library

```go
res, err := goat.CheckSource(ctx, goat.Source{Module: tla, Config: cfg},
	goat.Options{Workers: 8})
if err != nil {
	return err
}
if res.Status != "ok" {
	for _, step := range res.Trace {
		fmt.Println(step.Action, step.State)
	}
}
```

`goat.Check` checks files on disk; `goat.Conform` / `ConformSource` check a recorded trace; `Parse` and `Validate` parse a module or bind a
configuration without checking. See [examples/library](examples/library/main.go). Checks run one
at a time within a process (the string table is shared); each uses `Options.Workers` threads.

## MCP server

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
  successors, splitting the next-state relation into actions as TLC names them; Naturals,
  Integers, Sequences, FiniteSets, TLC, Bags (partly).
- `check`: breadth-first search, invariants, constraints, VIEW, SYMMETRY, ALIAS, deadlock,
  implied invariants and actions, liveness (tableau x state graph with stuttering, Tarjan,
  fairness expanded as TLC does). The parallel search is level-synchronous: workers expand a level
  and claim new states in a sharded set keyed by (level, parent position, successor index); the
  smallest key wins, so numbering and every statistic are those of the one-worker search.
- `trace`: TLC-style text and the `-json` object. `cfg`: the `.cfg` parser.

## Compatibility

The acceptance gate is a harness (`cmd/compat`) that runs a binary over a corpus and compares its
normalized output (dates, durations, the banner) with outputs recorded from everystate 0.4.2:

```sh
make golden ORACLE=/path/to/everystate   # record
make compat                               # compare bin/goat
bin/compat -bin bin/goat -modes text,json,text-w8,json-w32 -run liveness
```

The corpus (`testdata/upstream`: everystate's test inputs under their MIT license, plus
`testdata/local`) has 117 cases, compared in text, JSON, `-workers 8`/`32`, `-tool`, `-dump`
and `-dump dot` modes. Everything matches except the counterexample cycle printed for three
liveness cases (verdict, counts and loop index match); see PROGRESS.md. The TLA+ community modules
are embedded (`stdlib/community`, MIT) with native versions of the operators TLC implements in
Java. `goat conform` (trace conformance: does a recorded JSONL trace match a behaviour of the
spec?) matches everystate on a 102-case corpus (`testdata/conform`), text and JSON.
Not implemented yet: PlusCal translation,
IOUtils' Java serialization. `-simulate` makes its own random choices (as everystate's differ from
TLC's), and `-dump dot` names nodes with goat's fingerprints rather than TLC's.

Known differences: for some liveness violations the cycle printed is a different (valid) cycle
than TLC's; the banner names goat.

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
