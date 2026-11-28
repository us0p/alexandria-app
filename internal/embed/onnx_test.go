package embed

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// These tests need no model or runtime: they cover how ONNX fails before it
// loads anything. The model tests are in onnx_model_test.go, behind the
// embedmodel build tag.

func TestRuntimeLibrary(t *testing.T) {
	for goos, want := range map[string]string{
		"linux":   "libonnxruntime.so",
		"darwin":  "libonnxruntime.dylib",
		"windows": "onnxruntime.dll",
		"freebsd": "libonnxruntime.so",
	} {
		if got := runtimeLibrary(goos); got != want {
			t.Errorf("runtimeLibrary(%q) = %q, want %q", goos, got, want)
		}
	}
	if RuntimeLibrary() == "" {
		t.Error("RuntimeLibrary() is empty")
	}
}

func TestNewONNXMissingFiles(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "present")
	if err := os.WriteFile(present, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	for name, cfg := range map[string]ONNXConfig{
		"runtime":   {RuntimePath: missing, ModelPath: present, TokenizerPath: present},
		"model":     {RuntimePath: present, ModelPath: missing, TokenizerPath: present},
		"tokenizer": {RuntimePath: present, ModelPath: present, TokenizerPath: missing},
		"all empty": {},
	} {
		t.Run(name, func(t *testing.T) {
			e, err := NewONNX(cfg)
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("NewONNX = %v, %v; want fs.ErrNotExist", e, err)
			}
		})
	}
}

func TestNewONNXInvalidConfig(t *testing.T) {
	for name, cfg := range map[string]ONNXConfig{
		"one token":       {MaxTokens: 1},
		"negative thread": {Threads: -2},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewONNX(cfg); err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("NewONNX(%+v) = %v, want a config error", cfg, err)
			}
		})
	}
}

func TestNewONNXBadTokenizer(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "tokenizer.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewONNX(ONNXConfig{RuntimePath: bad, ModelPath: bad, TokenizerPath: bad}); err == nil {
		t.Fatal("NewONNX with a broken tokenizer.json succeeded")
	}
}

func TestClosedONNXRefusesToEmbed(t *testing.T) {
	var e ONNX
	if err := e.Close(); err != nil {
		t.Fatalf("Close of an unopened embedder = %v", err)
	}
	if _, err := e.Embed(t.Context(), []string{"x"}); err == nil {
		t.Fatal("Embed on a closed embedder succeeded")
	}
}
