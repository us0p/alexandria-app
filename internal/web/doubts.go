package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// DoubtWorkspace is the Doubts of an open Library. *workspace.Workspace
// satisfies it; a Workspace that does not (the in-memory one) has none.
type DoubtWorkspace interface {
	CreateDoubt(ctx context.Context, d workspace.DoubtDraft) (string, error)
	EditDoubt(ctx context.Context, id, text, notePath string) error
	ResolveDoubt(ctx context.Context, id string) error
	ReopenDoubt(ctx context.Context, id string) error
	DeleteDoubt(ctx context.Context, id string) error
	Doubt(ctx context.Context, id string) (doubt.Doubt, error)
	Doubts(ctx context.Context, st doubt.State) ([]doubt.Doubt, error)
	DoubtCounts(ctx context.Context) (open, resolved int, err error)
	AskDoubt(ctx context.Context, id string) error
	DoubtAsk(id string) workspace.DoubtAsk
	DoubtAI(ctx context.Context) workspace.DoubtAI
	DoubtDraftFromAnswer(ctx context.Context, answerID string) (workspace.DoubtDraft, error)
	Correction(ctx context.Context, answerID string) (workspace.Correction, error)
}

func (s *Server) registerDoubts() {
	s.mux.HandleFunc("GET /doubts", s.page(s.doubtsPage))
	s.mux.HandleFunc("POST /doubts", s.handleDoubtCreate)
	s.mux.HandleFunc("GET /doubts/{id}", s.handleDoubtItem)
	s.mux.HandleFunc("POST /doubts/{id}/edit", s.handleDoubtEdit)
	s.mux.HandleFunc("POST /doubts/{id}/ask", s.handleDoubtAsk)
	s.mux.HandleFunc("POST /doubts/{id}/resolve", s.handleDoubtState)
	s.mux.HandleFunc("POST /doubts/{id}/reopen", s.handleDoubtState)
	s.mux.HandleFunc("POST /doubts/{id}/delete", s.handleDoubtDelete)
	s.mux.HandleFunc("POST /review/doubt", s.handleReviewDoubt)
}

func (s *Server) doubtWorkspace() DoubtWorkspace {
	dw, _ := s.currentWorkspace().(DoubtWorkspace)
	return dw
}

// doubtOpenCount is how many Doubts are open, 0 without Doubts. It must not
// be called with s.mu held.
func (s *Server) doubtOpenCount(ctx context.Context) int {
	dw := s.doubtWorkspace()
	if dw == nil {
		return 0
	}
	open, _, err := dw.DoubtCounts(ctx)
	if err != nil {
		return 0
	}
	return open
}

// doubtNewHref opens the new Doubt form linked to a Note.
func doubtNewHref(notePath string) string {
	return "/doubts?new=1&note=" + url.QueryEscape(notePath)
}

// doubtsView is the "Dúvidas" screen under Notes.
type doubtsView struct {
	Notice *notice
	// Tab is "open" or "resolved".
	Tab      string
	Open     int
	Resolved int
	Items    []doubtItem
	// Form is the new Doubt form, or nil when it is closed.
	Form *doubtForm
	// Notes are the Notes a Doubt can link to.
	Notes []noteOption
	// NoSearch says the model cannot search the web: the form warns of it.
	NoSearch bool
}

type noteOption struct{ Path, Title string }

// doubtForm is the new Doubt form with what the user typed.
type doubtForm struct {
	Text string
	Note string
	AI   bool
}

// doubtItem is one Doubt of the list.
type doubtItem struct {
	ID    string
	Tab   string
	Text  string
	Date  string
	State doubt.State
	// NotePath is the linked Note, NoteTitle its title (the path when the
	// Note is gone), NoteHref where to read it ("" when it is gone).
	NotePath  string
	NoteTitle string
	NoteHref  string
	Topics    []string
	// Question is the prompt of the linked Question, with the answer and
	// the Correction the Doubt kept.
	Question   string
	Answered   string
	Correction string
	Answer     *doubtAnswerView
	// Mode is "" (reading), "edit" or "delete" (asking to confirm).
	Mode string
	// Running is true while the model answers: the item polls.
	Running bool
	// CanAsk says a model is set up; NoSearch that it cannot search.
	CanAsk   bool
	NoSearch bool
	// Err is why the last answer failed, said once.
	Err string
	// Chat is the conversation of a Doubt saved from one, shown open;
	// ChatRef and ChatCount offer to open the others.
	Chat      *chatView
	ChatRef   string
	ChatCount int
	// Notes feed the Note picker of the edit form.
	Notes []noteOption
}

