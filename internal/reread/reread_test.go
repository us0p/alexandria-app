package reread_test

import (
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
)

var t0 = time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

func rec(id string, mins int, path, section string, start, end int, v review.Verdict, day string) reread.Record {
	return reread.Record{ID: id, At: t0.Add(time.Duration(mins) * time.Minute), Added: reread.Added{
		Source: reread.Source{Kind: reread.SourceReview}, ClaimID: "c-" + id, NotePath: path, Section: section,
		StartLine: start, EndLine: end, Verdict: v, Day: day,
	}}
}

func TestMergeCollapsesRereadsOfTheSameNoteSection(t *testing.T) {
	challenge := reread.Source{Kind: reread.SourceChallenge, Topic: "go", Level: 2}
	withSource := func(r reread.Record, s reread.Source) reread.Record { r.Source = s; return r }
	for _, tc := range []struct {
		name string
		in   []reread.Record
		want []reread.Item // ID, Count, Verdict, lines, Day, times checked
	}{
		{name: "none"},
		{
			name: "same heading merges and keeps the worst verdict and the latest time",
			in: []reread.Record{
				rec("a", 0, "n.md", "Intro", 3, 4, review.Partial, "2026-11-02"),
				rec("b", 5, "n.md", "Intro", 8, 9, review.Wrong, "2026-11-02"),
				rec("c", 9, "n.md", "Intro", 5, 6, review.Partial, "2026-11-02"),
			},
			want: []reread.Item{{NotePath: "n.md", Section: "Intro", Count: 3, Verdict: review.Wrong, StartLine: 3, EndLine: 9, Day: "2026-11-02", FirstAt: t0, LatestAt: t0.Add(9 * time.Minute)}},
		},
		{
			name: "partial stays partial when nothing is worse",
			in: []reread.Record{
				rec("a", 0, "n.md", "Intro", 3, 4, review.Partial, "2026-11-02"),
				rec("b", 1, "n.md", "Intro", 3, 4, review.Partial, "2026-11-02"),
			},
			want: []reread.Item{{NotePath: "n.md", Section: "Intro", Count: 2, Verdict: review.Partial, StartLine: 3, EndLine: 4, Day: "2026-11-02", FirstAt: t0, LatestAt: t0.Add(time.Minute)}},
		},
		{
			name: "another heading or another Note is another item",
			in: []reread.Record{
				rec("a", 0, "n.md", "Intro", 3, 4, review.Wrong, "2026-11-02"),
				rec("b", 1, "n.md", "Outro", 30, 31, review.Wrong, "2026-11-02"),
				rec("c", 2, "m.md", "Intro", 3, 4, review.Wrong, "2026-11-02"),
			},
			want: []reread.Item{
				{NotePath: "n.md", Section: "Intro", Count: 1, Verdict: review.Wrong, StartLine: 3, EndLine: 4, Day: "2026-11-02", FirstAt: t0, LatestAt: t0},
				{NotePath: "n.md", Section: "Outro", Count: 1, Verdict: review.Wrong, StartLine: 30, EndLine: 31, Day: "2026-11-02", FirstAt: t0.Add(time.Minute), LatestAt: t0.Add(time.Minute)},
				{NotePath: "m.md", Section: "Intro", Count: 1, Verdict: review.Wrong, StartLine: 3, EndLine: 4, Day: "2026-11-02", FirstAt: t0.Add(2 * time.Minute), LatestAt: t0.Add(2 * time.Minute)},
			},
		},
		{
			name: "a Note with no headings merges all its Rereads, and a Link's whole-Note one too",
			in: []reread.Record{
				rec("a", 0, "n.md", "", 3, 4, review.Partial, "2026-11-02"),
				rec("b", 1, "n.md", " ", 0, 0, review.Wrong, "2026-11-02"),
			},
			want: []reread.Item{{NotePath: "n.md", Count: 2, Verdict: review.Wrong, StartLine: 3, EndLine: 4, Day: "2026-11-02", FirstAt: t0, LatestAt: t0.Add(time.Minute)}},
		},
		{
			name: "the day is the one of the first Reread, whatever the input order",
			in: []reread.Record{
				rec("b", 600, "n.md", "Intro", 3, 4, review.Wrong, "2026-11-03"),
				rec("a", 0, "n.md", "Intro", 3, 4, review.Wrong, "2026-11-02"),
			},
			want: []reread.Item{{NotePath: "n.md", Section: "Intro", Count: 2, Verdict: review.Wrong, StartLine: 3, EndLine: 4, Day: "2026-11-02", FirstAt: t0, LatestAt: t0.Add(600 * time.Minute)}},
		},
		{
			name: "sources are listed once each",
			in: []reread.Record{
				rec("a", 0, "n.md", "Intro", 3, 4, review.Wrong, "2026-11-02"),
				withSource(rec("b", 1, "n.md", "Intro", 3, 4, review.Wrong, "2026-11-02"), challenge),
				withSource(rec("c", 2, "n.md", "Intro", 3, 4, review.Wrong, "2026-11-02"), challenge),
			},
			want: []reread.Item{{
				NotePath: "n.md", Section: "Intro", Count: 3, Verdict: review.Wrong, StartLine: 3, EndLine: 4, Day: "2026-11-02", FirstAt: t0, LatestAt: t0.Add(2 * time.Minute),
				Sources: []reread.Source{{Kind: reread.SourceReview}, challenge},
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := reread.Merge(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("items = %d, want %d: %+v", len(got), len(tc.want), got)
			}
			for i, w := range tc.want {
				g := got[i]
				if g.NotePath != w.NotePath || g.Section != w.Section || g.Count != w.Count || g.Verdict != w.Verdict ||
					g.StartLine != w.StartLine || g.EndLine != w.EndLine || g.Day != w.Day || !g.FirstAt.Equal(w.FirstAt) || !g.LatestAt.Equal(w.LatestAt) {
					t.Errorf("item %d = %+v, want %+v", i, g, w)
				}
				if g.ID != reread.ItemID(w.NotePath, w.Section) || len(g.IDs()) != w.Count {
					t.Errorf("item %d id %q / ids %v", i, g.ID, g.IDs())
				}
				if w.Sources != nil && !slices.Equal(g.Sources, w.Sources) {
					t.Errorf("item %d sources = %v, want %v", i, g.Sources, w.Sources)
				}
			}
		})
	}
}

func TestMergeIsTheSameWhateverTheInputOrder(t *testing.T) {
	in := []reread.Record{
		rec("a", 0, "n.md", "Intro", 3, 4, review.Partial, "2026-11-02"),
		rec("b", 1, "n.md", "Intro", 5, 6, review.Wrong, "2026-11-02"),
		rec("c", 2, "m.md", "", 0, 0, review.Wrong, "2026-11-02"),
	}
	rev := slices.Clone(in)
	slices.Reverse(rev)
	a, b := reread.Merge(in), reread.Merge(rev)
	if len(a) != len(b) {
		t.Fatalf("%d vs %d items", len(a), len(b))
	}
	for i := range a {
		if a[i].ID != b[i].ID || !slices.Equal(a[i].IDs(), b[i].IDs()) || a[i].Verdict != b[i].Verdict {
			t.Errorf("item %d differs: %+v vs %+v", i, a[i], b[i])
		}
	}
}

func TestByDayGroupsNewestDayFirstAcrossMidnight(t *testing.T) {
	// 23:50 and 00:10 are minutes apart but on different local days.
	items := reread.Merge([]reread.Record{
		rec("a", 0, "a.md", "", 1, 2, review.Wrong, "2026-11-02"),
		rec("b", 1, "b.md", "", 1, 2, review.Wrong, "2026-11-02"),
		rec("c", 20, "c.md", "", 1, 2, review.Partial, "2026-11-03"),
		rec("d", 21, "a.md", "", 1, 2, review.Wrong, "2026-11-03"), // merges into a.md, which first arrived on the 2nd
	})
	got := reread.ByDay(items)
	if len(got) != 2 || got[0].Day != "2026-11-03" || got[1].Day != "2026-11-02" {
		t.Fatalf("groups = %+v", got)
	}
	if len(got[0].Items) != 1 || got[0].Items[0].NotePath != "c.md" {
		t.Errorf("day 3 = %+v", got[0].Items)
	}
	// Within the 2nd, the item with the latest Reread comes first: a.md was
	// reached again later, though it first arrived before b.md.
	if len(got[1].Items) != 2 || got[1].Items[0].NotePath != "a.md" || got[1].Items[0].Count != 2 || got[1].Items[1].NotePath != "b.md" {
		t.Errorf("day 2 = %+v", got[1].Items)
	}
	if reread.ByDay(nil) != nil {
		t.Error("no items must give no groups")
	}
}

func TestWorse(t *testing.T) {
	for _, tc := range []struct{ a, b, want review.Verdict }{
		{review.Partial, review.Wrong, review.Wrong},
		{review.Wrong, review.Partial, review.Wrong},
		{review.Partial, review.Partial, review.Partial},
		{review.Correct, review.Partial, review.Partial},
		{"", review.Wrong, review.Wrong},
	} {
		if got := reread.Worse(tc.a, tc.b); got != tc.want {
			t.Errorf("Worse(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestClearedByValid(t *testing.T) {
	for by, want := range map[reread.ClearedBy]bool{reread.ClearedMarked: true, reread.ClearedReview: true, reread.ClearedChallenge: true, "": false, "x": false} {
		if by.Valid() != want {
			t.Errorf("%q.Valid() = %v", by, !want)
		}
	}
}
