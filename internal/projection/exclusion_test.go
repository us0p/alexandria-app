package projection_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

func rulesText(t *testing.T, h *reviewHarness) string {
	t.Helper()
	got, err := projection.ExclusionRules(t.Context(), h.db())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestExclusionRulesLastWriteWinsAcrossBothEventKinds(t *testing.T) {
	h := newReviewHarness(t)
	if got := rulesText(t, h); got != "" {
		t.Fatalf("a fresh Library has rules %q", got)
	}
	// An old Ignored Folders event replays as one anchored line per folder.
	put(h, library.IgnoredFoldersKind, library.IgnoredFolders{Folders: []string{"b", "a", "a/x"}})
	if got := rulesText(t, h); got != "/a/\n/b/" {
		t.Errorf("old event = %q, want /a/ and /b/ (sorted, child dropped)", got)
	}
	put(h, library.ExclusionRulesKind, library.ExclusionRulesSet{Text: "*.excalidraw.md\r\n!keep.md"})
	if got := rulesText(t, h); got != "*.excalidraw.md\n!keep.md" {
		t.Errorf("new event = %q, want it to replace the old one (line endings unified)", got)
	}
	put(h, library.IgnoredFoldersKind, library.IgnoredFolders{Folders: []string{"c"}})
	if got := rulesText(t, h); got != "/c/" {
		t.Errorf("a later old event = %q, want it to win by log order", got)
	}
	put(h, library.ExclusionRulesKind, library.ExclusionRulesSet{})
	if got := rulesText(t, h); got != "" {
		t.Errorf("empty text = %q, want none", got)
	}
	h.checkContinuityRebuild("exclusion rules")
}

func TestRestoringIgnoredClaimsKeepsTheirHistory(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("clippings/a.md", "h1"), facts("notes/b.md", "h1")}})
	extracted(h, "clippings/a.md", "h1", cclaim("a1", "clippings/a.md", "h1", "Copied claim."))
	extracted(h, "notes/b.md", "h1", cclaim("b1", "notes/b.md", "h1", "My claim."))
	put(h, questions.GeneratedKind, open("q-a1", "a1"))
	put(h, questions.GeneratedKind, open("q-b1", "b1"))
	answer(h, "a1", "q-a1", review.Correct)
	answer(h, "a1", "q-a1", review.Wrong)
	history, _ := projection.CardOf(t.Context(), h.db(), "a1")

	put(h, library.ExclusionRulesKind, library.ExclusionRulesSet{Text: "/clippings/"})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "a1", Reason: claims.ReasonExcluded})
	if active, _ := projection.ActiveClaims(t.Context(), h.db()); len(active) != 1 || active[0].ID != "b1" {
		t.Fatalf("active = %+v, want only the Claim outside the folder", active)
	}
	if cards, _ := projection.ReviewCards(t.Context(), h.db()); len(cards) != 0 {
		t.Errorf("review cards = %d, an ignored Claim must not be drawn", len(cards))
	}
	retired, _ := projection.ExcludedRetired(t.Context(), h.db())
	if len(retired) != 1 || retired[0].ID != "a1" {
		t.Fatalf("ignored-retired = %+v", retired)
	}
	h.checkContinuityRebuild("ignored")

	put(h, library.ExclusionRulesKind, library.ExclusionRulesSet{})
	put(h, claims.RestoredKind, claims.Restored{ClaimIDs: []string{"a1"}})
	active, _ := projection.ActiveClaims(t.Context(), h.db())
	if len(active) != 2 {
		t.Fatalf("active = %+v, want both Claims back", active)
	}
	if card, _ := projection.CardOf(t.Context(), h.db(), "a1"); !sameCard(card, history) {
		t.Errorf("the restored Claim lost its card: %+v vs %+v", card, history)
	}
	if pool, _ := projection.QuestionPool(t.Context(), h.db(), "a1"); len(pool) != 1 {
		t.Errorf("pool = %d, want the Claim's Question kept", len(pool))
	}
	if cards, _ := projection.ReviewCards(t.Context(), h.db()); len(cards) != 1 {
		t.Errorf("review cards = %d, want the restored Claim's card back", len(cards))
	}
	h.checkContinuityRebuild("restored")
}

func TestRestoredOnlyTouchesClaimsRetiredByAnIgnoredFolder(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("gone", "a.md", "h1", "One."), cclaim("failed", "a.md", "h1", "Two."), cclaim("live", "a.md", "h1", "Three."))
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "gone", Reason: claims.ReasonNoteRemoved})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "failed", Reason: claims.ReasonFailedRevalidation})
	put(h, claims.RestoredKind, claims.Restored{ClaimIDs: []string{"gone", "failed", "live", "unknown"}})
	got := map[string]bool{}
	for _, c := range live(t, h.db()) {
		got[c.ID] = c.Retired
	}
	if !got["gone"] || !got["failed"] || got["live"] {
		t.Errorf("retired = %v: only a Claim an ignored folder retired may be restored", got)
	}
	h.checkContinuityRebuild("restore of other reasons")
}

func TestIgnoredClaimsFollowTheirNoteWhenItIsRenamed(t *testing.T) {
	tests := []struct {
		name     string
		from, to string
	}{
		{"moved out of the ignored folder", "clippings/a.md", "notes/a.md"},
		{"renamed inside the ignored folder", "clippings/a.md", "clippings/b.md"},
		{"moved into another ignored folder", "clippings/a.md", "refs/a.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newReviewHarness(t)
			put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts(tt.from, "h1")}})
			extracted(h, tt.from, "h1", cclaim("a1", tt.from, "h1", "Claim."))
			put(h, library.ExclusionRulesKind, library.ExclusionRulesSet{Text: "/clippings/"})
			put(h, claims.RetiredKind, claims.Retired{ClaimID: "a1", Reason: claims.ReasonExcluded})
			put(h, library.ScanAppliedKind, library.ScanApplied{
				Removed: []string{tt.from}, Renamed: []library.Rename{{From: tt.from, To: tt.to}}, Notes: []library.NoteFacts{facts(tt.to, "h1")},
			})
			retired, _ := projection.ExcludedRetired(t.Context(), h.db())
			if len(retired) != 1 || retired[0].NotePath != tt.to {
				t.Fatalf("ignored-retired = %+v, want the Claim to follow its Note to %s", retired, tt.to)
			}
			h.checkContinuityRebuild("renamed")
		})
	}
}
