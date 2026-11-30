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
				">"+tt.label+"</button>",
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

// A link clicked inside a Note tab targets the tab's panel: /notes answers
// with the fragment instead of the app.
func TestNotesFromInsideATabIsAFragment(t *testing.T) {
	srv, _ := openServer(t)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/notes?path=notes/linked_lists.md", http.NoBody)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Target", "tabpanel-note-3")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	body := rec.Body.String()
	mustContain(t, body, "c-reader--tab", "Linked List")
	mustNotContain(t, body, `id="app"`, "c-topbar", `class="c-apptabs"`)

	// From the app itself it is still the whole screen.
	mustContain(t, htmx(t, srv, http.MethodGet, "/notes?path=notes/linked_lists.md").Body.String(), `id="app"`, `class="c-apptabs"`)
}

func TestReviewHasItsOwnTabBar(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	body := post(t, srv, "/review/start", nil).Body.String()
	mustContain(t, body, `data-tabs-scope="review"`, `role="tablist"`, ">Pergunta 1</button>", `aria-selected="true"`, `data-close-label="Fechar aba"`)
	mustNotContain(t, body, "data-tab-close", `data-tabs-scope="main"`)

	b, ok, err := ws.OpenBlock(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	body = post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"certo"}}).Body.String()
	mustContain(t, body, ">Pergunta 1</button>", `href="/notes?lines=3-3&amp;path=recursion.md" data-open-tab>`)
}
