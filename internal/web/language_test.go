package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/settings"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func settingsIn(lang applang.Language) *fakeSettings {
	st := settings.Defaults()
	st.AppLanguage = lang
	return &fakeSettings{st: st}
}

func TestOneLanguageTypeServesTheInterfaceAndTheGeneratedText(t *testing.T) {
	// The two are one type: each converts to the other without a cast.
	toUI := func(l applang.Language) i18n.Lang { return l }
	toGen := func(l i18n.Lang) applang.Language { return l }
	if toGen(toUI(applang.EN)) != applang.EN || i18n.PTBR != applang.PTBR {
		t.Error("i18n.Lang and applang.Language must be the same type and values")
	}
	for _, l := range applang.All {
		if !i18n.Has(l) {
			t.Errorf("App Language %q has no interface catalog", l)
		}
	}
}

func TestEnglishRendersTheShellAndScreens(t *testing.T) {
	fs := settingsIn(applang.EN)
	srv := newServerWith(t, Options{Settings: fs, Opener: fakeOpener{"/lib": fixtureLibrary()}.open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}

	today := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, today, `<html lang="en">`, ">Today<", ">Notes<", ">Challenges<", ">Progress<", ">Settings<",
		"Library", "Knowledge Gaps", "Warnings", "Topics", "Check for changes", "Light theme", "What is Scan?")
	mustNotContain(t, today, "Lacunas", "Hoje", "Verificar mudanças")

	notes := do(t, srv, http.MethodGet, "/notes").Body.String()
	mustContain(t, notes, `<html lang="en">`, "Knowledge Gaps", "Warnings")

	set := do(t, srv, http.MethodGet, "/settings").Body.String()
	mustContain(t, set, "AI provider", "Daily token budget", "New Claims per day", "App Language",
		"translated the first time they are shown", "What is Language?")
	mustNotContain(t, set, "Provedor de IA", "Consumo de IA")

	how := do(t, srv, http.MethodGet, howPath).Body.String()
	mustContain(t, how, "How it works", "Daily Review and blocks", "Knowledge Gaps", "Streak Freeze")
}

func TestPortugueseIsTheDefaultAndTheHTMLLangFollowsIt(t *testing.T) {
	srv := newServerWith(t, Options{Settings: settingsIn("")})
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, `<html lang="pt-BR">`, "Hoje")
	if srv.language() != i18n.PTBR {
		t.Errorf("language() = %q", srv.language())
	}
}

func TestEnglishFormatsNumbersMoneyAndDates(t *testing.T) {
	en, pt := formatter{lang: i18n.EN}, formatter{lang: i18n.PTBR}
	day := time.Date(2026, time.November, 28, 15, 4, 0, 0, time.UTC)
	tests := []struct {
		name      string
		got, want string
	}{
		{"reais", en.brl(9.87), "R$9.87"},
		{"dollars", en.usd(0.5), "US$0.50"},
		{"under a cent", en.brl(0.001), "< R$0.01"},
		{"thousands of tokens", en.tokens(58_300), "58.3k tokens"},
		{"millions of tokens", en.tokens(1_310_000), "1.31M tokens"},
		{"one token", en.tokens(1), "1 token"},
		{"month", en.monthName(time.March), "March"},
		{"day", en.day(day), "11/28"},
		{"time today", en.when(day, day), "at 3:04 PM"},
		{"portuguese reais", pt.brl(9.87), "R$ 9,87"},
		{"portuguese day", pt.day(day), "28/11"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
		}
	}
}

func TestSetupStartsWithTheLanguageStep(t *testing.T) {
	fs := settingsIn(applang.PTBR)
	srv := newServerWith(t, Options{FirstRun: true, Settings: fs})

	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, `<html lang="pt-BR">`, "1. Escolha o idioma", `name="language" value="pt-BR"`, `name="language" value="en"`,
		">Português<", ">English<", `href="/welcome?step=library"`, `aria-pressed="true"`)

	rec := post(t, srv, "/welcome/language", url.Values{"language": {"en"}})
	mustContain(t, rec.Body.String(), "1. Choose the language", "Language saved.", "Welcome to Alexandria", "Skip setup",
		`href="/welcome?step=library"`, "Library", "AI provider", "Similarity model")
	if st, _ := fs.Load(); st.AppLanguage != applang.EN {
		t.Errorf("machine default = %q, want en", st.AppLanguage)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/welcome?step=library").Body.String(), `<html lang="en">`, "2. Choose the Library folder")

	rec = post(t, srv, "/welcome/language", url.Values{"language": {"klingon"}})
	mustContain(t, rec.Body.String(), "Invalid form.")
	if srv.language() != i18n.EN {
		t.Errorf("an unknown language changed the interface to %q", srv.language())
	}

	post(t, srv, "/welcome/language", url.Values{"language": {"pt"}})
	mustContain(t, do(t, srv, http.MethodGet, "/welcome").Body.String(), "1. Escolha o idioma")
}

