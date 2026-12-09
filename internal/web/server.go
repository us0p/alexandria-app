// Package web serves the app's UI: HTML views rendered on the server and
// swapped in by HTMX, plus embedded static assets (CSS, fonts, htmx).
package web

import (
	"bytes"
	"context"
	"embed"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/library"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Options are the Server's collaborators. Zero values are safe: without a
// Picker, choosing a folder reports that the dialog is unavailable, and
// without an Opener the real disk is used.
type Options struct {
	Picker FolderPicker
	Opener FolderOpener
	// Workspaces opens a Library's persisted state. Without it the applied
	// Scan is kept in memory only.
	Workspaces WorkspaceOpener
	// OnOpen, when set, is told the root of every Library the user opens,
	// so it can be reopened on the next start.
	OnOpen func(root string)
	// Settings backs the Settings screen; without it the screen
	// says it is unavailable.
	Settings SettingsBackend
	// Model downloads the similarity model from "Configurações"; without
	// it that section says it is unavailable.
	Model SimilarityModel
	// FirstRun opens the first-run guide instead of "Hoje" until the user
	// finishes or skips it; OnOnboarded is then told, so it can remember.
	FirstRun    bool
	OnOnboarded func() error
	// Prices feeds the AI Cost card of Settings and its retry button;
	// without it the card reports the price source as unavailable.
	Prices PriceFeeds
	// Now is the clock of the AI Cost card; nil uses the system clock.
	Now func() time.Time
}

// Server is the http.Handler behind the desktop window.
type Server struct {
	mux *http.ServeMux
	// views holds the parsed templates of each interface language.
	views      map[i18n.Lang]*template.Template
	log        *slog.Logger
	picker     FolderPicker
	open       FolderOpener
	workspaces WorkspaceOpener
	onOpen     func(root string)
	settings   SettingsBackend
	notes      noteRenderer
	model      SimilarityModel
	onboarded  func() error
	// models caches the provider's model list between Settings renders.
	models *modelCache
	// prices and now feed the AI Cost card of Settings.
	prices PriceFeeds
	now    func() time.Time
	// lang is the App Language the interface renders in; translating tracks
	// the Claims being translated in the background.
	lang        langHolder
	translating translations

	mu sync.Mutex
	// firstRun: the opening screen is the first-run guide.
	firstRun bool
	theme    Theme
	current  *openLibrary // nil until a Scan is applied
	pending  *pendingScan // a Scan waiting for "Aplicar"
	// startup explains, on the opening screen, why the Library given on
	// the command line could not be opened.
	startup *notice
}

// openLibrary is the Library the app is showing, as of the last applied Scan.
type openLibrary struct {
	root     string
	fsys     fs.FS
	snapshot library.Snapshot
	lib      *library.Library
	ws       Workspace
}

// pendingScan is a Scan whose diff is shown but not applied yet.
type pendingScan struct {
	root   string
	fsys   fs.FS
	result library.ScanResult
	ws     Workspace
	first  bool // no Scan of this Library was ever applied
}

// NewServer builds a Server with every route registered.
func NewServer(log *slog.Logger, opts Options) (*Server, error) {
	views := map[i18n.Lang]*template.Template{}
	for _, lang := range i18n.Languages() {
		t, err := template.New("").Funcs(funcsFor(lang)).ParseFS(templateFS, "templates/*.html")
		if err != nil {
			return nil, err
		}
		views[lang] = t
	}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	if opts.Opener == nil {
		opts.Opener = OpenDir
	}
	if opts.Workspaces == nil {
		opts.Workspaces = openMemoryWorkspace
	}
	if opts.OnOpen == nil {
		opts.OnOpen = func(string) {}
	}

	if opts.Prices == nil {
		opts.Prices = noPriceFeeds{}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Server{
		prices:     opts.Prices,
		now:        opts.Now,
		mux:        http.NewServeMux(),
		views:      views,
		log:        log,
		picker:     opts.Picker,
		open:       opts.Opener,
		workspaces: opts.Workspaces,
		onOpen:     opts.OnOpen,
		settings:   opts.Settings,
		notes:      newNoteRenderer(),
		model:      opts.Model,
		onboarded:  opts.OnOnboarded,
		firstRun:   opts.FirstRun,
		theme:      ThemeDark,
		models:     &modelCache{now: time.Now},
	}
	s.refreshLanguage(context.Background(), nil)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	s.mux.HandleFunc("GET /{$}", s.page(s.todayPage))
	s.mux.HandleFunc("GET /notes", s.page(s.notesPage))
	s.mux.HandleFunc("GET /tabs/note", s.handleNoteTab)
	s.mux.HandleFunc("GET /gaps", s.page(s.gapsPage))
	s.mux.HandleFunc("GET /warnings", s.page(s.warningsPage))
	s.mux.HandleFunc("GET "+filesPrefix+"{path...}", s.handleFile)
	s.mux.HandleFunc("POST /theme", s.handleToggleTheme)
	s.mux.HandleFunc("POST /library/pick", s.handlePick)
	s.mux.HandleFunc("POST /library/scan", s.handleRescan)
	s.mux.HandleFunc("POST /library/apply", s.handleApply)
	s.mux.HandleFunc("POST /library/discard", s.handleDiscard)
	s.mux.HandleFunc("GET /claims", s.handleClaimsPanel)
	s.mux.HandleFunc("POST /claims/retry", s.handleRetryClaims)
	s.mux.HandleFunc("GET /claims/progress", s.handleProgress)
	s.mux.HandleFunc("GET /settings", s.page(s.settingsPage))
	s.mux.HandleFunc("POST /settings", s.handleSaveSettings)
	s.mux.HandleFunc("POST /settings/language", s.handleSettingsLanguage)
	s.mux.HandleFunc("POST /settings/test", s.handleTestSettings)
	s.mux.HandleFunc("POST /settings/models", s.handleModels)
	s.mux.HandleFunc("POST /settings/exclusion", s.handleSaveExclusion)
	s.mux.HandleFunc("POST /settings/exclusion/preview", s.handlePreviewExclusion)
	s.mux.HandleFunc("POST /settings/exclusion/picker", s.handleExclusionPicker)
	s.mux.HandleFunc("POST /settings/exclusion/picker/summary", s.handlePickerSummary)
	s.mux.HandleFunc("POST /settings/exclusion/picker/apply", s.handlePickerApply)
	s.mux.HandleFunc("GET /settings/usage", s.handleUsageCard)
	s.mux.HandleFunc("POST /settings/usage/retry", s.handleUsageRetry)
	s.registerReview()
	s.registerFocus()
	s.registerRereads()
	s.registerDoubts()
	s.registerChat()
	s.registerChatEdit()
	s.registerNoteEdits()
	s.registerChallenges()
	s.registerContinuity()
	s.registerEconomy()
	s.registerWelcome()
	s.registerHow()
	return s, nil
}

// ServeHTTP implements http.Handler.
//
// Every response is "Cache-Control: no-store" unless it is a static asset or a
// handler sets its own value (library attachments use "no-cache"). WebKitGTK
// reuses custom-scheme responses without Cache-Control forever, which showed
// stale screens (docs/adr/0006-no-store-for-dynamic-responses.md).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/static/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	s.mux.ServeHTTP(w, r)
}

// appView is everything the "app" template needs. Exactly one of Today,
// Browse, Settings, Review, Edits, Challenges, Challenge and Continuity is
// set.
type appView struct {
	Theme    Theme
	Open     bool   // a Library is open: the top bar shows navigation
	Screen   string // "today", "notes", "gaps", "warnings", "settings", "review", "edits", "challenges", "challenge" or "continuity"
	Today    *todayView
	Browse   *browseView
	Settings *settingsView
	// Review is a Daily Review screen, shown in full-screen focus mode
	// (Focus hides the top bar).
	Review *reviewView
	Focus  bool
	// Edits is a Note Edits screen: the Change Review, Edit Conflicts or
	// Note History.
	Edits *editsView
	// Challenges is the "Desafios" screen, and Challenge a Challenge run
	// in full-screen focus mode.
	Challenges *challengesView
	Challenge  *challengeView
	// Achievements and Shop are the two sections of "Progresso":
	// Conquistas and the Shop (Loja).
	Achievements *achievementsView
	Shop         *shopView
	// Badge counts the pending Change Review items and Edit Conflicts; it
	// is left out in focus mode.
	Badge *editBadge
	// Continuity is the Continuidade or Aposentadas screen; MatchBadge
	// counts the recognized Claims waiting for the user.
	Continuity *continuityView
	MatchBadge int
	// Doubts is the "Dúvidas" screen under Notes.
	Doubts *doubtsView
	// Welcome is a step of the first-run guide.
	Welcome *welcomeView
	// How is the "Como funciona" page.
	How *howView
	// Nav is the side navigation of the Notes screens; Coins is the balance
	// on the Loja tab (HasCoins: the Library has an economy).
	Nav      *notesNav
	Coins    int
	HasCoins bool
	status   int
}

// pageFunc builds the view of a screen from its query string.
type pageFunc func(q url.Values) appView

// page serves a GET screen: the full page on a normal load, only the #app
// fragment on an HTMX request.
func (s *Server) page(build pageFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.show(w, r, build(r.URL.Query()))
	}
}

