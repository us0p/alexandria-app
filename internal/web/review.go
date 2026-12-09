package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// ReviewWorkspace is the Daily Review side of an open Library.
// *workspace.Workspace satisfies it; a Workspace that does not (the
// in-memory one) has no Daily Review.
type ReviewWorkspace interface {
	ReviewToday(ctx context.Context) (workspace.ReviewToday, error)
	OpenBlock(ctx context.Context) (workspace.ReviewBlock, bool, error)
	StartBlock(ctx context.Context) (workspace.ReviewBlock, error)
	Block(ctx context.Context, id string) (workspace.ReviewBlock, error)
	Answer(ctx context.Context, blockID string, pos int, text string) (workspace.Correction, error)
	Skip(ctx context.Context, blockID string, pos int) (workspace.Correction, error)
	Dispute(ctx context.Context, answerID, reason string, rewrite bool) (workspace.Correction, error)
	Correction(ctx context.Context, answerID string) (workspace.Correction, error)
	ReportQuestion(ctx context.Context, blockID string, pos int, reason questions.ReportReason, comment string) (workspace.ReviewBlock, error)
	RateQuestions(ctx context.Context, blockID string, ratings []questions.Feedback) (int, error)
}

// NoteErrorReporter turns "A nota está errada" on a Correction into a
// proposed Note Edit for the answer's Claim. *workspace.Workspace satisfies
// it; without it the Correction screen does not offer the action.
type NoteErrorReporter interface {
	ReportNoteError(ctx context.Context, answerID, comment string) (workspace.Correction, noteedit.Edit, error)
}

func (s *Server) registerReview() {
	s.mux.HandleFunc("GET /review", s.handleReview)
	s.mux.HandleFunc("POST /review/start", s.handleStartBlock)
	s.mux.HandleFunc("POST /review/answer", s.handleAnswer)
	s.mux.HandleFunc("POST /review/skip", s.handleSkip)
	s.mux.HandleFunc("POST /review/report", s.handleReport)
	s.mux.HandleFunc("POST /review/dispute", s.handleDispute)
	s.mux.HandleFunc("GET /rewrites/status", s.handleRewriteStatus)
	s.mux.HandleFunc("POST /review/note-error", s.handleNoteError)
	s.registerSidePanel()
	s.mux.HandleFunc("GET /review/blocks/{id}", s.handleBlockResume)
	s.mux.HandleFunc("GET /review/blocks/{id}/summary", s.handleSessionSummary)
	s.mux.HandleFunc("GET /review/blocks/{id}/done", s.handleBlockDone)
	s.mux.HandleFunc("GET /review/blocks/{id}/feedback", s.handleFeedbackForm)
	s.mux.HandleFunc("POST /review/blocks/{id}/feedback", s.handleFeedback)
}

func (s *Server) reviewWorkspace() ReviewWorkspace {
	rw, _ := s.currentWorkspace().(ReviewWorkspace)
	return rw
}

func (s *Server) noteErrorReporter() NoteErrorReporter {
	r, _ := s.currentWorkspace().(NoteErrorReporter)
	return r
}

// dashboardReview is the Daily Review on the "Hoje" dashboard.
type dashboardReview struct {
	workspace.ReviewToday
	Problem string
	// Focus is the Focus and Focus Session part of the card; nil when the
	// Library has no Focus.
	Focus *focusCard
}

func (s *Server) dashboardReview(ctx context.Context) *dashboardReview {
	rw := s.reviewWorkspace()
	if rw == nil {
		return nil
	}
	t, err := rw.ReviewToday(ctx)
	if err != nil {
		s.log.Error("read daily review", "err", err)
		return &dashboardReview{Problem: s.t("review.read_error")}
	}
	return &dashboardReview{ReviewToday: t}
}

// reviewView is one screen of the Daily Review, in full-screen focus mode.
type reviewView struct {
	// Screen is "question", "correction", "done", "feedback" or "summary".
	Screen string
	Notice *notice
	// Block progress: Position is 1-based.
	BlockID  string
	Position int
	Total    int
	Question *questionView
	// Draft is the answer typed before a failed Correction.
	Draft      string
	Correction *correctionView
	XP         int
	// NoneAnswered is true on the done screen of a block whose every
	// Question was reported or skipped: it earned nothing and does not
	// count.
	NoneAnswered bool
	Feedback     []feedbackItem
	Today        *workspace.ReviewToday
	// Session is true on every screen of a Focus Session, which the
	// Daily Review's screens are reused for.
	Session bool
}

