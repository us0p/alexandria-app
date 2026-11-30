package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/settings"
)

const secretKey = "AIzaSy-SUPER-SECRET-KEY-9876"

// fakeSettings keeps settings in memory and hands out a fake provider.
type fakeSettings struct {
	mu       sync.Mutex
	st       settings.Settings
	env      map[string]string
	provider llm.Provider
	provErr  error
	built    []settings.Settings
	spent    int
}

func (f *fakeSettings) Load() (settings.Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st, nil
}

func (f *fakeSettings) Save(st settings.Settings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.st = st
	return nil
}

func (f *fakeSettings) Getenv(k string) string { return f.env[k] }

func (f *fakeSettings) Provider(_ context.Context, st settings.Settings) (llm.Provider, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.built = append(f.built, st)
	return f.provider, f.provErr
}

func (f *fakeSettings) SpentToday() (int, error) { return f.spent, nil }

// lister is a fake provider that also lists models.
type lister struct {
	llmtest.Fake
	models []llm.Model
	err    error
}

func (l *lister) Models(context.Context) ([]llm.Model, error) { return l.models, l.err }

func postForm(t *testing.T, h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func validForm() url.Values {
	return url.Values{"provider": {"gemini"}, "model": {"gemini-3.5-flash-lite"}, "dailyTokenBudget": {"50000"}, "newClaimsPerDay": {"10"}}
}

func TestSettingsScreenNeverRendersTheKey(t *testing.T) {
	st := settings.Defaults()
	st.APIKey = secretKey
	fs := &fakeSettings{st: st, spent: 1234}
	srv := newServerWith(t, Options{Settings: fs})

	body := do(t, srv, http.MethodGet, "/settings").Body.String()
	if strings.Contains(body, secretKey) || strings.Contains(body, secretKey[:12]) {
		t.Fatal("the settings page renders the API key")
	}
	mustContain(t, body, "Configurações", "••••9876", "Chave salva neste computador", "Remover a chave salva",
		`name="dailyTokenBudget"`, `value="200000"`, `name="newClaimsPerDay"`, `value="10"`, `name="newLinksPerDay"`, `value="3"`, "Usados hoje neste computador: 1234",
		"Testar conexão", `hx-post="/settings/models"`, `aria-current="page">Configurações`)
}

func TestSettingsShowsTheEnvironmentFallback(t *testing.T) {
	fs := &fakeSettings{st: settings.Defaults(), env: map[string]string{settings.EnvAPIKey: secretKey}}
	body := do(t, newServerWith(t, Options{Settings: fs}), http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "Usando a variável de ambiente GEMINI_API_KEY", "••••9876")
	if strings.Contains(body, secretKey) {
		t.Fatal("the env key is rendered")
	}
}

func TestSettingsPreviewOpenAICompatible(t *testing.T) {
	fs := &fakeSettings{st: settings.Defaults()}
	body := do(t, newServerWith(t, Options{Settings: fs}), http.MethodGet, "/settings?provider=openai").Body.String()
	mustContain(t, body, `name="baseUrl"`, "http://localhost:11434/v1", `<option value="openai" selected>`)
	if strings.Contains(body, `hx-post="/settings/models"`) {
		t.Error("the OpenAI-compatible form types the model instead of listing")
	}
}

func TestSaveSettingsKeepsTheKeyWhenBlankAndWakesExtraction(t *testing.T) {
	st := settings.Defaults()
	st.APIKey = secretKey
	fs := &fakeSettings{st: st}
	ws := &workspaces{}
	srv := newServerWith(t, Options{Settings: fs, Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: ws.open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}

	form := validForm()
	form.Set("model", "gemini-2.5-flash")
	form.Set("newLinksPerDay", "5")
	rec := postForm(t, srv, "/settings", form)
	mustContain(t, rec.Body.String(), "Configurações salvas.")
	got, _ := fs.Load()
	if got.NewLinksPerDay != 5 {
		t.Errorf("new links per day = %d, want 5", got.NewLinksPerDay)
	}
	if got.APIKey != secretKey || got.Model != "gemini-2.5-flash" || got.DailyTokenBudget != 50000 {
		t.Errorf("saved = %+v", got)
	}
	if ws.byID["/lib"].woken != 1 {
		t.Error("saving settings did not wake extraction")
	}

	form.Set("apiKey", "  new-key-1234567  ")
	postForm(t, srv, "/settings", form)
	if got, _ := fs.Load(); got.APIKey != "new-key-1234567" {
		t.Errorf("new key = %q", got.APIKey)
	}
	form.Del("apiKey")
	form.Set("clearKey", "1")
	postForm(t, srv, "/settings", form)
	if got, _ := fs.Load(); got.APIKey != "" {
		t.Error("clearKey kept the key")
	}
}

func TestSaveSettingsValidates(t *testing.T) {
	cases := map[string]func(url.Values){
		"budget":       func(f url.Values) { f.Set("dailyTokenBudget", "-3") },
		"claims a day": func(f url.Values) { f.Set("newClaimsPerDay", "abc") },
		"links a day":  func(f url.Values) { f.Set("newLinksPerDay", "0") },
		"base url":     func(f url.Values) { f.Set("provider", "openai"); f.Set("baseUrl", "localhost:11434") },
		"model":        func(f url.Values) { f.Set("provider", "openai"); f.Set("model", "") },
	}
	for name, mutate := range cases {
		st := settings.Defaults()
		st.APIKey = secretKey
		fs := &fakeSettings{st: st}
		srv := newServerWith(t, Options{Settings: fs})
		form := validForm()
		mutate(form)
		body := postForm(t, srv, "/settings", form).Body.String()
		if !strings.Contains(body, "Não foi possível salvar") {
			t.Errorf("%s: no error shown", name)
		}
		if strings.Contains(body, secretKey) {
			t.Errorf("%s: the error page renders the key", name)
		}
		if got, _ := fs.Load(); got != st {
			t.Errorf("%s: invalid settings were saved: %+v", name, got)
		}
	}
}

func TestTestConnection(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: "ok", Model: "gemini-x", Usage: llm.Usage{Total: 7}}}}}
	st := settings.Defaults()
	st.APIKey = secretKey
	fs := &fakeSettings{st: st, provider: fake}
	srv := newServerWith(t, Options{Settings: fs})

	body := postForm(t, srv, "/settings/test", validForm()).Body.String()
	mustContain(t, body, `id="settings-test"`, "Conexão funcionando: gemini-x respondeu (7 tokens).")
	if len(fake.Calls()) != 1 || fs.built[0].APIKey != secretKey {
		t.Errorf("test used %+v", fs.built)
	}

	fake.Replies = []llmtest.Reply{{Err: &llm.Error{Kind: llm.KindAuth, Status: 400, Message: "API key not valid"}}}
	body = postForm(t, srv, "/settings/test", validForm()).Body.String()
	mustContain(t, body, "c-notice--error", "A chave da API foi recusada")
	if strings.Contains(body, secretKey) {
		t.Fatal("the test result renders the key")
	}

	fs.provErr = &llm.Error{Kind: llm.KindNotConfigured, Message: "falta a chave da API do Gemini"}
	mustContain(t, postForm(t, srv, "/settings/test", validForm()).Body.String(), "falta a chave da API do Gemini")
}

