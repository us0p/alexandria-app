package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	return newServerWith(t, Options{})
}

func newServerWith(t *testing.T, opts Options) *Server {
	t.Helper()
	srv, err := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), opts)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

// post sends an HTMX form post.
func post(t *testing.T, h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func do(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, http.NoBody)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHomeRendersFullPageInDarkTheme(t *testing.T) {
	rec := do(t, newTestServer(t), http.MethodGet, "/")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{"<!doctype html>", `data-theme="dark"`, "/static/css/main.css", "/static/vendor/htmx.min.js", "Tema claro"} {
		if !strings.Contains(body, want) {
			t.Errorf("home page is missing %q", want)
		}
	}
}

func TestToggleThemeReturnsAppFragmentAndPersists(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodPost, "/theme")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<!doctype html>") {
		t.Error("toggle returned a full page, want only the #app fragment")
	}
	if !strings.Contains(body, `id="app"`) || !strings.Contains(body, `data-theme="light"`) {
		t.Errorf("toggle fragment should be #app in the light theme, got:\n%s", body)
	}

	if home := do(t, srv, http.MethodGet, "/").Body.String(); !strings.Contains(home, `data-theme="light"`) {
		t.Error("reloading the page lost the toggled theme")
	}

	if again := do(t, srv, http.MethodPost, "/theme").Body.String(); !strings.Contains(again, `data-theme="dark"`) {
		t.Error("second toggle should return to the dark theme")
	}
}

func TestRoutes(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		path        string
		wantStatus  int
		wantTypeHas string
	}{
		{name: "stylesheet", method: http.MethodGet, path: "/static/css/main.css", wantStatus: http.StatusOK, wantTypeHas: "text/css"},
		{name: "tokens layer", method: http.MethodGet, path: "/static/css/settings.tokens.css", wantStatus: http.StatusOK, wantTypeHas: "text/css"},
		{name: "htmx", method: http.MethodGet, path: "/static/vendor/htmx.min.js", wantStatus: http.StatusOK, wantTypeHas: "javascript"},
		{name: "font", method: http.MethodGet, path: "/static/fonts/IBMPlexMono-Regular-Latin1.woff2", wantStatus: http.StatusOK, wantTypeHas: "font/woff2"},
		{name: "unknown page", method: http.MethodGet, path: "/nope", wantStatus: http.StatusNotFound},
		{name: "missing asset", method: http.MethodGet, path: "/static/css/nope.css", wantStatus: http.StatusNotFound},
		{name: "theme only accepts POST", method: http.MethodGet, path: "/theme", wantStatus: http.StatusMethodNotAllowed},
	}
	srv := newTestServer(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, srv, tt.method, tt.path)
			if rec.Code != tt.wantStatus {
				t.Fatalf("%s %s: status = %d, want %d", tt.method, tt.path, rec.Code, tt.wantStatus)
			}
			if tt.wantTypeHas != "" && !strings.Contains(rec.Header().Get("Content-Type"), tt.wantTypeHas) {
				t.Errorf("%s: Content-Type = %q, want it to contain %q", tt.path, rec.Header().Get("Content-Type"), tt.wantTypeHas)
			}
		})
	}
}

func TestRenderUnknownViewIsAClean500(t *testing.T) {
	srv := newTestServer(t)
	rec := httptest.NewRecorder()

	srv.render(rec, http.StatusOK, "does-not-exist", nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if strings.Contains(rec.Body.String(), "<html") {
		t.Error("a failed render must not leak a partial page")
	}
}

func TestCacheControl(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		hx     bool
		want   string
	}{
		{name: "full page", method: http.MethodGet, path: "/", want: "no-store"},
		{name: "settings page", method: http.MethodGet, path: "/settings", want: "no-store"},
		{name: "htmx fragment", method: http.MethodGet, path: "/notes", hx: true, want: "no-store"},
		{name: "post", method: http.MethodPost, path: "/theme", hx: true, want: "no-store"},
		{name: "static asset stays cacheable", method: http.MethodGet, path: "/static/css/main.css", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, http.NoBody)
			if tc.hx {
				req.Header.Set("HX-Request", "true")
			}
			rec := httptest.NewRecorder()
			newTestServer(t).ServeHTTP(rec, req)
			if got := rec.Header().Get("Cache-Control"); got != tc.want {
				t.Errorf("Cache-Control = %q, want %q", got, tc.want)
			}
		})
	}
}