// langWorkspace is a fake Library that keeps its own App Language and
// translates Claims on demand.
type langWorkspace struct {
	*fakeWorkspace
	lmu          sync.Mutex
	lang         applang.Language
	machine      func() applang.Language
	setCalls     []applang.Language
	translateErr error
	// gate, when set, holds a Translation until it is closed.
	gate        chan struct{}
	translates  int
	translated  bool
	originals   []claims.Claim
	translation map[string]string
}

func (w *langWorkspace) AppLanguage(context.Context) (applang.Language, error) {
	w.lmu.Lock()
	defer w.lmu.Unlock()
	if w.lang == "" {
		return w.machine(), nil
	}
	return w.lang, nil
}

func (w *langWorkspace) SetAppLanguage(_ context.Context, l applang.Language) error {
	w.lmu.Lock()
	defer w.lmu.Unlock()
	w.lang = l
	w.setCalls = append(w.setCalls, l)
	return nil
}

func (w *langWorkspace) TranslateNoteClaims(context.Context, string) (int, error) {
	w.lmu.Lock()
	w.translates++
	gate, err := w.gate, w.translateErr
	w.lmu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return 0, err
	}
	w.lmu.Lock()
	w.translated = true
	w.lmu.Unlock()
	return len(w.originals), nil
}

// NoteClaims shows the Claims in the language they are in: the original until
// the Translation is done.
func (w *langWorkspace) NoteClaims(context.Context, string) ([]claims.Claim, error) {
	w.lmu.Lock()
	defer w.lmu.Unlock()
	out := make([]claims.Claim, len(w.originals))
	for i, c := range w.originals {
		if w.translated {
			c.Text, c.Language = w.translation[c.ID], applang.EN
		}
		out[i] = c
	}
	return out, nil
}

func (w *langWorkspace) calls() (translates int, sets []applang.Language) {
	w.lmu.Lock()
	defer w.lmu.Unlock()
	return w.translates, append([]applang.Language(nil), w.setCalls...)
}

func langServer(t *testing.T, fs *fakeSettings) (*Server, *langWorkspace) {
	t.Helper()
	ws := &langWorkspace{
		fakeWorkspace: &fakeWorkspace{},
		originals:     []claims.Claim{{ID: "c1", Text: "A recursão precisa de um caso base.", Quote: "caso base", Language: applang.PTBR}},
		translation:   map[string]string{"c1": "Recursion needs a base case."},
		machine:       func() applang.Language { st, _ := fs.Load(); return st.AppLanguage },
	}
	ws.set("notes/recursion.md", workspace.NoteExtraction{Status: workspace.StatusDone, Claims: 1})
	srv := newServerWith(t, Options{
		Settings: fs, Opener: fakeOpener{"/lib": fixtureLibrary()}.open,
		Workspaces: func(context.Context, string) (Workspace, error) { return ws, nil },
	})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	return srv, ws
}

func TestSettingsLanguageChangeIsRecordedInTheLibraryAndSwitchesTheScreens(t *testing.T) {
	fs := settingsIn(applang.PTBR)
	srv, ws := langServer(t, fs)
	mustContain(t, do(t, srv, http.MethodGet, "/settings").Body.String(), `<html lang="pt-BR">`, "Idioma do app",
		`<option value="pt-BR" selected>`, "O que é Idioma?")

	rec := post(t, srv, "/settings/language", url.Values{"language": {"en"}})
	mustContain(t, rec.Body.String(), "Language changed.", "App Language", `<option value="en" selected>`, "What is Language?")
	mustNotContain(t, rec.Body.String(), "Idioma do app")
	if _, sets := ws.calls(); len(sets) != 1 || sets[0] != applang.EN {
		t.Errorf("SetAppLanguage calls = %v, want [en]", sets)
	}
	if st, _ := fs.Load(); st.AppLanguage != applang.EN {
		t.Errorf("machine default = %q, want en", st.AppLanguage)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), `<html lang="en">`, "Knowledge Gaps")

	post(t, srv, "/settings/language", url.Values{"language": {"pt-BR"}})
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), `<html lang="pt-BR">`, "Lacunas")
}

func TestTheLibraryLanguageWinsOverTheMachineSetting(t *testing.T) {
	fs := settingsIn(applang.PTBR)
	srv, ws := langServer(t, fs)
	ws.lang = applang.EN // the Library chose English on another device
	srv.refreshLanguage(t.Context(), ws)
	if srv.language() != i18n.EN {
		t.Errorf("language() = %q, want the Library's en", srv.language())
	}
	srv.refreshLanguage(t.Context(), nil) // no Library open: the machine setting
	if srv.language() != i18n.PTBR {
		t.Errorf("language() = %q, want the machine's pt-BR", srv.language())
	}
}

