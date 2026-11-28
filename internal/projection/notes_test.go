package projection_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { c.t = c.t.Add(time.Second); return c.t }

// harness is a Library log with a cache over it.
type harness struct {
	t     *testing.T
	log   *eventlog.Log
	cache *cache.Cache
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	lib := t.TempDir()
	log, err := eventlog.Open(eventlog.Config{Library: lib, ConfigDir: t.TempDir(), Clock: &fixedClock{t: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	c, _, err := cache.Open(t.Context(), cache.Config{
		BaseDir: t.TempDir(), Library: lib, LibraryID: log.LibraryID(), Source: log,
		Projectors: []cache.Projector{projection.Notes{}, projection.Claims{}, projection.NoteEdits{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return &harness{t: t, log: log, cache: c}
}

func appendEvent[T any](h *harness, k eventlog.Kind[T], payload T) {
	h.t.Helper()
	d, err := k.Draft(payload)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.log.Append(d); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.cache.CatchUp(context.Background()); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) db() *sql.DB { return h.cache.DB() }

func facts(path, hash string) library.NoteFacts {
	return library.NoteFacts{Path: path, ID: "id-" + path, Hash: hash, Size: 10, ModTime: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Title: "T " + path, Topics: []string{"go", "x"}}
}

func paths(t *testing.T, db *sql.DB) []string {
	t.Helper()
	notes, err := projection.CurrentNotes(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range notes {
		out = append(out, n.Path+"@"+n.Hash)
	}
	return out
}

func TestNotesProjectorFollowsAppliedScans(t *testing.T) {
	h := newHarness(t)
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1"), facts("c.md", "h1")}})
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{
		Notes:   []library.NoteFacts{facts("a.md", "h2"), facts("d.md", "h1")},
		Removed: []string{"b.md"},
		Renamed: []library.Rename{{From: "c.md", To: "d.md"}},
	})

	if got, want := paths(t, h.db()), []string{"a.md@h2", "d.md@h1"}; !slices.Equal(got, want) {
		t.Errorf("notes = %v, want %v", got, want)
	}
	notes, _ := projection.CurrentNotes(t.Context(), h.db())
	if n := notes[0]; n.ID != "id-a.md" || n.Title != "T a.md" || !slices.Equal(n.Topics, []string{"go", "x"}) || n.Size != 10 || n.ModTime.IsZero() {
		t.Errorf("facts lost: %+v", n)
	}
}

func TestNotesProjectorRebuildsTheSameState(t *testing.T) {
	h := newHarness(t)
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})
	appendEvent(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"a.md"}})
	before := paths(t, h.db())
	if _, err := h.cache.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	if after := paths(t, h.db()); !slices.Equal(before, after) {
		t.Errorf("rebuild = %v, want %v", after, before)
	}
}
