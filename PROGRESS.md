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
- [ ] M1 lexer, parser, cfg
- [ ] M2 evaluator, sequential BFS, invariants, deadlock (DocQueue 11-step trace)
- [ ] M3 parallel BFS, deterministic traces, benchmarks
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
