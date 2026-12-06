package projection_test

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

// claimTables are the Notes and Claims tables.
var claimTables = []string{"notes", "claims", "claim_extractions", "claim_matches", "claim_purges", "claim_note_meta", "contradictions", "ignored_folders"}

// continuityDump renders every projected table: the Notes and Claim tables,
// the review, Note Edit and Challenge ones (dump) and the economy ones.
func continuityDump(t *testing.T, db *sql.DB) string {
	t.Helper()
	var sb strings.Builder
	for _, table := range claimTables {
		fmt.Fprintf(&sb, "## %s\n", table)
		dumpTable(t, db, table, &sb)
	}
	return sb.String() + dump(t, db) + economyState(t, db)
}

func (h *reviewHarness) checkContinuityRebuild(step string) {
	h.t.Helper()
	fresh := h.openCache()
	if got, want := continuityDump(h.t, h.db()), continuityDump(h.t, fresh.DB()); got != want {
		h.t.Fatalf("after %s, incremental != full rebuild:\n--- incremental\n%s\n--- rebuild\n%s", step, got, want)
	}
}

func cclaim(id, path, hash, text string) claims.Claim {
	return claims.Claim{ID: id, NotePath: path, NoteHash: hash, Text: text, Quote: "quote " + id, StartLine: 2, EndLine: 2, PromptVersion: 3}
}

func extracted(h *reviewHarness, path, hash string, cs ...claims.Claim) {
	h.t.Helper()
	var idsOf []string
	for _, c := range cs {
		put(h, claims.ExtractedKind, c)
		idsOf = append(idsOf, c.ID)
	}
	put(h, claims.NoteExtractedKind, claims.NoteExtracted{NotePath: path, NoteHash: hash, Claims: len(cs), ClaimIDs: append([]string{}, idsOf...)})
}

func live(t *testing.T, db *sql.DB) map[string]projection.ClaimState {
	t.Helper()
	ls, err := projection.LiveClaims(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]projection.ClaimState{}
	for _, c := range ls {
		out[c.ID] = c
	}
	return out
}

func answer(h *reviewHarness, claimID, questionID string, v review.Verdict) {
	h.t.Helper()
	block := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: []review.BlockItem{{ClaimID: claimID, QuestionID: questionID, Kind: review.KindNew}}})
	put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 0, ClaimID: claimID, QuestionID: questionID, Kind: review.KindNew, Verdict: v})
}

func TestRevalidationKeepsAndRetiresInTheExtractionRecord(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "Recursion calls itself."), cclaim("a2", "a.md", "h1", "Base cases stop recursion."))
	put(h, questions.GeneratedKind, open("q-a1", "a1"))
	answer(h, "a1", "q-a1", review.Correct)
	before, _ := projection.CardOf(t.Context(), h.db(), "a1")

	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h2")}})
	put(h, claims.ExtractedKind, cclaim("a3", "a.md", "h2", "A new fact."))
	put(h, claims.NoteExtractedKind, claims.NoteExtracted{
		NotePath: "a.md", NoteHash: "h2", Claims: 1, ClaimIDs: []string{"a3"},
		Kept:    []claims.Kept{{ClaimID: "a1", NotePath: "a.md", NoteHash: "h2", StartLine: 5, EndLine: 5, Quote: "quote a1", How: claims.KeptVerbatim}},
		Retired: []claims.Retired{{ClaimID: "a2", Reason: claims.ReasonFailedRevalidation}},
	})
	got, _ := projection.NoteClaims(t.Context(), h.db(), "a.md")
	if !slices.Equal(ids(got), []string{"a1", "a3"}) || got[0].StartLine != 5 || got[0].NoteHash != "h2" {
		t.Fatalf("claims = %+v", got)
	}
	if after, _ := projection.CardOf(t.Context(), h.db(), "a1"); !sameCard(before, after) {
		t.Error("a kept Claim must keep its card")
	}
	ls := live(t, h.db())
	if a2 := ls["a2"]; !a2.Retired || a2.RetireReason != claims.ReasonFailedRevalidation || a2.RetiredHash != "h2" {
		t.Errorf("a2 = %+v", a2)
	}
	h.checkContinuityRebuild("revalidation")

	// A second device's record of the same version changes nothing.
	put(h, claims.NoteExtractedKind, claims.NoteExtracted{
		NotePath: "a.md", NoteHash: "h2", ClaimIDs: []string{},
		Retired: []claims.Retired{{ClaimID: "a1", Reason: claims.ReasonFailedRevalidation}},
	})
	if got, _ := projection.NoteClaims(t.Context(), h.db(), "a.md"); !slices.Equal(ids(got), []string{"a1", "a3"}) {
		t.Errorf("a losing record must not retire: %v", ids(got))
	}
	h.checkContinuityRebuild("a duplicate record")
}