type questionView struct {
	Pos     int
	Prompt  string
	Kind    review.ItemKind
	Recheck bool
	Tier    questions.Tier
	// Link is true for a Question about how two Notes relate (M8).
	Link bool
	// Origin says where the Question comes from, in plain text: it never
	// links to the Note, so it orients without giving the answer away.
	Origin string
	// Reasons are the quick reasons of "Pergunta ruim…".
	Reasons []reportReason
	// Rewrite is set the first time a rewritten Question is asked: the
	// "Reescrita" chip opens the previous version and why it was rewritten.
	Rewrite *rewriteView
}

// rewriteView is what the "Reescrita" chip shows.
type rewriteView struct {
	Previous string
	Reasons  []rewriteReasonView
}

// rewriteReasonView is one reason that triggered a rewrite, with where it
// came from ("Pergunta ruim em 08/12") and the text the user gave.
type rewriteReasonView struct {
	Source string
	Text   string
}

// reportReason is one quick reason of a Question Report.
type reportReason struct {
	Value string
	Label string
}

type correctionView struct {
	AnswerID    string
	Prompt      string
	Answer      string
	Verdict     review.Verdict
	Explanation string
	Expected    string
	Quote       string
	NotePath    string
	SourceHref  string
	Lines       string
	Disputed    bool
	// Skipped is true for a skip ("Pular"): the screen says "Pulada" and
	// shows only the expected answer and the passage.
	Skipped    bool
	CanDispute bool
	// DisputeError and DisputeReason re-open the Dispute form after a
	// submission without a reason.
	DisputeError  string
	DisputeReason string
	Voided        bool
	// CanReport offers "Pergunta ruim" after answering; it is false once the
	// Question is reported or replaced. BlockID and Position say where the
	// Question sits in its block.
	CanReport bool
	BlockID   string
	Position  int
	// Reasons are the quick reasons of "Pergunta ruim".
	Reasons []reportReason
	// CanReportNote offers "A nota está errada"; NoteReported says a
	// correction of the Note was just proposed.
	CanReportNote bool
	NoteReported  bool
	// CanDoubt offers "Salvar como dúvida"; DoubtSaved says one was just
	// saved from this Correction.
	CanDoubt   bool
	DoubtSaved bool
	// EditHref opens the Note's file in the side panel ("Editar nota"); it
	// is empty when the Question has no single Note or no editor is open.
	EditHref string
	// ChatHref opens the side panel on the conversation about this
	// Question ("Conversar"); ChatCount is how many messages it has.
	ChatHref  string
	ChatCount int
	// Link names both Notes of a Question about a Link (M8), or is nil.
	Link *linkNotes
	// NextHref continues the session: the next Question or, after the
	// last one, the block's end.
	NextHref  string
	BlockDone bool
}

// feedbackItem is the card of one Question on the rating page: the
// Question, the answer, the Correction and the Note passage, so the three
// scores are given with the evidence in view.
type feedbackItem struct {
	Pos        int
	QuestionID string
	Prompt     string
	// Reported is true for a Question reported during the block: it is
	// listed as bad and not rated.
	Reported    bool
	Answered    bool
	Answer      string
	Verdict     review.Verdict
	Explanation string
	Expected    string
	Quote       string
	// Source reads "Note title › section" (the title alone without a
	// section); SourceHref opens the passage.
	Source     string
	SourceHref string
	// Link names both Notes of a Question about a Link, which has no quote.
	Link *linkNotes
}

// verdictLabel and verdictIcon say each answer state in words and with an
// icon, so color is never the only signal.
func verdictLabel(lang i18n.Lang, v review.Verdict) string {
	switch v {
	case review.Correct:
		return i18n.T(lang, "verdict.correct")
	case review.Partial:
		return i18n.T(lang, "verdict.partial")
	default:
		return i18n.T(lang, "verdict.wrong")
	}
}

func verdictIcon(v review.Verdict) string {
	switch v {
	case review.Correct:
		return "✓"
	case review.Partial:
		return "◐"
	default:
		return "✕"
	}
}

var tierKeys = map[questions.Tier]string{
	questions.TierDefinition:  "tier.definition",
	questions.TierMechanism:   "tier.mechanism",
	questions.TierApplication: "tier.application",
}

