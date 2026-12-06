package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// claimsServer opens the fixture Library with a fake workspace.
func claimsServer(t *testing.T) (*Server, *fakeWorkspace) {
	t.Helper()
	ws := &workspaces{}
	srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: ws.open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	return srv, ws.byID["/lib"]
}

func (f *fakeWorkspace) set(path string, x workspace.NoteExtraction, cs ...claims.Claim) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.extractions == nil {
		f.extractions, f.claims = map[string]workspace.NoteExtraction{}, map[string][]claims.Claim{}
	}
	f.extractions[path], f.claims[path] = x, cs
}

func claimsURL(path string) string {
	return "/notes?" + url.Values{"path": {path}, "view": {"claims"}}.Encode()
}

func TestClaimsViewListsStatementQuoteAndSection(t *testing.T) {
	srv, ws := claimsServer(t)
	ws.set("notes/recursion.md", workspace.NoteExtraction{Status: workspace.StatusDone, Claims: 1, Dropped: 2, Usage: llm.Usage{Total: 420}},
		claims.Claim{ID: "c1", Text: "A recursão precisa de um caso base.", Quote: "precisa de um <caso base>", Section: "Caso base"})

	rec := do(t, srv, http.MethodGet, claimsURL("notes/recursion.md"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	mustContain(t, body, `id="claims-panel"`, "Extração concluída", "c-chip--done",
		"A recursão precisa de um caso base.", "<blockquote class=\"c-claim__quote\">precisa de um &lt;caso base&gt;</blockquote>",
		"Seção: Caso base", "2 descartadas na checagem da fonte", "420 tokens", `aria-current="page">Afirmações`)
	if strings.Contains(body, "every 2s") {
		t.Error("a finished extraction should not poll")
	}
	if strings.Contains(body, `class="c-prose"`) {
		t.Error("the Claims view should replace the Note text")
	}
}

func TestClaimsViewPollsWhileExtracting(t *testing.T) {
	srv, ws := claimsServer(t)
	for _, st := range []workspace.Status{workspace.StatusPending, workspace.StatusRunning} {
		ws.set("notes/recursion.md", workspace.NoteExtraction{Status: st})
		body := htmx(t, srv, http.MethodGet, "/claims?path=notes/recursion.md").Body.String()
		mustContain(t, body, `hx-trigger="every 2s"`, `hx-get="/claims?path=notes%2Frecursion.md"`, "Extração "+newTestServer(t).statusLabel(st))
		if strings.Contains(body, "c-topbar") {
			t.Error("the panel route should return only the panel")
		}
	}
}

// Opened as a document (a reload, a restored history entry), the panel route
// must show the whole screen, never the bare panel with no top bar.
func TestClaimsPanelAsADocumentRedirectsToTheFullScreen(t *testing.T) {
	srv, ws := claimsServer(t)
	ws.set("notes/recursion.md", workspace.NoteExtraction{Status: workspace.StatusRunning})
	rec := do(t, srv, http.MethodGet, "/claims?path=notes%2Frecursion.md")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != claimsURL("notes/recursion.md") {
		t.Fatalf("GET /claims = %d -> %q, want 303 to %q", rec.Code, rec.Header().Get("Location"), claimsURL("notes/recursion.md"))
	}
	full := do(t, srv, http.MethodGet, rec.Header().Get("Location")).Body.String()
	mustContain(t, full, `class="c-topbar"`, `id="app"`, `id="claims-panel"`)
	// The poll names its own target, so it never inherits #app from the shell.
	mustContain(t, htmx(t, srv, http.MethodGet, "/claims?path=notes/recursion.md").Body.String(), `hx-target="this"`, `hx-swap="outerHTML"`)
}

func TestClaimsViewFailureOffersRetry(t *testing.T) {
	srv, ws := claimsServer(t)
	ws.set("notes/recursion.md", workspace.NoteExtraction{Status: workspace.StatusFailed, Err: &llm.Error{Kind: llm.KindInvalidResponse, Message: "JSON quebrado"}})

	body := do(t, srv, http.MethodGet, claimsURL("notes/recursion.md")).Body.String()
	mustContain(t, body, "Extração falhou", "c-chip--failed", "c-notice--error", "formato inesperado: JSON quebrado", "Tentar de novo", `hx-post="/claims/retry"`)

	rec := htmx(t, srv, http.MethodPost, "/claims/retry?path=notes%2Frecursion.md")
	if len(ws.retried) != 1 || ws.retried[0] != "notes/recursion.md" {
		t.Errorf("retried = %v", ws.retried)
	}
	mustContain(t, rec.Body.String(), "Extração pendente", "every 2s")
}

func TestClaimsViewExplainsAPause(t *testing.T) {
	srv, ws := claimsServer(t)
	ws.set("notes/recursion.md", workspace.NoteExtraction{Status: workspace.StatusPending, Err: &llm.Error{Kind: llm.KindBudget, Message: "200 de 100 tokens usados hoje"}})
	body := do(t, srv, http.MethodGet, claimsURL("notes/recursion.md")).Body.String()
	mustContain(t, body, "c-notice--info", "orçamento diário de tokens deste computador acabou", "Abrir Configurações")

	ws.set("notes/recursion.md", workspace.NoteExtraction{Status: workspace.StatusPending, Err: workspace.ErrExtractionOff})
	body = do(t, srv, http.MethodGet, claimsURL("notes/recursion.md")).Body.String()
	if strings.Contains(body, "every 2s") {
		t.Error("no queue runs: polling would never end")
	}
}

func TestClaimsViewUnknownNoteAndNoLibrary(t *testing.T) {
	srv, _ := claimsServer(t)
	if rec := do(t, srv, http.MethodGet, claimsURL("nope.md")); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if rec := htmx(t, srv, http.MethodGet, "/claims?path=nope.md"); rec.Code != http.StatusOK {
		t.Errorf("htmx status = %d, want 200 so the panel swaps", rec.Code)
	}
	mustContain(t, htmx(t, newTestServer(t), http.MethodGet, "/claims?path=a.md").Body.String(), "Escolha a pasta da Biblioteca")
}

func TestReaderOffersTheClaimsTab(t *testing.T) {
	srv, _ := claimsServer(t)
	body := do(t, srv, http.MethodGet, "/notes?topic=algorithms&path=notes/recursion.md").Body.String()
	mustContain(t, body, `class="c-tabs"`, `href="/notes?path=notes%2Frecursion.md&amp;topic=algorithms&amp;view=claims"`, `aria-current="page">Nota`)
}

func TestTodayShowsExtractionProgress(t *testing.T) {
	srv, ws := claimsServer(t)
	ws.mu.Lock()
	ws.prog = workspace.Progress{Enabled: true, Total: 4, Done: 1, Failed: 1, Running: "notes/recursion.md"}
	ws.mu.Unlock()
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, `id="claims-progress"`, "1 de 4 notas extraídas", "1 falhou", "extraindo</span> notes/recursion.md", "width: 25%", "every 3s")

	ws.mu.Lock()
	ws.prog = workspace.Progress{Enabled: true, Total: 4, Done: 2, Paused: &llm.Error{Kind: llm.KindAuth}}
	ws.mu.Unlock()
	body = htmx(t, srv, http.MethodGet, "/claims/progress").Body.String()
	mustContain(t, body, "Pausada", "A chave da API foi recusada", "Abrir Configurações")
	if strings.Contains(body, "every 3s") {
		t.Error("a pause the user must fix should not poll")
	}

	ws.mu.Lock()
	ws.prog = workspace.Progress{}
	ws.mu.Unlock()
	if body := do(t, srv, http.MethodGet, "/").Body.String(); strings.Contains(body, "claims-progress") {
		t.Error("progress shown while extraction is off")
	}
}

func TestDescribeLLMError(t *testing.T) {
	for kind, want := range map[llm.Kind]string{
		llm.KindNotConfigured:   "Falta configurar o provedor de IA",
		llm.KindAuth:            "chave da API foi recusada",
		llm.KindQuota:           "HTTP 429",
		llm.KindBudget:          "orçamento diário",
		llm.KindNetwork:         "conexão com a internet",
		llm.KindTimeout:         "demorou demais",
		llm.KindServer:          "erro do servidor",
		llm.KindBadRequest:      "Confira o modelo",
		llm.KindInvalidResponse: "formato inesperado",
	} {
		if got := newTestServer(t).describeLLMError(&llm.Error{Kind: kind}); !strings.Contains(got, want) {
			t.Errorf("%s: %q lacks %q", kind, got, want)
		}
	}
}
