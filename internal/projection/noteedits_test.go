package projection_test

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
)

var at = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

func proposal(kind noteedit.Kind, path, before, after string) noteedit.Edit {
	return noteedit.NewEdit(kind, path, "porque sim", []byte(before), []byte(after), at)
}

func states(t *testing.T, db *sql.DB) string {
	t.Helper()
	all, err := projection.NoteEditsIn(t.Context(), db, projection.EditPending, projection.EditConflict, projection.EditApplied, projection.EditDismissed)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range all {
		fmt.Fprintf(&b, "%s %s %s %s\n", e.Path, e.Kind, e.State, e.Patch.To[:8])
	}
	files, err := projection.HistoryFiles(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		h, err := projection.History(t.Context(), db, f.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range h {
			fmt.Fprintf(&b, "history %s %s %s reverted=%v resolved=%v\n", e.Path, e.Kind, e.Patch.To[:8], e.RevertedBy != "", e.Resolved)
		}
	}
	return b.String()
}

func TestNoteEditsProjector(t *testing.T) {
	h := newHarness(t)
	id := proposal(noteedit.KindAddID, "a.md", "# A\n", "---\nid: a\n---\n# A\n")
	link := proposal(noteedit.KindUpdateLinks, "b.md", "[x](x.md)\n", "[x](y.md)\n")
	corr := proposal(noteedit.KindCorrection, "c.md", "wrong\n", "right\n")
	corr.ClaimID, corr.Comment = "c1", "está errado"
	for _, e := range []noteedit.Edit{id, link, corr, id} { // a duplicate proposal is ignored
		appendEvent(h, noteedit.ProposedKind, e)
	}
	pending, conflicts, err := projection.EditCounts(t.Context(), h.db())
	if err != nil || pending != 3 || conflicts != 0 {
		t.Fatalf("counts = %d, %d, %v", pending, conflicts, err)
	}
	got, ok, err := projection.NoteEdit(t.Context(), h.db(), corr.ID)
	if err != nil || !ok || got.State != projection.EditPending || got.ClaimID != "c1" || got.Comment != "está errado" ||
		got.Patch.To != corr.Patch.To || len(got.Patch.Hunks) != 1 || got.ProposedAt.IsZero() {
		t.Fatalf("edit = %+v, %v, %v", got, ok, err)
	}

	// Approving: id applies, the link edit conflicts, the correction is
	// postponed (nothing happens to it).
	written := noteedit.ApplyEdits([]byte("# A\n"), []noteedit.Edit{id}).Applied[0]
	appendEvent(h, noteedit.AppliedKind, written)
	appendEvent(h, noteedit.AppliedKind, written) // recorded once
	appendEvent(h, noteedit.ConflictedKind, noteedit.Conflicted{EditID: link.ID, Path: "b.md", FileHash: "x"})
	pending, conflicts, _ = projection.EditCounts(t.Context(), h.db())
	if pending != 1 || conflicts != 1 {
		t.Errorf("counts after approval = %d pending, %d conflicts", pending, conflicts)
	}

	// Reverting the id edit marks the entry.
	rev := noteedit.Revert(written, at)
	appendEvent(h, noteedit.ProposedKind, rev)
	if pending, _, _ := projection.EditCounts(t.Context(), h.db()); pending != 1 {
		t.Errorf("a revert must not count as pending Change Review: %d", pending)
	}
	appendEvent(h, noteedit.AppliedKind, noteedit.ApplyRevert([]byte("---\nid: a\n---\n# A\n"), rev).Applied[0])
	entry, ok, _ := projection.HistoryOf(t.Context(), h.db(), id.ID)
	if !ok || entry.RevertedBy != rev.ID || entry.Kind != noteedit.KindAddID {
		t.Errorf("history entry = %+v", entry)
	}
	hist, _ := projection.History(t.Context(), h.db(), "a.md")
	if len(hist) != 2 || hist[0].EditID != rev.ID {
		t.Errorf("history = %+v, want the revert first", hist)
	}

	// The conflict is resolved, the correction dismissed.
	appendEvent(h, noteedit.AppliedKind, link.Resolved([]byte("[x](x.md) mine\n"), []byte("[x](y.md) mine\n")))
	appendEvent(h, noteedit.DismissedKind, noteedit.Dismissed{EditID: corr.ID, Reason: noteedit.DismissByUser})
	if pending, conflicts, _ := projection.EditCounts(t.Context(), h.db()); pending != 0 || conflicts != 0 {
		t.Errorf("counts at the end = %d, %d", pending, conflicts)
	}
	// A dismissed edit cannot come back as a conflict.
	appendEvent(h, noteedit.ConflictedKind, noteedit.Conflicted{EditID: corr.ID})
	if got, _, _ := projection.NoteEdit(t.Context(), h.db(), corr.ID); got.State != projection.EditDismissed {
		t.Errorf("state = %s", got.State)
	}

	files, _ := projection.HistoryFiles(t.Context(), h.db())
	if len(files) != 2 {
		t.Errorf("history files = %+v", files)
	}

	before := states(t, h.db())
	if _, err := h.cache.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	if after := states(t, h.db()); after != before {
		t.Errorf("rebuild differs\nincremental:\n%s\nrebuilt:\n%s", before, after)
	}
	if !strings.Contains(before, "history b.md update-links") || !strings.Contains(before, "resolved=true") {
		t.Errorf("state:\n%s", before)
	}
}

func TestRenamedNoteTakesItsEditsAndHistory(t *testing.T) {
	h := newHarness(t)
	e := proposal(noteedit.KindAddID, "old.md", "a\n", "b\n")
	done := proposal(noteedit.KindCorrection, "old.md", "x\n", "y\n")
	appendEvent(h, noteedit.ProposedKind, e)
	appendEvent(h, noteedit.ProposedKind, done)
	appendEvent(h, noteedit.AppliedKind, noteedit.ApplyEdits([]byte("x\n"), []noteedit.Edit{done}).Applied[0])
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{Renamed: []library.Rename{{From: "old.md", To: "new.md"}}})

	pending, _ := projection.NoteEditsIn(t.Context(), h.db(), projection.EditPending)
	if len(pending) != 1 || pending[0].Path != "new.md" {
		t.Errorf("pending = %+v", pending)
	}
	if hist, _ := projection.History(t.Context(), h.db(), "new.md"); len(hist) != 1 {
		t.Errorf("history at the new path = %+v", hist)
	}
}

func TestClaimByID(t *testing.T) {
	h := newHarness(t)
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}})
	appendEvent(h, claims.ExtractedKind, claim("c1", "a.md", "h1"))
	got, ok, err := projection.ClaimByID(t.Context(), h.db(), "c1")
	if err != nil || !ok || got.Text != "t c1" || got.StartLine != 3 || got.Inactive {
		t.Errorf("claim = %+v, %v, %v", got, ok, err)
	}
	if _, ok, _ := projection.ClaimByID(t.Context(), h.db(), "nope"); ok {
		t.Error("unknown claim found")
	}
}