func tierLabel(lang i18n.Lang, t questions.Tier) string {
	if key, ok := tierKeys[t]; ok {
		return i18n.T(lang, key)
	}
	return ""
}

// sourceHref opens a Note in the reader with the lines a Claim rests on.
func sourceHref(path string, start, end int) string {
	q := url.Values{"path": {path}}
	if start > 0 {
		q.Set("lines", fmt.Sprintf("%d-%d", start, max(end, start)))
	}
	return "/notes?" + q.Encode()
}

func (s *Server) showReview(w http.ResponseWriter, r *http.Request, v *reviewView) {
	if c := v.Correction; c != nil {
		c.CanReportNote = !c.NoteReported && c.Link == nil && s.noteErrorReporter() != nil
		c.CanDoubt = !c.DoubtSaved && s.doubtWorkspace() != nil
		path := ""
		if c.Link == nil && c.NotePath != "" && s.noteFileEditor() != nil {
			path = c.NotePath
		}
		ref := ""
		if cw := s.chatWorkspace(); cw != nil && c.AnswerID != "" && !c.Skipped {
			ref = chat.AnswerRef(c.AnswerID)
			c.ChatHref = chatPanelHref(ref, path, true)
			c.ChatCount, _ = cw.ChatMessageCount(r.Context(), ref)
		}
		if path != "" {
			c.EditHref = chatPanelHref(ref, path, false)
		}
	}
	s.show(w, r, appView{Open: true, Screen: "review", Focus: true, Review: v})
}

// reviewUnavailable explains why the Daily Review cannot run, on the
// opening screen.
func (s *Server) reviewUnavailable(w http.ResponseWriter, r *http.Request) {
	s.show(w, r, s.today(s.info("review.open_library")))
}

func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	rw := s.reviewWorkspace()
	if rw == nil {
		s.reviewUnavailable(w, r)
		return
	}
	b, ok, err := rw.OpenBlock(r.Context())
	if err != nil {
		s.log.Error("read open block", "err", err)
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.read_error")))
		return
	}
	if !ok {
		s.showReview(w, r, s.summary(r.Context(), rw, nil))
		return
	}
	s.showReview(w, r, s.questionScreen(b, b.Next(), "", nil))
}

// summary is the session screen between blocks.
func (s *Server) summary(ctx context.Context, rw ReviewWorkspace, n *notice) *reviewView {
	v := &reviewView{Screen: "summary", Notice: n}
	t, err := rw.ReviewToday(ctx)
	if err != nil {
		s.log.Error("read daily review", "err", err)
		if v.Notice == nil {
			v.Notice = s.fail("review.read_error")
		}
		return v
	}
	v.Today = &t
	return v
}

// blockSummary is the screen after a block that has no Question left to ask:
// the session summary of a Focus Session, the Daily Review summary otherwise.
func (s *Server) blockSummary(ctx context.Context, rw ReviewWorkspace, b workspace.ReviewBlock, n *notice) *reviewView {
	if b.Kind == review.BlockFocus {
		return s.sessionSummary(ctx, rw, b, n)
	}
	return s.summary(ctx, rw, n)
}

func (s *Server) questionScreen(b workspace.ReviewBlock, pos int, draft string, n *notice) *reviewView {
	it, q := b.Items[pos], b.Questions[pos]
	var rewrite *rewriteView
	if pos < len(b.Rewrites) && b.Rewrites[pos] != nil {
		rewrite = s.rewriteViewOf(b.Rewrites[pos])
	}
	return &reviewView{
		Screen: "question", Notice: n, BlockID: b.ID, Session: b.Kind == review.BlockFocus, Position: pos + 1, Total: len(b.Items), Draft: draft,
		Question: &questionView{
			Pos: pos, Prompt: q.Prompt, Kind: it.Kind, Recheck: it.Recheck, Tier: q.Tier, Link: pos < len(b.Links) && b.Links[pos] != nil,
			Origin: s.originOf(b, pos), Reasons: s.reportReasons(), Rewrite: rewrite,
		},
	}
}

