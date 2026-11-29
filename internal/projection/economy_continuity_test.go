package projection_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

// How the economy (M9) reads Claim continuity (M7): Mature Claims and
// Topic Levels follow matches, relocations, Retirement and Purge.

func topicNote(path, hash string) library.NoteFacts {
	return library.NoteFacts{Path: path, ID: "id-" + path, Hash: hash, Title: path, Topics: []string{"t"}}
}

// storedLevel is the Topic Level the economy recorded for topic, and the
// best it celebrated.
func storedLevel(t *testing.T, h *reviewHarness, topic string) (level, best int) {
	t.Helper()
	err := h.db().QueryRowContext(t.Context(), `SELECT level, best FROM economy_topic_levels WHERE topic = ?`, topic).Scan(&level, &best)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return level, best
}

func liveLevel(t *testing.T, h *reviewHarness, topic string) projection.TopicLevel {
	t.Helper()
	ls, err := projection.TopicLevels(t.Context(), h.db())
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if l.Topic == topic {
			return l
		}
	}
	return projection.TopicLevel{}
}

func matureClaims(t *testing.T, h *reviewHarness) int {
	t.Helper()
	m, err := projection.Measures(t.Context(), h.db())
	if err != nil {
		t.Fatal(err)
	}
	return m.MatureClaims
}

// mature answers the Claims right on three days far enough apart to make
// them Mature.
func (h *reviewHarness) mature(days [3]string, ids ...string) {
	h.t.Helper()
	for _, d := range days {
		h.at(d, 9)
		h.block(d, ids...)
	}
}

func topicUps(t *testing.T, h *reviewHarness) int {
	t.Helper()
	cs, err := projection.PendingCelebrations(t.Context(), h.db())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range cs {
		if c.Kind == projection.CelebrationTopicLevel {
			n++
		}
	}
	return n
}

func TestTopicLevelsFollowRetirementAndARestoringMatch(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{topicNote("a.md", "h1"), topicNote("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "Recursion needs a base case."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "Slices are views."))
	h.mature([3]string{"2026-11-02", "2026-11-05", "2026-11-12"}, "a1")
	if l, best := storedLevel(t, h, "t"); l != 2 || best != 2 || liveLevel(t, h, "t").Level != 2 {
		t.Fatalf("one of two Mature: stored %d (best %d), live %+v", l, best, liveLevel(t, h, "t"))
	}

	// The Note is deleted: its Claim retires and counts for nothing.
	h.at("2026-11-13", 9)
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md"}})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "a1", Reason: claims.ReasonNoteRemoved})
	if l, _ := storedLevel(t, h, "t"); l != 1 || matureClaims(t, h) != 0 {
		t.Errorf("after the Retirement: stored level %d, Mature %d; want 1 and 0", l, matureClaims(t, h))
	}
	h.checkContinuityRebuild("a Retirement")

	// It is recreated under a new name, and the match restores the old
	// Claim with its Mature card.
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{topicNote("c.md", "h9")}})
	extracted(h, "c.md", "h9", cclaim("n1", "c.md", "h9", "A recursive function needs a base case."))
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "n1", OldClaimID: "a1", Similarity: 0.95, Tier: claims.TierSame})
	live := liveLevel(t, h, "t")
	if live.Claims != 2 || live.Mature != 1 || live.Level != 2 {
		t.Errorf("live = %+v, want the restored Claim once, Mature", live)
	}
	if l, best := storedLevel(t, h, "t"); l != 2 || best != 2 || matureClaims(t, h) != 1 {
		t.Errorf("after the match: stored level %d (best %d), Mature %d", l, best, matureClaims(t, h))
	}
	if n := topicUps(t, h); n != 1 {
		t.Errorf("topic level-ups = %d, want 1: regaining a level is not a new best", n)
	}
	h.checkContinuityRebuild("a restoring match")
}

func TestMergedClaimsCountOnceAndRetiredOrPurgedNotAtAll(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{topicNote("a.md", "h1"), topicNote("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "Slices are views."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "Slices are views over arrays."), cclaim("b2", "b.md", "h1", "Maps are hashed."))
	h.mature([3]string{"2026-11-02", "2026-11-05", "2026-11-12"}, "a1", "b1")
	if n := matureClaims(t, h); n != 2 {
		t.Fatalf("Mature = %d", n)
	}

	// b1 is the same fact as a1 (the user confirms it): one knowledge
	// item, one Mature Claim.
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b1", OldClaimID: "a1", Similarity: 0.85, Tier: claims.TierConfirm})
	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b1", OldClaimID: "a1", Accept: true})
	live := liveLevel(t, h, "t")
	if n := matureClaims(t, h); n != 1 || live.Claims != 2 || live.Mature != 1 {
		t.Errorf("after the merge: Mature %d, live %+v; want 1 of 2", n, live)
	}
	if l, _ := storedLevel(t, h, "t"); l != live.Level {
		t.Errorf("stored level %d, live %d", l, live.Level)
	}
	h.checkContinuityRebuild("a merge")

	// Both Notes go away: Retired, then Purged, the Claims count zero.
	h.at("2026-11-13", 9)
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md", "b.md"}, Notes: []library.NoteFacts{topicNote("c.md", "h1")}})
	extracted(h, "c.md", "h1", cclaim("c1", "c.md", "h1", "Strings are bytes."))
	for _, id := range []string{"a1", "b2"} {
		put(h, claims.RetiredKind, claims.Retired{ClaimID: id, Reason: claims.ReasonNoteRemoved})
	}
	if n, l := matureClaims(t, h), liveLevel(t, h, "t"); n != 0 || l.Claims != 1 || l.Level != 1 {
		t.Errorf("after the Retirement: Mature %d, live %+v", n, l)
	}
	if l, _ := storedLevel(t, h, "t"); l != 1 {
		t.Errorf("stored level %d, want 1", l)
	}
	put(h, claims.PurgedKind, claims.Purged{ClaimIDs: []string{"a1", "b2"}})
	if n, l := matureClaims(t, h), liveLevel(t, h, "t"); n != 0 || l.Claims != 1 {
		t.Errorf("after the Purge: Mature %d, live %+v", n, l)
	}
	h.checkContinuityRebuild("a Purge")
}
