package workspace_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func (e *reviewEnv) progress(since int) workspace.RewriteProgress {
	e.t.Helper()
	p, err := e.w.RewriteProgress(e.t.Context(), since)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func TestRewriteProgressFollowsASuccessfulRewrite(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	e.llm.rewrite = &llmtest.Fake{Replies: []llmtest.Reply{rewriteReply(1)}}
	b := e.start()
	if p := e.progress(0); p.Pending != 0 || p.Running || p.Seq != 0 || p.Done != 0 || p.Failed != 0 {
		t.Fatalf("idle progress = %+v", p)
	}

	if _, err := e.w.ReportQuestion(t.Context(), b.ID, 0, questions.ReasonAmbiguous, "duas leituras"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the outcome", func() bool { return e.progress(0).Done == 1 })
	waitFor(t, "the job to stop", func() bool { return !e.progress(0).Running })
	p := e.progress(0)
	if p.Pending != 0 || p.Seq != 1 || p.Failed != 0 || p.LastDone.IsZero() || !p.LastFailed.IsZero() {
		t.Errorf("progress = %+v", p)
	}
	// With the cursor at the end nothing is new.
	if n := e.progress(p.Seq); n.Done != 0 || n.Failed != 0 || n.Seq != p.Seq {
		t.Errorf("progress after the cursor = %+v", n)
	}
}

func TestRewriteProgressReportsAFailureAndKeepsItPending(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	e.llm.rewrite = &llmtest.Fake{Func: func(llm.Request) (llm.Response, error) {
		return llm.Response{}, &llm.Error{Kind: llm.KindServer, Message: "fora do ar"}
	}}
	b := e.start()
	if _, err := e.w.ReportQuestion(t.Context(), b.ID, 0, questions.ReasonAmbiguous, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the failure", func() bool { return e.progress(0).Failed >= 1 })
	waitFor(t, "the job to stop", func() bool { return !e.progress(0).Running })
	p := e.progress(0)
	if p.Pending != 1 || p.Done != 0 || p.LastFailed.IsZero() {
		t.Errorf("progress = %+v, want one failure and the Question still pending", p)
	}
}

func TestRewrittenQuestionCarriesItsOriginUntilAnswered(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	e.llm.rewrite = &llmtest.Fake{Replies: []llmtest.Reply{rewriteReply(1)}}
	b := e.start()
	old := b.Items[0]
	if b.Rewrites[0] != nil {
		t.Fatalf("a Question that replaces none has an origin: %+v", b.Rewrites[0])
	}
	if _, err := e.w.ReportQuestion(t.Context(), b.ID, 0, questions.ReasonGivesAnswerAway, "traz a resposta"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the rewrite", func() bool { return len(e.pool(old.ClaimID)) == 2 })

	next := e.start()
	o := next.Rewrites[0]
	if o == nil || o.Previous.ID != old.QuestionID || len(o.Reasons) != 1 ||
		o.Reasons[0].Reason != questions.ReasonGivesAnswerAway || o.Reasons[0].Comment != "traz a resposta" || o.Reasons[0].Disputed {
		t.Fatalf("origin = %+v", o)
	}
	if _, err := e.w.Answer(t.Context(), next.ID, 0, "certo"); err != nil {
		t.Fatal(err)
	}
	got, err := e.w.Block(t.Context(), next.ID)
	if err != nil || got.Rewrites[0] != nil {
		t.Errorf("after answering, origin = %+v, %v", got.Rewrites[0], err)
	}
}
