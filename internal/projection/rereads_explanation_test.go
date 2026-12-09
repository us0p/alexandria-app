package projection_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

func TestLastExplanationIsEmptyWhenTheLastAttemptWasASkip(t *testing.T) {
	h := newReviewHarness(t)
	start := func(q string) string {
		return put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: []review.BlockItem{{ClaimID: "c1", QuestionID: q, Kind: review.KindNew}}})
	}
	attempt := func(q, explanation string, skip bool) {
		put(h, review.AnsweredKind, review.Answered{BlockID: start(q), ClaimID: "c1", QuestionID: q, Kind: review.KindNew, Skip: skip, Verdict: review.Wrong, Explanation: explanation})
	}
	explain := func(q string) string {
		s, err := projection.LastExplanation(t.Context(), h.db(), q)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := explain("q1"); got != "" {
		t.Errorf("no attempt: %q", got)
	}
	attempt("q1", "primeira explicação", false)
	if got := explain("q1"); got != "primeira explicação" {
		t.Errorf("one answer: %q", got)
	}
	attempt("q1", "segunda explicação", false)
	if got := explain("q1"); got != "segunda explicação" {
		t.Errorf("latest answer: %q", got)
	}
	attempt("q1", "", true)
	if got := explain("q1"); got != "" {
		t.Errorf("a skip after an answer must show no explanation, got %q", got)
	}
	attempt("q2", "", true)
	attempt("q2", "depois", false)
	if got := explain("q2"); got != "depois" {
		t.Errorf("an answer after a skip: %q", got)
	}
}