func TestSettingsLanguageRecordsAnEventInARealLibrary(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("---\ntags: [t]\n---\n# A\n\nTexto.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs := settingsIn(applang.PTBR)
	cfg := workspace.Config{
		ConfigDir: t.TempDir(), CacheDir: t.TempDir(),
		AppLanguage: func() applang.Language { st, _ := fs.Load(); return st.AppLanguage },
	}
	var ws *workspace.Workspace
	srv := newServerWith(t, Options{Settings: fs, Workspaces: func(ctx context.Context, root string) (Workspace, error) {
		w, err := workspace.Open(ctx, root, cfg)
		ws = w
		return w, err
	}})
	t.Cleanup(func() { _ = srv.Close() })
	if err := srv.OpenLibrary(root); err != nil {
		t.Fatal(err)
	}

	mustContain(t, post(t, srv, "/settings/language", url.Values{"language": {"en"}}).Body.String(), "Language changed.")
	// The machine default goes back to Portuguese: only the Library's own
	// event can make the answer English now.
	st, _ := fs.Load()
	st.AppLanguage = applang.PTBR
	_ = fs.Save(st)
	got, err := ws.AppLanguage(t.Context())
	if err != nil || got != applang.EN {
		t.Errorf("AppLanguage = %q, %v; want en from the Library's event", got, err)
	}
	srv.refreshLanguage(t.Context(), ws)
	if srv.language() != i18n.EN {
		t.Errorf("language() = %q, want en", srv.language())
	}
}

func TestClaimsPanelTranslatesInTheBackgroundAndShowsTheOriginalMeanwhile(t *testing.T) {
	srv, ws := langServer(t, settingsIn(applang.EN))
	ws.gate = make(chan struct{})

	body := htmx(t, srv, http.MethodGet, "/claims?path=notes/recursion.md").Body.String()
	mustContain(t, body, "translating…", "A recursão precisa de um caso base.", `hx-trigger="every 2s"`)
	mustNotContain(t, body, "Recursion needs a base case.")

	// Polling while it runs starts nothing more.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if n, _ := ws.calls(); n == 1 || time.Now().After(deadline) {
			break
		}
	}
	htmx(t, srv, http.MethodGet, "/claims?path=notes/recursion.md")
	if n, _ := ws.calls(); n != 1 {
		t.Errorf("translations started = %d, want 1", n)
	}

	close(ws.gate)
	deadline := time.Now().Add(5 * time.Second)
	for {
		body = htmx(t, srv, http.MethodGet, "/claims?path=notes/recursion.md").Body.String()
		if strings.Contains(body, "Recursion needs a base case.") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the Claim was never translated:\n%s", body)
		}
		time.Sleep(5 * time.Millisecond)
	}
	mustNotContain(t, body, "translating…", "every 2s")
	mustContain(t, body, "Extraction done", "1 Claim")
}

func TestClaimsPanelAlreadyInTheAppLanguageStartsNothing(t *testing.T) {
	srv, ws := langServer(t, settingsIn(applang.PTBR))
	body := htmx(t, srv, http.MethodGet, "/claims?path=notes/recursion.md").Body.String()
	mustNotContain(t, body, "traduzindo", "every 2s")
	if n, _ := ws.calls(); n != 0 {
		t.Errorf("translations started = %d, want 0", n)
	}
}

func TestClaimsPanelStopsPollingWhenTranslationFails(t *testing.T) {
	srv, ws := langServer(t, settingsIn(applang.EN))
	ws.translateErr = workspace.ErrTranslationOff

	htmx(t, srv, http.MethodGet, "/claims?path=notes/recursion.md")
	deadline := time.Now().Add(5 * time.Second)
	var body string
	for {
		body = htmx(t, srv, http.MethodGet, "/claims?path=notes/recursion.md").Body.String()
		if !strings.Contains(body, "translating…") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the failed translation kept the panel polling")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mustContain(t, body, "translations are turned off", "A recursão precisa de um caso base.")
	mustNotContain(t, body, "every 2s")
	if n, _ := ws.calls(); n != 1 {
		t.Errorf("translations started = %d, want no retry within the cooldown", n)
	}
}

func TestLLMErrorsAreSaidInTheAppLanguage(t *testing.T) {
	budget := &llm.Error{Kind: llm.KindBudget, Message: "1 de 2 tokens usados hoje", Code: llm.CodeBudgetSpent, Args: []any{"spent", 200000, "limit", 200000}}
	provider := &llm.Error{Kind: llm.KindBadRequest, Status: 400, Message: "model not found"}
	tests := []struct {
		lang applang.Language
		err  error
		want string
	}{
		{applang.EN, budget, "raise the budget in Settings: 200000 of 200000 tokens used today."},
		{applang.PTBR, budget, "aumente o orçamento em Configurações: 200000 de 200000 tokens usados hoje."},
		{applang.EN, workspace.ErrExtractionOff, "Claim extraction is turned off"},
		{applang.EN, workspace.ErrReviewOff, "the Daily Review is turned off"},
		{applang.EN, provider, "Check the model: model not found."},
		{applang.EN, &llm.Error{Kind: "weird"}, "Unexpected error: llm: weird"},
	}
	for _, tt := range tests {
		srv := newServerWith(t, Options{Settings: settingsIn(tt.lang)})
		if got := srv.describeLLMError(tt.err); !strings.Contains(got, tt.want) {
			t.Errorf("%s: describeLLMError = %q, want it to contain %q", tt.lang, got, tt.want)
		}
	}
}
