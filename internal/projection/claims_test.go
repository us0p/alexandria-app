package projection_test

import (
	"slices"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/projection"
)

func claim(id, path, hash string) claims.Claim {
	return claims.Claim{ID: id, NotePath: path, NoteID: "id", NoteHash: hash, Text: "t " + id, Quote: "q " + id, StartLine: 3, EndLine: 4, Section: "S", PromptVersion: 1, Model: "m"}
}

func ids(cs []claims.Claim) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

func TestClaimsProjector(t *testing.T) {
	h := newHarness(t)
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})

	pending, err := projection.PendingExtractions(t.Context(), h.db())
	if err != nil || len(pending) != 2 {
		t.Fatalf("pending = %+v, %v; want both Notes", pending, err)
	}

	appendEvent(h, claims.ExtractedKind, claim("c2", "a.md", "h1"))
	appendEvent(h, claims.ExtractedKind, claim("c1", "a.md", "h1"))
	appendEvent(h, claims.ExtractedKind, claim("c1", "a.md", "h1")) // a duplicate is ignored
	appendEvent(h, claims.NoteExtractedKind, claims.NoteExtracted{NotePath: "a.md", NoteHash: "h1", NoteID: "id", Claims: 2, Dropped: 1, Drops: map[string]int{claims.DropUnsupported: 1}, PromptVersion: 1, Model: "m", Usage: llm.Usage{Input: 10, Output: 5, Total: 15}})

	got, err := projection.NoteClaims(t.Context(), h.db(), "a.md")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids(got), []string{"c2", "c1"}) {
		t.Errorf("claims = %v, want extraction order c2, c1", ids(got))
	}
	if c := got[0]; c.Text != "t c2" || c.Quote != "q c2" || c.Section != "S" || c.StartLine != 3 || c.EndLine != 4 || c.Model != "m" || c.PromptVersion != 1 || c.NoteHash != "h1" {
		t.Errorf("claim = %+v", c)
	}
	x, ok, err := projection.Extraction(t.Context(), h.db(), "a.md", "h1")
	if err != nil || !ok || x.Claims != 2 || x.Dropped != 1 || x.Drops[claims.DropUnsupported] != 1 || x.Usage.Total != 15 {
		t.Errorf("extraction = %+v %v %v", x, ok, err)
	}
	if _, ok, _ := projection.Extraction(t.Context(), h.db(), "b.md", "h1"); ok {
		t.Error("b.md has no extraction yet")
	}
	pending, _ = projection.PendingExtractions(t.Context(), h.db())
	if len(pending) != 1 || pending[0].Path != "b.md" {
		t.Errorf("pending = %+v, want b.md", pending)
	}

	appendEvent(h, claims.RetiredKind, claims.Retired{ClaimID: "c1", Reason: claims.ReasonNoteChanged})
	got, _ = projection.NoteClaims(t.Context(), h.db(), "a.md")
	if !slices.Equal(ids(got), []string{"c2"}) {
		t.Errorf("after retiring c1: %v", ids(got))
	}
	active, _ := projection.ActiveClaims(t.Context(), h.db())
	if len(active) != 1 || active[0] != (claims.Active{ID: "c2", NotePath: "a.md", NoteHash: "h1"}) {
		t.Errorf("active = %+v", active)
	}
}

func TestRenamedNoteKeepsItsClaims(t *testing.T) {
	h := newHarness(t)
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("old.md", "h1")}})
	appendEvent(h, claims.ExtractedKind, claim("c1", "old.md", "h1"))
	appendEvent(h, claims.NoteExtractedKind, claims.NoteExtracted{NotePath: "old.md", NoteHash: "h1", Claims: 1})
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{
		Notes:   []library.NoteFacts{facts("new.md", "h1")},
		Renamed: []library.Rename{{ID: "id", From: "old.md", To: "new.md"}},
	})

	got, _ := projection.NoteClaims(t.Context(), h.db(), "new.md")
	if !slices.Equal(ids(got), []string{"c1"}) {
		t.Errorf("claims of new.md = %v, want c1", ids(got))
	}
	if pending, _ := projection.PendingExtractions(t.Context(), h.db()); len(pending) != 0 {
		t.Errorf("a renamed, unchanged Note is pending again: %+v", pending)
	}
	if _, err := h.cache.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := projection.NoteClaims(t.Context(), h.db(), "new.md"); len(got) != 1 {
		t.Errorf("after rebuild: %v", ids(got))
	}
}
