package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/applang"
)

// TestLoadingToastRegionComesFromTheCatalog checks that every full page
// carries the toast region and that its texts follow the App Language.
func TestLoadingToastRegionComesFromTheCatalog(t *testing.T) {
	cases := []struct {
		name string
		srv  *Server
		want []string
	}{
		{"pt-BR", newTestServer(t), []string{`data-default="Carregando…"`, `data-close="Fechar aviso"`}},
		{"en", newServerWith(t, Options{Settings: settingsIn(applang.EN)}), []string{`data-default="Loading…"`, `data-close="Dismiss notice"`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := do(t, tc.srv, http.MethodGet, "/").Body.String()
			mustContain(t, body, `id="toasts"`, `aria-live="polite"`, `src="/static/js/toast.js"`)
			mustContain(t, body, tc.want...)
			if strings.Index(body, `id="toasts"`) < strings.Index(body, `id="app"`) {
				t.Error("the toast region should sit after #app, outside it, so a swap keeps the toasts")
			}
		})
	}
}

func TestLoadingToastScriptAndStyleAreServed(t *testing.T) {
	srv := newTestServer(t)
	js := do(t, srv, http.MethodGet, "/static/js/toast.js").Body.String()
	mustContain(t, js, "window.alexToast", "htmx:beforeRequest", "data-loading")
	// The stack starts below whichever bars the screen has, wrapped or not.
	mustContain(t, js, `"c-topbar"`, `"c-focus__bar"`, `"c-apptabs"`)
	css := do(t, srv, http.MethodGet, "/static/css/components.toast.css").Body.String()
	mustContain(t, css, "prefers-reduced-motion")
	mustContain(t, do(t, srv, http.MethodGet, "/static/css/main.css").Body.String(), "components.toast.css")
}
