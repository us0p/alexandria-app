package workspace_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// chatEnv is a Library with one answered Question, whose conversations the
// fake model answers.
type chatEnv struct {
	*reviewEnv
	fake *llmtest.Fake
	c    workspace.Correction
	ref  string
}

func newChatEnv(t *testing.T, search bool, replies ...llmtest.Reply) *chatEnv {
	t.Helper()
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	f := &llmtest.Fake{Search: search, Replies: replies}
	e.llm.chat = f
	c := e.answerAll(e.start(), func(int) string { return "errado" })[0]
	return &chatEnv{reviewEnv: e, fake: f, c: c, ref: chat.AnswerRef(c.Answer.ID)}
}

func (e *chatEnv) thread() []chat.Message {
	e.t.Helper()
	s, err := e.w.ChatSubject(e.t.Context(), e.ref)
	if err != nil {
		e.t.Fatal(err)
	}
	ms, err := e.w.ChatThread(e.t.Context(), s.Thread)
	if err != nil {
		e.t.Fatal(err)
	}
	return ms
}

func (e *chatEnv) settle(thread string) workspace.ChatRun {
	e.t.Helper()
	var run workspace.ChatRun
	waitFor(e.t, "the answer to settle", func() bool {
		run = e.w.ChatRun(thread)
		return !run.Running
	})
	return run
}

func (e *chatEnv) send(text string) string {
	e.t.Helper()
	if err := e.w.SendChat(e.t.Context(), e.ref, text); err != nil {
		e.t.Fatal(err)
	}
	s, _ := e.w.ChatSubject(e.t.Context(), e.ref)
	e.settle(s.Thread)
	return s.Thread
}

func TestChatSubjectCarriesTheQuestionTheAnswerTheCorrectionAndThePassage(t *testing.T) {
	e := newChatEnv(t, false)
	s, err := e.w.ChatSubject(t.Context(), e.ref)
	if err != nil {
		t.Fatal(err)
	}
	if s.Thread != chat.ThreadOfQuestion(e.c.Answer.QuestionID) || s.QuestionID != e.c.Answer.QuestionID || s.NotePath != "a.md" || s.DoubtID != "" {
		t.Errorf("subject = %+v", s)
	}
	cx := s.Context
	if cx.Question != e.c.Question.Prompt || cx.Expected != e.c.Question.Answer || cx.Answer != "errado" ||
		cx.Correction != e.c.Answer.Explanation || cx.Claim != e.c.Claim.Text || cx.Passage != e.c.Claim.Quote || cx.Passage == "" {
		t.Errorf("context = %+v", cx)
	}

	for _, bad := range []string{"", "nope", "answer:", "answer:missing"} {
		if _, err := e.w.ChatSubject(t.Context(), bad); err == nil {
			t.Errorf("ChatSubject(%q) succeeded", bad)
		}
	}
	if _, err := e.w.ChatSubject(t.Context(), "nope"); !errors.Is(err, workspace.ErrBadChatRef) {
		t.Errorf("bad ref: %v", err)
	}
	if _, err := e.w.ChatSubject(t.Context(), chat.AnswerRef("missing")); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("unknown answer: %v", err)
	}
}

