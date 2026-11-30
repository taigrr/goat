# Progress

## Clean-room rule
Implemented from the TLA+ language definition (Specifying Systems, the TLA+ grammar) and from the
observed behaviour of the everystate 0.4.2 binary (used as an oracle). everystate's Rust source is
not read or translated. Its test inputs are vendored under testdata/upstream/ with their MIT notice.

## Layout
- `internal/compat`, `cmd/compat`: compat harness (case discovery, run, normalize, golden record/diff)
- `tools/extract-corpus.mjs`: materializes everystate's test inputs into `testdata/upstream/<group>/<case>/`
- `testdata/local/`: our own cases (DocQueue from the research run)
- `testdata/golden/`: normalized oracle outputs (`text.json`, `json.json` per case)
- planned: `tla/{lexer,parser,ast,eval}`, `cfg`, `check`, `trace`, `cmd/everystate`, `cmd/everystate-mcp`, root package API

## Milestones
- [x] M0 skeleton, LICENSE, harness, corpus (115 cases x 2 modes), baseline
- [x] M1 lexer, parser, cfg
- [x] M2 evaluator, sequential BFS, invariants, deadlock (DocQueue 11-step trace, byte-identical)
- [x] M3 parallel BFS, deterministic traces, benchmarks (bench/bench.py)
- [ ] M4 liveness and fairness
- [ ] M5 MCP server, library API, docs
- [ ] M6 coverage toward >=95% parity

## Baseline (M0)
Oracle: everystate 0.4.2 (/tmp/research-everystate/target/release/everystate).
Oracle vs its own goldens: 230/230 (deterministic after normalization).
Oracle exit codes over 115 cases: 0 x67, 12 x28, 13 x11, 150 x5, 10/11/75/255 x1 each.
Stub binary: 0/230.

## Notes
- Set TMPDIR=/tmp on this machine (the inherited TMPDIR does not exist); the Makefile does it.
- Corpus not included yet: tlaplus/Examples (git clone blocked here), pcal tests (PlusCal is out of scope for now), conform/simulate tests.

## Status (after M3)
Compat (text+json, 230 runs): ~150/230. Groups: local 8/8, examples 4/4, cli 2/2, misc 2/2,
regress 72/80, workers 46/52, liveness 12/46 (M4), community 0/42 (community modules, M6).
`-workers 8` gives byte-identical output to `-workers 1` on every corpus case (modes text-w8/json-w8).

## Decisions
- Parallel search = speculative expansion: workers expand queued states ahead (successors,
  fingerprints, constraint/invariant/implied-action verdicts for unseen states) and a single
  committer replays the sequential algorithm over the results. Same numbering, counts, traces.
- Order-dependent specs (Print/PrintT/TLCSet/TLCGet/RandomElement/JavaTime reachable from the
  checked definitions) run sequentially. New strings during parallel expansion: interning is
  frozen; a worker that would intern a new string hands the state back to the committer, which
  expands it with workers paused (deterministic intern order).
- States are stored encoded (value codec, pointer-free 4MB chunks); fingerprint = hash of the
  encoding unless VIEW/SYMMETRY. Sharded FP set (256 shards).
- Variable print order: simulation of TLC's java.util.Hashtable over SANY's symbol table.
- Pretty printer: col + len(flat) + trailing-delimiters <= 80; differentially tested against
  `everystate --ppr` (3000 random values at width 80 pass). Narrow widths still differ (unused).

## Perf (bench/bench.py, 32-core box)
workers-ok (340k distinct): go 1.76s/0.42s/0.59s at 1/8/32 workers; everystate 0.65/0.21/0.19.
Memory lower than everystate (82-145MB vs 100-248MB). Sequential evaluator ~2.7x slower:
allocation-heavy; to optimize later (Env/closure allocations, set construction).
Above ~8 workers the committer and spinning workers limit scaling.

## Open issues
- Liveness / temporal properties (M4). Labels & subexpression selectors (4 regress cases).
- Community modules (FiniteSetsExt, Folds, Functions, SequencesExt, Graphs, Json, CSV, IOUtils,
  Bitwise, ...) not implemented. Background jobs get killed on this machine: run compat in the
  foreground per group (`bin/compat -run <group>`).