func TestModelsListOnlyFromTheProvider(t *testing.T) {
	l := &lister{models: []llm.Model{{ID: "gemini-a", Name: "Gemini A"}, {ID: "gemini-3.5-flash-lite", Name: "Flash-Lite"}}}
	fs := &fakeSettings{st: settings.Defaults(), provider: l}
	srv := newServerWith(t, Options{Settings: fs})
	// Each step must reach the provider, so the cache expires between them.
	now := time.Now()
	srv.models.now = func() time.Time { now = now.Add(2 * modelCacheTTL); return now }

	body := postForm(t, srv, "/settings/models", validForm()).Body.String()
	mustContain(t, body, "<select", `<option value="gemini-3.5-flash-lite" selected>`, "Gemini A (gemini-a)")

	form := validForm()
	form.Set("model", "gemini-old")
	mustContain(t, postForm(t, srv, "/settings/models", form).Body.String(), "gemini-old (atual)")

	l.err = &llm.Error{Kind: llm.KindNetwork}
	body = postForm(t, srv, "/settings/models", validForm()).Body.String()
	mustContain(t, body, `type="text" name="model" value="gemini-3.5-flash-lite"`, "Não foi possível listar os modelos")

	fs.provider = &llmtest.Fake{}
	mustContain(t, postForm(t, srv, "/settings/models", validForm()).Body.String(), "não lista modelos")
}

// countingLister counts Models calls.
type countingLister struct {
	lister
	calls int
}

