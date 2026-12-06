package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestMainTabBarPinsTheCurrentScreen(t *testing.T) {
	srv, _ := openServer(t)
	tests := []struct{ path, label string }{
		{"/", "Hoje"},
		{"/notes", "Notas"},
		{"/settings", "Configurações"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			body := do(t, srv, http.MethodGet, tt.path).Body.String()
			mustContain(t, body,
				`data-tabs-scope="main"`, `data-close-label="Fechar aba"`,
				`role="tablist" aria-label="Abas abertas"`,
				`id="tab-pinned" class="c-apptabs__tab" type="button" role="tab" aria-selected="true" aria-controls="tabpanel-pinned"`,
				">"+tt.label+"</button>", `role="status" aria-live="polite" data-tabs-live data-label="Nota aberta em outra aba: {title}"`,
				`id="tabpanel-pinned"`, `role="tabpanel"`, "/static/js/tabs.js")
			// The pinned tab cannot be closed, and the bar sits under the top bar.
			mustNotContain(t, body, "data-tab-close")
			if strings.Index(body, `class="c-apptabs"`) < strings.Index(body, `<header class="c-topbar"`) {
				t.Error("the tab bar is above the top bar")
			}
		})
	}
}

func TestNoTabBarWithoutALibrary(t *testing.T) {
	body := do(t, newTestServer(t), http.MethodGet, "/").Body.String()
	mustNotContain(t, body, `class="c-apptabs"`, "data-tabs-scope")
}

func TestReaderOffersOpenInTab(t *testing.T) {
	srv, _ := openServer(t)
	body := do(t, srv, http.MethodGet, "/notes?path=notes/recursion.md").Body.String()
	mustContain(t, body, `class="c-reader__open" href="/notes?path=notes%2Frecursion.md" data-open-tab>Abrir em aba</a>`)
}

func TestNoteTabEndpointReturnsOnlyTheNote(t *testing.T) {
	srv, _ := openServer(t)
	for _, hx := range []bool{false, true} {
		var rec *httptest.ResponseRecorder
		if hx {
			rec = htmx(t, srv, http.MethodGet, "/tabs/note?path=notes/recursion.md&lines=3-4")
		} else {
			rec = do(t, srv, http.MethodGet, "/tabs/note?path=notes/recursion.md&lines=3-4")
		}
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		mustContain(t, body, "c-reader--tab", "Recursion", "c-excerpt")
		mustNotContain(t, body, "<html", "c-topbar", `class="c-apptabs"`, `id="app"`)
	}
	// A missing Note is explained inside the tab, still as a 2xx for htmx.
	rec := htmx(t, srv, http.MethodGet, "/tabs/note?path=nope.md")
	if rec.Code != http.StatusOK {
		t.Errorf("missing Note: status = %d", rec.Code)
	}
	mustNotContain(t, rec.Body.String(), "c-topbar")
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func TestReviewHasItsOwnTabBar(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	body := post(t, srv, "/review/start", nil).Body.String()
	mustContain(t, body, `data-tabs-scope="review"`, `role="tablist"`, ">Pergunta 1</button>", `aria-selected="true"`, `data-close-label="Fechar aba"`,
		`data-tabs-live data-label="Nota aberta em outra aba: {title}"`)
	mustNotContain(t, body, "data-tab-close", `data-tabs-scope="main"`)

	b, ok, err := ws.OpenBlock(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	body = post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"certo"}}).Body.String()
	mustContain(t, body, ">Pergunta 1</button>", `href="/notes?lines=3-3&amp;path=recursion.md" data-open-tab>`)
}

// The Claims panel polls from inside a Note tab. tabs.js sends the links of a
// Note tab that leave the reader to #app, and must not do the same to a poll,
// or the bare panel replaces the whole app and the top bar is gone.
func TestTabsScriptNeverSendsAPollOrAFragmentToTheApp(t *testing.T) {
	js := do(t, newTestServer(t), http.MethodGet, "/static/js/tabs.js").Body.String()
	mustContain(t, js,
		`elt.tagName === "A" || elt.tagName === "FORM"`, // only navigations are redirected to #app
		`resp.indexOf('id="app"') < 0`,                  // a response without the shell never replaces it
		`e.detail.shouldSwap = false`)
}
