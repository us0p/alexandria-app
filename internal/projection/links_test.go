package projection_test

import (
	"slices"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

// linkTables are the tables projection.Links creates.
var linkTables = []string{"link_items", "link_relations"}

func knowledgeIDs(t *testing.T, h *reviewHarness) []string {
	t.Helper()
	ls, err := projection.KnowledgeLinks(t.Context(), h.db())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range ls {
		out = append(out, l.Source+">"+l.Target)
	}
	return out
}

func linked(h *reviewHarness, source, target string, typ library.LinkType) string {
	h.t.Helper()
	id := links.NewItemID(source, "", target, "")
	put(h, links.RecordedKind, links.Recorded{ItemID: id, Source: source, Target: target, Type: typ})
	return id
}

func TestLinkItemIsKnowledgeOnlyWhenBothNotesHaveClaims(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1"), facts("c.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "A."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "B."))
	linked(h, "a.md", "b.md", library.LinkDependsOn)
	linked(h, "a.md", "c.md", library.LinkUntyped)
	if got := knowledgeIDs(t, h); !slices.Equal(got, []string{"a.md>b.md"}) {
		t.Fatalf("knowledge = %v, want only the Link whose Notes both have Claims", got)
	}
	extracted(h, "c.md", "h1", cclaim("c1", "c.md", "h1", "C."))
	if got := knowledgeIDs(t, h); !slices.Equal(got, []string{"a.md>b.md", "a.md>c.md"}) {
		t.Fatalf("knowledge = %v after c.md got a Claim", got)
	}
	// The untyped one is not askable until its relation is inferred.
	q, err := projection.LinkQueue(t.Context(), h.db())
	if err != nil || len(q) != 1 || q[0] != links.NewItemID("a.md", "", "b.md", "") {
		t.Fatalf("queue = %v, %v", q, err)
	}
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "b1", Reason: claims.ReasonFailedRevalidation})
	if got := knowledgeIDs(t, h); !slices.Equal(got, []string{"a.md>c.md"}) {
		t.Fatalf("knowledge = %v after b.md lost its only Claim", got)
	}
	h.checkRebuild("eligibility")
}

func TestLinkItemFollowsRenamesAndKeepsHistoryWhenRetired(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "A."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "B."))
	id := linked(h, "a.md", "b.md", library.LinkExpands)
	qn := links.Open(links.Subject{ItemID: id, Source: "A", Target: "B", Relation: links.RelationExpands}, questions.TierDefinition)
	put(h, questions.GeneratedKind, qn)
	answer(h, id, qn.ID, review.Correct)

	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("z/b2.md", "h1")}, Renamed: []library.Rename{{From: "b.md", To: "z/b2.md"}}})
	l, ok, err := projection.LinkByID(t.Context(), h.db(), id)
	if err != nil || !ok || l.Target != "z/b2.md" || !l.Seen || !l.Knowledge {
		t.Fatalf("after rename: %+v %v %v", l, ok, err)
	}
	put(h, links.RetiredKind, links.Retired{ItemID: id, Reason: links.ReasonLinkRemoved})
	if _, ok, _ := projection.LinkByID(t.Context(), h.db(), id); ok {
		t.Fatal("a Retired item is still active")
	}
	recorded, _ := projection.RecordedLinks(t.Context(), h.db())
	if len(recorded) != 1 || !recorded[0].Retired {
		t.Fatalf("recorded = %+v, want the Retired item kept", recorded)
	}
	card, _ := projection.CardOf(t.Context(), h.db(), id)
	if card.Reps == 0 {
		t.Error("the Retired item lost its card")
	}
	// The Link comes back: same item, same card.
	put(h, links.RecordedKind, links.Recorded{ItemID: id, Source: "a.md", Target: "z/b2.md", Type: library.LinkExpands})
	if l, ok, _ := projection.LinkByID(t.Context(), h.db(), id); !ok || !l.Seen {
		t.Fatalf("revived = %+v %v", l, ok)
	}
	h.checkRebuild("rename and retirement")
}

