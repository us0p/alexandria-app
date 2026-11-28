package workspace_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// factsNote is a Note in Topic "t" with one Claim per fact; every fact has its
// own words, so no two Claims match each other.
func factsNote(title string, nums ...int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "---\ntags: [t]\n---\n# %s\n\n", title)
	for _, n := range nums {
		fmt.Fprintf(&sb, "Fato%d descreve valor%d sobre tema%d.\n", n, n, n)
	}
	return sb.String()
}

func seq(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i + 1
	}
	return out
}

// activeClaims maps the active Claims (neither Retired nor superseded) to
// their Note.
func (e *contEnv) activeClaims() map[string]bool {
	e.t.Helper()
	as, err := projection.ActiveClaims(e.t.Context(), workspace.ProjectionDB(e.w))
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]bool{}
	for _, a := range as {
		out[a.ID] = true
	}
	return out
}

// checkDraw fails unless every item of r is a Question of an active Claim
// it names.
func (e *contEnv) checkDraw(r workspace.ChallengeRun) {
	e.t.Helper()
	active := e.activeClaims()
	db := workspace.ProjectionDB(e.w)
	for i, it := range r.Items {
		if !active[it.ClaimID] {
			e.t.Errorf("item %d draws Claim %s, which is Retired or superseded", i, it.ClaimID)
		}
		q, ok, err := projection.QuestionByID(e.t.Context(), db, it.QuestionID)
		if err != nil || !ok || q.ClaimID != it.ClaimID {
			e.t.Errorf("item %d: Question %s is of %q (%v %v), want %s", i, it.QuestionID, q.ClaimID, ok, err, it.ClaimID)
		}
	}
}

// A Note is deleted and recreated while the similarity model is missing:
// the user reviews and challenges the new Claims, then the model arrives
// and matches them to the old ones. Eligibility, Questions and the
// Challenge's Rechecks all follow the surviving (old) Claims.
func TestChallengesFollowClaimContinuity(t *testing.T) {
	ctx := t.Context()
	e := newContEnv(t, map[string]string{"a.md": factsNote("A", seq(12)...)}, true, 1)
	olds := map[string]bool{}
	for _, c := range e.claimsOf("a.md") {
		olds[c.ID] = true
	}
	e.review(12, allCorrect)

	e.remove("a.md")
	e.write("b.md", factsNote("B", seq(12)...))
	e.rescan()
	if tc := e.topic(); tc.Claims != 12 || tc.Seen != 0 {
		t.Fatalf("the recreated Note's new Claims are not seen yet: %+v", tc)
	}
	news := map[string]bool{}
	for _, c := range e.claimsOf("b.md") {
		news[c.ID] = true
	}
	e.review(12, allCorrect)
	run := e.startChallenge(challenge.Level1)
	e.checkDraw(run)
	run = e.play(run, time.Second, 0, 5)
	if len(run.Outcome.Rechecks) != 2 {
		t.Fatalf("rechecks = %v", run.Outcome.Rechecks)
	}
	for _, it := range run.Items {
		if !news[it.ClaimID] {
			t.Fatalf("the run drew %s, not a Claim of the recreated Note", it.ClaimID)
		}
	}

	// The model arrives: each new Claim continues as its old one.
	e.model.ready.Store(true)
	e.w.ReloadModel()
	waitFor(t, "model", func() bool { st, _ := e.w.Continuity(ctx); return st.ModelReady })
	e.settle()
	for _, c := range e.claimsOf("b.md") {
		if !olds[c.ID] {
			t.Fatalf("b.md has Claim %s, want every old Claim restored", c.ID)
		}
	}

	// (a) Seen counts the surviving Claims, each once.
	ts, err := projection.ChallengeTopics(ctx, workspace.ProjectionDB(e.w))
	if err != nil || len(ts) != 1 || ts[0].Claims != 12 || len(ts[0].Seen) != 12 {
		t.Fatalf("topics after matching = %+v, %v", ts, err)
	}
	for _, id := range ts[0].Seen {
		if !olds[id] {
			t.Errorf("seen Claim %s is not a surviving Claim", id)
		}
	}

	// (b) The Challenge's Rechecks moved to the surviving Claims and come
	// back in the next Daily Review on them.
	rs, err := projection.OpenRechecks(ctx, workspace.ProjectionDB(e.w))
	if err != nil || len(rs) != 2 {
		t.Fatalf("open rechecks = %+v, %v", rs, err)
	}
	for _, r := range rs {
		if !olds[r.ClaimID] {
			t.Errorf("Recheck on %s, want it on the surviving Claim", r.ClaimID)
		}
	}
	if td := e.today(); td.Rechecks != 2 {
		t.Errorf("Rechecks in the next Daily Review = %d", td.Rechecks)
	}

	// (b) Two facts leave the Note: their Claims retire, and a Challenge
	// draws only from the ten left.
	e.write("b.md", factsNote("B", seq(10)...))
	e.rescan()
	retired, _ := e.w.RetiredClaims(ctx)
	if len(retired) != 2 {
		t.Fatalf("retired = %+v", retired)
	}
	if tc := e.topic(); tc.Claims != 10 || tc.Seen != 10 {
		t.Fatalf("after retiring two: %+v", tc)
	}
	again := e.startChallenge(challenge.Level1)
	e.checkDraw(again)
	for _, it := range again.Items {
		if news[it.ClaimID] || slices.ContainsFunc(retired, func(r projection.RetiredClaim) bool { return r.ID == it.ClaimID }) {
			t.Errorf("the run drew %s: superseded or Retired", it.ClaimID)
		}
	}
	// The first run still renders: its Questions moved, none was lost.
	first, err := e.w.ChallengeRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, q := range first.Questions {
		if q.ID != first.Items[i].QuestionID {
			t.Errorf("first run item %d lost its Question", i)
		}
	}
}

