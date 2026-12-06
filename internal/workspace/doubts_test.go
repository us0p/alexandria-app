package workspace_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func doubtWorkspace(t *testing.T, fake *llmtest.Fake) *workspace.Workspace {
	t.Helper()
	cfg := editsConfig(newMachine(t))
	cfg.Prices = fixedPrice{}
	if fake != nil {
		cfg.NoteEdits = workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return fake, nil }}
	}
	return applied(t, editsLibrary(t), cfg)
}

func answerReply(text string, sources ...llm.Source) llmtest.Reply {
	return llmtest.Reply{Resp: llm.Response{Text: text, Provider: "fake", Model: "fake-model", Usage: llm.Usage{Input: 10, Output: 5, Total: 15}, Sources: sources}}
}

func TestDoubtLifecycleThroughTheWorkspace(t *testing.T) {
	ctx := t.Context()
	w := doubtWorkspace(t, nil)

	if _, err := w.CreateDoubt(ctx, workspace.DoubtDraft{Text: "  \n "}); !errors.Is(err, workspace.ErrEmptyDoubt) {
		t.Errorf("empty doubt: %v", err)
	}
	if _, err := w.CreateDoubt(ctx, workspace.DoubtDraft{Text: "x", NotePath: "nope.md"}); !errors.Is(err, workspace.ErrUnknownNote) {
		t.Errorf("unknown note: %v", err)
	}

	linked, err := w.CreateDoubt(ctx, workspace.DoubtDraft{Text: " Qual o caso base? ", NotePath: "notes/recursion.md"})
	if err != nil {
		t.Fatal(err)
	}
	free, err := w.CreateDoubt(ctx, workspace.DoubtDraft{Text: "Ler o paper"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := w.Doubt(ctx, linked)
	if err != nil || d.Text != "Qual o caso base?" || d.NotePath != "notes/recursion.md" || !slices.Equal(d.Topics, []string{"algorithms"}) || d.State != doubt.Open {
		t.Fatalf("doubt = %+v, %v", d, err)
	}
	if open, resolved, _ := w.DoubtCounts(ctx); open != 2 || resolved != 0 {
		t.Errorf("counts = %d, %d", open, resolved)
	}

	// The Doubt is not part of the knowledge base: no Claim, no Question.
	if cs := noteClaims(t, w, "notes/recursion.md"); len(cs) != 0 {
		t.Errorf("a Doubt made Claims: %+v", cs)
	}

	if err := w.EditDoubt(ctx, linked, "Qual o caso base de verdade?", "notes/stack.md"); err != nil {
		t.Fatal(err)
	}
	if d, _ = w.Doubt(ctx, linked); d.Text != "Qual o caso base de verdade?" || d.NotePath != "notes/stack.md" {
		t.Errorf("after edit: %+v", d)
	}
	if err := w.EditDoubt(ctx, linked, "sem ligação", ""); err != nil {
		t.Fatal(err)
	}
	if d, _ = w.Doubt(ctx, linked); d.NotePath != "" || len(d.Topics) != 0 {
		t.Errorf("after unlink: %+v", d)
	}
	if err := w.EditDoubt(ctx, linked, " ", ""); !errors.Is(err, workspace.ErrEmptyDoubt) {
		t.Errorf("edit to empty: %v", err)
	}

	if err := w.ResolveDoubt(ctx, free); err != nil {
		t.Fatal(err)
	}
	if rs, _ := w.Doubts(ctx, doubt.Resolved); len(rs) != 1 || rs[0].ID != free {
		t.Errorf("resolved = %+v", rs)
	}
	if err := w.ReopenDoubt(ctx, free); err != nil {
		t.Fatal(err)
	}
	if err := w.DeleteDoubt(ctx, linked); err != nil {
		t.Fatal(err)
	}
	if open, _, _ := w.DoubtCounts(ctx); open != 1 {
		t.Errorf("open after delete = %d", open)
	}
	for name, err := range map[string]error{
		"get":     func() error { _, err := w.Doubt(ctx, linked); return err }(),
		"edit":    w.EditDoubt(ctx, linked, "x", ""),
		"resolve": w.ResolveDoubt(ctx, linked),
		"reopen":  w.ReopenDoubt(ctx, linked),
		"delete":  w.DeleteDoubt(ctx, linked),
		"ask":     w.AskDoubt(ctx, linked),
	} {
		if !errors.Is(err, workspace.ErrUnknownDoubt) {
			t.Errorf("%s of a deleted doubt: %v", name, err)
		}
	}
}

func TestDoubtsSurviveAReopenedLibrary(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	w := applied(t, root, editsConfig(m))
	id, err := w.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Fica?"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w = openWith(t, root, editsConfig(m))
	if d, err := w.Doubt(t.Context(), id); err != nil || d.Text != "Fica?" {
		t.Errorf("after reopening: %+v, %v", d, err)
	}
}

func waitAnswered(t *testing.T, w *workspace.Workspace, id string) doubt.Doubt {
	t.Helper()
	waitFor(t, "the answer", func() bool {
		d, err := w.Doubt(t.Context(), id)
		return err == nil && d.Answer != nil
	})
	d, _ := w.Doubt(t.Context(), id)
	return d
}

func TestAskDoubtWithSearchRecordsAnswerSourcesAndUsage(t *testing.T) {
	fake := &llmtest.Fake{Search: true, Replies: []llmtest.Reply{answerReply("Porque o caso base para.", llm.Source{Title: "Wiki", URL: "https://w"})}}
	w := doubtWorkspace(t, fake)
	ctx := t.Context()
	id, _ := w.CreateDoubt(ctx, workspace.DoubtDraft{Text: "Por que para?", NotePath: "notes/recursion.md"})

	if ai := w.DoubtAI(ctx); !ai.Available || !ai.CanSearch {
		t.Errorf("DoubtAI = %+v", ai)
	}
	if err := w.AskDoubt(ctx, id); err != nil {
		t.Fatal(err)
	}
	d := waitAnswered(t, w, id)
	if d.Answer.Text != "Porque o caso base para." || !d.Answer.Searched || len(d.Answer.Sources) != 1 || d.Answer.Sources[0].URL != "https://w" || d.Answer.Model != "fake-model" {
		t.Errorf("answer = %+v", d.Answer)
	}
	waitFor(t, "the job to end", func() bool { return !w.DoubtAsk(id).Running })

	req := fake.Calls()[0]
	if !req.WebSearch || req.Purpose != llm.PurposeDoubtAnswer {
		t.Errorf("request = %+v", req)
	}
	if !strings.Contains(req.User, "Por que para?") || !strings.Contains(req.User, "A function that calls itself.") || !strings.Contains(req.User, "Recursion") {
		t.Errorf("the model did not get the doubt and the note:\n%s", req.User)
	}
	if !strings.HasPrefix(req.User, "<app_language>Brazilian Portuguese</app_language>") {
		t.Errorf("user content = %.80q", req.User)
	}

	// The call is in the AI Cost under its own purpose.
	day, err := w.UsageDay(ctx, "2026-11-28")
	if err != nil {
		t.Fatal(err)
	}
	purposes := map[string]int{}
	for _, g := range day.ByPurpose {
		purposes[g.Key] = g.Calls
	}
	if purposes[llm.PurposeDoubtAnswer] != 1 {
		t.Errorf("usage by purpose = %v", purposes)
	}
}

func TestAskDoubtWithoutSearchAnswersFromTheNoteAlone(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{answerReply("Só pela nota.", llm.Source{URL: "https://ignored"})}}
	w := doubtWorkspace(t, fake)
	id, _ := w.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Por quê?"})
	if ai := w.DoubtAI(t.Context()); !ai.Available || ai.CanSearch {
		t.Errorf("DoubtAI = %+v", ai)
	}
	if err := w.AnswerDoubt(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	d, _ := w.Doubt(t.Context(), id)
	if d.Answer == nil || d.Answer.Searched || len(d.Answer.Sources) != 0 {
		t.Errorf("answer = %+v", d.Answer)
	}
	if fake.Calls()[0].WebSearch {
		t.Error("asked for search without support")
	}
	// Asking again replaces the answer.
	fake.Replies = []llmtest.Reply{answerReply("Segunda.")}
	if err := w.AnswerDoubt(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if d, _ = w.Doubt(t.Context(), id); d.Answer.Text != "Segunda." {
		t.Errorf("answer = %+v", d.Answer)
	}
}

func TestAskDoubtFailuresAreReportedOnce(t *testing.T) {
	boom := &llm.Error{Kind: llm.KindQuota, Message: "devagar"}
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Err: boom}}}
	w := doubtWorkspace(t, fake)
	id, _ := w.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Por quê?"})
	if err := w.AskDoubt(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	var st workspace.DoubtAsk
	waitFor(t, "the failure", func() bool {
		st = w.DoubtAsk(id)
		return !st.Running && st.Err != nil
	})
	if llm.KindOf(st.Err) != llm.KindQuota {
		t.Errorf("err = %v", st.Err)
	}
	if again := w.DoubtAsk(id); again.Err != nil || again.Running {
		t.Errorf("the failure was reported twice: %+v", again)
	}
	if d, _ := w.Doubt(t.Context(), id); d.Answer != nil {
		t.Errorf("a failed call left an answer: %+v", d.Answer)
	}
}

func TestAskDoubtIsOneAtATimeAndNeedsAModel(t *testing.T) {
	release := make(chan struct{})
	fake := &llmtest.Fake{Func: func(llm.Request) (llm.Response, error) {
		<-release
		return answerReply("ok").Resp, nil
	}}
	w := doubtWorkspace(t, fake)
	id, _ := w.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Por quê?"})
	if err := w.AskDoubt(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if !w.DoubtAsk(id).Running {
		t.Error("not running while the model works")
	}
	if err := w.AskDoubt(t.Context(), id); !errors.Is(err, workspace.ErrAlreadyAnswering) {
		t.Errorf("second ask: %v", err)
	}
	close(release)
	waitAnswered(t, w, id)
	waitFor(t, "the job to end", func() bool { return !w.DoubtAsk(id).Running })

	// No model set up: asking fails and the Doubt stays as it was.
	off := doubtWorkspace(t, nil)
	oid, _ := off.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "x"})
	if err := off.AskDoubt(t.Context(), oid); !errors.Is(err, workspace.ErrCorrectionOff) {
		t.Errorf("without a model: %v", err)
	}
	if ai := off.DoubtAI(t.Context()); ai.Available || ai.CanSearch {
		t.Errorf("DoubtAI without a model = %+v", ai)
	}
}