// rewriteViewOf builds the content of the "Reescrita" chip.
func (s *Server) rewriteViewOf(o *projection.RewriteOrigin) *rewriteView {
	v := &rewriteView{Previous: o.Previous.Prompt}
	labels := map[string]string{}
	for _, r := range s.reportReasons() {
		labels[r.Value] = r.Label
	}
	for _, r := range o.Reasons {
		src, text := s.t("review.rewrite_from_report"), strings.TrimSpace(r.Comment)
		if r.Disputed {
			src = s.t("review.rewrite_from_dispute")
		} else if l := labels[string(r.Reason)]; l != "" {
			if text != "" {
				l += ": " + text
			}
			text = l
		}
		v.Reasons = append(v.Reasons, rewriteReasonView{
			Source: s.t("review.rewrite_source", "source", src, "date", r.At.Local().Format(s.t("review.rewrite_date_layout"))),
			Text:   text,
		})
	}
	return v
}

// reportReasons are the quick reasons offered by "Pergunta ruim…", each
// one a Question Report reason.
func (s *Server) reportReasons() []reportReason {
	return []reportReason{
		{string(questions.ReasonAmbiguous), s.t("review.report_ambiguous")},
		{string(questions.ReasonGivesAnswerAway), s.t("review.report_gives_away")},
		{string(questions.ReasonIrrelevant), s.t("review.report_irrelevant")},
		{string(questions.ReasonMissingContext), s.t("review.report_missing_context")},
		{string(questions.ReasonWrongAnswer), s.t("review.report_wrong_answer")},
	}
}

// originOf says where the Question at pos comes from: "Note › section ·
// Topic" for a Claim (the Note alone when it has no section heading), both
// Note titles for a Link. It is plain text on purpose.
func (s *Server) originOf(b workspace.ReviewBlock, pos int) string {
	var where, topic string
	if pos < len(b.Links) && b.Links[pos] != nil {
		l := b.Links[pos]
		where = s.t("review.origin_link", "source", l.SourceTitle, "target", l.TargetTitle)
		if len(l.Topics) > 0 {
			topic = l.Topics[0]
		}
	} else {
		if pos >= len(b.Origins) || pos >= len(b.Claims) {
			return ""
		}
		o := b.Origins[pos]
		if o.Title == "" {
			return ""
		}
		where, topic = o.Title, o.Topic
		if sec := strings.TrimSpace(b.Claims[pos].Section); sec != "" {
			where += " › " + sec
		}
	}
	out := s.t("review.origin", "where", where)
	if topic != "" {
		out += " · " + topic
	}
	return out
}

func (s *Server) handleStartBlock(w http.ResponseWriter, r *http.Request) {
	rw := s.reviewWorkspace()
	if rw == nil {
		s.reviewUnavailable(w, r)
		return
	}
	b, err := rw.StartBlock(r.Context())
	switch {
	case errors.Is(err, workspace.ErrNothingDue):
		s.showReview(w, r, s.summary(r.Context(), rw, nil))
		return
	case err != nil:
		s.log.Error("start block", "err", err)
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.prepare_error", "reason", s.describeLLMError(err))))
		return
	}
	w.Header().Set("HX-Push-Url", "/review")
	s.showReview(w, r, s.questionScreen(b, max(b.Next(), 0), "", nil))
}

func (s *Server) handleAnswer(w http.ResponseWriter, r *http.Request) {
	rw := s.reviewWorkspace()
	if rw == nil {
		s.reviewUnavailable(w, r)
		return
	}
	blockID, text := r.PostFormValue("block"), strings.TrimSpace(r.PostFormValue("answer"))
	pos, err := strconv.Atoi(r.PostFormValue("position"))
	if err != nil {
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.bad_question")))
		return
	}
	c, err := rw.Answer(r.Context(), blockID, pos, text)
	if err != nil {
		if errors.Is(err, workspace.ErrUnknownBlock) {
			s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.not_in_block")))
			return
		}
		s.log.Error("correct answer", "block", blockID, "position", pos, "err", err)
		b, berr := rw.Block(r.Context(), blockID)
		if berr != nil {
			s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.correct_error", "reason", s.describeLLMError(err))))
			return
		}
		s.showReview(w, r, s.questionScreen(b, pos, text, s.fail("review.correct_error_kept", "reason", s.describeLLMError(err))))
		return
	}
	s.showReview(w, r, s.correctionScreen(c))
}

