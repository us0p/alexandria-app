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
# `make embed-model` downloads pinned, checksummed files into .models/embed,
# which is gitignored. Only `make test-embed` needs them; `make check` does not.
EMBED_DIR       := $(CURDIR)/.models/embed
EMBED_HF        := https://huggingface.co/sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2/resolve/e8f8c211226b894fcb81acc59f3b34ba3efd5f42
EMBED_MODEL_SHA := 783fea82d71a58179b830a4dbd2d58447e640609e98eedf9ffa12622d375a672
EMBED_TOK_SHA   := 2c3387be76557bd40970cec13153b3bbf80407865484b209e655e5e4729076b8
ORT_VERSION     := 1.31.1
ORT_NUPKG_URL   := https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/$(ORT_VERSION)/microsoft.ml.onnxruntime.$(ORT_VERSION).nupkg
ORT_NUPKG_SHA   := 6871ccbc97f3d5bdb4095a1dcec33aa78d56f6ed8de5980ef5fa1d9f2e7c679a
ORT_PLATFORM    := $(shell uname -s)-$(shell uname -m)
ORT_RID         := $(or $(if $(filter Linux-x86_64,$(ORT_PLATFORM)),linux-x64),$(if $(filter Linux-aarch64,$(ORT_PLATFORM)),linux-arm64),$(if $(filter Darwin-arm64,$(ORT_PLATFORM)),osx-arm64))
ORT_LIB         := $(if $(filter Darwin-%,$(ORT_PLATFORM)),libonnxruntime.dylib,libonnxruntime.so)
SHA256          := $(shell command -v sha256sum >/dev/null 2>&1 && echo sha256sum || echo shasum -a 256)

# fetch URL, file, sha256: download to a temporary name and keep it only if the checksum matches.
define fetch
	@mkdir -p $(dir $(2))
	curl -fsSL --retry 3 -o $(2).part $(1)
	echo "$(3)  $(2).part" | $(SHA256) -c -
	mv $(2).part $(2)
endef

## embed-model: download the embedding model, tokenizer and ONNX Runtime into .models/embed
embed-model: $(EMBED_DIR)/model.onnx $(EMBED_DIR)/tokenizer.json $(EMBED_DIR)/$(ORT_LIB)

$(EMBED_DIR)/model.onnx:
	$(call fetch,$(EMBED_HF)/onnx/model_qint8_avx512.onnx,$@,$(EMBED_MODEL_SHA))

$(EMBED_DIR)/tokenizer.json:
	$(call fetch,$(EMBED_HF)/tokenizer.json,$@,$(EMBED_TOK_SHA))

$(EMBED_DIR)/$(ORT_LIB): $(EMBED_DIR)/onnxruntime.nupkg
	@test -n "$(ORT_RID)" || { echo "no ONNX Runtime build for $(ORT_PLATFORM)"; exit 1; }
	unzip -p $< runtimes/$(ORT_RID)/native/$(ORT_LIB) > $@.part && mv $@.part $@

$(EMBED_DIR)/onnxruntime.nupkg:
	$(call fetch,$(ORT_NUPKG_URL),$@,$(ORT_NUPKG_SHA))

## test-embed: run the embedding tests that need the real model (after embed-model)
test-embed: embed-model
	go test -race -tags embedmodel -v -run ONNX ./internal/embed/