func TestADoubtDeletedWhileTheModelWorksGetsNoAnswer(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	fake := &llmtest.Fake{Func: func(llm.Request) (llm.Response, error) {
		close(started)
		<-release
		return answerReply("tarde demais").Resp, nil
	}}
	w := doubtWorkspace(t, fake)
	id, _ := w.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Por quê?"})
	if err := w.AskDoubt(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := w.DeleteDoubt(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitFor(t, "the job to end", func() bool {
		st := w.DoubtAsk(id)
		return !st.Running
	})
	if _, err := w.Doubt(t.Context(), id); !errors.Is(err, workspace.ErrUnknownDoubt) {
		t.Errorf("deleted doubt: %v", err)
	}
}

func TestCloseWaitsForAnAnswerInFlight(t *testing.T) {
	release := make(chan struct{})
	fake := &llmtest.Fake{Func: func(req llm.Request) (llm.Response, error) {
		select {
		case <-release:
		case <-time.After(30 * time.Second):
		}
		return answerReply("x").Resp, nil
	}}
	w := doubtWorkspace(t, fake)
	id, _ := w.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Por quê?"})
	if err := w.AskDoubt(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDoubtDraftFromACorrectionLinksTheQuestionAndTheNote(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	b := e.start()
	c := e.answerAll(b, func(int) string { return "errado" })[0]

	d, err := e.w.DoubtDraftFromAnswer(t.Context(), c.Answer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.QuestionID != c.Answer.QuestionID || d.NotePath != "a.md" || d.Snapshot == nil ||
		d.Snapshot.Prompt != c.Question.Prompt || d.Snapshot.Answer != "errado" || d.Snapshot.Correction != c.Answer.Explanation {
		t.Errorf("draft = %+v", d)
	}
	d.Text = "Não entendi a correção"
	id, err := e.w.CreateDoubt(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := e.w.Doubt(t.Context(), id)
	if got.QuestionID != c.Answer.QuestionID || got.Snapshot.Answer != "errado" || got.NotePath != "a.md" || len(got.Topics) == 0 {
		t.Errorf("doubt = %+v", got)
	}
	if _, err := e.w.DoubtDraftFromAnswer(t.Context(), "nope"); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("unknown answer: %v", err)
	}
}