// handleSkip records a skip ("Pular") and shows the Correction at once: the
// expected answer and the passage, with no model call.
func (s *Server) handleSkip(w http.ResponseWriter, r *http.Request) {
	rw := s.reviewWorkspace()
	if rw == nil {
		s.reviewUnavailable(w, r)
		return
	}
	blockID := r.PostFormValue("block")
	pos, err := strconv.Atoi(r.PostFormValue("position"))
	if err != nil {
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.bad_question")))
		return
	}
	c, err := rw.Skip(r.Context(), blockID, pos)
	switch {
	case err == nil:
		s.showReview(w, r, s.correctionScreen(c))
	case errors.Is(err, workspace.ErrUnknownBlock):
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.not_in_block")))
	default:
		s.log.Error("skip question", "block", blockID, "position", pos, "err", err)
		if b, berr := rw.Block(r.Context(), blockID); berr == nil && b.Next() >= 0 {
			s.showReview(w, r, s.questionScreen(b, b.Next(), "", s.fail("review.skip_error")))
			return
		}
		if b, berr := rw.Block(r.Context(), blockID); berr == nil {
			s.showReview(w, r, s.blockSummary(r.Context(), rw, b, s.fail("review.skip_error")))
			return
		}
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.skip_error")))
	}
}

func (s *Server) correctionScreen(c workspace.Correction) *reviewView {
	b := c.Block
	done := b.Completed || b.Next() < 0
	cv := &correctionView{
		AnswerID: c.Answer.ID, Prompt: c.Question.Prompt, Answer: c.Answer.Answer,
		Verdict: c.Answer.Effective(), Explanation: c.Answer.Explanation, Expected: c.Question.Answer,
		Quote: c.Claim.Quote, NotePath: c.Claim.NotePath, SourceHref: sourceHref(c.Claim.NotePath, c.Claim.StartLine, c.Claim.EndLine),
		Disputed: c.Answer.Disputed, Voided: c.Answer.Voided, Skipped: c.Answer.Skipped,
		CanDispute: !c.Answer.Disputed && !c.Answer.Skipped && c.Answer.Verdict != review.Correct,
		NextHref:   "/review", BlockDone: done,
		CanReport: !c.Answer.Skipped && !c.Question.Excluded(), BlockID: b.ID, Position: c.Answer.Position, Reasons: s.reportReasons(),
		Link: s.linkNotesOf(c.Link),
	}
	if c.Claim.StartLine > 0 {
		cv.Lines = strconv.Itoa(c.Claim.StartLine)
		if c.Claim.EndLine > c.Claim.StartLine {
			cv.Lines += "–" + strconv.Itoa(c.Claim.EndLine)
		}
	}
	session := b.Kind == review.BlockFocus
	if session {
		cv.NextHref = sessionHref(b.ID)
	}
	if done {
		cv.NextHref = "/review/blocks/" + url.PathEscape(b.ID) + "/done"
	}
	return &reviewView{Screen: "correction", Session: session, BlockID: b.ID, Position: c.Answer.Position + 1, Total: len(b.Items), Correction: cv}
}

func (s *Server) handleDispute(w http.ResponseWriter, r *http.Request) {
	rw := s.reviewWorkspace()
	if rw == nil {
		s.reviewUnavailable(w, r)
		return
	}
	since := s.rewriteCursor(r.Context())
	c, err := rw.Dispute(r.Context(), r.PostFormValue("answer"), r.PostFormValue("reason"), r.PostFormValue("rewrite") != "")
	if errors.Is(err, workspace.ErrDisputeReason) {
		v := s.correctionScreen(c)
		v.Correction.DisputeError = s.t("review.dispute_reason_required")
		v.Correction.DisputeReason = r.PostFormValue("reason")
		s.showReview(w, r, v)
		return
	}
	if err != nil {
		s.log.Error("dispute", "err", err)
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.dispute_error")))
		return
	}
	s.announceRewrite(w, r, since)
	v := s.correctionScreen(c)
	v.Notice = s.info("review.disputed_notice")
	s.showReview(w, r, v)
}

// handleNoteError proposes a correction of the Note behind an answer ("A
// nota está errada"), for the next Change Review, and shows the same
// Correction again.
func (s *Server) handleNoteError(w http.ResponseWriter, r *http.Request) {
	rw, rep := s.reviewWorkspace(), s.noteErrorReporter()
	if rw == nil || rep == nil {
		s.reviewUnavailable(w, r)
		return
	}
	answerID := r.PostFormValue("answer")
	c, _, err := rep.ReportNoteError(r.Context(), answerID, r.PostFormValue("comment"))
	if err != nil && c.Answer.ID == "" {
		if !errors.Is(err, workspace.ErrUnknownBlock) {
			s.log.Error("report note error", "answer", answerID, "err", err)
		}
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.answer_missing")))
		return
	}
	v := s.correctionScreen(c)
	v.Notice = s.flagNotice(err)
	if err == nil {
		v.Correction.NoteReported = true
	} else if v.Notice.Level == "error" {
		s.log.Warn("propose correction from the daily review", "answer", answerID, "err", err)
	}
	s.showReview(w, r, v)
}