func (s *Server) show(w http.ResponseWriter, r *http.Request, v appView) {
	s.chrome(r.Context(), &v)
	if isHTMX(r) {
		// htmx swaps only 2xx responses; the view itself explains the error.
		s.render(w, http.StatusOK, "app", v)
		return
	}
	status := v.status
	if status == 0 {
		status = http.StatusOK
	}
	s.render(w, status, "layout", v)
}

// chrome fills what every screen shares: the theme and, outside focus mode,
// the top bar's Change Review badge.
func (s *Server) chrome(ctx context.Context, v *appView) {
	v.Theme = s.currentTheme()
	if !v.Focus {
		v.Badge = s.editBadge(ctx)
		v.MatchBadge = s.matchBadge(ctx)
		if v.Open {
			v.Coins, v.HasCoins = s.coinBalance(ctx)
		}
		if v.inNotes() {
			v.Nav = s.notesNavFor(ctx, *v)
		}
	}
}

func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// pageFor finds the screen a URL shows, so actions that do not change the
// screen (the theme toggle) can re-render it.
func (s *Server) pageFor(u *url.URL) appView {
	switch u.Path {
	case "/notes":
		return s.notesPage(u.Query())
	case "/gaps":
		return s.gapsPage(u.Query())
	case "/warnings":
		return s.warningsPage(u.Query())
	case "/settings":
		return s.settingsPage(u.Query())
	case "/edits":
		return s.changeReviewPage(u.Query())
	case "/edits/conflicts":
		return s.conflictsPage(u.Query())
	case "/history":
		return s.historyPage(u.Query())
	case "/challenges":
		return s.challengesPage(u.Query())
	case "/doubts":
		return s.doubtsPage(u.Query())
	case "/continuity":
		return s.continuityPage(u.Query())
	case "/retired":
		return s.retiredPage(u.Query())
	case "/progress", "/achievements":
		return s.achievementsPage(u.Query())
	case "/shop":
		return s.shopPage(u.Query())
	case "/welcome":
		return s.welcomePage(u.Query())
	case howPath:
		return s.howPage(u.Query())
	default:
		return s.todayPage(u.Query())
	}
}

func (s *Server) currentTheme() Theme {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.theme
}

func (s *Server) handleToggleTheme(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.theme = s.theme.Toggle()
	s.mu.Unlock()

	u := &url.URL{Path: "/"}
	if cur, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && cur.Path != "" {
		u = cur
	}
	v := s.pageFor(u)
	s.chrome(r.Context(), &v)
	s.render(w, http.StatusOK, "app", v)
}

// t renders the catalog message key in the App Language.
func (s *Server) t(key string, args ...any) string { return i18n.T(s.language(), key, args...) }

// info and fail build the notice of a message key.
func (s *Server) info(key string, args ...any) *notice {
	return &notice{Level: "info", Text: s.t(key, args...)}
}

func (s *Server) fail(key string, args ...any) *notice {
	return &notice{Level: "error", Text: s.t(key, args...)}
}

// render executes a view into a buffer first, so a template error becomes a
// clean 500 instead of a half-written page.
func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.views[s.language()].ExecuteTemplate(&buf, name, data); err != nil {
		s.log.Error("render view", "view", name, "err", err)
		http.Error(w, s.t("error.render"), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := buf.WriteTo(w); err != nil {
		s.log.Error("write response", "view", name, "err", err)
	}
}
