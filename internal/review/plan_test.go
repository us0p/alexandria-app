package review_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/review"
)

var sp = func() *time.Location {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		return time.FixedZone("BRT", -3*3600)
	}
	return loc
}()

func TestDayBoundaryIsLocalMidnight(t *testing.T) {
	// 01:30 UTC is still the previous evening in São Paulo.
	at := time.Date(2026, 11, 3, 1, 30, 0, 0, time.UTC)
	d := review.DayOf(at, sp)
	if d != "2026-11-02" {
		t.Fatalf("DayOf = %s", d)
	}
	if got := d.Start(sp); !got.Equal(time.Date(2026, 11, 2, 0, 0, 0, 0, sp)) {
		t.Errorf("Start = %v", got)
	}
	if got := d.End(sp); !got.Equal(time.Date(2026, 11, 3, 0, 0, 0, 0, sp)) {
		t.Errorf("End = %v", got)
	}
	if d.Next() != "2026-11-03" || d.Prev() != "2026-11-01" || review.Day("2026-03-01").Prev() != "2026-02-28" {
		t.Error("Next/Prev")
	}
	if !review.Day("junk").Start(sp).IsZero() || review.Day("junk").Next() != "junk" {
		t.Error("a malformed day")
	}
}

func claimIDs(items []review.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.ClaimID+":"+string(it.Kind))
	}
	return out
}

func queue(n int) []string {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("q%02d", i))
	}
	return out
}

func TestPlanOrdersDueThenRechecksThenNew(t *testing.T) {
	end := day(1)
	plan := review.Plan(review.PlanInput{
		End: end,
		InReview: []review.InReview{
			{ClaimID: "late", Card: review.Card{Due: day(0).Add(time.Hour)}},
			{ClaimID: "future", Card: review.Card{Due: day(5)}},
			{ClaimID: "early", Card: review.Card{Due: day(-2)}},
			{ClaimID: "flagged", Card: review.Card{Due: day(9)}},
			{ClaimID: "due-and-flagged", Card: review.Card{Due: day(0)}},
		},
		Rechecks:  []string{"flagged", "due-and-flagged"},
		Queue:     []string{"n1", "n2", "early"},
		NewPerDay: 10,
	})
	want := []string{"early:due", "due-and-flagged:due", "late:due", "flagged:recheck", "n1:new", "n2:new"}
	if got := claimIDs(plan); !slices.Equal(got, want) {
		t.Errorf("plan = %v\nwant   %v", got, want)
	}
	if !plan[1].Recheck || !plan[3].Recheck || plan[0].Recheck {
		t.Errorf("recheck flags = %+v", plan)
	}
}

func TestPlanRecheckOfUnreviewedClaimIsNew(t *testing.T) {
	plan := review.Plan(review.PlanInput{End: day(1), Rechecks: []string{"x"}, NewPerDay: 0})
	if len(plan) != 1 || plan[0].Kind != review.KindNew || !plan[0].Recheck {
		t.Errorf("plan = %+v", plan)
	}
}

func TestIntakeLimitAcrossDays(t *testing.T) {
	q := queue(25)
	var reviewed []review.InReview
	var days [][]string
	for d := range 4 {
		introduced := 0
		for pass := range 3 {
			// Several passes in a day: the intake only shrinks as Claims
			// enter review.
			plan := review.Plan(review.PlanInput{End: day(d + 1), InReview: reviewed, Queue: q, IntroducedToday: introduced, NewPerDay: 10})
			var fresh []string
			for _, it := range plan {
				if it.Kind == review.KindNew {
					fresh = append(fresh, it.ClaimID)
				}
			}
			if pass == 0 {
				days = append(days, fresh)
			}
			// Answer three of them: they enter review, due far away.
			n := min(3, len(fresh))
			for _, id := range fresh[:n] {
				reviewed = append(reviewed, review.InReview{ClaimID: id, Card: review.Card{Due: day(100)}})
				q = slices.DeleteFunc(q, func(s string) bool { return s == id })
			}
			introduced += n
		}
	}
	for i, want := range []int{10, 10, 7, 0} {
		if len(days[i]) != want {
			t.Errorf("day %d offers %d new Claims, want %d (%v)", i, len(days[i]), want, days[i])
		}
	}
	if days[0][0] != "q00" || days[1][0] != "q09" {
		t.Errorf("intake does not take the head of the queue: %v / %v", days[0], days[1])
	}
}

func TestIntakeRoomNeverNegative(t *testing.T) {
	if plan := review.Plan(review.PlanInput{End: day(1), Queue: queue(3), IntroducedToday: 12, NewPerDay: 10}); len(plan) != 0 {
		t.Errorf("plan = %+v", plan)
	}
}

func TestBlocks(t *testing.T) {
	for n, want := range map[int]int{0: 0, 1: 1, 9: 1, 10: 1, 11: 2, 25: 3} {
		if got := review.Blocks(n); got != want {
			t.Errorf("Blocks(%d) = %d, want %d", n, got, want)
		}
	}
	items := review.Plan(review.PlanInput{End: day(1), Queue: queue(25), NewPerDay: 25})
	if got := review.NextBlock(items); len(got) != review.BlockSize || got[0].ClaimID != "q00" {
		t.Errorf("NextBlock = %v", claimIDs(got))
	}
	if got := review.NextBlock(items[:3]); len(got) != 3 {
		t.Errorf("NextBlock of 3 = %v", claimIDs(got))
	}
}

func TestLinkIntakeIsSeparateFromClaimIntake(t *testing.T) {
	links := []string{"link:a", "link:b", "link:c", "link:d", "link:e"}
	plan := review.Plan(review.PlanInput{
		End: day(1), Queue: queue(4), NewPerDay: 2, IntroducedToday: 1,
		LinkQueue: links, NewLinksPerDay: 3, LinksIntroducedToday: 1,
		InReview: []review.InReview{{ClaimID: "link:z", Card: review.Card{Due: day(0)}}},
		Rechecks: []string{"link:y"},
	})
	want := []string{"link:z:due", "link:y:new", "q00:new", "link:a:new", "link:b:new"}
	if got := claimIDs(plan); !slices.Equal(got, want) {
		t.Errorf("plan = %v\nwant   %v", got, want)
	}
	// A full Claim intake leaves the Link intake untouched, and the other
	// way round.
	plan = review.Plan(review.PlanInput{End: day(1), Queue: queue(4), NewPerDay: 2, IntroducedToday: 2, LinkQueue: links, NewLinksPerDay: 3})
	if got := claimIDs(plan); !slices.Equal(got, []string{"link:a:new", "link:b:new", "link:c:new"}) {
		t.Errorf("plan with a full Claim intake = %v", got)
	}
	plan = review.Plan(review.PlanInput{End: day(1), Queue: queue(4), NewPerDay: 2, LinkQueue: links, NewLinksPerDay: 3, LinksIntroducedToday: 5})
	if got := claimIDs(plan); !slices.Equal(got, []string{"q00:new", "q01:new"}) {
		t.Errorf("plan with a full Link intake = %v", got)
	}
}
