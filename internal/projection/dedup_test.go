package projection_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

// syncedSource is a merged event log whose devices' events arrive in
// chunks, as a sync tool delivers them. Positions count events per device.
type syncedSource struct {
	arrived map[string][]eventlog.Event
}

func (s *syncedSource) deliver(events ...eventlog.Event) {
	for _, e := range events {
		s.arrived[e.Device] = append(s.arrived[e.Device], e)
	}
}

func (s *syncedSource) ReadSince(from eventlog.Positions) (eventlog.Batch, error) {
	b := eventlog.Batch{Next: eventlog.Positions{}}
	for device, events := range s.arrived {
		done := int(from[device]["f"])
		b.Events = append(b.Events, events[done:]...)
		b.Next[device] = map[string]int64{"f": int64(len(events))}
	}
	eventlog.Sort(b.Events)
	return b, nil
}

// device writes one device's events with an explicit clock.
type device struct {
	t    *testing.T
	name string
	seq  uint64
}

var epoch = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func event[T any](d *device, at int, k eventlog.Kind[T], payload T) eventlog.Event {
	d.t.Helper()
	draft, err := k.Draft(payload)
	if err != nil {
		d.t.Fatal(err)
	}
	d.seq++
	return eventlog.Event{
		ID: fmt.Sprintf("%s-%02d", d.name, d.seq), Device: d.name, Seq: d.seq,
		At: epoch.Add(time.Duration(at) * time.Second), Type: draft.Type, V: draft.V, Data: draft.Data,
	}
}

// extraction is the events one device writes when it extracts a.md@h1:
// its Claims, then the record, one second apart from start.
func extraction(d *device, start int, ids ...string) []eventlog.Event {
	var out []eventlog.Event
	for i, id := range ids {
		out = append(out, event(d, start+i, claims.ExtractedKind, claim(id, "a.md", "h1")))
	}
	rec := claims.NoteExtracted{NotePath: "a.md", NoteID: "id", NoteHash: "h1", Claims: len(ids), ClaimIDs: ids, PromptVersion: 2, Model: d.name}
	return append(out, event(d, start+len(ids), claims.NoteExtractedKind, rec))
}

func openCache(t *testing.T, src cache.Source) *cache.Cache {
	t.Helper()
	c, _, err := cache.Open(t.Context(), cache.Config{
		BaseDir: t.TempDir(), LibraryID: "0194b3a0-0000-7000-8000-000000000001", Source: src,
		Projectors: []cache.Projector{projection.Notes{}, projection.Claims{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// claimState lists every Claim with how it stands, and the extraction
// record of a.md@h1.
func claimState(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT id, COALESCE(superseded_by, ''), COALESCE(supersede_reason, ''), retired_at_ns IS NOT NULL FROM claims ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var (
			id, by, reason string
			retired        bool
		)
		if err := rows.Scan(&id, &by, &reason, &retired); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("%s by=%s %s retired=%v", id, by, reason, retired))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	x, ok, err := projection.Extraction(context.Background(), db, "a.md", "h1")
	if err != nil {
		t.Fatal(err)
	}
	lines = append(lines, fmt.Sprintf("extraction %v model=%s claims=%d", ok, x.Model, x.Claims))
	return strings.Join(lines, "\n")
}

func activeIDs(t *testing.T, db *sql.DB) []string {
	t.Helper()
	got, err := projection.NoteClaims(context.Background(), db, "a.md")
	if err != nil {
		t.Fatal(err)
	}
	active, err := projection.ActiveClaims(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != len(got) {
		t.Errorf("ActiveClaims has %d, NoteClaims %d", len(active), len(got))
	}
	out := ids(got)
	slices.Sort(out)
	return out
}

func TestDuplicateExtractionFromTwoDevicesKeepsTheFirst(t *testing.T) {
	cases := []struct {
		name       string
		aAt, bAt   int // when each device starts extracting
		wantActive []string
		wantModel  string
	}{
		// A's record (t=12) sorts before B's (t=14): A's Claims, shared
		// one included, are active; B's own Claims were applied both
		// before A's record (b1) and after it (b2).
		{"A first", 10, 11, []string{"a1", "shared"}, "dev-a"},
		{"B first", 20, 10, []string{"b1", "b2", "shared"}, "dev-b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
			scan := event(a, 1, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}})
			fromA := append([]eventlog.Event{scan}, extraction(a, c.aAt, "a1", "shared")...)
			fromB := extraction(b, c.bAt, "b1", "shared", "b2")

			// Incremental: each device's events reach the cache in its own
			// sync, A's first, so B's may sort before what was applied.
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
			if got := activeIDs(t, c1.DB()); !slices.Equal(got, c.wantActive) {
				t.Errorf("active = %v, want %v", got, c.wantActive)
			}
			if x, _, _ := projection.Extraction(t.Context(), c1.DB(), "a.md", "h1"); x.Model != c.wantModel {
				t.Errorf("extraction from %s, want %s", x.Model, c.wantModel)
			}

			// Interleaved: every event arrives on its own, in log order.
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

			incremental, interleaved := claimState(t, c1.DB()), claimState(t, c2.DB())
			if _, err := c1.Rebuild(t.Context()); err != nil {
				t.Fatal(err)
			}
			if rebuilt := claimState(t, c1.DB()); rebuilt != incremental || rebuilt != interleaved {
				t.Errorf("states differ\nincremental:\n%s\ninterleaved:\n%s\nrebuilt:\n%s", incremental, interleaved, rebuilt)
			}
			if !strings.Contains(incremental, claims.SupersededDuplicate) {
				t.Errorf("no Claim superseded with a reason:\n%s", incremental)
			}
		})
	}
}

func TestSupersededClaimsAreNotRetiredAgainAndStayOut(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	src := &syncedSource{arrived: map[string][]eventlog.Event{}}
	src.deliver(event(a, 1, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}}))
	src.deliver(extraction(a, 10, "a1")...)
	src.deliver(extraction(b, 11, "b1")...)
	c := openCache(t, src)
	if got := activeIDs(t, c.DB()); !slices.Equal(got, []string{"a1"}) {
		t.Fatalf("active = %v", got)
	}
	// The Note changes: only the active Claim retires.
	src.deliver(event(a, 30, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h2")}}))
	if _, err := c.CatchUp(t.Context()); err != nil {
		t.Fatal(err)
	}
	current, _ := projection.CurrentNotes(t.Context(), c.DB())
	active, _ := projection.ActiveClaims(t.Context(), c.DB())
	if got := claims.Retirements(current, active); len(got) != 1 || got[0].ClaimID != "a1" {
		t.Errorf("retirements = %+v, want only a1", got)
	}
}

func TestLegacyExtractionRecordKeepsClaimsAlreadyApplied(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	src := &syncedSource{arrived: map[string][]eventlog.Event{}}
	src.deliver(event(a, 1, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1")}}))
	src.deliver(event(a, 2, claims.ExtractedKind, claim("a1", "a.md", "h1")))
	src.deliver(event(b, 3, claims.ExtractedKind, claim("b1", "a.md", "h1")))
	src.deliver(event(a, 4, claims.NoteExtractedKind, claims.NoteExtracted{NotePath: "a.md", NoteHash: "h1", Claims: 1}))
	src.deliver(event(b, 5, claims.ExtractedKind, claim("b2", "a.md", "h1")))
	c := openCache(t, src)
	if got := activeIDs(t, c.DB()); !slices.Equal(got, []string{"a1", "b1"}) {
		t.Errorf("active = %v, want the Claims applied before the record", got)
	}
}
