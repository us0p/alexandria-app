package projection_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
)

// rereadTables are the tables projection.Rereads creates.
var rereadTables = []string{"rereads"}

func openCache2(t *testing.T, src cache.Source) *cache.Cache {
	t.Helper()
	c, _, err := cache.Open(t.Context(), cache.Config{
		BaseDir: t.TempDir(), LibraryID: "0194b3a0-0000-7000-8000-000000000001", Source: src,
		Projectors: []cache.Projector{projection.Notes{}, projection.Claims{}, projection.Rereads{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func added(claimID, path, section string, start int, v review.Verdict, day string) reread.Added {
	return reread.Added{
		Source: reread.Source{Kind: reread.SourceReview}, QuestionID: "q-" + claimID, ClaimID: claimID, NotePath: path,
		Section: section, StartLine: start, EndLine: start + 1, Verdict: v, Prompt: "Q " + claimID, Response: "R " + claimID, Day: day,
	}
}

// listing renders the Reread list, for comparing caches.
func listing(t *testing.T, q projection.Querier) string {
	t.Helper()
	days, err := projection.RereadList(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	var out string
	for _, d := range days {
		out += d.Day + "\n"
		for _, it := range d.Items {
			out += fmt.Sprintf("  %s %q %s %d-%d x%d %s %v\n", it.NotePath, it.Section, it.Verdict, it.StartLine, it.EndLine, it.Count, it.NoteTitle, it.IDs())
		}
	}
	return out
}

func TestRereadProjectionMergesClearsAndFollowsTheNote(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h"), facts("b.md", "h")}})
	id1 := put(h, reread.AddedKind, added("c1", "a.md", "Intro", 3, review.Partial, "2026-11-02"))
	id2 := put(h, reread.AddedKind, added("c2", "a.md", "Intro", 8, review.Wrong, "2026-11-02"))
	put(h, reread.AddedKind, added("c3", "b.md", "", 1, review.Wrong, "2026-11-03"))
	db := h.db()

	days, err := projection.RereadList(t.Context(), db)
	if err != nil || len(days) != 2 || days[0].Day != "2026-11-03" || days[1].Day != "2026-11-02" {
		t.Fatalf("days = %+v, %v", days, err)
	}
	it := days[1].Items[0]
	if len(days[1].Items) != 1 || it.Count != 2 || it.Verdict != review.Wrong || it.StartLine != 3 || it.EndLine != 9 || it.NoteTitle != "T a.md" || it.Section != "Intro" ||
		!slices.Equal(it.IDs(), []string{id1, id2}) {
		t.Fatalf("merged item = %+v", it)
	}
	if got := days[0].Items[0]; got.NoteTitle != "T b.md" || got.Section != "" {
		t.Errorf("item without a heading = %+v", got)
	}

	// The reader's lookup carries the Question and the answer of each.
	of, err := projection.RereadsOfNote(t.Context(), db, "a.md")
	if err != nil || len(of) != 1 || len(of[0].Rereads) != 2 || of[0].Rereads[0].Prompt != "Q c1" || of[0].Rereads[1].Response != "R c2" {
		t.Fatalf("a.md rereads = %+v, %v", of, err)
	}
	if none, _ := projection.RereadsOfNote(t.Context(), db, "zzz.md"); len(none) != 0 {
		t.Errorf("unknown Note has %+v", none)
	}
	h.checkRebuild("adds")

	// A rename keeps the Rereads at the new path.
	put(h, library.ScanAppliedKind, library.ScanApplied{Renamed: []library.Rename{{From: "a.md", To: "z.md"}}, Notes: []library.NoteFacts{facts("z.md", "h")}})
	if of, _ := projection.RereadsOfNote(t.Context(), db, "z.md"); len(of) != 1 || of[0].Count != 2 || of[0].NoteTitle != "T z.md" {
		t.Errorf("after rename: %+v", of)
	}
	if of, _ := projection.RereadsOfNote(t.Context(), db, "a.md"); len(of) != 0 {
		t.Errorf("old path still has %+v", of)
	}

	// Marking clears every merged Reread of the item.
	byID, ok, err := projection.RereadItemByID(t.Context(), db, reread.ItemID("z.md", "Intro"))
	if err != nil || !ok {
		t.Fatalf("item by id: %v %v", ok, err)
	}
	put(h, reread.ClearedKind, reread.Cleared{By: reread.ClearedMarked, RereadIDs: byID.IDs()})
	if _, ok, _ := projection.RereadItemByID(t.Context(), db, byID.ID); ok {
		t.Error("marked item still open")
	}

	// A removed Note takes its Rereads with it.
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"b.md"}})
	if days, _ := projection.RereadList(t.Context(), db); len(days) != 0 {
		t.Errorf("after removal: %+v", days)
	}
	h.checkRebuild("clear and removal")
}

func TestRereadClearedByACorrectAnswerOnlyReachesWhatCameBefore(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h")}})
	put(h, reread.AddedKind, added("c1", "a.md", "S", 1, review.Wrong, "2026-11-02"))
	put(h, reread.AddedKind, added("c2", "a.md", "S", 5, review.Wrong, "2026-11-02"))
	put(h, reread.ClearedKind, reread.Cleared{By: reread.ClearedChallenge, ClaimID: "c1"})
	of, _ := projection.RereadsOfNote(t.Context(), h.db(), "a.md")
	if len(of) != 1 || of[0].Count != 1 || of[0].Rereads[0].ClaimID != "c2" {
		t.Fatalf("after clearing c1: %+v", of)
	}
	if open, _ := projection.HasOpenReread(t.Context(), h.db(), "c1"); open {
		t.Error("c1 still open")
	}
	if open, _ := projection.HasOpenReread(t.Context(), h.db(), "c2"); !open {
		t.Error("c2 not open")
	}
	// A wrong answer to c1 afterwards is a new Reread.
	put(h, reread.AddedKind, added("c1", "a.md", "S", 1, review.Partial, "2026-11-02"))
	if open, _ := projection.HasOpenReread(t.Context(), h.db(), "c1"); !open {
		t.Error("a later Reread of c1 must be open")
	}
	var by string
	if err := h.db().QueryRowContext(t.Context(), `SELECT cleared_by FROM rereads WHERE claim_id = 'c1' AND cleared_at_ns IS NOT NULL`).Scan(&by); err != nil || by != "challenge" {
		t.Errorf("cleared_by = %q, %v", by, err)
	}
	h.checkRebuild("clear by claim")
}

func TestRereadsConvergeAcrossDevicesWhateverTheDeliveryOrder(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	scan := event(a, 1, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h")}})
	fromA := []eventlog.Event{
		scan,
		event(a, 10, reread.AddedKind, added("c1", "a.md", "S", 1, review.Wrong, "2026-11-02")),
		// A answers c2 correctly at 30: clears what is open then.
		event(a, 30, reread.ClearedKind, reread.Cleared{By: reread.ClearedReview, ClaimID: "c2"}),
	}
	fromB := []eventlog.Event{
		event(b, 20, reread.AddedKind, added("c2", "a.md", "S", 5, review.Partial, "2026-11-02")), // cleared by A at 30
		event(b, 40, reread.AddedKind, added("c2", "a.md", "S", 5, review.Wrong, "2026-11-02")),   // after it: stays open
		event(b, 50, reread.ClearedKind, reread.Cleared{By: reread.ClearedMarked, RereadIDs: []string{"dev-a-02"}}),
	}
	all := slices.Concat(fromA, fromB)
	eventlog.Sort(all)

	state := func(name string, deliver func(src *syncedSource, step func())) string {
		src := &syncedSource{arrived: map[string][]eventlog.Event{}}
		c := openCache2(t, src)
		deliver(src, func() {
			if _, err := c.CatchUp(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
		got := listing(t, c.DB())
		if _, err := c.Rebuild(t.Context()); err != nil {
			t.Fatal(err)
		}
		if rebuilt := listing(t, c.DB()); rebuilt != got {
			t.Errorf("%s: incremental != rebuild:\n%s\n%s", name, got, rebuilt)
		}
		return got
	}
	orders := map[string]func(src *syncedSource, step func()){
		"A then B": func(s *syncedSource, step func()) { s.deliver(fromA...); step(); s.deliver(fromB...); step() },
		"B then A": func(s *syncedSource, step func()) { s.deliver(fromB...); step(); s.deliver(fromA...); step() },
		"one by one in log order": func(s *syncedSource, step func()) {
			for _, e := range all {
				s.deliver(e)
				step()
			}
		},
		"all at once": func(s *syncedSource, step func()) { s.deliver(all...); step() },
	}
	var want string
	for name, deliver := range orders {
		got := state(name, deliver)
		if want == "" {
			want = got
		}
		if got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, want)
		}
	}
	// c1 was marked by B; c2's first Reread was cleared by A and its second
	// stayed.
	if want != "2026-11-02\n  a.md \"S\" wrong 5-6 x1 T a.md [dev-b-02]\n" {
		t.Errorf("converged list:\n%s", want)
	}
}

func TestMalformedRereadEventsAreSkipped(t *testing.T) {
	d := &device{t: t, name: "dev"}
	for name, ev := range map[string]eventlog.Event{
		"correct verdict": event(d, 1, reread.AddedKind, added("c", "a.md", "", 1, review.Correct, "2026-11-02")),
		"no Note":         event(d, 2, reread.AddedKind, added("c", "", "", 1, review.Wrong, "2026-11-02")),
		"no day":          event(d, 3, reread.AddedKind, added("c", "a.md", "", 1, review.Wrong, "")),
		"unknown way":     event(d, 4, reread.ClearedKind, reread.Cleared{By: "x", ClaimID: "c"}),
	} {
		src := &syncedSource{arrived: map[string][]eventlog.Event{}}
		c := openCache2(t, src)
		src.deliver(ev)
		if _, err := c.CatchUp(t.Context()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := listing(t, c.DB()); got != "" {
			t.Errorf("%s: projected %q", name, got)
		}
	}
}

func TestRereadProjectionKeepsTheExpectedAnswerAndExplanation(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h")}})
	first := added("c1", "a.md", "Intro", 3, review.Wrong, "2026-11-02")
	first.Expected, first.Explanation = "primeiro esperado", "primeira explicação"
	last := added("c1", "a.md", "Intro", 3, review.Wrong, "2026-11-03")
	last.Expected, last.Explanation = "último esperado", "última explicação"
	put(h, reread.AddedKind, first)
	put(h, reread.AddedKind, last)
	// An event written before these fields existed projects without them.
	put(h, reread.AddedKind, added("c2", "a.md", "Intro", 8, review.Partial, "2026-11-03"))
	of, err := projection.RereadsOfNote(t.Context(), h.db(), "a.md")
	if err != nil || len(of) != 1 || len(of[0].Rereads) != 3 {
		t.Fatalf("rereads = %+v, %v", of, err)
	}
	rs := of[0].Rereads
	if rs[0].Expected != "primeiro esperado" || rs[1].Expected != "último esperado" || rs[1].Explanation != "última explicação" || rs[2].Expected != "" || rs[2].Explanation != "" {
		t.Errorf("rereads = %+v", rs)
	}
	h.checkRebuild("expected and explanation")
}