type doubtAnswerView struct {
	Text     string
	Searched bool
	Sources  []doubt.Source
}

func (s *Server) doubtDate(ns int64) string {
	d := time.Unix(0, ns).Local()
	n := time.Now()
	if s.now != nil {
		n = s.now()
	}
	month := s.t(monthKeys[d.Month()-1])
	if d.Year() != n.Year() {
		return s.t("reread.date_year", "day", d.Day(), "month", month, "year", d.Year())
	}
	return s.t("reread.date", "day", d.Day(), "month", month)
}

// noteOptions lists the Library's Notes for the picker.
func (s *Server) noteOptions() []noteOption {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		return nil
	}
	var out []noteOption
	for _, n := range cur.lib.Notes("") {
		out = append(out, noteOption{Path: n.Path, Title: n.DisplayTitle()})
	}
	return out
}

func (s *Server) doubtItemFor(dw DoubtWorkspace, d doubt.Doubt, ai workspace.DoubtAI, tab, mode string) doubtItem {
	it := doubtItem{
		ID: d.ID, Tab: tab, Text: d.Text, Date: s.doubtDate(d.CreatedAtNS), State: d.State, NotePath: d.NotePath, Topics: d.Topics,
		Question: d.Snapshot.Prompt, Answered: d.Snapshot.Answer, Correction: d.Snapshot.Correction,
		Mode: mode, CanAsk: ai.Available, NoSearch: ai.Available && !ai.CanSearch,
	}
	if d.NotePath != "" {
		it.NoteTitle = d.NotePath
		s.mu.Lock()
		cur := s.current
		s.mu.Unlock()
		if cur != nil {
			if n, ok := cur.lib.Note(d.NotePath); ok {
				it.NoteTitle, it.NoteHref = n.DisplayTitle(), noteHref(d.NotePath)
			}
		}
	}
	if d.Answer != nil {
		it.Answer = &doubtAnswerView{Text: d.Answer.Text, Searched: d.Answer.Searched, Sources: d.Answer.Sources}
	}
	st := dw.DoubtAsk(d.ID)
	it.Running = st.Running
	if st.Err != nil {
		s.log.Warn("answer doubt", "doubt", d.ID, "err", st.Err)
		it.Err = s.t("doubts.answer_error", "detail", s.describeLLMError(st.Err))
	}
	if mode == "edit" {
		it.Notes = s.noteOptions()
	}
	s.doubtChat(&it, d)
	return it
}

func (s *Server) doubtsPage(q url.Values) appView {
	var form *doubtForm
	if q.Get("new") != "" {
		form = &doubtForm{Note: q.Get("note")}
	}
	return s.doubtsScreen(context.Background(), q.Get("tab"), nil, form)
}

// doubtsScreen builds the list of one tab, with the new Doubt form when
// form is set.
func (s *Server) doubtsScreen(ctx context.Context, tab string, n *notice, form *doubtForm) appView {
	if tab != "resolved" {
		tab = "open"
	}
	s.mu.Lock()
	open := s.current != nil
	s.mu.Unlock()
	if !open {
		return s.today(s.info("continuity.pick_library"))
	}
	dv := &doubtsView{Tab: tab, Notice: n, Form: form}
	v := appView{Open: true, Screen: "doubts", Doubts: dv}
	dw := s.doubtWorkspace()
	if dw == nil {
		dv.Notice = s.info("doubts.unavailable")
		return v
	}
	st := doubt.Open
	if tab == "resolved" {
		st = doubt.Resolved
	}
	ds, err := dw.Doubts(ctx, st)
	if err == nil {
		dv.Open, dv.Resolved, err = dw.DoubtCounts(ctx)
	}
	if err != nil {
		s.log.Error("read doubts", "err", err)
		dv.Notice = s.fail("doubts.read_error")
		return v
	}
	ai := dw.DoubtAI(ctx)
	dv.NoSearch = ai.Available && !ai.CanSearch
	for _, d := range ds {
		dv.Items = append(dv.Items, s.doubtItemFor(dw, d, ai, tab, ""))
	}
	if form != nil {
		dv.Notes = s.noteOptions()
	}
	return v
}

