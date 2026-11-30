package questions

import (
	"cmp"
	"slices"
)

// Stored is a Question of a pool with what the pool knows about it.
type Stored struct {
	Question
	// Seq orders Questions by when they were generated.
	Seq int
	// Uses counts the answers given to it.
	Uses int
	// Disputes counts the Corrections disputed after it, evidence against
	// its Correctness.
	Disputes int
	// Removed is true when it left the pool (see RemovedLowCorrectness).
	Removed bool
	// Reported is true while a Question Report on it awaits its rewrite:
	// the Question is excluded from sessions but not Retired.
	Reported bool
	// Replaces is the id of the reported Question this one was rewritten
	// from, or "".
	Replaces string
}

// Excluded reports whether the Question takes no part in sessions.
func (s Stored) Excluded() bool { return s.Removed || s.Reported }

// Want is the Question a session needs from a Claim's pool.
type Want struct {
	Format Format
	Tier   Tier
	// Truth, for true/false, asks for a true (or false) statement; nil
	// takes either.
	Truth *bool
	// Last is the Question asked last about the Claim, avoided when the
	// pool has another.
	Last string
}

func (w Want) matches(s Stored) bool {
	if s.Excluded() || s.Format != w.Format || s.Tier != w.Tier {
		return false
	}
	// A multiple-choice Question stored before the filter may still give
	// its answer away by a unit; a new one is generated instead.
	if s.Format == FormatMultipleChoice && SurfaceGiveaway(s.Options) {
		return false
	}
	if w.Truth != nil && (s.Truth == nil || *s.Truth != *w.Truth) {
		return false
	}
	return true
}

// Select picks the Question to ask from a Claim's pool: a usable one of the
// format and tier wanted, other than the last one asked when there is a
// choice, preferring the least disputed, then the least used, then the
// oldest. ok is false when the pool has none and one must be generated.
func Select(pool []Stored, w Want) (q Question, ok bool) {
	var usable []Stored
	for _, s := range pool {
		if w.matches(s) {
			usable = append(usable, s)
		}
	}
	if len(usable) == 0 {
		return Question{}, false
	}
	if len(usable) > 1 {
		usable = slices.DeleteFunc(usable, func(s Stored) bool { return s.ID == w.Last })
	}
	best := slices.MinFunc(usable, func(a, b Stored) int {
		return cmp.Or(cmp.Compare(a.Disputes, b.Disputes), cmp.Compare(a.Uses, b.Uses), cmp.Compare(a.Seq, b.Seq))
	})
	return best.Question, true
}
