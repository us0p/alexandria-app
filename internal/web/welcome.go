package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/us0p/alexandria-app/internal/i18n"
)

// The steps of the first-run guide ("Boas-vindas"), in order. Every step
// can be skipped and redone later: the Library from "Hoje", the rest from
// "Configurações".
const (
	stepLanguage = "language"
	stepLibrary  = "library"
	stepLLM      = "llm"
	stepModel    = "model"
)

var welcomeSteps = []struct{ ID, LabelKey string }{
	{stepLanguage, "welcome.step_language"},
	{stepLibrary, "welcome.step_library"},
	{stepLLM, "welcome.step_llm"},
	{stepModel, "welcome.step_model"},
}

// welcomeView is one step of the first-run guide.
type welcomeView struct {
	Notice *notice
	Step   string
	Steps  []welcomeStep
	// Language step: the App Language in force.
	Language i18n.Lang
	// Next is the step after this one, or "" on the last.
	Next string
	// Library step.
	Picker  bool
	Library *librarySummary
	// LLM step: the provider part of the settings form.
	Settings *settingsView
	// Model step.
	Model *modelView
}

type welcomeStep struct {
	ID, Label string
	Number    int
	Current   bool
	Done      bool
}

func validStep(step string) string {
	for _, s := range welcomeSteps {
		if s.ID == step {
			return step
		}
	}
	return stepLanguage
}

func (s *Server) registerWelcome() {
	s.mux.HandleFunc("GET /welcome", s.page(s.welcomePage))
	s.mux.HandleFunc("POST /welcome/language", s.handleWelcomeLanguage)
	s.mux.HandleFunc("POST /welcome/library", s.handleWelcomeLibrary)
	s.mux.HandleFunc("POST /welcome/llm", s.handleWelcomeLLM)
	s.mux.HandleFunc("POST /welcome/done", s.handleWelcomeDone)
}

// firstRunPending reports whether the opening screen is the first-run guide.
func (s *Server) firstRunPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.firstRun
}

func (s *Server) welcomePage(q url.Values) appView {
	return s.welcome(validStep(q.Get("step")), nil, q.Get("provider"))
}

// welcome builds step of the guide. provider previews another LLM provider
// on the LLM step, as the select of "Configurações" does.
func (s *Server) welcome(step string, n *notice, provider string) appView {
	v := welcomeView{Notice: n, Step: step, Language: s.language()}
	current := 0
	for i, st := range welcomeSteps {
		if st.ID == step {
			current = i
		}
	}
	for i, st := range welcomeSteps {
		v.Steps = append(v.Steps, welcomeStep{ID: st.ID, Label: s.t(st.LabelKey), Number: i + 1, Current: i == current, Done: i < current})
	}
	if current+1 < len(welcomeSteps) {
		v.Next = welcomeSteps[current+1].ID
	}
	s.mu.Lock()
	open := s.current != nil
	if s.current != nil {
		lib := s.current.lib
		v.Library = &librarySummary{Root: s.current.root, Notes: lib.Len(), Topics: len(lib.Topics())}
	}
	s.mu.Unlock()
	switch step {
	case stepLibrary:
		v.Picker = s.picker != nil
	case stepLLM:
		sv := s.settingsScreen(nil, provider).Settings
		if n != nil && sv.Notice == nil {
			sv.Notice = n
		}
		v.Notice, v.Settings = sv.Notice, sv
	case stepModel:
		v.Model = s.modelView()
	}
	return appView{Open: open, Screen: "welcome", Welcome: &v}
}

// handleWelcomeLibrary opens the Library chosen with the folder dialog
// ("pick") or typed as a path, and applies its first Scan straight away,
// as opening a Library at startup does.
func (s *Server) handleWelcomeLibrary(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.show(w, r, s.welcome(stepLibrary, s.fail("error.invalid_form"), ""))
		return
	}
	root := strings.TrimSpace(r.PostFormValue("path"))
	if r.PostFormValue("pick") != "" {
		if s.picker == nil {
			s.show(w, r, s.welcome(stepLibrary, s.fail("welcome.no_picker"), ""))
			return
		}
		var err error
		if root, err = s.picker.PickFolder(r.Context()); err != nil {
			s.log.Error("pick folder", "err", err)
			s.show(w, r, s.welcome(stepLibrary, s.fail("today.picker_error", "err", err), ""))
			return
		}
	}
	if root == "" {
		s.show(w, r, s.welcome(stepLibrary, s.info("today.no_folder"), ""))
		return
	}
	if n := s.openFirst(r.Context(), root); n != nil {
		s.show(w, r, s.welcome(stepLibrary, n, ""))
		return
	}
	s.show(w, r, s.welcome(stepLibrary, s.info("welcome.library_opened"), ""))
}

// openFirst scans root and, when it is a new Library, applies the first
// Scan. It returns a notice only when something went wrong.
func (s *Server) openFirst(ctx context.Context, root string) *notice {
	if _, err := s.runScan(ctx, root); err != nil {
		return s.scanNotice(root, err)
	}
	s.mu.Lock()
	p := s.pending
	s.mu.Unlock()
	if p != nil && p.root == root {
		if err := s.apply(ctx, p); err != nil {
			s.log.Error("apply first scan", "root", root, "err", err)
			return s.fail("welcome.open_error", "err", err)
		}
	}
	return nil
}

// handleWelcomeLLM saves the provider, model and key, keeping the limits,
// and moves on to the model step.
func (s *Server) handleWelcomeLLM(w http.ResponseWriter, r *http.Request) {
	if s.settings == nil {
		s.show(w, r, s.welcome(stepModel, nil, ""))
		return
	}
	saved, _ := s.settings.Load()
	st, err := s.formSettings(r, saved)
	if err != nil {
		v := s.welcome(stepLLM, s.fail("settings.save_failed", "err", err), "")
		s.fillSettingsView(v.Welcome.Settings, st)
		v.Welcome.Settings.KeyMask, v.Welcome.Settings.KeySource = maskOf(s, saved)
		s.show(w, r, v)
		return
	}
	if err := s.settings.Save(st); err != nil {
		s.log.Error("save settings", "err", err)
		s.show(w, r, s.welcome(stepLLM, s.fail("settings.save_error", "err", err), ""))
		return
	}
	if ws := s.currentWorkspace(); ws != nil {
		ws.WakeExtraction()
	}
	s.show(w, r, s.welcome(stepModel, s.info("welcome.llm_saved"), ""))
}

// handleWelcomeDone ends the guide for good and shows "Hoje".
func (s *Server) handleWelcomeDone(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.firstRun = false
	s.mu.Unlock()
	if s.onboarded != nil {
		if err := s.onboarded(); err != nil {
			s.log.Warn("remember the first-run guide", "err", err)
		}
	}
	w.Header().Set("HX-Push-Url", "/")
	s.show(w, r, s.today(nil))
}
