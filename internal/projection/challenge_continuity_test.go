package projection_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

// How Timed Challenges (M5) and Claim continuity (M7) meet in the cache.

// TestHarnessDumpsEveryProjectedTable keeps the rebuild checks honest: the
// dumps they compare cover every table the workspace's projectors create.
func TestHarnessDumpsEveryProjectedTable(t *testing.T) {
	h := newReviewHarness(t)
	rows, err := h.db().QueryContext(t.Context(), `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
		AND name NOT IN ('schema_version', 'log_position', 'log_watermark') ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	dumped := slices.Concat(claimTables, reviewTables, challengeTables, linkTables, economyTables, usageTables, rereadTables, doubtTables, chatTables, translationTables)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(dumped, name) {
			t.Errorf("table %s is not compared by the incremental == full rebuild checks", name)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range allProjectors() {
		names = append(names, p.Name())
	}
	for _, want := range []string{"notes", "claims", "review", "note_edits", "challenges", "coins", "links", "economy", "rereads", "translations"} {
		if !slices.Contains(names, want) {
			t.Errorf("projectors = %v, missing %s", names, want)
		}
	}
	// Review moves rows by reading claims: it must come after Claims.
	if slices.Index(names, "review") < slices.Index(names, "claims") {
		t.Errorf("projectors = %v: review must follow claims", names)
	}
	// The economy reads every other table for the same event: it comes last.
	if names[len(names)-1] != "economy" {
		t.Errorf("projectors = %v: economy must come last", names)
	}
}

// seenOf returns the seen Claims and the active Claim count of a Topic.
func seenOf(t *testing.T, h *reviewHarness, topic string) ([]string, int) {
	t.Helper()
	ts, err := projection.ChallengeTopics(t.Context(), h.db())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range ts {
		if tc.Topic == topic {
			return tc.Seen, tc.Claims
		}
	}
	return nil, 0
}

func TestChallengeSeenClaimsFollowTheSurvivingClaim(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "Slices are views."), cclaim("a2", "a.md", "h1", "Maps are hashed."), cclaim("a3", "a.md", "h1", "Strings are bytes."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "Slices are views over arrays."), cclaim("b2", "b.md", "h1", "Maps are hash tables."))
	for _, id := range []string{"a1", "a2", "a3", "b1", "b2"} {
		put(h, questions.GeneratedKind, open("q-"+id, id))
		answer(h, id, "q-"+id, review.Correct)
	}
	if seen, n := seenOf(t, h, "go"); n != 5 || !slices.Equal(seen, []string{"a1", "a2", "a3", "b1", "b2"}) {
		t.Fatalf("before matching: seen %v of %d", seen, n)
	}

	// An automatic match: b1 continues as a1, which carries its answers.
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b1", OldClaimID: "a1", Similarity: 0.95, Tier: claims.TierSame})
	if seen, n := seenOf(t, h, "go"); n != 4 || !slices.Equal(seen, []string{"a1", "a2", "a3", "b2"}) {
		t.Errorf("after a match: seen %v of %d, want the surviving a1 counted once", seen, n)
	}
	h.checkRebuild("an automatic match")

	// A proposed match leaves both until the user accepts it.
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b2", OldClaimID: "a2", Similarity: 0.85, Tier: claims.TierConfirm})
	if seen, _ := seenOf(t, h, "go"); !slices.Contains(seen, "b2") {
		t.Errorf("a pending proposal must not change what is seen: %v", seen)
	}
	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b2", OldClaimID: "a2", Accept: true})
	if seen, n := seenOf(t, h, "go"); n != 3 || !slices.Equal(seen, []string{"a1", "a2", "a3"}) {
		t.Errorf("after accepting: seen %v of %d", seen, n)
	}
	h.checkRebuild("an accepted match")

	// A Retired Claim is never seen, even with answers.
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "a3", Reason: claims.ReasonFailedRevalidation})
	if seen, n := seenOf(t, h, "go"); n != 2 || !slices.Equal(seen, []string{"a1", "a2"}) {
		t.Errorf("after retiring a3: seen %v of %d", seen, n)
	}
	// A Claim matched later to the Retired one restores it, and it is
	// seen again through the history it carries.
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1"), facts("c.md", "h1")}})
	extracted(h, "c.md", "h1", cclaim("c1", "c.md", "h1", "Strings are byte slices."))
	if seen, n := seenOf(t, h, "go"); n != 3 || slices.Contains(seen, "c1") || slices.Contains(seen, "a3") {
		t.Errorf("a new unanswered Claim: seen %v of %d", seen, n)
	}
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "c1", OldClaimID: "a3", Similarity: 0.93, Tier: claims.TierSame})
	if seen, n := seenOf(t, h, "go"); n != 3 || !slices.Equal(seen, []string{"a1", "a2", "a3"}) {
		t.Errorf("after restoring a3: seen %v of %d", seen, n)
	}
	h.checkRebuild("a restoring match")
}

func TestChallengeQuestionsAndRechecksFollowMatches(t *testing.T) {
	h := newReviewHarness(t)
	ctx := t.Context()
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "Slices are views."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "Slices are views over arrays."))
	put(h, questions.GeneratedKind, open("q-a1", "a1"))
	put(h, questions.GeneratedKind, open("q-b1", "b1"))
	answer(h, "b1", "q-b1", review.Correct)

	// A Challenge run over b1 misses it: the run raises a Recheck on b1.
	items := make([]challenge.Item, 10)
	for i := range items {
		items[i] = challenge.Item{ClaimID: "b1", QuestionID: "q-b1"}
	}
	run := put(h, challenge.StartedKind, challenge.Started{Challenge: level1("go"), Items: items, Budget: time.Minute, StartedAt: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC), Seed: 1})
	finish(t, h, run, 0)
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "b1", QuestionID: "q-b1", Source: "challenge"})

	// b1 is matched to a1: its Questions and the Recheck follow a1.
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b1", OldClaimID: "a1", Similarity: 0.95, Tier: claims.TierSame})
	if rs, _ := projection.OpenRechecks(ctx, h.db()); !reflect.DeepEqual(rs, []projection.Recheck{{ClaimID: "a1", QuestionID: "q-b1"}}) {
		t.Errorf("rechecks = %+v, want the Challenge's Recheck on the surviving a1", rs)
	}
	if pool, _ := projection.QuestionPool(ctx, h.db(), "b1"); len(pool) != 0 {
		t.Errorf("the superseded b1 still has Questions to draw: %+v", pool)
	}
	if pool, _ := projection.QuestionPool(ctx, h.db(), "a1"); len(pool) != 2 {
		t.Errorf("pool of a1 = %d Questions, want its own and b1's", len(pool))
	}
	if q, ok, _ := projection.QuestionByID(ctx, h.db(), "q-b1"); !ok || q.ClaimID != "a1" {
		t.Errorf("q-b1 = %+v %v, want it on a1", q, ok)
	}
	h.checkRebuild("a match after a Challenge")

	// A run started before the match ends after it (another device): its
	// Recheck, and a Question generated late, land on a1 too.
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "b1", QuestionID: "q-b1", Source: "challenge"})
	put(h, questions.GeneratedKind, open("q-b1-late", "b1"))
	var stray int
	if err := h.db().QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM review_rechecks WHERE claim_id <> 'a1') + (SELECT COUNT(*) FROM questions WHERE claim_id <> 'a1')`).Scan(&stray); err != nil || stray != 0 {
		t.Errorf("%d rows left on b1 (%v)", stray, err)
	}
	// The run itself keeps what it asked.
	if r, ok, _ := projection.ChallengeRunByID(ctx, h.db(), run); !ok || r.Items[0].ClaimID != "b1" || r.Reward == nil {
		t.Errorf("run = %+v", r)
	}
	h.checkRebuild("late rows for a matched Claim")

	// Removing a.md alone moves a1 to b.md, where it was matched; once
	// both Notes are gone a1 is Retired, and its Recheck is not offered
	// and it is not seen.
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md"}})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "a1", Reason: claims.ReasonNoteRemoved})
	if seen, _ := seenOf(t, h, "go"); !slices.Equal(seen, []string{"a1"}) {
		t.Errorf("a1 moved to b.md: seen = %v", seen)
	}
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"b.md"}})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "a1", Reason: claims.ReasonNoteRemoved})
	if rs, _ := projection.OpenRechecks(ctx, h.db()); len(rs) != 0 {
		t.Errorf("rechecks on a Retired Claim = %+v", rs)
	}
	if seen, _ := seenOf(t, h, "go"); len(seen) != 0 {
		t.Errorf("seen = %v", seen)
	}
	h.checkRebuild("a retired Claim")
}

