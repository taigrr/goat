# everystate-go

A clean-room Go reimplementation of [everystate](https://github.com/mattzcarey/everystate), a
TLC-compatible TLA+ model checker. It is meant as a drop-in replacement for the `everystate` 0.4.2
binary (same flags, `.cfg` handling, text and `-json` output, exit codes), and also ships as a Go
library and an MCP server.

Status: early development; see [PROGRESS.md](PROGRESS.md).

## Compatibility harness

```sh
make golden    # record everystate's outputs over testdata/ (needs ORACLE=path/to/everystate)
make compat    # run bin/everystate over the corpus and diff against the golden outputs
```

Outputs are normalized (dates, durations, the engine banner, rates, scratch paths) before comparison.

## License

0BSD (see LICENSE). The test inputs under `testdata/upstream/` come from everystate and remain under
their MIT license (`testdata/upstream/LICENSE`).
