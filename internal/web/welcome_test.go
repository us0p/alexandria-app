package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/settings"
)

func TestFirstRunOpensTheGuideInsteadOfToday(t *testing.T) {
	srv := newServerWith(t, Options{FirstRun: true, Picker: picker("", nil)})
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Boas-vindas ao Alexandria", "1. Escolha a pasta da Biblioteca", `aria-current="step"`,
		"Escolher pasta", `href="/welcome?step=llm"`, "Pular configuração")
	mustNotContain(t, body, "Caminho da pasta")

	plain := newServerWith(t, Options{})
	mustNotContain(t, do(t, plain, http.MethodGet, "/").Body.String(), "Boas-vindas")
	mustContain(t, do(t, plain, http.MethodGet, "/welcome").Body.String(), "Boas-vindas", "1. Escolha a pasta da Biblioteca")
}

func TestWelcomeStepsAndUnknownStep(t *testing.T) {
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}, Model: &fakeModel{status: ModelStatus{Bytes: 127 << 20, BundledRuntime: true}}})
	body := do(t, srv, http.MethodGet, "/welcome?step=llm").Body.String()
	mustContain(t, body, "2. Configure o provedor de IA", "Testar conexão", `hx-post="/settings/test"`,
		`name="dailyTokenBudget" value="200000"`, "Salvar e continuar", `href="/welcome?step=model"`)

	body = do(t, srv, http.MethodGet, "/welcome?step=model").Body.String()
	mustContain(t, body, "3. Baixe o modelo de similaridade", "Download de cerca de <strong>127 MB</strong>",
		"Baixar modelo de similaridade", "Concluir")
	mustNotContain(t, body, `>Pular</a>`)

	mustContain(t, do(t, srv, http.MethodGet, "/welcome?step=nope").Body.String(), "1. Escolha a pasta da Biblioteca")
	mustContain(t, do(t, srv, http.MethodGet, "/welcome?step=llm&provider=openai").Body.String(), "URL base", "llama3.2")
}

func TestWelcomeOpensTheLibraryAndAppliesTheFirstScan(t *testing.T) {
	var opened []string
	srv := newServerWith(t, Options{
		FirstRun: true, Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open,
		OnOpen: func(root string) { opened = append(opened, root) },
	})
	body := post(t, srv, "/welcome/library", url.Values{"pick": {"1"}}).Body.String()
	mustContain(t, body, "Biblioteca aberta.", "/lib", "4 notas", "Trocar pasta", "Continuar")
	if len(opened) != 1 || opened[0] != "/lib" {
		t.Errorf("OnOpen = %v, want the Library remembered", opened)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/notes").Body.String(), "Linked List")
}

func TestWelcomeLibraryByTypedPath(t *testing.T) {
	srv := newServerWith(t, Options{FirstRun: true, Opener: fakeOpener{"/lib": fixtureLibrary()}.open})
	body := do(t, srv, http.MethodGet, "/welcome").Body.String()
	mustContain(t, body, "Caminho da pasta", "Abrir pasta")

	mustContain(t, post(t, srv, "/welcome/library", url.Values{"path": {"  /lib "}}).Body.String(), "Biblioteca aberta.", "/lib")
}

func TestWelcomeLibraryErrors(t *testing.T) {
	tests := []struct {
		name string
		opts Options
		form url.Values
		want string
	}{
		{name: "no picker in --serve", opts: Options{}, form: url.Values{"pick": {"1"}}, want: "O seletor de pastas não está disponível"},
		{name: "picker fails", opts: Options{Picker: picker("", errors.New("no display"))}, form: url.Values{"pick": {"1"}}, want: "no display"},
		{name: "canceled", opts: Options{Picker: picker("", nil)}, form: url.Values{"pick": {"1"}}, want: "Nenhuma pasta escolhida."},
		{name: "blank path", opts: Options{}, form: url.Values{"path": {"  "}}, want: "Nenhuma pasta escolhida."},
		{name: "missing folder", opts: Options{Opener: fakeOpener{}.open}, form: url.Values{"path": {"/nope"}}, want: "c-notice--error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := post(t, newServerWith(t, tt.opts), "/welcome/library", tt.form).Body.String()
			mustContain(t, body, tt.want, "1. Escolha a pasta da Biblioteca")
			mustNotContain(t, body, "Biblioteca aberta.")
		})
	}
}

