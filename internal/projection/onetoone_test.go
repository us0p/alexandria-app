package projection_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

func offered(t *testing.T, db *sql.DB) []string {
	t.Helper()
	ps, err := projection.PendingMatches(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range ps {
		out = append(out, p.New.ID+"->"+p.Old.ID)
	}
	return out
}

// retiredOld sets up a.md with one Claim, then removes the Note so the
// Claim is Retired, and brings b.md.
func retiredOld(h *reviewHarness) {
	h.t.Helper()
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("old", "a.md", "h1", "A Byte is a group of 8 bits."))
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md"}, Notes: []library.NoteFacts{facts("b.md", "h2")}})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "old", Reason: claims.ReasonNoteRemoved})
}

func confirm(h *reviewHarness, newID string, sim float64) {
	h.t.Helper()
	put(h, claims.MatchingKind, claims.Matching{ClaimID: newID, OldClaimID: "old", Similarity: sim, Tier: claims.TierConfirm})
}

func TestAnOldClaimIsOfferedOnlyToItsBestMatchAndInheritedOnce(t *testing.T) {
	h := newReviewHarness(t)
	retiredOld(h)
	extracted(h, "b.md", "h2",
		cclaim("b1", "b.md", "h2", "x"), cclaim("b2", "b.md", "h2", "y"), cclaim("b3", "b.md", "h2", "z"),
		cclaim("b4", "b.md", "h2", "w"), cclaim("b5", "b.md", "h2", "v"))
	confirm(h, "b1", claims.MatchConfirm+0.02)
	confirm(h, "b2", claims.MatchConfirm+0.06)
	confirm(h, "b3", claims.MatchConfirm+0.06) // ties with b2: the earlier extracted goes first
	confirm(h, "b5", claims.MatchConfirm-0.01) // below the threshold: simply new
	if got := offered(t, h.db()); !slices.Equal(got, []string{"b2->old"}) {
		t.Fatalf("offered = %v, want only the best match", got)
	}
	h.checkContinuityRebuild("competing proposals")

	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b2", OldClaimID: "old", Accept: false})
	if got := offered(t, h.db()); !slices.Equal(got, []string{"b3->old"}) {
		t.Fatalf("after rejecting b2, offered = %v, want the next best", got)
	}
	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b3", OldClaimID: "old", Accept: false})
	if got := offered(t, h.db()); !slices.Equal(got, []string{"b1->old"}) {
		t.Fatalf("after rejecting b3, offered = %v", got)
	}
	h.checkContinuityRebuild("rejections")

	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b1", OldClaimID: "old", Accept: true})
	if got := offered(t, h.db()); len(got) != 0 {
		t.Errorf("offered after accepting = %v", got)
	}
	// An automatic match of another Claim does not inherit it again.
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b4", OldClaimID: "old", Similarity: 0.95, Tier: claims.TierSame})
	if got, _ := projection.NoteClaims(t.Context(), h.db(), "b.md"); !slices.Equal(ids(got), []string{"old", "b2", "b3", "b4", "b5"}) {
		t.Errorf("claims of b.md = %v, want old continuing as b1 and the others new", ids(got))
	}
	ls := live(t, h.db())
	if ls["old"].Text != "x" || !ls["b4"].Matched || !ls["old"].Inherited {
		t.Errorf("old = %+v, b4 = %+v", ls["old"], ls["b4"])
	}
	h.checkContinuityRebuild("an inheritance")

	// Nor does a Claim of a later Note, while the old Claim stays active.
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("b.md", "h2"), facts("c.md", "h3")}})
	extracted(h, "c.md", "h3", cclaim("c1", "c.md", "h3", "x again"))
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "c1", OldClaimID: "old", Similarity: 0.95, Tier: claims.TierSame})
	if _, ok := live(t, h.db())["c1"]; !ok {
		t.Error("an inherited, active Claim must not be inherited again")
	}
	h.checkContinuityRebuild("a second heir refused")

	// Once Retired again (b.md went away), a new Claim may inherit it.
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"b.md"}, Notes: []library.NoteFacts{facts("c.md", "h3"), facts("d.md", "h4")}})
	put(h, claims.RetiredKind, claims.Retired{ClaimID: "old", Reason: claims.ReasonNoteRemoved})
	if ls := live(t, h.db()); !ls["old"].Retired || ls["old"].Inherited {
		t.Fatalf("old = %+v, want Retired and free to inherit", ls["old"])
	}
	extracted(h, "d.md", "h4", cclaim("d1", "d.md", "h4", "x once more"))
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "d1", OldClaimID: "old", Similarity: 0.95, Tier: claims.TierSame})
	if got, _ := projection.NoteClaims(t.Context(), h.db(), "d.md"); !slices.Equal(ids(got), []string{"old"}) {
		t.Errorf("claims of d.md = %v, want old restored", ids(got))
	}
	h.checkContinuityRebuild("a later heir")
}

