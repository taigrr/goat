# Progress

Project name: **goat** (module github.com/taigrr/goat; repo dir ~/code/foss/goat; binaries `goat`,
`goat-mcp`; drop-in for `everystate` by name via install/symlink).

## Clean-room rule
Implemented from the TLA+ language definition (Specifying Systems, the TLA+ grammar) and from the
observed behaviour of the everystate 0.4.2 binary (used as an oracle). everystate's Rust source is
not read or translated. Its test inputs are vendored under testdata/upstream/ with their MIT notice.

## Layout
- `goat.go`, `parse.go`: library API (Check, CheckSource, Parse, Validate)
- `cmd/goat` (CLI), `cmd/goat-mcp` (MCP server), `cmd/compat` + `internal/compat` (harness)
- `internal/run`: the command line's check flow (text, -json, -tool, -simulate, -dump), shared by
  CLI, library and MCP
- `tla/lexer`, `tla/parser`, `tla/ast`, `tla/value`, `tla/eval`; `cfg`; `check` (BFS, parallel
  level-synchronous and committer searches, liveness, simulation, dump); `trace` (output)
- `stdlib/community`: embedded CommunityModules (MIT)
- `testdata/upstream` (everystate test inputs, MIT), `testdata/local`, `testdata/golden`,
  `testdata/sim`; `tools/extract-corpus.mjs`; `bench/`

## Current status (summary)
Compat: 3092/3092 runs pass (462 cases; text, json, -workers 8, -tool, dot, dump), including
workers/liveness{,-view,-symmetry}, a 238-case evaluation-error corpus (testdata/local/errors)
and temporal-branch cases (testdata/local/temporal-*), all recorded from the everystate 0.4.2
binary. goat beats everystate at 32 workers on every bench spec.
Out of scope: PlusCal; everystate's fingerprint values (dot node names; the harness renumbers
them); narrow pretty-printer widths (never used by the checker).

Oracle: `gh release download v0.4.2 -R mattzcarey/everystate -p 'everystate-<os>-<arch>.tar.gz'`,
then `make golden ORACLE=/path/to/everystate` (or `bin/compat -record -oracle ... -run <case>`).

## Milestones
- [x] M0 skeleton, LICENSE, harness, corpus (115 cases x 2 modes), baseline
- [x] M1 lexer, parser, cfg
- [x] M2 evaluator, sequential BFS, invariants, deadlock (DocQueue 11-step trace, byte-identical)
- [x] M3 parallel BFS, deterministic traces, benchmarks (bench/bench.py)
- [x] M4 liveness and fairness
- [x] M5 MCP server, library API, docs
- [x] M6 coverage toward >=95% parity (222/230 = 96.5%)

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

