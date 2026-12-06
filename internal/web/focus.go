package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/us0p/alexandria-app/internal/focus"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// FocusWorkspace is the Focus and Focus Session side of an open Library.
// *workspace.Workspace satisfies it; a Workspace that does not has neither.
type FocusWorkspace interface {
	Focus(ctx context.Context) (focus.Focus, error)
	SetFocus(ctx context.Context, f focus.Focus) error
	FocusCounts(ctx context.Context) (workspace.FocusCounts, error)
	PreviewFocusSession(ctx context.Context, selection focus.Focus, size int) (review.SessionDraw, error)
	StartFocusSession(ctx context.Context, selection focus.Focus, size int) (workspace.ReviewBlock, error)
	OpenFocusSession(ctx context.Context) (workspace.ReviewBlock, bool, error)
}

func (s *Server) registerFocus() {
	s.mux.HandleFunc("GET /focus/edit", s.handleFocusEdit)
	s.mux.HandleFunc("POST /focus/save", s.handleFocusSave)
	s.mux.HandleFunc("POST /focus/clear", s.handleFocusClear)
	s.mux.HandleFunc("POST /focus/remove", s.handleFocusRemove)
	s.mux.HandleFunc("GET /focus/session", s.handleFocusSetup)
	s.mux.HandleFunc("GET /focus/session/preview", s.handleFocusPreview)
	s.mux.HandleFunc("POST /focus/session/start", s.handleFocusStart)
}

func (s *Server) focusWorkspace() FocusWorkspace {
	fw, _ := s.currentWorkspace().(FocusWorkspace)
	return fw
}

// defaultSessionSize is the size the setup starts on.
const defaultSessionSize = 20

// focusCard is the Focus on the Daily Review card of "Hoje".
type focusCard struct {
	// Chips are the Topics and Notes in the saved Focus.
	Chips []focusChip
	Set   bool
	// In and Out count the due Questions inside and outside the Focus (due, Rechecks and new).
	In, Out, Total int
	// SessionOpen is true while a Focus Session is in progress.
	SessionOpen bool
	// Panel is the picker or the Focus Session setup, when open.
	Panel *focusPanel
}

// focusChip is one removable Topic or Note of the Focus.
type focusChip struct {
	Kind  string // "topic" or "note"
	Name  string // the Topic name or the Note path
	Label string
}

// focusPanel is the in-page picker ("edit") or the Focus Session setup
// ("session").
type focusPanel struct {
	Mode    string
	Lists   []focusList
	Size    int
	Sizes   []int
	Preview *focusPreview
}

// focusList is one searchable list of checkboxes: the Topics or the Notes.
type focusList struct {
	Name, Title, Empty string
	Options            []focusOption
}

// focusOption is one checkbox of the picker.
type focusOption struct {
	Value   string
	Label   string
	Count   int
	Checked bool
}

// focusPreview is what a Focus Session of the chosen size would hold.
type focusPreview struct {
	Items          int
	Due, Seen, New int
	Problem        string
}

// focusCardFor builds the Focus part of the Daily Review card.
func (s *Server) focusCardFor(ctx context.Context, panel *focusPanel) *focusCard {
	fw := s.focusWorkspace()
	if fw == nil {
		return nil
	}
	counts, err := fw.FocusCounts(ctx)
	if err != nil {
		s.log.Error("read focus", "err", err)
		return nil
	}
	c := &focusCard{Set: !counts.Focus.Empty(), In: counts.In(), Out: counts.Outside, Panel: panel}
	c.Total = c.In + c.Out
	for _, t := range counts.Focus.Topics {
		c.Chips = append(c.Chips, focusChip{Kind: "topic", Name: t, Label: t})
	}
	for _, n := range counts.Focus.Notes {
		c.Chips = append(c.Chips, focusChip{Kind: "note", Name: n, Label: s.noteLabel(n)})
	}
	if _, open, err := fw.OpenFocusSession(ctx); err == nil {
		c.SessionOpen = open
	}
	return c
}

// noteLabel is the title of the Note at path, or the path itself.
func (s *Server) noteLabel(path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != nil {
		if n, ok := s.current.lib.Note(path); ok && n.Title != "" {
			return n.Title
		}
	}
	return path
}