func (s *Server) doubtNotice(err error) *notice {
	switch {
	case errors.Is(err, workspace.ErrEmptyDoubt):
		return s.fail("doubts.empty_text")
	case errors.Is(err, workspace.ErrUnknownNote):
		return s.fail("doubts.unknown_note")
	case errors.Is(err, workspace.ErrUnknownDoubt):
		return s.fail("doubts.gone")
	case errors.Is(err, workspace.ErrAlreadyAnswering):
		return s.fail("doubts.already")
	}
	s.log.Error("doubts", "err", err)
	return s.fail("doubts.write_error")
}

// askNotice starts the answer of a saved Doubt when the user asked for it,
// and says what happened.
func (s *Server) askAfterSave(ctx context.Context, dw DoubtWorkspace, id string, ask bool) *notice {
	if !ask {
		return s.info("doubts.saved")
	}
	if err := dw.AskDoubt(ctx, id); err != nil {
		s.log.Warn("ask doubt", "doubt", id, "err", err)
		return s.fail("doubts.saved_no_ai", "detail", s.describeLLMError(err))
	}
	return s.info("doubts.saved_asking")
}

func (s *Server) handleDoubtCreate(w http.ResponseWriter, r *http.Request) {
	dw := s.doubtWorkspace()
	if dw == nil {
		s.show(w, r, s.doubtsScreen(r.Context(), "", nil, nil))
		return
	}
	form := &doubtForm{Text: r.PostFormValue("text"), Note: strings.TrimSpace(r.PostFormValue("note")), AI: r.PostFormValue("ai") != ""}
	id, err := dw.CreateDoubt(r.Context(), workspace.DoubtDraft{Text: form.Text, NotePath: form.Note})
	if err != nil {
		s.show(w, r, s.doubtsScreen(r.Context(), "", s.doubtNotice(err), form))
		return
	}
	s.show(w, r, s.doubtsScreen(r.Context(), "", s.askAfterSave(r.Context(), dw, id, form.AI), nil))
}

// itemFragment renders one Doubt in place.
func (s *Server) itemFragment(w http.ResponseWriter, r *http.Request, mode string) {
	dw := s.doubtWorkspace()
	if dw == nil {
		s.show(w, r, s.doubtsScreen(r.Context(), "", nil, nil))
		return
	}
	tab := r.FormValue("tab")
	d, err := dw.Doubt(r.Context(), r.PathValue("id"))
	if err != nil {
		// The Doubt is gone (deleted on another device): show the list.
		s.show(w, r, s.doubtsScreen(r.Context(), tab, s.doubtNotice(err), nil))
		return
	}
	s.render(w, http.StatusOK, "doubtItem", s.doubtItemFor(dw, d, dw.DoubtAI(r.Context()), tab, mode))
}

func (s *Server) handleDoubtItem(w http.ResponseWriter, r *http.Request) {
	mode := r.FormValue("mode")
	if mode != "edit" && mode != "delete" {
		mode = ""
	}
	s.itemFragment(w, r, mode)
}

func (s *Server) handleDoubtEdit(w http.ResponseWriter, r *http.Request) {
	dw := s.doubtWorkspace()
	if dw == nil {
		s.show(w, r, s.doubtsScreen(r.Context(), "", nil, nil))
		return
	}
	if err := dw.EditDoubt(r.Context(), r.PathValue("id"), r.PostFormValue("text"), strings.TrimSpace(r.PostFormValue("note"))); err != nil {
		if errors.Is(err, workspace.ErrUnknownDoubt) {
			s.show(w, r, s.doubtsScreen(r.Context(), r.PostFormValue("tab"), s.doubtNotice(err), nil))
			return
		}
		// Keep the form open with the notice above the list.
		s.show(w, r, s.doubtsScreen(r.Context(), r.PostFormValue("tab"), s.doubtNotice(err), nil))
		return
	}
	s.itemFragment(w, r, "")
}

