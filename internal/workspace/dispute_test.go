package workspace_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func TestDisputeNeedsAReason(t *testing.T) {
	for _, reason := range []string{"", "   ", "\n\t"} {
		e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
		b := e.start()
		c := e.answerAll(b, func(int) string { return "errado" })[0]
		got, err := e.w.Dispute(t.Context(), c.Answer.ID, reason, true)
		if !errors.Is(err, workspace.ErrDisputeReason) || got.Answer.Disputed {
			t.Errorf("reason %q: disputed = %v, err = %v", reason, got.Answer.Disputed, err)
		}
		again, _ := e.w.Correction(t.Context(), c.Answer.ID)
		if again.Answer.Disputed || again.Question.Disputes != 0 {
			t.Errorf("reason %q: the blank Dispute left a trace: %+v", reason, again.Answer)
		}
	}
}

func TestDisputeReasonIsKeptAndGoesToLaterCorrections(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	b := e.start()
	c := e.answerAll(b, func(int) string { return "errado" })[0]
	d, err := e.w.Dispute(t.Context(), c.Answer.ID, "a nota aceita essa resposta", false)
	if err != nil || !d.Answer.Disputed || d.Answer.Effective() != review.Correct {
		t.Fatalf("dispute = %+v, %v", d.Answer, err)
	}
	reasons, err := projection.DisputeReasons(t.Context(), workspace.ProjectionDB(e.w), c.Question.ID)
	if err != nil || len(reasons) != 1 || reasons[0] != "a nota aceita essa resposta" {
		t.Fatalf("reasons = %v, %v", reasons, err)
	}
	// Without a rewrite the Question is not queued for one.
	if p := e.pool(c.Question.ClaimID); len(p) != 1 || p[0].Excluded() {
		t.Fatalf("pool = %+v", p)
	}
}

func TestDisputeWithRewriteQueuesTheRewriteAndKeepsTheLineage(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	fake := &llmtest.Fake{Replies: []llmtest.Reply{rewriteReply(1)}}
	e.llm.rewrite = fake
	b := e.start()
	c := e.answerAll(b, func(int) string { return "errado" })[0]
	old := c.Question

	if _, err := e.w.Dispute(t.Context(), c.Answer.ID, "a pergunta é ambígua demais", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the rewrite", func() bool { return len(e.pool(old.ClaimID)) == 2 })

	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("rewrite calls = %d", len(calls))
	}
	for _, want := range []string{"<reason>disputed_correction</reason>", "<comment>a pergunta é ambígua demais</comment>"} {
		if !strings.Contains(calls[0].User, want) {
			t.Errorf("the rewrite request lacks %q:\n%s", want, calls[0].User)
		}
	}
	nq := e.pool(old.ClaimID)[1]
	if nq.Replaces != old.ID {
		t.Fatalf("new Question = %+v", nq)
	}

	// The reason follows the rewrite: the next Correction of the new
	// Question carries it.
	for range 60 {
		e.nextDay()
	}
	next := e.start()
	if next.Items[0].QuestionID != nq.ID {
		t.Fatalf("next block asks %s, want %s", next.Items[0].QuestionID, nq.ID)
	}
	if _, err := e.w.Answer(t.Context(), next.ID, 0, "errado"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.llm.lastCorr, "a pergunta é ambígua demais") {
		t.Errorf("the Correction of the rewrite lacks the reason:\n%s", e.llm.lastCorr)
	}
}