func (s *Server) blockFor(w http.ResponseWriter, r *http.Request) (ReviewWorkspace, workspace.ReviewBlock, bool) {
	rw := s.reviewWorkspace()
	if rw == nil {
		s.reviewUnavailable(w, r)
		return nil, workspace.ReviewBlock{}, false
	}
	b, err := rw.Block(r.Context(), r.PathValue("id"))
	if err != nil {
		if !errors.Is(err, workspace.ErrUnknownBlock) {
			s.log.Error("read block", "err", err)
		}
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.block_missing")))
		return nil, b, false
	}
	return rw, b, true
}

func (s *Server) handleBlockDone(w http.ResponseWriter, r *http.Request) {
	rw, b, ok := s.blockFor(w, r)
	if !ok {
		return
	}
	if !b.Completed {
		if b.Kind == review.BlockFocus {
			s.handleBlockResume(w, r)
			return
		}
		s.handleReview(w, r)
		return
	}
	s.showReview(w, r, s.doneScreen(r.Context(), rw, b, nil))
}

// doneScreen closes a block. A block with no answered Question (all of them
// were reported) earned nothing and says so instead of "+0 XP".
func (s *Server) doneScreen(ctx context.Context, rw ReviewWorkspace, b workspace.ReviewBlock, n *notice) *reviewView {
	v := s.summary(ctx, rw, n)
	v.Screen, v.BlockID, v.XP, v.Total = "done", b.ID, b.XP, len(b.Items)
	v.Session = b.Kind == review.BlockFocus
	v.NoneAnswered = b.Real() == 0
	return v
}

// handleReport records a Question Report ("Pergunta ruim…") and moves on to
// the next Question, or to the end of the block.
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	rw := s.reviewWorkspace()
	if rw == nil {
		s.reviewUnavailable(w, r)
		return
	}
	blockID := r.PostFormValue("block")
	pos, err := strconv.Atoi(r.PostFormValue("position"))
	if err != nil {
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.bad_question")))
		return
	}
	reason := questions.ReportReason(r.PostFormValue("reason"))
	since := s.rewriteCursor(r.Context())
	b, err := rw.ReportQuestion(r.Context(), blockID, pos, reason, strings.TrimSpace(r.PostFormValue("comment")))
	if err == nil {
		s.announceRewrite(w, r, since)
	}
	if answerID := r.PostFormValue("answer"); answerID != "" {
		// Reported from the Correction: the answer stands, and the same
		// Correction is shown again.
		s.reportedAfterAnswer(w, r, rw, answerID, err)
		return
	}
	var n *notice
	switch {
	case err == nil, errors.Is(err, workspace.ErrReported):
		n = s.info("review.reported")
	case errors.Is(err, workspace.ErrUnknownBlock):
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.not_in_block")))
		return
	case errors.Is(err, workspace.ErrInvalidReport):
		n = s.fail("review.report_invalid")
	default:
		s.log.Error("report question", "block", blockID, "position", pos, "err", err)
		n = s.fail("review.report_error")
	}
	if b.ID == "" {
		// The block did not come back with the error.
		var berr error
		if b, berr = rw.Block(r.Context(), blockID); berr != nil {
			s.showReview(w, r, s.summary(r.Context(), rw, n))
			return
		}
	}
	if b.Completed {
		w.Header().Set("HX-Push-Url", "/review/blocks/"+url.PathEscape(b.ID)+"/done")
		s.showReview(w, r, s.doneScreen(r.Context(), rw, b, nil))
		return
	}
	next := b.Next()
	if errors.Is(err, workspace.ErrInvalidReport) && pos >= 0 && pos < len(b.Items) && b.Answers[pos] == nil && !b.IsSkipped(pos) {
		next = pos // stay on the Question being reported
	}
	if next < 0 {
		s.showReview(w, r, s.blockSummary(r.Context(), rw, b, n))
		return
	}
	s.showReview(w, r, s.questionScreen(b, next, "", n))
}