func TestSendChatWithSearchStoresTheThreadTheSourcesAndTheUsage(t *testing.T) {
	e := newChatEnv(t, true, answerReply("Sim, por isso.", llm.Source{Title: "Wiki", URL: "https://w"}, llm.Source{Title: "sem url"}))
	ai := e.w.ChatAI(t.Context())
	if !ai.Available || !ai.CanSearch {
		t.Fatalf("ChatAI = %+v", ai)
	}
	thread := e.send("  E se a pilha estiver vazia?  ")

	ms := e.thread()
	if len(ms) != 2 {
		t.Fatalf("thread = %+v", ms)
	}
	if u, a := ms[0], ms[1]; u.Role != chat.User || u.Text != "E se a pilha estiver vazia?" || u.Searched ||
		a.Role != chat.Assistant || a.Text != "Sim, por isso." || !a.Searched || a.Model != "fake-model" ||
		len(a.Sources) != 1 || a.Sources[0].URL != "https://w" || a.Sources[0].Title != "Wiki" {
		t.Errorf("messages = %+v", ms)
	}

	req := e.fake.Calls()[0]
	if !req.WebSearch || req.Purpose != llm.PurposeQuestionChat || req.System != chat.Prompt {
		t.Errorf("request = %+v", req)
	}
	if !strings.HasPrefix(req.User, "<app_language>Brazilian Portuguese</app_language>") {
		t.Errorf("user content = %.80q", req.User)
	}
	for _, want := range []string{
		"Question: " + e.c.Question.Prompt, "Expected answer: " + e.c.Question.Answer, "Student's answer: errado",
		"Correction: " + e.c.Answer.Explanation, "Claim: " + e.c.Claim.Text, e.c.Claim.Quote, "Student: E se a pilha estiver vazia?",
	} {
		if !strings.Contains(req.User, want) {
			t.Errorf("the model was not given %q:\n%s", want, req.User)
		}
	}

	// The call is in the AI Cost under its own purpose.
	day, err := e.w.UsageDay(t.Context(), "2026-11-02")
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]int{}
	for _, g := range day.ByPurpose {
		calls[g.Key] = g.Calls
	}
	if calls[llm.PurposeQuestionChat] != 1 {
		t.Errorf("usage by purpose = %v", calls)
	}

	// The thread survives: a second message sees the first exchange, and the
	// count and the Doubt-less subject follow.
	e.fake.Replies = []llmtest.Reply{answerReply("Segunda.")}
	e.send("E depois?")
	if n, _ := e.w.ChatMessageCount(t.Context(), e.ref); n != 4 {
		t.Errorf("count = %d", n)
	}
	if hist := e.fake.Calls()[1].User; !strings.Contains(hist, "Student: E se a pilha estiver vazia?\nTutor: Sim, por isso.\nStudent: E depois?") {
		t.Errorf("history not sent:\n%s", hist)
	}
	if run := e.w.ChatRun(thread); run.Running || run.Err != nil {
		t.Errorf("run = %+v", run)
	}
}

func TestSendChatWithoutSearchAnswersFromTheNoteAndSaysSo(t *testing.T) {
	e := newChatEnv(t, false, answerReply("Só pela nota.", llm.Source{URL: "https://ignored"}))
	if ai := e.w.ChatAI(t.Context()); !ai.Available || ai.CanSearch {
		t.Fatalf("ChatAI = %+v", ai)
	}
	e.send("Por quê?")
	ms := e.thread()
	if a := ms[1]; a.Searched || len(a.Sources) != 0 || a.Text != "Só pela nota." {
		t.Errorf("answer = %+v", a)
	}
	if e.fake.Calls()[0].WebSearch {
		t.Error("asked for a search the model cannot do")
	}
}

func TestSendChatFailureKeepsTheMessageAndRetryAnswersIt(t *testing.T) {
	boom := &llm.Error{Kind: llm.KindQuota, Message: "devagar"}
	e := newChatEnv(t, false, llmtest.Reply{Err: boom}, answerReply("Agora foi."))
	thread := e.send("Me explica melhor")

	run := e.w.ChatRun(thread)
	if llm.KindOf(run.Err) != llm.KindQuota {
		t.Fatalf("run = %+v", run)
	}
	// The failure stays, so a reload can still show it; the message too.
	if again := e.w.ChatRun(thread); again.Err == nil {
		t.Error("the failure was forgotten")
	}
	if ms := e.thread(); len(ms) != 1 || ms[0].Role != chat.User || ms[0].Text != "Me explica melhor" {
		t.Fatalf("thread after the failure = %+v", ms)
	}

	if err := e.w.RetryChat(t.Context(), e.ref); err != nil {
		t.Fatal(err)
	}
	if run := e.settle(thread); run.Err != nil {
		t.Fatalf("run after retry = %+v", run)
	}
	ms := e.thread()
	if len(ms) != 2 || ms[1].Text != "Agora foi." {
		t.Errorf("thread after retry = %+v", ms)
	}
	if got := e.fake.Calls()[1].User; strings.Count(got, "Student: Me explica melhor") != 1 {
		t.Errorf("the message was sent twice:\n%s", got)
	}

	// Retrying a thread that ends with an answer asks nothing.
	if err := e.w.RetryChat(t.Context(), e.ref); err != nil || len(e.fake.Calls()) != 2 {
		t.Errorf("retry on an answered thread: %v, %d calls", err, len(e.fake.Calls()))
	}
}