func TestWelcomeSavesTheProviderAndKeepsTheLimits(t *testing.T) {
	st := settings.Defaults()
	st.DailyTokenBudget, st.NewClaimsPerDay = 777, 4
	fs := &fakeSettings{st: st}
	srv := newServerWith(t, Options{Settings: fs, Model: &fakeModel{}})
	form := url.Values{"provider": {"gemini"}, "model": {"gemini-x"}, "apiKey": {secretKey}, "dailyTokenBudget": {"777"}, "newClaimsPerDay": {"4"}, "newLinksPerDay": {"3"}}
	body := postForm(t, srv, "/welcome/llm", form).Body.String()
	mustContain(t, body, "Provedor de IA salvo.", "3. Baixe o modelo de similaridade")
	if strings.Contains(body, secretKey) {
		t.Fatal("the guide renders the key")
	}
	saved, _ := fs.Load()
	if saved.APIKey != secretKey || saved.Model != "gemini-x" || saved.DailyTokenBudget != 777 || saved.NewClaimsPerDay != 4 {
		t.Errorf("saved = %+v", saved)
	}

	bad := url.Values{"provider": {"openai"}, "model": {""}, "dailyTokenBudget": {"777"}, "newClaimsPerDay": {"4"}}
	body = postForm(t, srv, "/welcome/llm", bad).Body.String()
	mustContain(t, body, "Não foi possível salvar: informe o modelo.", "2. Configure o provedor de IA")

	noBackend := newServerWith(t, Options{})
	mustContain(t, postForm(t, noBackend, "/welcome/llm", form).Body.String(), "3. Baixe o modelo de similaridade")
	mustContain(t, do(t, noBackend, http.MethodGet, "/welcome?step=llm").Body.String(), "não estão disponíveis neste modo")
}

func TestWelcomeDoneEndsTheGuide(t *testing.T) {
	calls := 0
	srv := newServerWith(t, Options{FirstRun: true, OnOnboarded: func() error { calls++; return errors.New("disk full") }})
	rec := post(t, srv, "/welcome/done", nil)
	mustContain(t, rec.Body.String(), "A Biblioteca ainda não foi carregada")
	if rec.Header().Get("HX-Push-Url") != "/" || calls != 1 {
		t.Errorf("push = %q, calls = %d", rec.Header().Get("HX-Push-Url"), calls)
	}
	mustNotContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "Boas-vindas")
	// Without a callback the guide still ends.
	mustNotContain(t, post(t, newServerWith(t, Options{FirstRun: true}), "/welcome/done", nil).Body.String(), "Boas-vindas")
}

func TestSettingsLinksBackToTheGuide(t *testing.T) {
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}})
	mustContain(t, do(t, srv, http.MethodGet, "/settings").Body.String(), `href="/welcome"`, "Refazer a configuração inicial")
}

func TestThemeToggleKeepsTheGuideStep(t *testing.T) {
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/theme", http.NoBody)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Current-URL", "http://app/welcome?step=llm")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	mustContain(t, rec.Body.String(), "2. Configure o provedor de IA")
}

func TestWelcomeIsNotABrowsingScreen(t *testing.T) {
	srv, _ := openServer(t)
	body := do(t, srv, http.MethodGet, "/welcome").Body.String()
	mustContain(t, body, "Continuar")
	mustNotContain(t, body, `href="/notes" aria-current="page"`, `>Pular</a>`)
	mustContain(t, do(t, srv, http.MethodGet, "/welcome?step=llm").Body.String(), `>Pular</a>`)
}