func (c *countingLister) Models(ctx context.Context) ([]llm.Model, error) {
	c.calls++
	return c.lister.Models(ctx)
}

func settingsPageBody(t *testing.T, srv http.Handler) string {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/settings", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec.Body.String()
}

func TestModelListIsCached(t *testing.T) {
	l := &countingLister{lister: lister{models: []llm.Model{{ID: "gemini-a", Name: "Gemini A"}}}}
	st := settings.Defaults()
	st.APIKey = secretKey
	fs := &fakeSettings{st: st, provider: l}
	srv := newServerWith(t, Options{Settings: fs})
	now := time.Now()
	srv.models.now = func() time.Time { return now }

	if body := settingsPageBody(t, srv); !strings.Contains(body, `hx-post="/settings/models" hx-trigger="load"`) {
		t.Fatalf("cold page should load the models after rendering:\n%s", body)
	}
	mustContain(t, postForm(t, srv, "/settings/models", validForm()).Body.String(), "<select")
	postForm(t, srv, "/settings/models", validForm())
	if l.calls != 1 {
		t.Fatalf("cache hit should skip the provider, got %d calls", l.calls)
	}

	body := settingsPageBody(t, srv)
	mustContain(t, body, "<select", "Gemini A (gemini-a)")
	if strings.Contains(body, `hx-trigger="load"`) || strings.Contains(body, secretKey) {
		t.Fatalf("cached page must not load again nor show the key:\n%s", body)
	}

	now = now.Add(modelCacheTTL + time.Second)
	if body := settingsPageBody(t, srv); !strings.Contains(body, `hx-trigger="load"`) {
		t.Fatal("expired cache should fall back to loading")
	}
	postForm(t, srv, "/settings/models", validForm())
	if l.calls != 2 {
		t.Fatalf("expiry should call the provider again, got %d calls", l.calls)
	}
}

func TestModelListCacheSkipsErrorsAndOtherKeys(t *testing.T) {
	l := &countingLister{lister: lister{err: &llm.Error{Kind: llm.KindNetwork}}}
	fs := &fakeSettings{st: settings.Defaults(), provider: l}
	srv := newServerWith(t, Options{Settings: fs})

	postForm(t, srv, "/settings/models", validForm())
	postForm(t, srv, "/settings/models", validForm())
	if l.calls != 2 {
		t.Fatalf("errors must not be cached, got %d calls", l.calls)
	}

	l.err, l.models = nil, []llm.Model{{ID: "gemini-a", Name: "Gemini A"}}
	form := validForm()
	form.Set("apiKey", "key-one")
	postForm(t, srv, "/settings/models", form)
	postForm(t, srv, "/settings/models", form)
	form.Set("apiKey", "key-two")
	postForm(t, srv, "/settings/models", form)
	if l.calls != 4 {
		t.Fatalf("a different key must miss the cache, got %d calls", l.calls)
	}
}

func TestSettingsUnavailableWithoutBackend(t *testing.T) {
	srv := newTestServer(t)
	mustContain(t, do(t, srv, http.MethodGet, "/settings").Body.String(), "não estão disponíveis neste modo")
	mustContain(t, postForm(t, srv, "/settings/test", validForm()).Body.String(), "não estão disponíveis")
	mustContain(t, postForm(t, srv, "/settings/models", validForm()).Body.String(), "indisponível")
}

func TestModelFieldAlwaysRendersTheHintSlot(t *testing.T) {
	const slot = `<span class="c-field__hint c-field__hint--model">`
	l := &lister{models: []llm.Model{{ID: "gemini-a", Name: "Gemini A"}}}
	fs := &fakeSettings{st: settings.Defaults(), provider: l}
	srv := newServerWith(t, Options{Settings: fs})

	// Loaded: the slot is there, empty.
	mustContain(t, postForm(t, srv, "/settings/models", validForm()).Body.String(), "<select", slot+"</span>")

	// Error: the slot carries the problem (the cached list has expired).
	srv.models.now = func() time.Time { return time.Now().Add(2 * modelCacheTTL) }
	l.err = &llm.Error{Kind: llm.KindNetwork}
	mustContain(t, postForm(t, srv, "/settings/models", validForm()).Body.String(), slot+"Não foi possível listar os modelos")

	// Loading: the initial render of the Settings screen.
	mustContain(t, do(t, srv, http.MethodGet, "/settings").Body.String(), slot+"Carregando os modelos disponíveis…</span>")
}