func TestSendChatRejectsEmptyMessagesAndWorksOneAtATime(t *testing.T) {
	release := make(chan struct{})
	e := newChatEnv(t, false)
	e.fake.Func = func(llm.Request) (llm.Response, error) {
		<-release
		return answerReply("ok").Resp, nil
	}
	if err := e.w.SendChat(t.Context(), e.ref, " \n "); !errors.Is(err, workspace.ErrEmptyMessage) {
		t.Errorf("empty message: %v", err)
	}
	if err := e.w.SendChat(t.Context(), e.ref, "primeira"); err != nil {
		t.Fatal(err)
	}
	s, _ := e.w.ChatSubject(t.Context(), e.ref)
	if !e.w.ChatRun(s.Thread).Running {
		t.Error("not running while the model works")
	}
	// The message is on the thread at once, before the answer arrives.
	if ms := e.thread(); len(ms) != 1 || ms[0].Text != "primeira" {
		t.Errorf("thread while waiting = %+v", ms)
	}
	if err := e.w.SendChat(t.Context(), e.ref, "segunda"); !errors.Is(err, workspace.ErrChatBusy) {
		t.Errorf("second send: %v", err)
	}
	if ms := e.thread(); len(ms) != 1 {
		t.Errorf("a refused message was recorded: %+v", ms)
	}
	close(release)
	e.settle(s.Thread)
	if ms := e.thread(); len(ms) != 2 {
		t.Errorf("thread = %+v", ms)
	}
}

func TestChatNeedsAModel(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	c := e.answerAll(e.start(), func(int) string { return "errado" })[0]
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := e.cfg
	cfg.NoteEdits = workspace.NoteEditConfig{}
	off := openWith(t, e.root, cfg)
	ref := chat.AnswerRef(c.Answer.ID)
	if err := off.SendChat(t.Context(), ref, "oi"); !errors.Is(err, workspace.ErrCorrectionOff) {
		t.Errorf("without a model: %v", err)
	}
	if err := off.RetryChat(t.Context(), ref); !errors.Is(err, workspace.ErrCorrectionOff) {
		t.Errorf("retry without a model: %v", err)
	}
	if ai := off.ChatAI(t.Context()); ai.Available || ai.CanSearch {
		t.Errorf("ChatAI without a model = %+v", ai)
	}
}

func TestChatThreadIsPerQuestionAndSurvivesReopening(t *testing.T) {
	e := newChatEnv(t, false, answerReply("Resposta."))
	e.send("Pergunta minha")
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	re := openWith(t, e.root, e.cfg)
	ms, err := re.ChatThread(t.Context(), chat.ThreadOfQuestion(e.c.Answer.QuestionID))
	if err != nil || len(ms) != 2 || ms[0].Text != "Pergunta minha" || ms[1].Text != "Resposta." {
		t.Errorf("reopened thread = %+v, %v", ms, err)
	}
	// The same Question under another answer (a later review) is the same
	// conversation.
	s, err := re.ChatSubject(t.Context(), e.ref)
	if err != nil || s.Thread != chat.ThreadOfQuestion(e.c.Answer.QuestionID) {
		t.Errorf("subject = %+v, %v", s, err)
	}
}

