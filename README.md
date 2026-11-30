# everystate-go

A clean-room Go reimplementation of [everystate](https://github.com/mattzcarey/everystate), a
TLC-compatible TLA+ model checker. It ships as:

- `everystate`: a drop-in replacement for the everystate 0.4.2 command line (same flags, `.cfg`
  handling, TLC-style text output, `-json` result object and exit codes);
- a Go library (`github.com/taigrr/everystate-go`);
- `everystate-mcp`: a Model Context Protocol server exposing `check_spec`, `parse_spec` and
  `validate_spec`.

Static binaries (`CGO_ENABLED=0`), no runtime dependencies. License: 0BSD.

Status: under development; see [PROGRESS.md](PROGRESS.md) for the milestone log and open issues.

## Install

```sh
CGO_ENABLED=0 go install github.com/taigrr/everystate-go/cmd/everystate@latest
CGO_ENABLED=0 go install github.com/taigrr/everystate-go/cmd/everystate-mcp@latest
```

## Command line

```sh
everystate [-config FILE] [-deadlock] [-json] [-workers N|auto] SPEC[.tla]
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
same as with one worker.

## Library

```go
res, err := everystate.CheckSource(ctx, everystate.Source{Module: tla, Config: cfg},
	everystate.Options{Workers: 8})
if err != nil {
	return err
}
if res.Status != "ok" {
	for _, step := range res.Trace {
		fmt.Println(step.Action, step.State)
	}
}
```

`everystate.Check` checks files on disk; `Parse` and `Validate` parse a module or bind a
configuration without checking. See [examples/library](examples/library/main.go). Checks run one
at a time within a process (the string table is shared); each uses `Options.Workers` threads.

## MCP server

```json
{"mcpServers": {"everystate": {"command": "everystate-mcp"}}}
```

| Tool | Input | Output |
|---|---|---|
| `check_spec` | `spec`, `cfg`, optional `modules`, `workers`, `no_deadlock`, `text` | the `-json` result plus `exitCode` (and the TLC text) |
| `parse_spec` | `spec` | module name, extends, constants, variables, definitions, or the syntax error |
| `validate_spec` | `spec`, `cfg`, optional `modules` | `ok`, or the error kind and message; actions, invariants, properties |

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
make compat                               # compare bin/everystate
bin/compat -bin bin/everystate -modes text,json,text-w8,json-w32 -run liveness
```

The corpus (`testdata/upstream`: everystate's test inputs under their MIT license, plus
`testdata/local`) has 115 cases, 230 runs in text and JSON: **222 match (96.5%)**, the same with
`-workers 8`. The remaining differences are listed in PROGRESS.md. The TLA+ community modules
are embedded (`stdlib/community`, MIT) with native versions of the operators TLC implements in
Java. Not implemented yet: parameterized instances, `-simulate`, `-dump`, `-tool`, `conform`,
PlusCal, periodic liveness checking (`-lncheck`), IOUtils' Java serialization.

Known differences: for some liveness violations the cycle printed is a different (valid) cycle
than TLC's; the banner names everystate-go.

## Performance

`bench/bench.py` compares wall time and peak memory with everystate (16 cores, 32 threads):

| spec (distinct states) | workers | everystate-go | everystate |
|---|---|---|---|
| workers-ok (340k) | 32 | 0.18 s | 0.17 s |
| constraints-ok (231k) | 32 | 0.15 s | 0.15 s |
| many-init (46k) | 32 | 0.05 s | 0.09 s |
| DocQueue-Stuck (25k) | 32 | 0.05 s | 0.08 s |

## License

0BSD (see LICENSE), except `stdlib/community/` (the TLA+ CommunityModules, MIT, see
`stdlib/community/LICENSE`). This is a clean-room reimplementation, written from the TLA+ language
definition and the observed behaviour of the everystate and TLC binaries; everystate's source
code was not used. The test inputs under `testdata/upstream/` come from everystate and remain under
their MIT license (`testdata/upstream/LICENSE`).

Dependencies: only `everystate-mcp` links the official MCP Go SDK
(`github.com/modelcontextprotocol/go-sdk`, MIT/Apache-2.0) and its dependencies. The library and
the command line use the Go standard library only.
