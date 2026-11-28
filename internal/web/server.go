// Package web serves the app's UI: HTML views rendered on the server and
// swapped in by HTMX, plus embedded static assets (CSS, fonts, htmx).
package web

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Server is the http.Handler behind the desktop window.
type Server struct {
	mux   *http.ServeMux
	views *template.Template
	log   *slog.Logger

	mu    sync.Mutex
	theme Theme
}

// NewServer builds a Server with every route registered.
func NewServer(log *slog.Logger) (*Server, error) {
	views, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}

	s := &Server{mux: http.NewServeMux(), views: views, log: log, theme: ThemeDark}
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	s.mux.HandleFunc("GET /{$}", s.handleHome)
	s.mux.HandleFunc("POST /theme", s.handleToggleTheme)
	return s, nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

type appView struct {
	Theme Theme
}

func (s *Server) currentTheme() Theme {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.theme
}

func (s *Server) handleHome(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "layout", appView{Theme: s.currentTheme()})
}

func (s *Server) handleToggleTheme(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.theme = s.theme.Toggle()
	theme := s.theme
	s.mu.Unlock()

	s.render(w, "app", appView{Theme: theme})
}

// render executes a view into a buffer first, so a template error becomes a
// clean 500 instead of a half-written page.
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.views.ExecuteTemplate(&buf, name, data); err != nil {
		s.log.Error("render view", "view", name, "err", err)
		http.Error(w, "Não foi possível montar esta tela.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := buf.WriteTo(w); err != nil {
		s.log.Error("write response", "view", name, "err", err)
	}
}