func TestSaveChatAsDoubtLinksTheThreadAndGoesOnFromTheDoubt(t *testing.T) {
	e := newChatEnv(t, false, answerReply("Primeira."), answerReply("Da dúvida."))
	ctx := t.Context()

	if _, _, err := e.w.SaveChatAsDoubt(ctx, e.ref); !errors.Is(err, workspace.ErrEmptyChat) {
		t.Errorf("saving an empty conversation: %v", err)
	}
	if _, _, err := e.w.SaveChatAsDoubt(ctx, chat.DoubtRef("x")); !errors.Is(err, workspace.ErrBadChatRef) {
		t.Errorf("saving from a Doubt: %v", err)
	}
	thread := e.send("  Não entendi a correção.  ")
	id, existing, err := e.w.SaveChatAsDoubt(ctx, e.ref)
	if err != nil || existing {
		t.Fatalf("save = %q, %v, %v", id, existing, err)
	}
	d, err := e.w.Doubt(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Text != "Não entendi a correção." || d.Thread != thread || d.QuestionID != e.c.Answer.QuestionID || d.NotePath != "a.md" ||
		d.Snapshot.Answer != "errado" || d.Snapshot.Correction != e.c.Answer.Explanation {
		t.Errorf("doubt = %+v", d)
	}

	// Saving again returns the same Doubt; the Correction's subject knows it.
	again, existing, err := e.w.SaveChatAsDoubt(ctx, e.ref)
	if err != nil || !existing || again != id {
		t.Errorf("second save = %q, %v, %v", again, existing, err)
	}
	if s, _ := e.w.ChatSubject(ctx, e.ref); s.DoubtID != id {
		t.Errorf("subject DoubtID = %q", s.DoubtID)
	}

	// From the Doubt the same thread goes on, with the Doubt's context.
	dref := chat.DoubtRef(id)
	ds, err := e.w.ChatSubject(ctx, dref)
	if err != nil || ds.Thread != thread || ds.DoubtID != id || ds.Context.DoubtText != d.Text || ds.Context.Question != e.c.Question.Prompt || ds.NotePath != "a.md" {
		t.Fatalf("doubt subject = %+v, %v", ds, err)
	}
	if err := e.w.SendChat(ctx, dref, "E nesta tela?"); err != nil {
		t.Fatal(err)
	}
	e.settle(thread)
	ms := e.thread()
	if len(ms) != 4 || ms[2].Text != "E nesta tela?" || ms[3].Text != "Da dúvida." {
		t.Errorf("thread = %+v", ms)
	}
	if req := e.fake.Calls()[1]; !strings.Contains(req.User, "Doubt: Não entendi a correção.") || !strings.Contains(req.User, "Student: Não entendi a correção.\nTutor: Primeira.\nStudent: E nesta tela?") {
		t.Errorf("the Doubt's conversation did not carry its history and context:\n%s", req.User)
	}
}

func TestADoubtWithoutAConversationHasItsOwnThread(t *testing.T) {
	e := newChatEnv(t, false, answerReply("Sobre a dúvida."))
	ctx := t.Context()
	id, err := e.w.CreateDoubt(ctx, workspace.DoubtDraft{Text: "Qual o caso base?", NotePath: "a.md"})
	if err != nil {
		t.Fatal(err)
	}
	ref := chat.DoubtRef(id)
	if err := e.w.SendChat(ctx, ref, "Me ajuda"); err != nil {
		t.Fatal(err)
	}
	s, err := e.w.ChatSubject(ctx, ref)
	if err != nil || s.Thread != chat.ThreadOfDoubt(id) {
		t.Fatalf("subject = %+v, %v", s, err)
	}
	e.settle(s.Thread)
	if ms, _ := e.w.ChatThread(ctx, s.Thread); len(ms) != 2 {
		t.Errorf("thread = %+v", ms)
	}
	if req := e.fake.Calls()[0].User; !strings.Contains(req, "Doubt: Qual o caso base?") || !strings.Contains(req, "<note_passage") {
		t.Errorf("context lacks the doubt or the Note:\n%s", req)
	}
	if err := e.w.DeleteDoubt(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.w.ChatSubject(ctx, ref); !errors.Is(err, workspace.ErrUnknownDoubt) {
		t.Errorf("deleted doubt: %v", err)
	}
}