func TestInferredRelationIsCurrentOnlyForTheNoteVersions(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "A."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "B."))
	id := linked(h, "a.md", "b.md", library.LinkUntyped)
	pending, _ := projection.PendingRelations(t.Context(), h.db())
	if len(pending) != 1 {
		t.Fatalf("pending = %+v", pending)
	}
	put(h, links.InferredKind, links.Inferred{ItemID: id, SourceHash: "h1", TargetHash: "h1", Relation: links.RelationExampleOf, Rationale: "A é um caso de B."})
	// A second inference of the same versions (another device) is ignored.
	put(h, links.InferredKind, links.Inferred{ItemID: id, SourceHash: "h1", TargetHash: "h1", Relation: links.RelationContrasts, Rationale: "x"})
	l, _, _ := projection.LinkByID(t.Context(), h.db(), id)
	if l.Relation != links.RelationExampleOf || !l.Current || !l.Inferred || !l.Askable() {
		t.Fatalf("item = %+v", l)
	}
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("b.md", "h2")}})
	l, _, _ = projection.LinkByID(t.Context(), h.db(), id)
	if l.Current || l.Relation != links.RelationExampleOf {
		t.Fatalf("after b.md changed: %+v, want the old relation kept but due for inference", l)
	}
	put(h, links.InferredKind, links.Inferred{ItemID: id, SourceHash: "h1", TargetHash: "h2", Relation: links.RelationDependsOn, Rationale: "A precisa de B."})
	l, _, _ = projection.LinkByID(t.Context(), h.db(), id)
	if !l.Current || l.Relation != links.RelationDependsOn {
		t.Fatalf("after re-inference: %+v", l)
	}
	// A typed Link carries its relation and is never pending.
	typed := linked(h, "b.md", "a.md", library.LinkContrasts)
	tl, _, _ := projection.LinkByID(t.Context(), h.db(), typed)
	if tl.Relation != links.RelationContrasts || tl.Inferred || !tl.Current {
		t.Fatalf("typed = %+v", tl)
	}
	h.checkRebuild("inference")
}

func TestLinkIntakeCountsApartFromClaims(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "A."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "B."))
	id := linked(h, "a.md", "b.md", library.LinkExpands)
	put(h, questions.GeneratedKind, open("q-a1", "a1"))
	answer(h, "a1", "q-a1", review.Correct)
	answer(h, id, "q-l", review.Wrong)
	claimsToday, _ := projection.IntroducedOn(t.Context(), h.db(), "2026-11-02")
	linksToday, _ := projection.LinksIntroducedOn(t.Context(), h.db(), "2026-11-02")
	if claimsToday != 1 || linksToday != 1 {
		t.Fatalf("introduced: %d Claims, %d Links", claimsToday, linksToday)
	}
	cards, _ := projection.LinkCards(t.Context(), h.db())
	if len(cards) != 1 || cards[0].ClaimID != id {
		t.Fatalf("link cards = %+v", cards)
	}
	claimCards, _ := projection.ReviewCards(t.Context(), h.db())
	if len(claimCards) != 1 || claimCards[0].ClaimID != "a1" {
		t.Fatalf("claim cards = %+v, want the Link card apart", claimCards)
	}
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: id, QuestionID: "q-l", Source: "challenge"})
	rs, _ := projection.OpenLinkRechecks(t.Context(), h.db())
	if len(rs) != 1 || rs[0].ClaimID != id {
		t.Fatalf("link rechecks = %+v", rs)
	}
	tops, _ := projection.ConnectionTopics(t.Context(), h.db())
	if len(tops) != 2 || tops[0].Topic != "go" || !slices.Equal(tops[0].Seen(), []string{id}) {
		t.Fatalf("connection topics = %+v", tops)
	}
	h.checkRebuild("intake")
}
