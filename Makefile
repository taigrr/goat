ORACLE ?= /tmp/research-everystate/target/release/everystate
export CGO_ENABLED=0
export TMPDIR := /tmp

.PHONY: build test lint compat golden corpus
build:
	go build -o bin/everystate ./cmd/everystate
	go build -o bin/compat ./cmd/compat
	go build -o bin/everystate-mcp ./cmd/everystate-mcp
test:
	go test ./...
lint:
	gofmt -l . | tee /dev/stderr | (! read)
	go vet ./...
	staticcheck ./...
compat: build
	bin/compat -bin bin/everystate -report compat-report.json
golden: build
	bin/compat -record -oracle $(ORACLE)
corpus:
	node tools/extract-corpus.mjs /tmp/research-everystate/src
