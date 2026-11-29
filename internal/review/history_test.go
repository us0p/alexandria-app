package review_test

import (
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/review"
)

func TestAnythingDue(t *testing.T) {
	loc := time.UTC
	d := review.DayOf(t0, loc) // 2026-11-02
	start := d.Start(loc)
	active := review.Span{From: start.AddDate(0, 0, -30)}
	answered := func(at time.Time) []review.Answer { return []review.Answer{ans("a", at, review.Correct)} }
	reviewedLongAgo := answered(start.AddDate(0, 0, -20)) // first Good: due in a few days, long past
	reviewedYesterday := answered(start.Add(-time.Hour))  // due in days, not today

	for _, tc := range []struct {
		name string
		h    []review.ClaimHistory
		want bool
	}{
		{"no Claims", nil, false},
		{"a Claim not extracted yet", []review.ClaimHistory{{Active: review.Span{From: d.End(loc)}}}, false},
		{"a Claim retired before the day", []review.ClaimHistory{{Active: review.Span{From: active.From, Until: start.Add(-time.Minute)}}}, false},
		{"a Claim waiting to enter review", []review.ClaimHistory{{Active: active}}, true},
		{"a Claim first answered that day was waiting", []review.ClaimHistory{{Active: active, Answers: answered(start.Add(time.Hour))}}, true},
		{"a Claim reviewed yesterday is not due", []review.ClaimHistory{{Active: active, Answers: reviewedYesterday}}, false},
		{"a Claim overdue", []review.ClaimHistory{{Active: active, Answers: reviewedLongAgo}}, true},
		{"an open Recheck", []review.ClaimHistory{{Active: active, Answers: reviewedYesterday, Rechecks: []review.Span{{From: start.Add(-time.Hour)}}}}, true},
		{"a Recheck cleared before the day", []review.ClaimHistory{{Active: active, Answers: reviewedYesterday, Rechecks: []review.Span{{From: start.Add(-2 * time.Hour), Until: start.Add(-time.Hour)}}}}, false},
		// Link items (M8) count like Claims: a day where only a Link item
		// was due had something due.
		{"only a Link item overdue", []review.ClaimHistory{
			{ClaimID: "c1", Active: active, Answers: reviewedYesterday},
			{ClaimID: "link:a>b", Active: active, Answers: reviewedLongAgo},
		}, true},
		{"only a Link item waiting to enter review", []review.ClaimHistory{
			{ClaimID: "c1", Active: active, Answers: reviewedYesterday},
			{ClaimID: "link:a>b", Active: active},
		}, true},
		{"a Link item flagged for Recheck", []review.ClaimHistory{
			{ClaimID: "link:a>b", Active: active, Answers: reviewedYesterday, Rechecks: []review.Span{{From: start.Add(-time.Hour)}}},
		}, true},
		{"a Link item not askable yet", []review.ClaimHistory{{ClaimID: "link:a>b", Active: review.Span{From: d.End(loc)}}}, false},
	} {
		if got := review.AnythingDue(d, loc, tc.h); got != tc.want {
			t.Errorf("%s: AnythingDue = %v, want %v", tc.name, got, tc.want)
		}
	}
}
