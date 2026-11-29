package main

import (
	"errors"
	"io"
	"runtime"
	"testing"

	"github.com/us0p/alexandria-app/internal/embed"
)

func TestParseDefaults(t *testing.T) {
	o, err := parse(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if o.dir != ".models/embed" || o.runtimeOnly || o.goos != runtime.GOOS || o.goarch != runtime.GOARCH {
		t.Errorf("defaults = %+v", o)
	}
	if _, err := parse([]string{"-nope"}, io.Discard); err == nil {
		t.Error("unknown flag accepted")
	}
}

func TestAssets(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		names []string
		err   error
	}{
		{name: "everything", args: []string{"-goos", "linux", "-goarch", "amd64"}, names: []string{embed.ModelFile, embed.TokenizerFile, "libonnxruntime.so"}},
		{name: "runtime for Windows arm64", args: []string{"-runtime-only", "-goos", "windows", "-goarch", "arm64"}, names: []string{"onnxruntime.dll"}},
		{name: "runtime for the Mac", args: []string{"-runtime-only", "-goos", "darwin", "-goarch", "arm64"}, names: []string{"libonnxruntime.dylib"}},
		{name: "no Intel Mac", args: []string{"-runtime-only", "-goos", "darwin", "-goarch", "amd64"}, err: embed.ErrUnsupportedPlatform},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, err := parse(tt.args, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			as, err := o.assets()
			if tt.err != nil {
				if !errors.Is(err, tt.err) {
					t.Fatalf("err = %v, want %v", err, tt.err)
				}
				return
			}
			if err != nil || len(as) != len(tt.names) {
				t.Fatalf("assets = %+v, %v", as, err)
			}
			for i, a := range as {
				if a.Name != tt.names[i] {
					t.Errorf("asset %d = %s, want %s", i, a.Name, tt.names[i])
				}
			}
		})
	}
}

func TestRunRejectsAnUnsupportedPlatform(t *testing.T) {
	err := run(options{dir: t.TempDir(), runtimeOnly: true, goos: "linux", goarch: "386"})
	if !errors.Is(err, embed.ErrUnsupportedPlatform) {
		t.Errorf("err = %v", err)
	}
}
