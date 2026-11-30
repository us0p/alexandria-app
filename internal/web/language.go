package web

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/translation"
)

// LanguageWorkspace is the App Language of an open Library and the
// Translation of its Claims. *workspace.Workspace satisfies it; a Workspace
// that does not (the in-memory one) keeps the language on this machine only.
type LanguageWorkspace interface {
	// AppLanguage is the Library's own choice, else this machine's default.
	AppLanguage(ctx context.Context) (applang.Language, error)
	// SetAppLanguage records the choice in the Library's event log.
	SetAppLanguage(ctx context.Context, lang applang.Language) error
	// TranslateNoteClaims translates the Claims of the Note at path that are
	// not in the App Language yet.
	TranslateNoteClaims(ctx context.Context, path string) (int, error)
}

// langHolder keeps the App Language the interface renders in. It holds an
// i18n.Lang, which is applang.Language, so the interface and the text the app
// generates are one value and cannot disagree.
type langHolder struct{ v atomic.Value }

func (h *langHolder) get() i18n.Lang {
	if l, ok := h.v.Load().(i18n.Lang); ok {
		return l
	}
	return i18n.Default
}

func (h *langHolder) set(l i18n.Lang) { h.v.Store(l.OrDefault()) }

// language is the App Language the interface renders in: the open Library's
// own choice, or this machine's setting when no Library is open
// (docs/adr/0007-app-language-for-generated-content.md). refreshLanguage
// keeps it in step.
func (s *Server) language() i18n.Lang { return s.lang.get() }

// machineLanguage is the per-machine default App Language.
func (s *Server) machineLanguage() applang.Language {
	if s.settings == nil {
		return applang.Default
	}
	st, err := s.settings.Load()
	if err != nil {
		return applang.Default
	}
	return st.AppLanguage.OrDefault()
}

// refreshLanguage re-reads the App Language: from ws when a Library is open,
// else from this machine's settings.
func (s *Server) refreshLanguage(ctx context.Context, ws Workspace) {
	lang := s.machineLanguage()
	if lw, ok := ws.(LanguageWorkspace); ok {
		if l, err := lw.AppLanguage(ctx); err == nil {
			lang = l
		} else {
			s.log.Warn("read app language", "err", err)
		}
	}
	s.lang.set(lang)
}

// chooseLanguage saves lang as this machine's default and, when a Library is
// open, records it in the Library, then renders the next screens in it.
func (s *Server) chooseLanguage(ctx context.Context, lang applang.Language) error {
	if s.settings != nil {
		st, err := s.settings.Load()
		if err != nil {
			return err
		}
		st.AppLanguage = lang
		if err := s.settings.Save(st); err != nil {
			return err
		}
	}
	ws := s.currentWorkspace()
	if lw, ok := ws.(LanguageWorkspace); ok {
		if err := lw.SetAppLanguage(ctx, lang); err != nil {
			return err
		}
	}
	s.refreshLanguage(ctx, ws)
	return nil
}

// formLanguage reads the "language" field of a form.
func formLanguage(r *http.Request) (applang.Language, bool) {
	if err := r.ParseForm(); err != nil {
		return "", false
	}
	return applang.Parse(r.PostFormValue("language"))
}

func (s *Server) handleWelcomeLanguage(w http.ResponseWriter, r *http.Request) {
	lang, ok := formLanguage(r)
	if !ok {
		s.show(w, r, s.welcome(stepLanguage, s.fail("error.invalid_form"), ""))
		return
	}
	if err := s.chooseLanguage(r.Context(), lang); err != nil {
		s.log.Error("choose language", "err", err)
		s.show(w, r, s.welcome(stepLanguage, s.fail("settings.language_error", "err", err), ""))
		return
	}
	s.show(w, r, s.welcome(stepLanguage, s.info("welcome.language_saved"), ""))
}

func (s *Server) handleSettingsLanguage(w http.ResponseWriter, r *http.Request) {
	lang, ok := formLanguage(r)
	if !ok {
		s.show(w, r, s.settingsScreen(s.fail("error.invalid_form"), ""))
		return
	}
	if err := s.chooseLanguage(r.Context(), lang); err != nil {
		s.log.Error("choose language", "err", err)
		s.show(w, r, s.settingsScreen(s.fail("settings.language_error", "err", err), ""))
		return
	}
	s.show(w, r, s.settingsScreen(s.info("settings.language_saved"), ""))
}

// translateRetry is how long a Note waits before its Claims are sent to the
// translator again after a try that failed or left some untranslated.
const translateRetry = 30 * time.Second

// translations tracks the background Translation of the Claims of each Note,
// so opening a panel starts at most one at a time.
type translations struct {
	mu    sync.Mutex
	notes map[string]*translationRun
}

type translationRun struct {
	running bool
	err     error
	at      time.Time
}

// pendingClaims reports whether any of cs is still shown in another language
// than lang.
func pendingClaims(cs []claims.Claim, lang i18n.Lang) bool {
	for _, c := range cs {
		if translation.Needed(c.Language, lang) {
			return true
		}
	}
	return false
}

// translateNote makes sure the Translation of the Claims of the Note at path
// runs in the background and reports its state: running means the panel
// should poll, err is the failure of the last try, if any.
func (s *Server) translateNote(ws Workspace, path string) (running bool, err error) {
	lw, ok := ws.(LanguageWorkspace)
	if !ok {
		return false, nil
	}
	t := &s.translating
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.notes == nil {
		t.notes = map[string]*translationRun{}
	}
	run := t.notes[path]
	if run != nil && (run.running || s.now().Sub(run.at) < translateRetry) {
		return run.running, run.err
	}
	run = &translationRun{running: true, at: s.now()}
	t.notes[path] = run
	go func() {
		_, err := lw.TranslateNoteClaims(context.Background(), path)
		if err != nil {
			s.log.Warn("translate claims", "path", path, "err", err)
		}
		t.mu.Lock()
		run.running, run.err, run.at = false, err, s.now()
		t.mu.Unlock()
	}()
	return true, nil
}