// reportedAfterAnswer shows the Correction again after a Question Report
// made from it.
func (s *Server) reportedAfterAnswer(w http.ResponseWriter, r *http.Request, rw ReviewWorkspace, answerID string, err error) {
	c, cerr := rw.Correction(r.Context(), answerID)
	if cerr != nil {
		s.showReview(w, r, s.summary(r.Context(), rw, s.fail("review.answer_missing")))
		return
	}
	v := s.correctionScreen(c)
	switch {
	case err == nil:
		v.Notice = s.info("review.reported_after")
	case errors.Is(err, workspace.ErrInvalidReport):
		v.Notice = s.fail("review.report_invalid")
	default:
		s.log.Error("report answered question", "answer", answerID, "err", err)
		v.Notice = s.fail("review.report_error")
	}
	s.showReview(w, r, v)
}

func (s *Server) handleFeedbackForm(w http.ResponseWriter, r *http.Request) {
	_, b, ok := s.blockFor(w, r)
	if !ok {
		return
	}
	v := &reviewView{Screen: "feedback", BlockID: b.ID, Total: len(b.Items), Session: b.Kind == review.BlockFocus}
	for i, q := range b.Questions {
		item := feedbackItem{Pos: i + 1, QuestionID: q.ID, Prompt: q.Prompt, Expected: q.Answer, Reported: b.IsSkipped(i)}
		if a := b.Answers[i]; a != nil {
			item.Answered, item.Answer, item.Verdict, item.Explanation = true, a.Answer, a.Effective(), a.Explanation
		}
		if i < len(b.Links) && b.Links[i] != nil {
			item.Link = s.linkNotesOf(b.Links[i])
		} else if c := b.Claims[i]; c.NotePath != "" {
			item.Quote = c.Quote
			item.Source = b.NoteTitles[i]
			if c.Section != "" {
				item.Source += " › " + c.Section
			}
			item.SourceHref = sourceHref(c.NotePath, c.StartLine, c.EndLine)
		}
		v.Feedback = append(v.Feedback, item)
	}
	s.showReview(w, r, v)
}

func (s *Server) handleFeedback(w http.ResponseWriter, r *http.Request) {
	rw, b, ok := s.blockFor(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.showReview(w, r, s.blockSummary(r.Context(), rw, b, s.fail("error.invalid_form")))
		return
	}
	var ratings []questions.Feedback
	for _, q := range b.Questions {
		score := func(name string) int {
			n, _ := strconv.Atoi(r.PostFormValue(name + "-" + q.ID))
			return n
		}
		ratings = append(ratings, questions.Feedback{QuestionID: q.ID, Correctness: score("correctness"), Clarity: score("clarity"), Relevance: score("relevance")})
	}
	n, err := rw.RateQuestions(r.Context(), b.ID, ratings)
	if err != nil {
		s.log.Error("rate questions", "err", err)
		s.showReview(w, r, s.blockSummary(r.Context(), rw, b, s.fail("review.rate_error")))
		return
	}
	msg := s.info("review.rated_none")
	if n > 0 {
		msg = s.info("review.rated", "count", n)
	}
	if b.Kind == review.BlockFocus {
		w.Header().Set("HX-Push-Url", "/review/blocks/"+url.PathEscape(b.ID)+"/summary")
		s.showReview(w, r, s.sessionSummary(r.Context(), rw, b, msg))
		return
	}
	w.Header().Set("HX-Push-Url", "/review")
	s.showReview(w, r, s.summary(r.Context(), rw, msg))
}

// excerptView is the passage of a Note a Claim rests on.
type excerptView struct {
	Lines string
	Text  string
}

// excerpt returns lines "a-b" (from 1, counted in the Note body, as Claims
// count them) of n, or nil when the range is missing or not in the Note.
func excerpt(n library.Note, lines string) *excerptView {
	from, to, ok := strings.Cut(lines, "-")
	if !ok {
		to = from
	}
	start, err1 := strconv.Atoi(from)
	end, err2 := strconv.Atoi(to)
	body := strings.Split(n.Body, "\n")
	if err1 != nil || err2 != nil || start < 1 || end < start || end > len(body) {
		return nil
	}
	label := strconv.Itoa(start)
	if end > start {
		label += "–" + strconv.Itoa(end)
	}
	return &excerptView{Lines: label, Text: strings.Join(body[start-1:end], "\n")}
}
