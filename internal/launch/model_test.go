package launch

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/settings"
)

func TestModelManagerDownloadsThenReportsInstalled(t *testing.T) {
	body := []byte("pinned bytes")
	sum := sha256.Sum256(body)
	// The handler blocks until the test has made its second click, so the
	// first download is guaranteed to still be running at that point.
	release := make(chan struct{})
	var releaseOnce sync.Once
	open := func() { releaseOnce.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	defer open() // runs before srv.Close, so a failed test never hangs on a blocked handler
	m := newModelManager(t.TempDir(), "")
	var assets []embed.Asset
	for _, name := range []string{embed.ModelFile, embed.TokenizerFile, embed.RuntimeLibrary()} {
		assets = append(assets, embed.Asset{Name: name, URL: srv.URL + "/" + name, SHA: hex.EncodeToString(sum[:])})
	}
	m.dl = embed.Downloader{Client: srv.Client(), Assets: assets}

	if st := m.ModelStatus(); st.Installed || st.Downloading || !strings.HasSuffix(st.Dir, "paraphrase-multilingual-MiniLM-L12-v2") {
		t.Fatalf("status = %+v", st)
	}
	if _, err := m.embedder(); err == nil {
		t.Error("no model, no embedder")
	}
	done := make(chan struct{})
	m.DownloadModel(func() { close(done) })
	m.DownloadModel(nil) // a second click while downloading does nothing
	if !m.ModelStatus().Downloading {
		t.Fatal("the first download should still be running")
	}
	open()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not finish")
	}
	if st := m.ModelStatus(); !st.Installed || st.Downloading || st.Err != nil || st.Progress.Index != 3 {
		t.Errorf("status = %+v", st)
	}
}

func TestModelManagerReportsAFailedDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("tampered")) }))
	defer srv.Close()
	m := newModelManager(t.TempDir(), "")
	m.dl = embed.Downloader{Client: srv.Client(), Assets: []embed.Asset{{Name: embed.ModelFile, URL: srv.URL, SHA: strings.Repeat("0", 64)}}}
	called := false
	m.DownloadModel(func() { called = true })
	deadline := time.Now().Add(5 * time.Second)
	for m.ModelStatus().Downloading {
		if time.Now().After(deadline) {
			t.Fatal("download did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st := m.ModelStatus(); st.Installed || st.Err == nil || called {
		t.Errorf("status = %+v, onDone called = %v", st, called)
	}
}

func TestJudgeUsesTheConfiguredProvider(t *testing.T) {
	b := &settingsBackend{store: &settings.Store{ConfigDir: t.TempDir()}, ledger: nil}
	if err := b.store.Save(settings.Settings{Provider: settings.ProviderOpenAI, Model: "fake", DailyTokenBudget: 1000, NewClaimsPerDay: 5}); err != nil {
		t.Fatal(err)
	}
	j, err := b.judge(t.Context())
	if err != nil || j.LLM == nil || j.Model != "fake" {
		t.Errorf("judge = %+v, %v", j, err)
	}
}

func TestModelManagerWithABundledRuntimeDownloadsOnlyTheModel(t *testing.T) {
	lib := filepath.Join(t.TempDir(), embed.RuntimeLibrary())
	if err := os.WriteFile(lib, []byte("lib"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newModelManager(t.TempDir(), lib)
	st := m.ModelStatus()
	if !st.BundledRuntime || st.Bytes != embed.ModelBytes+embed.TokenizerBytes || st.Installed {
		t.Fatalf("status = %+v", st)
	}
	if got := m.config().RuntimePath; got != lib {
		t.Errorf("RuntimePath = %q, want the bundled %q", got, lib)
	}
	if err := os.MkdirAll(m.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{embed.ModelFile, embed.TokenizerFile} {
		if err := os.WriteFile(filepath.Join(m.dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !m.ModelStatus().Installed {
		t.Error("model and tokenizer in the cache, runtime bundled: installed")
	}
}

func TestModelManagerWithoutABundledRuntimeDownloadsItToo(t *testing.T) {
	m := newModelManager(t.TempDir(), "")
	st := m.ModelStatus()
	if st.BundledRuntime || st.Bytes != embed.ModelBytes+embed.TokenizerBytes+embed.RuntimePackageBytes {
		t.Errorf("status = %+v", st)
	}
	if got := m.config().RuntimePath; filepath.Dir(got) != m.dir {
		t.Errorf("RuntimePath = %q, want it in the cache", got)
	}
}

func TestBundledRuntimeLooksBesideTheExecutable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "alexandria")
	lib := filepath.Join(dir, embed.RuntimeLibrary())
	for _, f := range []string{exe, lib} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	saved := executable
	t.Cleanup(func() { executable = saved })
	executable = func() (string, error) { return exe, nil }
	if got := bundledRuntime(); got != lib {
		t.Errorf("bundledRuntime() = %q, want %q", got, lib)
	}
	executable = func() (string, error) { return "", os.ErrNotExist }
	if got := bundledRuntime(); got != "" {
		t.Errorf("no executable: %q", got)
	}
}
