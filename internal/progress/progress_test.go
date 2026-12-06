package progress_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/review"
)

// days scripts what happened: "c" completed an exercise, "-" nothing due
// and nothing done, "m" something due and missed. The last letter is today.
type days struct {
	first review.Day
	kinds string
}

func (d days) at(day review.Day) byte {
	i := 0
	for x := d.first; x < day; x = x.Next() {
		i++
	}
	return d.kinds[i]
}

func (d days) Completed(day review.Day) bool   { return d.at(day) == 'c' }
func (d days) AnythingDue(day review.Day) bool { return d.at(day) != '-' }

func (d days) today() review.Day {
	t := d.first
	for range len(d.kinds) - 1 {
		t = t.Next()
	}
	return t
}

type freezeOn map[review.Day]bool

func (f freezeOn) Frozen(d review.Day) bool { return f[d] }

func TestStreak(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kinds  string
		days   int
		today  bool
		atRisk bool
	}{
		{"first day, block done", "c", 1, true, false},
		{"first day, nothing done yet", "m", 0, false, true},
		{"three days in a row", "ccc", 3, true, false},
		{"today pending keeps the streak", "ccm", 2, false, true},
		{"today with nothing due is still at risk", "cc-", 2, false, true},
		{"a day with nothing due and nothing done breaks it", "c-c", 1, true, false},
		{"several days with nothing due break it", "c---c", 1, true, false},
		{"nothing done and nothing due, no Streak, no risk", "-", 0, false, false},
		{"a missed day breaks it", "cmcc", 2, true, false},
		{"a missed yesterday leaves only today", "ccmc", 1, true, false},
		{"missed yesterday and today pending", "ccmm", 0, false, true},
	} {
		d := days{first: "2026-11-01", kinds: tc.kinds}
		s := progress.ComputeStreak(d.today(), d.first, d, nil)
		if s.Days != tc.days || s.Today != tc.today || s.AtRisk != tc.atRisk {
			t.Errorf("%s (%s): %+v, want days=%d today=%v atRisk=%v", tc.name, tc.kinds, s, tc.days, tc.today, tc.atRisk)
		}
	}
}

func TestStreakFreezeSeam(t *testing.T) {
	d := days{first: "2026-11-01", kinds: "cmc"}
	if s := progress.ComputeStreak(d.today(), d.first, d, progress.NoFreeze{}); s.Days != 1 {
		t.Errorf("without a freeze: %+v", s)
	}
	if s := progress.ComputeStreak(d.today(), d.first, d, freezeOn{"2026-11-02": true}); s.Days != 2 {
		t.Errorf("with a freeze on the missed day: %+v", s)
	}
}

func TestStreakFreezeCoversADayWithNothingDue(t *testing.T) {
	d := days{first: "2026-11-01", kinds: "c-c"}
	if s := progress.ComputeStreak(d.today(), d.first, d, freezeOn{"2026-11-02": true}); s.Days != 2 {
		t.Errorf("a Freeze covers a day with nothing due: %+v", s)
	}
}

func TestStreakBeforeAnyBlock(t *testing.T) {
	d := days{first: "2026-11-01", kinds: "m"}
	if s := progress.ComputeStreak("2026-11-01", "", d, nil); s.Days != 0 || !s.AtRisk {
		t.Errorf("%+v", s)
	}
}
