package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestThemeToggle(t *testing.T) {
	tests := []struct {
		name string
		in   Theme
		want Theme
	}{
		{name: "dark becomes light", in: ThemeDark, want: ThemeLight},
		{name: "light becomes dark", in: ThemeLight, want: ThemeDark},
		{name: "unknown falls back to dark", in: Theme("sepia"), want: ThemeDark},
		{name: "empty falls back to dark", in: Theme(""), want: ThemeDark},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.in.Toggle(); got != tt.want {
				t.Errorf("Toggle(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestThemeToggleLabelNamesTheNextTheme(t *testing.T) {
	srv := newTestServer(t)
	for in, want := range map[Theme]string{ThemeDark: "Tema claro", ThemeLight: "Tema escuro"} {
		srv.mu.Lock()
		srv.theme = in
		srv.mu.Unlock()
		if body := do(t, srv, http.MethodGet, "/").Body.String(); !strings.Contains(body, want) {
			t.Errorf("theme %q: the toggle should read %q", in, want)
		}
	}
}
