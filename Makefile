# Single entry point for every quality gate. Lefthook and CI call these targets,
# so tool versions are pinned here and nowhere else.

GOLANGCI_LINT_VERSION := v2.15.0
LEFTHOOK_VERSION      := v2.2.2

BIN := $(CURDIR)/bin
GOLANGCI_LINT := $(BIN)/golangci-lint
LEFTHOOK      := $(BIN)/lefthook

.DEFAULT_GOAL := check
.PHONY: tools hooks fmt fmt-check lint test tidy-check check build dev clean embed-model test-embed

## tools: install the pinned linter and hook manager into ./bin
tools: $(GOLANGCI_LINT) $(LEFTHOOK)

$(GOLANGCI_LINT): Makefile
	GOBIN=$(BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	@touch $@

$(LEFTHOOK): Makefile
	GOBIN=$(BIN) go install github.com/evilmartians/lefthook/v2@$(LEFTHOOK_VERSION)
	@touch $@

## hooks: install the git hooks from lefthook.yml (once per clone)
hooks: $(LEFTHOOK)
	$(LEFTHOOK) install

## fmt: rewrite Go files with gofumpt + goimports
fmt: $(GOLANGCI_LINT)
	$(GOLANGCI_LINT) fmt

## fmt-check: fail if any Go file is not formatted
fmt-check: $(GOLANGCI_LINT)
	$(GOLANGCI_LINT) fmt --diff

## lint: run every linter in .golangci.yml
lint: $(GOLANGCI_LINT)
	$(GOLANGCI_LINT) run

## test: run every unit test with the race detector
test:
	go test -race -cover ./...

## tidy-check: fail if go.mod or go.sum are not tidy
tidy-check:
	go mod tidy -diff

## check: every quality gate; a change is done only when this passes
check: fmt-check lint test tidy-check

## build: compile the desktop app into ./bin
build:
	go build -o $(BIN)/alexandria ./cmd/alexandria

## dev: run the desktop app from source
dev:
	go run ./cmd/alexandria

clean:
	rm -rf $(BIN)

# Embedding model (M7, docs/research/embeddings-spike.md). Never committed:
# `make embed-model` downloads the pinned, checksummed files into .models/embed,
# which is gitignored. The URLs and SHA-256 pins live in internal/embed
# (models.go), shared with the app's "Baixar modelo de similaridade".
# Only `make test-embed` needs them; `make check` does not.
EMBED_DIR := $(CURDIR)/.models/embed

## embed-model: download the embedding model, tokenizer and ONNX Runtime into .models/embed
embed-model:
	go run ./cmd/embedmodel -dir $(EMBED_DIR)

## test-embed: run the embedding tests that need the real model (after embed-model)
test-embed: embed-model
	go test -race -tags embedmodel -v -run ONNX ./internal/embed/
