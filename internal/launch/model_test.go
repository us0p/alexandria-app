package launch

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/settings"
)

func TestModelManagerDownloadsThenReportsInstalled(t *testing.T) {
	body := []byte("pinned bytes")
	sum := sha256.Sum256(body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	m := newModelManager(t.TempDir())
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
	m := newModelManager(t.TempDir())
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
