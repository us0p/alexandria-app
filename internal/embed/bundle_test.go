package embed

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestModelAssetsLeaveTheRuntimeOut(t *testing.T) {
	as := ModelAssets()
	if len(as) != 2 || as[0].Name != ModelFile || as[1].Name != TokenizerFile {
		t.Fatalf("ModelAssets() = %+v", as)
	}
	for _, a := range as {
		if a.Entry != "" || len(a.SHA) != 64 {
			t.Errorf("asset %+v", a)
		}
	}
}

func TestRuntimeAsset(t *testing.T) {
	a, err := RuntimeAsset("windows", "arm64")
	if err != nil || a.Name != "onnxruntime.dll" || a.Entry != "runtimes/win-arm64/native/onnxruntime.dll" {
		t.Fatalf("RuntimeAsset = %+v, %v", a, err)
	}
	for _, p := range [][2]string{{"darwin", "amd64"}, {"linux", "386"}, {"freebsd", "amd64"}} {
		if _, err := RuntimeAsset(p[0], p[1]); !errors.Is(err, ErrUnsupportedPlatform) {
			t.Errorf("%v: err = %v", p, err)
		}
	}
}

func TestDownloadBytes(t *testing.T) {
	if got, want := DownloadBytes(ModelAssets()), int64(ModelBytes+TokenizerBytes); got != want {
		t.Errorf("model only = %d, want %d", got, want)
	}
	all, err := Assets("linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := DownloadBytes(all), int64(ModelBytes+TokenizerBytes+RuntimePackageBytes); got != want {
		t.Errorf("with runtime = %d, want %d", got, want)
	}
	if DownloadBytes(nil) != 0 {
		t.Error("nothing to download costs nothing")
	}
}

func touch(t *testing.T, path string, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBundledRuntime(t *testing.T) {
	t.Run("beside the binary", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "alexandria.exe")
		touch(t, exe, "exe")
		touch(t, filepath.Join(dir, "onnxruntime.dll"), "dll")
		if got := BundledRuntime(exe, "windows"); got != filepath.Join(dir, "onnxruntime.dll") {
			t.Errorf("got %q", got)
		}
	})
	t.Run("in lib", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "alexandria")
		touch(t, exe, "exe")
		touch(t, filepath.Join(dir, "lib", "libonnxruntime.so"), "so")
		if got := BundledRuntime(exe, "linux"); got != filepath.Join(dir, "lib", "libonnxruntime.so") {
			t.Errorf("got %q", got)
		}
	})
	t.Run("in the app bundle", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "Alexandria.app", "Contents", "MacOS", "alexandria")
		touch(t, exe, "exe")
		lib := filepath.Join(dir, "Alexandria.app", "Contents", "Frameworks", "libonnxruntime.dylib")
		touch(t, lib, "dylib")
		if got := BundledRuntime(exe, "darwin"); got != lib {
			t.Errorf("got %q, want %q", got, lib)
		}
	})
	t.Run("through a launcher symlink", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "share", "alexandria")
		touch(t, exe, "exe")
		touch(t, filepath.Join(dir, "share", "libonnxruntime.so"), "so")
		link := filepath.Join(dir, "bin", "alexandria")
		if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(exe, link); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		want, _ := filepath.EvalSymlinks(filepath.Join(dir, "share", "libonnxruntime.so"))
		if got := BundledRuntime(link, "linux"); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("none, empty or a folder", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "alexandria")
		touch(t, exe, "exe")
		touch(t, filepath.Join(dir, "libonnxruntime.so"), "")
		if err := os.MkdirAll(filepath.Join(dir, "lib", "libonnxruntime.so"), 0o750); err != nil {
			t.Fatal(err)
		}
		if got := BundledRuntime(exe, "linux"); got != "" {
			t.Errorf("got %q, want none", got)
		}
		if got := BundledRuntime("", "linux"); got != "" {
			t.Errorf("no executable: got %q", got)
		}
	})
}

func TestPresent(t *testing.T) {
	dir := t.TempDir()
	as := ModelAssets()
	if Present(dir, as) {
		t.Error("empty folder")
	}
	touch(t, filepath.Join(dir, ModelFile), "m")
	touch(t, filepath.Join(dir, TokenizerFile), "t")
	if !Present(dir, as) {
		t.Error("both files present")
	}
	if Present(dir, append(as, Asset{Name: "libonnxruntime.so"})) {
		t.Error("runtime missing")
	}
}

func TestDownloadKeepsTheArchiveForTheNextPlatform(t *testing.T) {
	libX, libY := []byte("x-library"), []byte("y-library")
	pkg := zipOf(t, map[string][]byte{"runtimes/x/native/lib.so": libX, "runtimes/y/native/lib.dll": libY})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write(pkg)
	}))
	defer srv.Close()
	cache := t.TempDir()
	for _, a := range []Asset{
		{Name: "lib.so", URL: srv.URL, SHA: sha(libX), Entry: "runtimes/x/native/lib.so", ArchiveSHA: sha(pkg)},
		{Name: "lib.dll", URL: srv.URL, SHA: sha(libY), Entry: "runtimes/y/native/lib.dll", ArchiveSHA: sha(pkg)},
	} {
		dir := t.TempDir()
		d := Downloader{Client: srv.Client(), Assets: []Asset{a}, ArchiveDir: cache}
		if err := d.Download(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, a.Name)); err != nil {
			t.Errorf("%s not extracted: %v", a.Name, err)
		}
		if _, err := os.Stat(filepath.Join(dir, packageFile)); !os.IsNotExist(err) {
			t.Errorf("the archive belongs in ArchiveDir, not in %s", dir)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("archive fetched %d times, want once", hits.Load())
	}
}
