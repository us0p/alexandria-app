// Package progress holds the rules of XP and the Streak. It is pure: the
// days and what happened on them come in as values and functions.
package progress

import "github.com/us0p/alexandria-app/internal/review"

// XPPerBlock is the XP a completed Daily Review block earns. A correct
// answer earns nothing by itself.
const XPPerBlock = 20

// DayFacts tells the Streak what happened on a day.
type DayFacts interface {
	// Completed reports whether the user completed at least one exercise
	// on d with at least one real answer: a Daily Review block, a Challenge
	// run played to its end or a Focus Session.
	Completed(d review.Day) bool
	// AnythingDue reports whether the Daily Review of d had anything in it.
	// The Streak asks it only about today, to warn the user.
	AnythingDue(d review.Day) bool
}

// Freezer protects missed days: the workspace passes the days a Streak
// Freeze protected (projection.Economy). NoFreeze protects nothing.
type Freezer interface {
	// Frozen reports whether a Streak Freeze covers the missed day d.
	Frozen(d review.Day) bool
}

// NoFreeze is a Freezer that protects no day.
type NoFreeze struct{}

// Frozen implements Freezer.
func (NoFreeze) Frozen(review.Day) bool { return false }

// Streak is the Streak as of today.
type Streak struct {
	// Days is the number of days counted.
	Days int
	// Today is true when today already counts.
	Today bool
	// AtRisk is true when today does not count yet and there is a Streak to
	// lose or something is due: the Streak breaks at midnight unless an
	// exercise is completed.
	AtRisk bool
}

// ComputeStreak walks back from today to first (the first day the user
// ever used the Daily Review) and counts the consecutive days with a
// completed exercise. Today never breaks the Streak, since it is not over.
// A missed day a Freezer protects neither counts nor breaks it. Any other
// missed day ends it, even one with nothing due (since M12 a Challenge is
// always available).
func ComputeStreak(today, first review.Day, facts DayFacts, freeze Freezer) Streak {
	if freeze == nil {
		freeze = NoFreeze{}
	}
	var s Streak
	if first == "" || today < first {
		s.AtRisk = facts.AnythingDue(today)
		return s
	}
	for d := today; d >= first; d = d.Prev() {
		switch {
		case facts.Completed(d):
			s.Days++
			if d == today {
				s.Today = true
			}
		case d == today:
			s.AtRisk = facts.AnythingDue(d)
		case freeze.Frozen(d):
		default:
			return s
		}
	}
	s.AtRisk = s.AtRisk || (!s.Today && s.Days > 0)
	return s
}
