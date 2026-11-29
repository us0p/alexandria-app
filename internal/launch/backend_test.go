package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/settings"
	"github.com/us0p/alexandria-app/internal/web"
)

const secret = "AIzaSy-THIS-KEY-MUST-NEVER-LEAK-4242"

// fakeLLM answers every extraction with one Claim resting on the note's
// first content line. Tests never reach a real provider.
var fakeLLM = &llmtest.Fake{Func: func(req llm.Request) (llm.Response, error) {
	for _, line := range strings.Split(req.User, "\n") {
		num, text, ok := strings.Cut(line, "| ")
		n, err := strconv.Atoi(num)
		if !ok || err != nil || strings.HasPrefix(text, "#") {
			continue
		}
		data, _ := json.Marshal(map[string]any{"claims": []map[string]any{{"statement": "Fact: " + text, "start_line": n, "end_line": n}}})
		return llm.Response{Text: string(data), Model: "fake", Usage: llm.Usage{Input: 10, Output: 5, Total: 15}}, nil
	}
	return llm.Response{Text: `{"claims":[]}`}, nil
}}

var (
	provMu   sync.Mutex
	provKeys []string
)

func TestMain(m *testing.M) {
	getenv = func(string) string { return "" }
	newProvider = func(_ context.Context, st settings.Settings, env func(string) string) (llm.Provider, string, error) {
		key, _ := st.Key(env)
		provMu.Lock()
		provKeys = append(provKeys, key)
		provMu.Unlock()
		if key == "" && st.Provider == settings.ProviderGemini {
			return nil, "", &llm.Error{Kind: llm.KindNotConfigured}
		}
		return fakeLLM, "fake", nil
	}
	os.Exit(m.Run())
}

func TestAPIKeyNeverReachesTheLibraryEventsOrLogs(t *testing.T) {
	lib := t.TempDir()
	if err := os.WriteFile(filepath.Join(lib, "a.md"), []byte("---\nid: a\ntags: [x]\n---\n# Alpha\n\nAlpha is the first letter.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Config{Library: lib, ConfigDir: t.TempDir(), CacheDir: t.TempDir()}
	st := settings.Defaults()
	st.APIKey = secret
	if err := (&settings.Store{ConfigDir: c.ConfigDir}).Save(st); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	srv, err := NewServer(testLog(&logs), c, web.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(get(t, srv, "/notes?path=a.md&view=claims"), "Fact: Alpha is the first letter.") {
		if time.Now().After(deadline) {
			t.Fatal("extraction did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	provMu.Lock()
	used := len(provKeys) > 0 && provKeys[len(provKeys)-1] == secret
	provMu.Unlock()
	if !used {
		t.Fatal("extraction did not use the saved key")
	}

	// Nothing under the Library holds the key: not the events, not
	// library.json, nothing in .alexandria/.
	_ = filepath.WalkDir(lib, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, _ := os.ReadFile(p)
		if bytes.Contains(data, []byte(secret)) {
			t.Errorf("%s holds the API key", p)
		}
		return nil
	})
	if _, err := os.Stat(filepath.Join(lib, ".alexandria", "events")); err != nil {
		t.Fatalf("no events written: %v", err)
	}
	if strings.Contains(logs.String(), secret) {
		t.Error("the logs hold the API key")
	}
	for _, page := range []string{"/", "/settings", "/notes?path=a.md&view=claims"} {
		if strings.Contains(get(t, srv, page), secret) {
			t.Errorf("%s renders the API key", page)
		}
	}
	info, err := os.Stat(filepath.Join(c.ConfigDir, "alexandria", "settings.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("settings.json mode = %v, %v; want 0600", info.Mode().Perm(), err)
	}
	// The usage of the call was charged to this machine's ledger.
	if body := get(t, srv, "/settings"); !strings.Contains(body, "Usados hoje neste computador: 15") {
		t.Error("token usage not recorded in the per-machine ledger")
	}
}

func TestExtractOnlyFlag(t *testing.T) {
	c, err := ParseFlags([]string{"--extract-only", " notes/a.md, notes/b.md ,"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.extractOnly(); len(got) != 2 || got[0] != "notes/a.md" || got[1] != "notes/b.md" {
		t.Errorf("extractOnly = %v", got)
	}
}

func TestExtractionWithoutKeyIsPaused(t *testing.T) {
	lib := t.TempDir()
	if err := os.WriteFile(filepath.Join(lib, "a.md"), []byte("# Alpha\n\nAlpha.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(testLog(&bytes.Buffer{}), Config{Library: lib, ConfigDir: t.TempDir(), CacheDir: t.TempDir()}, web.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(get(t, srv, "/"), "Falta configurar o provedor") {
		if time.Now().After(deadline) {
			t.Fatal("the opening screen does not say extraction waits for a key")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReviewBuildersUseTheSettings(t *testing.T) {
	store := &settings.Store{ConfigDir: t.TempDir()}
	b := &settingsBackend{store: store, ledger: &llm.MemoryLedger{}}
	if b.newClaimsPerDay() != settings.DefaultNewClaimsPerDay {
		t.Errorf("default intake = %d", b.newClaimsPerDay())
	}
	if _, err := b.generator(t.Context()); llm.KindOf(err) != llm.KindNotConfigured {
		t.Errorf("generator without a key: %v", err)
	}
	if err := store.Save(settings.Settings{Provider: settings.ProviderGemini, APIKey: "k", NewClaimsPerDay: 3}); err != nil {
		t.Fatal(err)
	}
	g, err := b.generator(t.Context())
	if err != nil || g.Model != "fake" || g.LLM == nil {
		t.Errorf("generator = %+v, %v", g, err)
	}
	c, err := b.corrector(t.Context())
	if err != nil || c.Model != "fake" || c.LLM == nil {
		t.Errorf("corrector = %+v, %v", c, err)
	}
	if b.newClaimsPerDay() != 3 {
		t.Errorf("intake = %d", b.newClaimsPerDay())
	}
	if b.newLinksPerDay() != settings.DefaultNewLinksPerDay {
		t.Errorf("link intake = %d, want the default", b.newLinksPerDay())
	}
	inf, err := b.inferrer(t.Context())
	if err != nil || inf.Model != "fake" || inf.LLM == nil {
		t.Errorf("inferrer = %+v, %v", inf, err)
	}
}

func TestCorrectionLLMFollowsTheSettings(t *testing.T) {
	cfg := t.TempDir()
	b := &settingsBackend{store: &settings.Store{ConfigDir: cfg}, ledger: &llm.FileLedger{Path: filepath.Join(cfg, "usage.json")}}
	if _, err := b.correctionLLM(t.Context()); llm.KindOf(err) != llm.KindNotConfigured {
		t.Errorf("without a key: err = %v", err)
	}
	st := settings.Defaults()
	st.Provider = settings.ProviderOpenAI
	if err := b.store.Save(st); err != nil {
		t.Fatal(err)
	}
	p, err := b.correctionLLM(t.Context())
	if err != nil || p == nil {
		t.Fatalf("provider = %v, %v", p, err)
	}
}
