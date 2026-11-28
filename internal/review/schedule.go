package review

import (
	"slices"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"
)

// Card is a Claim's FSRS card.
type Card = fsrs.Card

// MatureStability is the stability, in days, from which a Claim is a Mature
// Claim: spaced repetition schedules it weeks apart.
const MatureStability = 21

// youngStability separates a Claim still being learned from one that holds
// for a week or more.
const youngStability = 7

// Level is a Claim's Knowledge Level, from its FSRS card.
type Level int

// The Knowledge Levels.
const (
	// LevelNew: no answer counts yet.
	LevelNew Level = iota
	// LevelLearning: stability under a week.
	LevelLearning
	// LevelYoung: stability from a week up to MatureStability.
	LevelYoung
	// LevelMature: a Mature Claim.
	LevelMature
)

// String names the level in Portuguese, for the UI.
func (l Level) String() string {
	switch l {
	case LevelLearning:
		return "aprendendo"
	case LevelYoung:
		return "consolidando"
	case LevelMature:
		return "madura"
	default:
		return "nova"
	}
}

// LevelOf returns the Knowledge Level of a card.
func LevelOf(c Card) Level {
	switch {
	case c.Reps == 0 || c.State == fsrs.New:
		return LevelNew
	case c.Stability >= MatureStability:
		return LevelMature
	case c.Stability >= youngStability:
		return LevelYoung
	default:
		return LevelLearning
	}
}

// Mature reports whether a card is a Mature Claim's.
func Mature(c Card) bool { return LevelOf(c) == LevelMature }

// Rating maps a verdict to FSRS: wrong is Again, partial is Hard, correct is
// Good. There is no Easy: the user does not grade themselves.
func Rating(v Verdict) fsrs.Rating {
	switch v {
	case Correct:
		return fsrs.Good
	case Partial:
		return fsrs.Hard
	default:
		return fsrs.Again
	}
}

// Answer is one recorded answer of a Claim, as the replay needs it.
type Answer struct {
	ID      string
	At      time.Time
	Kind    ItemKind
	Verdict Verdict
	// Disputed: the user disputed the Correction, so it counts as correct.
	Disputed bool
	// Voided: the Question was rated low on Correctness, so the answer does
	// not count at all.
	Voided bool
}

// Effective returns the verdict that counts: correct after a Dispute.
func (a Answer) Effective() Verdict {
	if a.Disputed {
		return Correct
	}
	return a.Verdict
}

// Counts reports whether the answer takes part in the schedule. A voided
// answer never does. A Recheck answer of a Claim that was not due counts
// only when it confirms the mistake (wrong); a right answer dismisses the
// Recheck and leaves the schedule as it was.
func (a Answer) Counts() bool {
	if a.Voided {
		return false
	}
	if a.Kind == KindRecheck {
		return a.Effective() == Wrong
	}
	return true
}

// scheduler is FSRS with whole-day intervals: short-term learning steps are
// off, because the Daily Review is a once-a-day session and a wrong answer
// comes back tomorrow, not in ten minutes. Fuzz is off so a replay always
// gives the same card.
var scheduler = func() *fsrs.FSRS {
	p := fsrs.DefaultParam()
	p.EnableShortTerm = false
	p.EnableFuzz = false
	return fsrs.NewFSRS(p)
}()

// Replay computes a Claim's card from its answers, in time order, skipping
// those that do not count. With no answer that counts, the card is new and
// due at once (its Due is the zero time).
func Replay(answers []Answer) Card {
	sorted := slices.Clone(answers)
	slices.SortStableFunc(sorted, func(a, b Answer) int { return a.At.Compare(b.At) })
	card := fsrs.NewCard(time.Time{})
	for _, a := range sorted {
		if !a.Counts() {
			continue
		}
		info, err := scheduler.Next(card, a.At, Rating(a.Effective()))
		if err != nil {
			// Only an answer stamped before the previous one can fail, and
			// the answers are sorted; skip it rather than lose the rest.
			continue
		}
		card = info.Card
	}
	return card
}

// ReplayBefore replays only the answers given before t: the card as it was
// at t.
func ReplayBefore(answers []Answer, t time.Time) Card {
	var before []Answer
	for _, a := range answers {
		if a.At.Before(t) {
			before = append(before, a)
		}
	}
	return Replay(before)
}
