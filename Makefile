# Single entry point for every quality gate. Lefthook and CI call these targets,
# so tool versions are pinned here and nowhere else.

GOLANGCI_LINT_VERSION := v2.15.0
LEFTHOOK_VERSION      := v2.2.2
# ShellCheck compiled to WebAssembly, so `go install` gives every OS the same pinned version.
SHELLCHECK_VERSION    := v0.11.1
# Windows icon, manifest and version resource (.syso), used by `make package` on Windows.
GO_WINRES_VERSION     := v0.3.3

GOOS   := $(shell go env GOOS)
HOSTOS := $(shell go env GOHOSTOS)
EXE    := $(if $(filter windows,$(HOSTOS)),.exe,)
BIN    := $(CURDIR)/bin
GOLANGCI_LINT := $(BIN)/golangci-lint$(EXE)
LEFTHOOK      := $(BIN)/lefthook$(EXE)
SHELLCHECK    := $(BIN)/shellcheck$(EXE)
GO_WINRES     := $(BIN)/go-winres$(EXE)

# The release version stamped into the binary (`alexandria --version`).
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X github.com/us0p/alexandria-app/internal/version.Version=$(VERSION)
SCRIPTS := install.sh $(wildcard scripts/*.sh)

.DEFAULT_GOAL := check
.PHONY: tools hooks fmt fmt-check lint lint-scripts test tidy-check check build dev clean embed-model test-embed package test-install

## tools: install the pinned linters and hook manager into ./bin
tools: $(GOLANGCI_LINT) $(LEFTHOOK) $(SHELLCHECK)

$(GOLANGCI_LINT): Makefile
	GOBIN=$(BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	@touch $@

$(LEFTHOOK): Makefile
	GOBIN=$(BIN) go install github.com/evilmartians/lefthook/v2@$(LEFTHOOK_VERSION)
	@touch $@

$(SHELLCHECK): Makefile
	GOBIN=$(BIN) go install github.com/wasilibs/go-shellcheck/cmd/shellcheck@$(SHELLCHECK_VERSION)
	@touch $@

# Built for this machine even when GOOS/GOARCH name a cross target.
$(GO_WINRES): Makefile
	GOOS=$(HOSTOS) GOARCH=$(shell go env GOHOSTARCH) GOBIN=$(BIN) go install github.com/tc-hib/go-winres@$(GO_WINRES_VERSION)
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

## lint-scripts: run ShellCheck on the installer and packaging scripts
lint-scripts: $(SHELLCHECK)
	$(SHELLCHECK) $(SCRIPTS)

## test: run every unit test with the race detector
test:
	go test -race -cover ./...

## tidy-check: fail if go.mod or go.sum are not tidy
tidy-check:
	go mod tidy -diff

## check: every quality gate; a change is done only when this passes
check: fmt-check lint lint-scripts test tidy-check

## build: compile the desktop app into ./bin
build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN)/alexandria ./cmd/alexandria

## dev: run the desktop app from source
dev:
	go run ./cmd/alexandria

clean:
	rm -rf $(BIN) build dist

## package: build the release package for this platform into dist/ (scripts/package.sh)
package: $(if $(filter windows,$(GOOS)),$(GO_WINRES))
	VERSION=$(VERSION) GO_WINRES=$(GO_WINRES) scripts/package.sh

## test-install: test install.sh in clean containers against dist/ (needs docker)
test-install:
	scripts/test-install.sh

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