// A run that ends after its Claim was matched raises its Recheck on the
// surviving Claim, and a wrong answer whose Claim was purged meanwhile
// raises none.
func TestChallengeEndingAfterAMatchOrAPurge(t *testing.T) {
	ctx := t.Context()
	e := newContEnv(t, map[string]string{"a.md": factsNote("A", seq(10)...)}, true, 1)
	e.review(10, allCorrect)
	run := e.startChallenge(challenge.Level1)
	// Answer all but the last; the first wrong.
	for pos := range 9 {
		e.clock.advance(time.Second)
		resp := right(run.Questions[pos])
		if pos == 0 {
			resp = wrong(run.Questions[pos])
		}
		var err error
		if run, err = e.w.AnswerChallenge(ctx, run.ID, pos, resp); err != nil {
			t.Fatal(err)
		}
	}
	// Meanwhile the Note goes away and its Claims are purged.
	e.remove("a.md")
	e.rescan()
	if n, err := e.w.Purge(ctx, nil, []string{"t"}); err != nil || n != 10 {
		t.Fatalf("purged %d: %v", n, err)
	}
	e.clock.advance(time.Second)
	run, err := e.w.AnswerChallenge(ctx, run.ID, 9, right(run.Questions[9]))
	if err != nil || !run.Finished() || run.Reward == nil {
		t.Fatalf("run = %+v, %v", run.ChallengeRun, err)
	}
	if len(run.Outcome.Rechecks) == 0 {
		t.Fatal("the outcome must still list the missed Question")
	}
	var flags int
	if err := workspace.ProjectionDB(e.w).QueryRowContext(ctx, `SELECT COUNT(*) FROM review_rechecks WHERE source = ?`, workspace.RecheckSourceChallenge).Scan(&flags); err != nil || flags != 0 {
		t.Errorf("%d Rechecks raised on purged Claims (%v)", flags, err)
	}
	if _, err := run.Run(); err != nil {
		t.Errorf("the run no longer replays: %v", err)
	}
}