func TestAnAutomaticMatchClosesTheProposalsForItsOldClaim(t *testing.T) {
	h := newReviewHarness(t)
	retiredOld(h)
	extracted(h, "b.md", "h2", cclaim("b1", "b.md", "h2", "x"), cclaim("b2", "b.md", "h2", "A Byte (B) is a group of 8 bits."))
	confirm(h, "b1", claims.MatchConfirm+0.05)
	if got := offered(t, h.db()); !slices.Equal(got, []string{"b1->old"}) {
		t.Fatalf("offered = %v", got)
	}
	put(h, claims.MatchingKind, claims.Matching{ClaimID: "b2", OldClaimID: "old", Similarity: 0.97, Tier: claims.TierSame})
	if got := offered(t, h.db()); len(got) != 0 {
		t.Errorf("offered = %v, want none: b2 inherited old", got)
	}
	// Accepting the closed proposal (another device saw it open) changes nothing.
	put(h, claims.MatchResolvedKind, claims.MatchResolved{ClaimID: "b1", OldClaimID: "old", Accept: true})
	if got, _ := projection.NoteClaims(t.Context(), h.db(), "b.md"); !slices.Equal(ids(got), []string{"old", "b1"}) {
		t.Errorf("claims of b.md = %v", ids(got))
	}
	if ls := live(t, h.db()); ls["old"].Text != "A Byte (B) is a group of 8 bits." {
		t.Errorf("old = %+v", ls["old"])
	}
	h.checkContinuityRebuild("an automatic match")
}

// continuityState lists every Claim with where it continues and lives.
func continuityState(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT id, note_path, COALESCE(superseded_by, ''), retired_at_ns IS NOT NULL,
		COALESCE(match_tier, ''), COALESCE(inherited_by, '') FROM claims ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var (
			id, path, by, tier, heir string
			retired                  bool
		)
		if err := rows.Scan(&id, &path, &by, &retired, &tier, &heir); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("%s %s by=%s retired=%v tier=%s heir=%s", id, path, by, retired, tier, heir))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

func TestTwoDevicesMatchingTheSameOldClaimKeepTheFirstInLogOrder(t *testing.T) {
	cases := []struct {
		name     string
		aAt, bAt int // when each device extracts its new Note
		winner   string
		winPath  string
		loser    string
		losePath string
	}{
		{"A first", 10, 11, "b1", "b.md", "c1", "c.md"},
		{"B first", 20, 10, "c1", "c.md", "b1", "b.md"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
			old := claim("old", "a.md", "h1")
			fromA := []eventlog.Event{
				event(a, 1, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}}),
				event(a, 2, claims.ExtractedKind, old),
				event(a, 3, claims.NoteExtractedKind, claims.NoteExtracted{NotePath: "a.md", NoteHash: "h1", Claims: 1, ClaimIDs: []string{"old"}}),
				event(a, 4, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md"}, Notes: []library.NoteFacts{facts("b.md", "h2"), facts("c.md", "h3")}}),
				event(a, 5, claims.RetiredKind, claims.Retired{ClaimID: "old", Reason: claims.ReasonNoteRemoved}),
				event(a, c.aAt, claims.ExtractedKind, claim("b1", "b.md", "h2")),
				event(a, c.aAt+1, claims.NoteExtractedKind, claims.NoteExtracted{NotePath: "b.md", NoteHash: "h2", Claims: 1, ClaimIDs: []string{"b1"}}),
				event(a, c.aAt+2, claims.MatchingKind, claims.Matching{ClaimID: "b1", OldClaimID: "old", Similarity: 0.95, Tier: claims.TierSame}),
			}
			fromB := []eventlog.Event{
				event(b, c.bAt, claims.ExtractedKind, claim("c1", "c.md", "h3")),
				event(b, c.bAt+1, claims.NoteExtractedKind, claims.NoteExtracted{NotePath: "c.md", NoteHash: "h3", Claims: 1, ClaimIDs: []string{"c1"}}),
				event(b, c.bAt+2, claims.MatchingKind, claims.Matching{ClaimID: "c1", OldClaimID: "old", Similarity: 0.93, Tier: claims.TierSame}),
			}

			src := &syncedSource{arrived: map[string][]eventlog.Event{}}
			c1 := openCache(t, src)
			src.deliver(fromA...)
			if _, err := c1.CatchUp(t.Context()); err != nil {
				t.Fatal(err)
			}
			src.deliver(fromB...)
			if _, err := c1.CatchUp(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got, _ := projection.NoteClaims(t.Context(), c1.DB(), c.winPath); !slices.Equal(ids(got), []string{"old"}) {
				t.Errorf("claims of %s = %v, want old continuing as %s", c.winPath, ids(got), c.winner)
			}
			if got, _ := projection.NoteClaims(t.Context(), c1.DB(), c.losePath); !slices.Equal(ids(got), []string{c.loser}) {
				t.Errorf("claims of %s = %v, want %s new", c.losePath, ids(got), c.loser)
			}

			all := append(append([]eventlog.Event{}, fromA...), fromB...)
			eventlog.Sort(all)
			src2 := &syncedSource{arrived: map[string][]eventlog.Event{}}
			c2 := openCache(t, src2)
			for _, e := range all {
				src2.deliver(e)
				if _, err := c2.CatchUp(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			incremental, interleaved := continuityState(t, c1.DB()), continuityState(t, c2.DB())
			if _, err := c1.Rebuild(t.Context()); err != nil {
				t.Fatal(err)
			}
			if rebuilt := continuityState(t, c1.DB()); rebuilt != incremental || rebuilt != interleaved {
				t.Errorf("states differ\nincremental:\n%s\ninterleaved:\n%s\nrebuilt:\n%s", incremental, interleaved, rebuilt)
			}
		})
	}
}
