package projection_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

func TestRewriteOriginOf(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	ctx := t.Context()
	items := []review.BlockItem{{ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew}}
	block := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: items})
	other := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: items})

	if _, ok, err := projection.RewriteOriginOf(ctx, h.db(), "q-b1"); ok || err != nil {
		t.Fatalf("a Question that replaces none has an origin: %v, %v", ok, err)
	}
	if _, ok, err := projection.RewriteOriginOf(ctx, h.db(), "nope"); ok || err != nil {
		t.Fatalf("unknown Question has an origin: %v, %v", ok, err)
	}

	ans := put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew, Verdict: review.Wrong})
	put(h, review.DisputedKind, review.Disputed{AnswerID: ans, Reason: "a nota aceita", Rewrite: true})
	put(h, questions.ReportedKind, questions.Reported{BlockID: other, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Reason: questions.ReasonAmbiguous, Comment: "duas leituras"})
	put(h, questions.RewrittenKind, questions.Rewritten{OldID: "q-b1", New: open("q-b1-v2", "b1")})
	h.checkRebuild("a rewrite with reasons")

	o, ok, err := projection.RewriteOriginOf(ctx, h.db(), "q-b1-v2")
	if err != nil || !ok {
		t.Fatalf("origin = %+v, %v, %v", o, ok, err)
	}
	if o.Previous.ID != "q-b1" || len(o.Reasons) != 2 {
		t.Fatalf("origin = %+v", o)
	}
	if r := o.Reasons[0]; !r.Disputed || r.Comment != "a nota aceita" || r.At.IsZero() {
		t.Errorf("first reason = %+v", r)
	}
	if r := o.Reasons[1]; r.Disputed || r.Reason != questions.ReasonAmbiguous || r.Comment != "duas leituras" {
		t.Errorf("second reason = %+v", r)
	}

	// A second rewrite keeps the Disputes of the lineage and the Reports on
	// the version it replaces.
	third := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: items})
	put(h, questions.ReportedKind, questions.Reported{BlockID: third, Position: 0, ClaimID: "b1", QuestionID: "q-b1-v2", Reason: questions.ReasonIrrelevant})
	put(h, questions.RewrittenKind, questions.Rewritten{OldID: "q-b1-v2", New: open("q-b1-v3", "b1")})
	o, _, _ = projection.RewriteOriginOf(ctx, h.db(), "q-b1-v3")
	if o.Previous.ID != "q-b1-v2" || len(o.Reasons) != 2 || !o.Reasons[0].Disputed || o.Reasons[1].Reason != questions.ReasonIrrelevant {
		t.Errorf("second origin = %+v", o)
	}
}