// panelFor builds a panel with sel ticked.
func (s *Server) panelFor(mode string, sel focus.Focus, size int) *focusPanel {
	p := &focusPanel{Mode: mode, Size: size, Sizes: review.SessionSizes}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return p
	}
	lib := s.current.lib
	topics := focusList{Name: "topic", Title: s.t("focus.topics"), Empty: s.t("focus.no_topics")}
	for _, t := range lib.Topics() {
		topics.Options = append(topics.Options, focusOption{Value: t.Name, Label: t.Name, Count: t.Count, Checked: slices.Contains(sel.Topics, t.Name)})
	}
	notes := focusList{Name: "note", Title: s.t("focus.notes"), Empty: s.t("focus.no_notes")}
	for _, n := range lib.Notes("") {
		label := n.Title
		if label == "" {
			label = n.Path
		}
		notes.Options = append(notes.Options, focusOption{Value: n.Path, Label: label, Checked: slices.Contains(sel.Notes, n.Path)})
	}
	p.Lists = []focusList{topics, notes}
	return p
}

// selectionOf reads the Topics and Notes ticked in a picker form.
func selectionOf(q url.Values) focus.Focus {
	return focus.Focus{Topics: q["topic"], Notes: q["note"]}.Normalize()
}

// sizeOf reads the session size of a form, defaulting to 20. An invalid one
// is kept so the domain can refuse it.
func sizeOf(q url.Values) int {
	n, err := strconv.Atoi(q.Get("size"))
	if err != nil {
		return defaultSessionSize
	}
	return n
}

// focusUnavailable explains why the Focus cannot be used.
func (s *Server) focusUnavailable(w http.ResponseWriter, r *http.Request) {
	s.show(w, r, s.today(s.info("focus.unavailable")))
}

func (s *Server) handleFocusEdit(w http.ResponseWriter, r *http.Request) {
	fw := s.focusWorkspace()
	if fw == nil {
		s.focusUnavailable(w, r)
		return
	}
	cur, err := fw.Focus(r.Context())
	if err != nil {
		s.log.Error("read focus", "err", err)
		s.show(w, r, s.today(s.fail("focus.save_error", "err", err)))
		return
	}
	s.show(w, r, s.todayWith(nil, s.panelFor("edit", cur, defaultSessionSize)))
}

func (s *Server) handleFocusSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.show(w, r, s.today(s.fail("error.invalid_form")))
		return
	}
	s.saveFocus(w, r, selectionOf(r.PostForm))
}

func (s *Server) handleFocusClear(w http.ResponseWriter, r *http.Request) {
	s.saveFocus(w, r, focus.Focus{})
}

// handleFocusRemove takes one chip out of the saved Focus.
func (s *Server) handleFocusRemove(w http.ResponseWriter, r *http.Request) {
	fw := s.focusWorkspace()
	if fw == nil {
		s.focusUnavailable(w, r)
		return
	}
	cur, err := fw.Focus(r.Context())
	if err != nil {
		s.show(w, r, s.today(s.fail("focus.save_error", "err", err)))
		return
	}
	name := r.PostFormValue("name")
	switch r.PostFormValue("kind") {
	case "topic":
		cur.Topics = slices.DeleteFunc(slices.Clone(cur.Topics), func(t string) bool { return t == name })
	case "note":
		cur.Notes = slices.DeleteFunc(slices.Clone(cur.Notes), func(n string) bool { return n == name })
	}
	s.saveFocus(w, r, cur)
}

// saveFocus records sel as the Focus and shows Hoje.
func (s *Server) saveFocus(w http.ResponseWriter, r *http.Request, sel focus.Focus) {
	fw := s.focusWorkspace()
	if fw == nil {
		s.focusUnavailable(w, r)
		return
	}
	if err := fw.SetFocus(r.Context(), sel); err != nil {
		s.log.Error("set focus", "err", err)
		s.show(w, r, s.today(s.fail("focus.save_error", "err", err)))
		return
	}
	msg := "focus.saved"
	if sel.Empty() {
		msg = "focus.cleared"
	}
	w.Header().Set("HX-Push-Url", "/")
	s.show(w, r, s.today(s.info(msg)))
}

// handleFocusSetup opens the Focus Session setup, prefilled with the saved
// Focus.
func (s *Server) handleFocusSetup(w http.ResponseWriter, r *http.Request) {
	fw := s.focusWorkspace()
	if fw == nil {
		s.focusUnavailable(w, r)
		return
	}
	cur, err := fw.Focus(r.Context())
	if err != nil {
		s.log.Error("read focus", "err", err)
		s.show(w, r, s.today(s.fail("focus.save_error", "err", err)))
		return
	}
	s.show(w, r, s.todayWith(nil, s.setupPanel(r.Context(), fw, cur, defaultSessionSize)))
}

