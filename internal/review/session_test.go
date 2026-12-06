package review_test

import (
	"slices"
	"testing"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"

	"github.com/us0p/alexandria-app/internal/review"
)

// seenCard is a card reviewed daysAgo days before now, with the stability.
func seenCard(id string, now time.Time, daysAgo int, stability float64, lapses uint64) review.InReview {
	last := now.AddDate(0, 0, -daysAgo)
	return review.InReview{ClaimID: id, Card: review.Card{
		State: fsrs.Review, Reps: 3, Lapses: lapses, Stability: stability, Difficulty: 5,
		LastReview: last, Due: now.AddDate(0, 0, 30),
	}}
}

func dueCard(id string, due time.Time) review.InReview {
	return review.InReview{ClaimID: id, Card: review.Card{State: fsrs.Review, Reps: 2, Stability: 3, Difficulty: 5, LastReview: due.AddDate(0, 0, -3), Due: due}}
}

func TestDrawSessionOrderAndCounts(t *testing.T) {
	now := day(5)
	end := day(6)
	inReview := []review.InReview{
		dueCard("d2", day(5).Add(2*time.Hour)),
		dueCard("d1", day(4)),
		seenCard("fresh", now, 1, 40, 0),
		seenCard("old", now, 20, 40, 0),
		seenCard("shaky", now, 2, 2, 4),
	}
	for _, tc := range []struct {
		name   string
		size   int
		queue  []string
		want   []string
		counts [6]int // due, seen, new available; due, seen, new drawn
	}{
		{
			"due, then the weakest seen, then new", 10,
			[]string{"n1", "n2"},
			[]string{"d1:due", "d2:due", "shaky:seen", "old:seen", "fresh:seen", "n1:new", "n2:new"},
			[6]int{2, 3, 2, 2, 3, 2},
		},
		{"the size cuts the draw: due first", 2, []string{"n1"}, []string{"d1:due", "d2:due"}, [6]int{2, 3, 1, 2, 0, 0}},
		{"the size cuts the seen", 3, []string{"n1"}, []string{"d1:due", "d2:due", "shaky:seen"}, [6]int{2, 3, 1, 2, 1, 0}},
		{
			"new items are not capped by a daily limit", 10, queue(8),
			[]string{"d1:due", "d2:due", "shaky:seen", "old:seen", "fresh:seen", "q00:new", "q01:new", "q02:new", "q03:new", "q04:new"},
			[6]int{2, 3, 8, 2, 3, 5},
		},
		{
			"a queued item already in review is not new", 10,
			[]string{"fresh", "n1", "n1"},
			[]string{"d1:due", "d2:due", "shaky:seen", "old:seen", "fresh:seen", "n1:new"},
			[6]int{2, 3, 1, 2, 3, 1},
		},
		{"a size of zero draws nothing", 0, queue(2), nil, [6]int{2, 3, 2, 0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := review.DrawSession(review.SessionInput{End: end, Now: now, Size: tc.size, InReview: inReview, Queue: tc.queue})
			if got := claimIDs(d.Items); !slices.Equal(got, tc.want) {
				t.Errorf("items = %v, want %v", got, tc.want)
			}
			got := [6]int{d.DueAvailable, d.SeenAvailable, d.NewAvailable, d.DueDrawn, d.SeenDrawn, d.NewDrawn}
			if got != tc.counts {
				t.Errorf("counts = %v, want %v", got, tc.counts)
			}
		})
	}
}

func TestDrawSessionEmptyAndTies(t *testing.T) {
	now, end := day(5), day(6)
	if d := review.DrawSession(review.SessionInput{End: end, Now: now, Size: 10}); len(d.Items) != 0 {
		t.Errorf("an empty selection drew %v", d.Items)
	}
	// Equal retention: the lowest stability goes first, then the most
	// lapses, then the id.
	a, b, c := seenCard("a", now, 0, 30, 0), seenCard("b", now, 0, 30, 3), seenCard("c", now, 0, 30, 3)
	d := review.DrawSession(review.SessionInput{End: end, Now: now, Size: 10, InReview: []review.InReview{a, c, b}})
	if got := claimIDs(d.Items); !slices.Equal(got, []string{"b:seen", "c:seen", "a:seen"}) {
		t.Errorf("ties = %v", got)
	}
}

func TestRetrievabilityFallsWithTimeAndRisesWithStability(t *testing.T) {
	now := day(30)
	weak := review.Retrievability(seenCard("x", now, 10, 5, 0).Card, now)
	strong := review.Retrievability(seenCard("x", now, 10, 50, 0).Card, now)
	fresh := review.Retrievability(seenCard("x", now, 0, 5, 0).Card, now)
	if !(weak < strong && weak < fresh) || fresh < 0.99 {
		t.Errorf("retrievability weak=%v strong=%v fresh=%v", weak, strong, fresh)
	}
	if got := review.Retrievability(review.Card{}, now); got != 0 {
		t.Errorf("a new card has %v", got)
	}
}

func TestSessionSizesAndXP(t *testing.T) {
	for n, want := range map[int]bool{0: false, 5: false, 10: true, 20: true, 30: true, 40: false} {
		if review.ValidSessionSize(n) != want {
			t.Errorf("ValidSessionSize(%d) != %v", n, want)
		}
	}
	for _, tc := range []struct{ items, size, want int }{
		{10, 10, 10}, {20, 20, 20}, {30, 30, 30}, // half of the 20 a block of 10 earns
		{5, 10, 5}, {15, 30, 15}, {1, 10, 1}, {0, 10, 0}, {10, 0, 0}, {40, 30, 30},
	} {
		if got := review.SessionXP(20, tc.items, tc.size); got != tc.want {
			t.Errorf("SessionXP(20, %d, %d) = %d, want %d", tc.items, tc.size, got, tc.want)
		}
	}
}

func TestPlanKeepLimitsEveryListAndLeavesTheRestAlone(t *testing.T) {
	in := review.PlanInput{
		End: day(1),
		InReview: []review.InReview{
			{ClaimID: "in-due", Card: review.Card{Due: day(0)}},
			{ClaimID: "out-due", Card: review.Card{Due: day(0)}},
			{ClaimID: "link:in", Card: review.Card{Due: day(0)}},
		},
		Rechecks: []string{"in-rc", "out-rc"},
		Queue:    []string{"out-new1", "in-new1", "in-new2", "in-new3"}, NewPerDay: 2,
		LinkQueue: []string{"link:out-new", "link:in-new"}, NewLinksPerDay: 1,
		Keep: func(id string) bool { return id == "link:in" || id == "link:in-new" || (len(id) > 2 && id[:2] == "in") },
	}
	want := []string{"in-due:due", "link:in:due", "in-rc:new", "in-new1:new", "in-new2:new", "link:in-new:new"}
	if got := claimIDs(review.Plan(in)); !slices.Equal(got, want) {
		t.Errorf("focused plan = %v, want %v", got, want)
	}
	// A nil Keep is the plain plan; a Keep that accepts nothing leaves
	// nothing to ask.
	in.Keep = nil
	if got := review.Plan(in); len(got) != 8 {
		t.Errorf("unfiltered plan has %d items: %v", len(got), claimIDs(got))
	}
	in.Keep = func(string) bool { return false }
	if got := review.Plan(in); len(got) != 0 {
		t.Errorf("a Focus with nothing in it: %v", claimIDs(got))
	}
}
