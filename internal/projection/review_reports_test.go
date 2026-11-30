package projection_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

func TestQuestionReportProjection(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	items := []review.BlockItem{{ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew}, {ClaimID: "b2", QuestionID: "q-b2", Kind: review.KindNew}}
	block := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: items})
	other := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: items[:1]})
	ctx := t.Context()

	put(h, questions.ReportedKind, questions.Reported{BlockID: block, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Reason: questions.ReasonAmbiguous, Comment: "duas leituras"})
	h.checkRebuild("a Report")
	b, _, _ := projection.BlockByID(ctx, h.db(), block)
	if !b.IsSkipped(0) || b.IsSkipped(1) || b.Next() != 1 || b.Resolved() != 1 || b.Answered() != 0 {
		t.Errorf("block after a Report: skipped %v next %d", b.Skipped, b.Next())
	}
	if card, _ := projection.CardOf(ctx, h.db(), "b1"); card.Reps != 0 {
		t.Errorf("a Report changed the schedule: %+v", card)
	}
	if q, _, _ := projection.QuestionByID(ctx, h.db(), "q-b1"); !q.Reported || q.Removed || !q.Excluded() {
		t.Errorf("reported Question = %+v", q)
	}

	// The same position twice changes nothing, and neither does an answer
	// to it; the same Question reported in another block adds a Report.
	put(h, questions.ReportedKind, questions.Reported{BlockID: block, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Reason: questions.ReasonIrrelevant})
	put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew, Verdict: review.Wrong})
	put(h, questions.ReportedKind, questions.Reported{BlockID: other, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Reason: questions.ReasonGivesAnswerAway})
	pending, err := projection.PendingRewrites(ctx, h.db())
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %+v, %v; want one entry for the Question reported twice", pending, err)
	}
	if got := pending[0].Reports; len(got) != 2 || got[0].Reason != questions.ReasonAmbiguous || got[0].Comment != "duas leituras" || got[1].Reason != questions.ReasonGivesAnswerAway {
		t.Errorf("reports = %+v", got)
	}

	// The evidence: Clarity for these reasons, Relevance for irrelevant.
	var clarity, relevance, rows int
	if err := h.db().QueryRowContext(ctx, `SELECT COALESCE(SUM(clarity), 0), COALESCE(SUM(relevance), 0), COUNT(*) FROM question_feedback WHERE question_id = 'q-b1' AND block_id = ''`).
		Scan(&clarity, &relevance, &rows); err != nil || clarity != 2 || relevance != 0 || rows != 2 {
		t.Errorf("evidence = clarity %d relevance %d rows %d (%v)", clarity, relevance, rows, err)
	}
	h.checkRebuild("repeated Reports")

	// The rewrite retires the old Question and links the new one; a late
	// Report on the old Question does not bring it back.
	put(h, questions.RewrittenKind, questions.Rewritten{OldID: "q-b1", New: open("q-b1-v2", "b1")})
	h.checkRebuild("a rewrite")
	pool, _ := projection.QuestionPool(ctx, h.db(), "b1")
	if len(pool) != 2 || !pool[0].Removed || pool[0].Reported || pool[1].Replaces != "q-b1" || pool[1].Excluded() {
		t.Errorf("pool = %+v", pool)
	}
	var reason string
	if err := h.db().QueryRowContext(ctx, `SELECT remove_reason FROM questions WHERE id = 'q-b1'`).Scan(&reason); err != nil || reason != questions.RemovedReplaced {
		t.Errorf("remove reason = %q, %v", reason, err)
	}
	put(h, questions.ReportedKind, questions.Reported{BlockID: other, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Reason: questions.ReasonAmbiguous})
	if pending, _ := projection.PendingRewrites(ctx, h.db()); len(pending) != 0 {
		t.Errorf("a late Report re-queued a rewrite: %+v", pending)
	}

	put(h, questions.RetiredKind, questions.Retired{QuestionID: "q-b2", Reason: questions.RemovedReported})
	if q, _, _ := projection.QuestionByID(ctx, h.db(), "q-b2"); !q.Removed {
		t.Error("Retired event did not retire the Question")
	}
	h.checkRebuild("a retirement")
}