// setupPanel is the setup of a Focus Session over sel, with its preview.
func (s *Server) setupPanel(ctx context.Context, fw FocusWorkspace, sel focus.Focus, size int) *focusPanel {
	p := s.panelFor("session", sel, size)
	p.Preview = s.previewFor(ctx, fw, sel, size)
	return p
}

func (s *Server) previewFor(ctx context.Context, fw FocusWorkspace, sel focus.Focus, size int) *focusPreview {
	draw, err := fw.PreviewFocusSession(ctx, sel, size)
	switch {
	case errors.Is(err, workspace.ErrInvalidSessionSize):
		return &focusPreview{Problem: s.t("focus.bad_size")}
	case err != nil:
		s.log.Error("preview focus session", "err", err)
		return &focusPreview{Problem: s.t("focus.preview_error")}
	}
	return &focusPreview{Items: len(draw.Items), Due: draw.DueDrawn, Seen: draw.SeenDrawn, New: draw.NewDrawn}
}

// handleFocusPreview answers the setup's live preview: only the preview.
func (s *Server) handleFocusPreview(w http.ResponseWriter, r *http.Request) {
	fw := s.focusWorkspace()
	if fw == nil {
		s.focusUnavailable(w, r)
		return
	}
	s.render(w, http.StatusOK, "focusPreview", s.previewFor(r.Context(), fw, selectionOf(r.URL.Query()), sizeOf(r.URL.Query())))
}

// handleFocusStart starts the Focus Session over the setup's selection, or
// resumes the open one, and shows its first Question in focus mode.
func (s *Server) handleFocusStart(w http.ResponseWriter, r *http.Request) {
	rw, fw := s.reviewWorkspace(), s.focusWorkspace()
	if rw == nil || fw == nil {
		s.reviewUnavailable(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.show(w, r, s.today(s.fail("error.invalid_form")))
		return
	}
	sel, size := selectionOf(r.PostForm), sizeOf(r.PostForm)
	b, err := fw.StartFocusSession(r.Context(), sel, size)
	var n *notice
	switch {
	case err == nil:
		w.Header().Set("HX-Push-Url", sessionHref(b.ID))
		s.showReview(w, r, s.questionScreen(b, max(b.Next(), 0), "", nil))
		return
	case errors.Is(err, workspace.ErrNothingToStudy):
		n = s.info("focus.nothing")
	case errors.Is(err, workspace.ErrInvalidSessionSize):
		n = s.fail("focus.bad_size")
	default:
		s.log.Error("start focus session", "err", err)
		n = s.fail("focus.prepare_error", "reason", s.describeLLMError(err))
	}
	s.show(w, r, s.todayWith(n, s.setupPanel(r.Context(), fw, sel, size)))
}

// sessionHref is where a Focus Session is resumed.
func sessionHref(id string) string { return "/review/blocks/" + url.PathEscape(id) }

// handleBlockResume shows the Question a block is on, or its end.
func (s *Server) handleBlockResume(w http.ResponseWriter, r *http.Request) {
	rw, b, ok := s.blockFor(w, r)
	if !ok {
		return
	}
	if b.Completed {
		s.showReview(w, r, s.doneScreen(r.Context(), rw, b, nil))
		return
	}
	s.showReview(w, r, s.questionScreen(b, max(b.Next(), 0), "", nil))
}

// handleSessionSummary closes a Focus Session after its ratings: its title
// and XP, and the way back to Hoje.
func (s *Server) handleSessionSummary(w http.ResponseWriter, r *http.Request) {
	rw, b, ok := s.blockFor(w, r)
	if !ok {
		return
	}
	s.showReview(w, r, s.sessionSummary(r.Context(), rw, b, nil))
}

// sessionSummary is the last screen of a Focus Session.
func (s *Server) sessionSummary(ctx context.Context, rw ReviewWorkspace, b workspace.ReviewBlock, n *notice) *reviewView {
	v := s.summary(ctx, rw, n)
	v.Screen, v.Session, v.BlockID, v.XP, v.Total = "summary", true, b.ID, b.XP, len(b.Items)
	return v
}