## M4 (liveness)
- Negated property /\ fairness (WF/SF expanded as TLC does) in NNF; top-level conjuncts of the
  forms []<>g and <>[]g (g temporal-free, []<>p \/ []<>q merged) are checked on SCCs, the rest
  goes to a tableau (GPVW-style expansion with promise fulfilment). Product with the state graph
  (stuttering step last among a state's successors); Tarjan from the initial product nodes; the
  first completed SCC that satisfies everything (after restricting to <>[] edges) is reported.
- Counterexample: entry = SCC member whose state is nearest to an initial state; prefix = BFS
  path in the product; cycle = greedy BFS to each unmet condition, then back. Stuttering-only
  steps that change only the tableau node are dropped. "State k: Stuttering" / "Back to state".
- Specs without fairness whose negated property has no []<>/<>[] part are checked during the
  search (finite witnesses), exit 12, like TLC.
- Result: all 20 test/liveness cases match (text+json, -workers 8 too). workers/liveness,
  -view, -symmetry: verdict, counts and loop index match, but TLC picks a different (longer)
  cycle; its cycle-construction order is not yet reproduced.
- Not done: periodic liveness checking during the search (-lncheck default thresholds), more than
  1 branch in the "satisfiability problem has N branches" line, \AA/\EE.

## Scaling pass (after M4)
- New default parallel mode: level-synchronous search (check/level.go). All workers expand a
  level; new states are claimed in a sharded set with key (level, parent position, successor
  index), smallest wins, which is exactly the sequential first-discovery. Winners are numbered by
  prefix sums; the first stopping event (violation, error, deadlock) in sequential order is
  replayed with the sequential statistics. Used when the spec is not order-dependent and has no
  temporal properties; otherwise the speculative committer (par.go) is used. A level that would
  intern a new string falls back to the committer search.
- Allocation work: continuation slabs instead of closures in action enumeration, reusable
  per-worker contexts, no copying of successor states, scratch encoding, slim successor records,
  sorted-set merges for \cup and \.
- Numbers (16 cores / 32 threads), seconds, everystate-go vs everystate:
  workers-ok 340k: w8 0.235/0.197, w16 0.191/0.185, w32 0.180/0.172
  constraints-ok 231k: w32 0.147/0.150; many-init w32 0.047/0.085; DocQueue-Stuck w32 0.046/0.082
  big N=90 761k: w1 2.52/1.50, w32 0.355/0.296
- Sequential evaluator is still ~1.7x slower than everystate; the next big step is compiling the
  AST to closures (or a register VM) instead of the interface type switch.

## M5
- Library: root package `everystate` (Check, CheckSource, Parse, Validate; Result mirrors -json
  plus ExitCode and Output). internal/run holds the CLI's check flow, shared by all front ends.
- MCP: cmd/everystate-mcp (official go-sdk v1.8.0): check_spec, parse_spec, validate_spec; tested
  with in-memory transports. Only this binary pulls the SDK.
- README rewritten; examples/library.

## M6 (coverage)
Compat (text + json, 230 runs): **222/230 (96.5%)**; with -workers 8 modes the same cases pass.
| group | pass |
|---|---|
| local (DocQueue etc.) | 8/8 |
| examples, cli, misc | 8/8 |
| regress | 78/80 |
| liveness | 40/40 |
| community + community-official | 42/42 |
| workers | 46/52 |

Remaining diffs (all 8):
- regress/labels-and-subexpression-selectors (text, json): needs parameterized instances
  (`P(n) == INSTANCE M WITH c <- n`, `P(4)!Sum(..)`, `P!Sum!@`), not implemented.
- workers/liveness, liveness-view, liveness-symmetry (text, json): verdict, state counts and the
  loop index match, but TLC prints a longer cycle; its cycle-construction order is not reproduced.

Done in M6: embedded CommunityModules (stdlib/community, MIT notice), native TLCExt, Bags and
overrides for the operators TLC implements in Java (Folds/FiniteSetsExt/Functions/BagsExt/
SequencesExt folds and helpers, Json, CSV, Statistics.ChiSquare with commons-math rescaling,
Graphs/UndirectedGraphs, VectorClocks, Combinatorics), with the error messages the fixtures pin
down; lazy sets/functions over infinite domains; memoized recursive functions; assumption-only
configurations; subexpression selectors and labels; selector error messages.
Integers are still 64-bit except where everystate visibly wraps to 32 bits (Json numbers,
choose overflow).

## Conform (trace conformance)
- `conform/` package + `goat conform` subcommand; corpus of 102 cases from
  `tools/conform-cases.py` in `testdata/conform`, goldens in `testdata/golden/conform`:
  204/204 (text, json). Library `goat.Conform`/`ConformSource`, MCP
  `conform_trace` (in-memory transport test), `conform -help` matching everystate: done.

## Next
- Evaluator speed (closure compilation) to pull ahead of everystate on large specs.
- Parameterized instances; TLC's liveness cycle order; periodic -lncheck; -simulate, -dump,
  -tool, conform (all done); PlusCal.

## Evaluator pass (after M6)
Method dispatch per node instead of a type switch; closed constant subexpressions evaluated once;
small set literals enumerated in place for `v' \in {..}`; `S \cup {e}` / `S \ {e}` without
building `{e}`; parent states decoded into a per-worker arena; closure-free sequential loop;
UNCHANGED variable lists cached on nodes. bench (16 cores/32 threads), goat vs everystate:
workers-ok w1 0.66/0.64, w32 0.145/0.170; constraints-ok w32 0.131/0.146; big-N90 w32
0.286/0.296; many-init w32 0.040/0.086; DocQueue-Stuck w32 0.041/0.080.
Note: a lock-free claim table was tried and was not faster than the sharded mutex map; the
remaining parallel overhead is mostly lower all-core clock (CPU time at 4 workers is 1.4x the
sequential, at 32 2.8x).

## Parameterized instances
`P(x) == INSTANCE M WITH c <- e(x)`: substitutions are compiled over the instance parameters and
read them from an argument stack on the evaluation context; `P(args)!Op`, `P!Op!@` as an
operator, named THEOREM/ASSUME as selector targets, LAMBDA as a binder for `!(args)`, and primed
operator parameters that stand for variables (`v' = ...` with v bound to x) assign x'.
Compat: **224/230 (97.4%)**. Remaining: workers/liveness, -view, -symmetry (TLC's cycle choice).

## -simulate and -lncheck
- `-simulate [num=N]`, `-depth N` (steps), `-seed`, `-aril`: random behaviours (PCG seeded by
  seed and aril, reproducible), invariants and deadlock on every state, action properties on every
  step (stuttering steps left out of the trace), temporal properties on each lasso (a behaviour
  that returns to one of its states) checked with the liveness engine on that lasso. Text and
  -json follow everystate's simulation output (mode, traces, seed, aril, distinct/queue -1).
  The random choices differ from everystate's (as everystate's differ from TLC's).
  Behaviour i draws from its own PCG stream (seed, aril ^ mix(i)), so -workers N generates
  behaviours in parallel with the same traces, counts and statistics as -workers 1 (the lowest
  index violation is reported). This changed the per-seed output of earlier goat versions once.
- `-lncheck default|final|off`: periodic temporal checks on the expanded part of the graph at
  65536 expanded states, then at every fourfold growth (GOAT_LNCHECK_FIRST /
  EVERYSTATE_LNCHECK_FIRST override the first threshold), stopping on a violation; final checks
  once; off never (the progress line is still printed). Output identical to everystate on
  LnShallow K=5 M=9 (Stable stops early, Flips/Toggle complete), also with -workers.
  New compat cases testdata/local/LnShallow-*-periodic.

## -dump and -tool
- `-dump FILE` (FILE.dump: the distinct states in BFS order) and `-dump dot[,actionlabels] FILE`
  (GraphViz: nodes, edges in generation order with optional action labels, rank groups per
  level of the states with successors). Node names are goat's fingerprints, not TLC's, so the
  compat modes `dot`/`dump` renumber fingerprints by first appearance; graphs are otherwise
  identical to everystate's (also checked on the 340k-state workers graph). -dump runs the
  search sequentially.
- `-tool`: TLC's message framing (@!@!@STARTMSG code:class), produced from the text output;
  `-tool -json` is plain -json. Compat modes `tool`, `tool-json`: all pass except the 3
  liveness-cycle cases.
- Compat with all modes (text, json, text/json -w8, tool, tool-json, dot, dump): everything
  except workers/liveness{,-view,-symmetry} matches. Large dot/dump goldens (>300 KB) are not
  kept; the harness skips them.

## Completion pass
- Liveness counterexample cycle as TLC prints it: from the loop entry, a shortest path to the
  SCC member the search discovered last, that member's first edge, then the shortest path back
  (with any unmet fairness/promise conditions visited in between). workers/liveness* pass.
- IOUtils natively: IOEnv, atoi, IOExec/IOEnvExec/IOExecTemplate/IOEnvExecTemplate,
  IOSerialize/IODeserialize in TLC's value-stream format (compression unsupported, as in
  everystate), TXT Serialize/Deserialize. IOUtilsTests is a compat case.
- Native Bitwise (&, |, ^^, Not, shiftR) and a quadratic CausalOrder (the community tests
  timed out on slow machines).
- Evaluation errors match everystate: messages located with "(evaluating the expression at
  ...)" where it locates them; Init/Next errors framed as TLC's unexpected exception;
  invariant errors "Evaluating invariant X failed." (text exit 76, -json 255); assumption
  evaluation errors are status error (255), only a FALSE assumption is status assumption (10);
  32-bit integer overflow; TLC's application, membership, equality and cardinality messages;
  operator spans start inside a parenthesized first operand.
- "satisfiability problem has N branches" and "Checking N branches of temporal properties"
  with N from the DNF of the negated properties; \AA/\EE properties are rejected before the
  search.
- Harness: macOS /private/tmp path normalization; conformance cases run in text and json only.