func TestPurgeKeepsChallengeRunHistory(t *testing.T) {
	h := newReviewHarness(t)
	ctx := t.Context()
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "Slices are views."))
	items := make([]challenge.Item, 10)
	for i := range items {
		id := "q-a1-" + string(rune('a'+i))
		put(h, questions.GeneratedKind, open(id, "a1"))
		items[i] = challenge.Item{ClaimID: "a1", QuestionID: id}
	}
	answer(h, "a1", items[0].QuestionID, review.Correct)
	run := put(h, challenge.StartedKind, challenge.Started{Challenge: level1("go"), Items: items, Budget: time.Minute, StartedAt: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC), Seed: 1})
	reward := finish(t, h, run, 2)
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "a1", QuestionID: items[2].QuestionID, Source: "challenge"})
	before, _, _ := projection.ChallengeRunByID(ctx, h.db(), run)
	progress, _ := projection.ChallengeProgress(ctx, h.db(), challenge.KindTimed, "go")
	coins, _ := projection.CoinBalance(ctx, h.db())

	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md"}})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "a1", Reason: claims.ReasonNoteRemoved})
	put(h, claims.PurgedKind, claims.Purged{ClaimIDs: []string{"a1"}})

	var left int
	if err := h.db().QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM questions) + (SELECT COUNT(*) FROM review_cards) + (SELECT COUNT(*) FROM review_rechecks)`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("purge left %d Questions, cards and Rechecks (%v)", left, err)
	}
	after, ok, err := projection.ChallengeRunByID(ctx, h.db(), run)
	if err != nil || !ok || !reflect.DeepEqual(after, before) {
		t.Fatalf("run after the purge = %+v (%v), want %+v", after, err, before)
	}
	// It replays through the rules from what it recorded.
	live, err := after.Run()
	if err != nil {
		t.Fatal(err)
	}
	if live.Status != challenge.StatusCompleted || live.Combo() != before.Outcome.Combo || *after.Reward != reward {
		t.Errorf("replayed run = %+v, reward %+v", live, *after.Reward)
	}
	if p, _ := projection.ChallengeProgress(ctx, h.db(), challenge.KindTimed, "go"); !reflect.DeepEqual(p, progress) {
		t.Errorf("progress after the purge = %+v, want %+v", p, progress)
	}
	if c, _ := projection.CoinBalance(ctx, h.db()); c != coins {
		t.Errorf("coins after the purge = %d, want %d", c, coins)
	}
	h.checkRebuild("a purge after a Challenge")
}