func (s *Server) handleDoubtAsk(w http.ResponseWriter, r *http.Request) {
	dw := s.doubtWorkspace()
	if dw == nil {
		s.show(w, r, s.doubtsScreen(r.Context(), "", nil, nil))
		return
	}
	if err := dw.AskDoubt(r.Context(), r.PathValue("id")); err != nil && !errors.Is(err, workspace.ErrAlreadyAnswering) {
		if errors.Is(err, workspace.ErrUnknownDoubt) {
			s.show(w, r, s.doubtsScreen(r.Context(), r.PostFormValue("tab"), s.doubtNotice(err), nil))
			return
		}
		s.log.Warn("ask doubt", "err", err)
		s.show(w, r, s.doubtsScreen(r.Context(), r.PostFormValue("tab"), s.fail("doubts.answer_error", "detail", s.describeLLMError(err)), nil))
		return
	}
	s.itemFragment(w, r, "")
}

func (s *Server) handleDoubtState(w http.ResponseWriter, r *http.Request) {
	dw := s.doubtWorkspace()
	if dw == nil {
		s.show(w, r, s.doubtsScreen(r.Context(), "", nil, nil))
		return
	}
	var err error
	if strings.HasSuffix(r.URL.Path, "/resolve") {
		err = dw.ResolveDoubt(r.Context(), r.PathValue("id"))
	} else {
		err = dw.ReopenDoubt(r.Context(), r.PathValue("id"))
	}
	var n *notice
	if err != nil {
		n = s.doubtNotice(err)
	}
	s.show(w, r, s.doubtsScreen(r.Context(), r.PostFormValue("tab"), n, nil))
}

func (s *Server) handleDoubtDelete(w http.ResponseWriter, r *http.Request) {
	dw := s.doubtWorkspace()
	if dw == nil {
		s.show(w, r, s.doubtsScreen(r.Context(), "", nil, nil))
		return
	}
	var n *notice
	if err := dw.DeleteDoubt(r.Context(), r.PathValue("id")); err != nil {
		n = s.doubtNotice(err)
	}
	s.show(w, r, s.doubtsScreen(r.Context(), r.PostFormValue("tab"), n, nil))
}

// handleReviewDoubt saves a Doubt from a Correction ("Salvar como dúvida"),
// linked to its Question and Note, and shows the same Correction again.
func (s *Server) handleReviewDoubt(w http.ResponseWriter, r *http.Request) {
	rw, dw := s.reviewWorkspace(), s.doubtWorkspace()
	if rw == nil || dw == nil {
		s.reviewUnavailable(w, r)
		return
	}
	answerID := r.PostFormValue("answer")
	c, err := dw.Correction(r.Context(), answerID)
	if err != nil {
		if !errors.Is(err, workspace.ErrUnknownBlock) {
			s.log.Error("doubt from correction", "answer", answerID, "err", err)
		}
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.answer_missing")))
		return
	}
	v := s.correctionScreen(c)
	draft, err := dw.DoubtDraftFromAnswer(r.Context(), answerID)
	if err == nil {
		draft.Text = r.PostFormValue("text")
		var id string
		if id, err = dw.CreateDoubt(r.Context(), draft); err == nil {
			v.Notice = s.askAfterSave(r.Context(), dw, id, r.PostFormValue("ai") != "")
			v.Correction.DoubtSaved = true
		}
	}
	if err != nil {
		v.Notice = s.doubtNotice(err)
	}
	s.showReview(w, r, v)
}

// doubtChat gives a Doubt its conversation: open when the Doubt was saved
// from one, a button to start one otherwise.
func (s *Server) doubtChat(it *doubtItem, d doubt.Doubt) {
	cw := s.chatWorkspace()
	if cw == nil || it.Mode != "" {
		return
	}
	ref := chat.DoubtRef(d.ID)
	if d.Thread != "" {
		if v, err := s.chatViewFor(context.Background(), cw, ref); err == nil {
			it.Chat = &v
		}
		return
	}
	it.ChatCount, _ = cw.ChatMessageCount(context.Background(), ref)
	if it.CanAsk || it.ChatCount > 0 {
		it.ChatRef = ref
	}
}