func TestMatchingRestoresARetiredClaimWithItsHistory(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{{Path: "recursion.md", Hash: "h1", Title: "Recursion", Topics: []string{"algorithms"}}}})
	extracted(h, "recursion.md", "h1", cclaim("old", "recursion.md", "h1", "Recursion needs a base case."))
	put(h, questions.GeneratedKind, open("q-old", "old"))
	answer(h, "old", "q-old", review.Correct)
	answer(h, "old", "q-old", review.Wrong)
	history, _ := projection.CardOf(t.Context(), h.db(), "old")

	// The Note is deleted and recreated under a new name.
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"recursion.md"}, Notes: []library.NoteFacts{facts("recursion_v2.md", "h9")}})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "old", Reason: claims.ReasonNoteRemoved})
	retired, _ := projection.RetiredClaims(t.Context(), h.db())
	if len(retired) != 1 || retired[0].ID != "old" || !retired[0].Note.Gone || !slices.Equal(retired[0].Note.Topics, []string{"algorithms"}) ||
		retired[0].Reason != claims.ReasonNoteRemoved || !slices.Equal(retired[0].Questions, []string{"Q q-old"}) {
		t.Fatalf("retired = %+v", retired)
	}
	extracted(h, "recursion_v2.md", "h9", cclaim("new", "recursion_v2.md", "h9", "A recursive function needs a base case."))
	put(h, questions.GeneratedKind, open("q-new", "new"))
	h.checkContinuityRebuild("before matching")

	put(h, claims.MatchingKind, claims.Matching{ClaimID: "new", OldClaimID: "old", Similarity: 0.91, Tier: claims.TierSame, Model: "m"})
	got, _ := projection.NoteClaims(t.Context(), h.db(), "recursion_v2.md")
	if len(got) != 1 || got[0].ID != "old" || got[0].Text != "A recursive function needs a base case." || got[0].NoteHash != "h9" {
		t.Fatalf("claims of the new Note = %+v, want the old Claim restored at the new source", got)
	}
	if card, _ := projection.CardOf(t.Context(), h.db(), "old"); !sameCard(card, history) {
		t.Errorf("the restored Claim lost its card: %+v vs %+v", card, history)
	}
	pool, _ := projection.QuestionPool(t.Context(), h.db(), "old")
	if len(pool) != 2 {
		t.Errorf("pool = %d Questions, want the old and the new Claim's", len(pool))
	}
	if retired, _ := projection.RetiredClaims(t.Context(), h.db()); len(retired) != 0 {
		t.Errorf("a restored Claim leaves the Retired view: %+v", retired)
	}
	if _, ok := live(t, h.db())["new"]; ok {
		t.Error("the new Claim continues as the old one")
	}
	h.checkContinuityRebuild("a restoring match")

	// Rows that arrive later for the new Claim follow it.
	answer(h, "new", "q-new", review.Correct)
	as, _ := projection.ClaimHistories(t.Context(), h.db())
	for _, c := range as {
		if c.ClaimID == "old" && len(c.Answers) != 3 {
			t.Errorf("old has %d answers, want 3", len(c.Answers))
		}
	}
	queue, _ := projection.ReviewQueue(t.Context(), h.db())
	if slices.Contains(queue, "new") {
		t.Error("the matched Claim must not enter review on its own")
	}
	h.checkContinuityRebuild("a late answer")
}

func TestMatchingAnActiveClaimMakesOneKnowledgeItem(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "Slices are views."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "Slices are views over arrays."))
	put(h, questions.GeneratedKind, open("q-b1", "b1"))
	answer(h, "b1", "q-b1", review.Correct)
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b1", OldClaimID: "a1", Similarity: 0.85, Tier: claims.TierSame})
	if got, _ := projection.NoteClaims(t.Context(), h.db(), "a.md"); len(got) != 1 || got[0].Text != "Slices are views." {
		t.Errorf("an active old Claim keeps its own source: %+v", got)
	}
	if card, _ := projection.CardOf(t.Context(), h.db(), "a1"); card.Reps != 1 {
		t.Errorf("the new Claim's answers move to the old one: %+v", card)
	}
	aliases, _ := projection.Aliases(t.Context(), h.db(), "a1")
	if len(aliases) != 1 || aliases[0].ID != "b1" || aliases[0].NotePath != "b.md" {
		t.Errorf("aliases = %+v", aliases)
	}
	// A repeated matching (another device) is ignored.
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b1", OldClaimID: "zzz", Tier: claims.TierNew})
	h.checkContinuityRebuild("an alias")

	// The old Note is removed: the Claim moves to where it was matched.
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md"}})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "a1", Reason: claims.ReasonNoteRemoved})
	if got, _ := projection.NoteClaims(t.Context(), h.db(), "b.md"); len(got) != 1 || got[0].ID != "a1" {
		t.Errorf("claims of b.md = %+v", got)
	}
	h.checkContinuityRebuild("a relocation")
}

