package embed

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func zipOf(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAssetsArePinnedPerPlatform(t *testing.T) {
	for _, p := range [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "arm64"}, {"windows", "amd64"}, {"windows", "arm64"}} {
		as, err := Assets(p[0], p[1])
		if err != nil || len(as) != 3 {
			t.Fatalf("%v: %v %v", p, as, err)
		}
		for _, a := range as {
			if len(a.SHA) != 64 || a.URL == "" {
				t.Errorf("%v: unpinned asset %+v", p, a)
			}
		}
		if as[2].Name != runtimeLibrary(p[0]) || as[2].Entry == "" || len(as[2].ArchiveSHA) != 64 {
			t.Errorf("%v: runtime asset %+v", p, as[2])
		}
	}
	if _, err := Assets("darwin", "amd64"); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Errorf("Intel Mac: err = %v", err)
	}
}

func TestDownloadVerifiesChecksumsAndExtractsTheRuntime(t *testing.T) {
	model, tok, lib := []byte("model-bytes"), []byte("tokenizer-bytes"), []byte("runtime-library")
	pkg := zipOf(t, map[string][]byte{"runtimes/x/native/lib.so": lib, "runtimes/y/native/lib.so": []byte("other")})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/model":
			_, _ = w.Write(model)
		case "/tok":
			_, _ = w.Write(tok)
		case "/pkg":
			_, _ = w.Write(pkg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	assets := []Asset{
		{Name: ModelFile, URL: srv.URL + "/model", SHA: sha(model)},
		{Name: TokenizerFile, URL: srv.URL + "/tok", SHA: sha(tok)},
		{Name: "lib.so", URL: srv.URL + "/pkg", SHA: sha(lib), Entry: "runtimes/x/native/lib.so", ArchiveSHA: sha(pkg)},
	}
	dir := t.TempDir()
	var last DownloadProgress
	d := Downloader{Client: srv.Client(), Assets: assets, Progress: func(p DownloadProgress) { last = p }}
	if err := d.Download(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{ModelFile: model, TokenizerFile: tok, "lib.so": lib} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, packageFile)); !os.IsNotExist(err) {
		t.Error("the runtime package should be removed after extraction")
	}
	if last.Index != 3 || last.Files != 3 || last.Done != int64(len(pkg)) {
		t.Errorf("last progress = %+v", last)
	}

	// A second run keeps the verified files and fetches nothing.
	before := hits.Load()
	if err := d.Download(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != before {
		t.Error("verified files were downloaded again")
	}

	// A corrupted file is fetched again.
	if err := os.WriteFile(filepath.Join(dir, ModelFile), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.Download(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ModelFile)); !bytes.Equal(got, model) {
		t.Error("corrupted model was not replaced")
	}
}

func TestDownloadRejectsAWrongChecksum(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("tampered")) }))
	defer srv.Close()
	dir := t.TempDir()
	d := Downloader{Client: srv.Client(), Assets: []Asset{{Name: ModelFile, URL: srv.URL, SHA: sha([]byte("original"))}}}
	if err := d.Download(t.Context(), dir); !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("left behind %v", entries)
	}
	if Installed(dir) {
		t.Error("Installed with no files")
	}
}

func TestDownloadReportsHTTPErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	d := Downloader{Client: srv.Client(), Assets: []Asset{{Name: ModelFile, URL: srv.URL, SHA: sha(nil)}}}
	if err := d.Download(t.Context(), t.TempDir()); err == nil {
		t.Fatal("want an error")
	}
}

func TestModelDirIsUnderTheCache(t *testing.T) {
	dir := ModelDir("/c")
	if filepath.Dir(filepath.Dir(dir)) != filepath.Join("/c", "alexandria") {
		t.Errorf("ModelDir = %s", dir)
	}
	cfg := Config(dir)
	if filepath.Dir(cfg.ModelPath) != dir || filepath.Base(cfg.RuntimePath) != RuntimeLibrary() {
		t.Errorf("Config = %+v", cfg)
	}
}

func TestStoreRoundTripsVectorsByTextAndModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "e.db")
	s, err := OpenStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, ok, err := s.Get(ctx, "m1", "a claim"); ok || err != nil {
		t.Fatalf("empty store: %v %v", ok, err)
	}
	v := []float32{0.5, -0.25, 1}
	if err := s.Put(ctx, "m1", "a  claim ", v); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get(ctx, "m1", "a claim")
	if !ok || err != nil || len(got) != 3 || got[1] != -0.25 {
		t.Fatalf("Get = %v %v %v", got, ok, err)
	}
	if _, ok, _ := s.Get(ctx, "m2", "a claim"); ok {
		t.Error("vectors of another model must not be returned")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// A damaged file is replaced by an empty store.
	if err := os.WriteFile(path, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err = OpenStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, ok, _ := s.Get(ctx, "m1", "a claim"); ok {
		t.Error("damaged store kept a vector")
	}
}