func TestConfirmFlowAndPurge(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{{Path: "a.md", Hash: "h1", Title: "A", Topics: []string{"go"}}}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "x"), cclaim("a2", "a.md", "h1", "y"), cclaim("a3", "a.md", "h1", "z"))
	put(h, questions.GeneratedKind, open("q-a3", "a3"))
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md"}, Notes: []library.NoteFacts{facts("b.md", "h2")}})
	for _, id := range []string{"a1", "a2", "a3"} {
		put(h, claims.RetiredKind, claims.Retired{ClaimID: id, Reason: claims.ReasonNoteRemoved})
	}
	extracted(h, "b.md", "h2", cclaim("b1", "b.md", "h2", "x'"), cclaim("b2", "b.md", "h2", "y'"))
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b1", OldClaimID: "a1", Similarity: 0.85, Tier: claims.TierConfirm})
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b2", OldClaimID: "a2", Similarity: 0.92, Tier: claims.TierConfirm, Downgraded: true})
	ps, err := projection.PendingMatches(t.Context(), h.db())
	if err != nil || len(ps) != 2 || ps[0].New.ID != "b1" || ps[0].Old.ID != "a1" || !ps[0].OldRetired || !ps[0].OldNote.Gone || ps[0].OldNote.Title != "A" || !ps[1].Downgraded {
		t.Fatalf("pending = %+v %v", ps, err)
	}
	h.checkContinuityRebuild("proposals")

	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b1", OldClaimID: "a1", Accept: true})
	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b2", OldClaimID: "a2", Accept: false})
	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b2", OldClaimID: "a2", Accept: true}) // already decided
	got, _ := projection.NoteClaims(t.Context(), h.db(), "b.md")
	if !slices.Equal(ids(got), []string{"a1", "b2"}) {
		t.Errorf("claims of b.md = %v, want a1 restored and b2 kept new", ids(got))
	}
	if ps, _ := projection.PendingMatches(t.Context(), h.db()); len(ps) != 0 {
		t.Errorf("pending = %+v", ps)
	}
	h.checkContinuityRebuild("decisions")

	// Purge: only Retired Claims go, with their Questions.
	put(h, claims.PurgedKind, claims.Purged{ClaimIDs: []string{"a3", "a1"}})
	retired, _ := projection.RetiredClaims(t.Context(), h.db())
	if len(retired) != 1 || retired[0].ID != "a2" {
		t.Errorf("retired = %+v", retired)
	}
	if pool, _ := projection.QuestionPool(t.Context(), h.db(), "a3"); len(pool) != 0 {
		t.Errorf("purged Questions = %+v", pool)
	}
	if got, _ := projection.NoteClaims(t.Context(), h.db(), "b.md"); !slices.Equal(ids(got), []string{"a1", "b2"}) {
		t.Errorf("an active Claim is never purged: %v", ids(got))
	}
	put(h, claims.ExtractedKind, cclaim("a3", "a.md", "h1", "z"))
	if _, ok := live(t, h.db())["a3"]; ok {
		t.Error("a purged Claim must not come back")
	}
	h.checkContinuityRebuild("a purge")
}

func TestJudgedPairsAreKeptOnce(t *testing.T) {
	h := newReviewHarness(t)
	j := claims.ContradictionJudged{ClaimA: "a", ClaimB: "b", TextA: "1", TextB: "2", Contradicts: true, Wrong: "a", Explanation: "x"}
	put(h, claims.ContradictionJudgedKind, j)
	j.Contradicts = false
	put(h, claims.ContradictionJudgedKind, j)
	cs, err := projection.Contradictions(t.Context(), h.db())
	if err != nil || len(cs) != 1 || !cs[0].Contradicts || cs[0].Key != j.Key() {
		t.Fatalf("contradictions = %+v %v", cs, err)
	}
	h.checkContinuityRebuild("judged pairs")
}
