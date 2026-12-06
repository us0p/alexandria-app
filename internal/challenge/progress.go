package challenge

import (
	"fmt"
	"time"
)

// Record is a Personal Record: the best completed run of a level.
type Record struct {
	Combo      int           `json:"combo"`
	Questions  int           `json:"questions"`
	Multiplier float64       `json:"multiplier"`
	TimeLeft   time.Duration `json:"timeLeft"`
}

// beats reports whether a run with combo/questions and timeLeft is better
// than r: a higher multiplier, or the same multiplier with more time left.
// Multipliers are compared as exact fractions.
func (r Record) beats(combo, questions int, timeLeft time.Duration) bool {
	a, b := combo*r.Questions, r.Combo*questions
	if a != b {
		return a > b
	}
	return timeLeft > r.TimeLeft
}

// LevelProgress is what the user has done at one level of a Topic.
type LevelProgress struct {
	// Completions counts the runs that completed the level (Outcome.Clears).
	Completions int `json:"completions"`
	// Record is the best run that ended in time, flawless or not.
	Record *Record `json:"record,omitempty"`
	// BestCorrect and BestQuestions are the best score at the level: the
	// most Questions answered right in one run ("Melhor: 8/10"), whether
	// or not the run ended in time. BestQuestions is 0 before any score.
	BestCorrect   int `json:"bestCorrect,omitempty"`
	BestQuestions int `json:"bestQuestions,omitempty"`
}

// noteScore keeps the best score. Scores compare as fractions, since a
// level can be drawn with a different number of Questions.
func (lp *LevelProgress) noteScore(o Outcome) {
	if o.Correct <= 0 || o.Questions <= 0 {
		return
	}
	if lp.BestQuestions == 0 || o.Correct*lp.BestQuestions > lp.BestCorrect*o.Questions {
		lp.BestCorrect, lp.BestQuestions = o.Correct, o.Questions
	}
}

// Progress is the user's Challenge progress for one Kind and Topic.
type Progress struct {
	Kind   Kind             `json:"kind"`
	Topic  string           `json:"topic"`
	Levels [3]LevelProgress `json:"levels"`
}

// NewProgress is the Progress of a Topic never challenged.
func NewProgress(k Kind, topic string) Progress {
	return Progress{Kind: k, Topic: topic}
}

// Unlocked reports whether level l can be played: level 1 always, each
// higher level once the level below has been completed.
func (p Progress) Unlocked(l Level) bool {
	if !l.Valid() {
		return false
	}
	return l == Level1 || p.Levels[l-2].Completions > 0
}

// Level returns the progress at level l.
func (p Progress) Level(l Level) LevelProgress {
	if !l.Valid() {
		return LevelProgress{}
	}
	return p.Levels[l-1]
}

// Reward is what applying an Outcome earned.
type Reward struct {
	XP    int `json:"xp"`
	Coins int `json:"coins"`
	// FirstCompletion is the first completion of the level for the Topic.
	FirstCompletion bool `json:"firstCompletion,omitempty"`
	// NewRecord is a completed run that set a new Personal Record.
	NewRecord bool `json:"newRecord,omitempty"`
	// Unlocked is the level this run unlocked, or 0.
	Unlocked Level `json:"unlocked,omitempty"`
	// PartialXPWithheld is a timed-out run whose partial XP the policy did
	// not pay, because the level had already been completed.
	PartialXPWithheld bool `json:"partialXPWithheld,omitempty"`
}

// PartialXPPolicy decides which timed-out runs earn their partial XP.
type PartialXPPolicy int

// Partial XP policies.
const (
	// PartialXPEveryRun earns the partial XP of every timed-out run.
	PartialXPEveryRun PartialXPPolicy = iota
	// PartialXPUntilCompleted earns partial XP only while the level has
	// never been completed for the Topic. See docs/challenge-rules.md.
	PartialXPUntilCompleted
)

// PartialXP is the policy Apply uses: the product owner's rule, partial XP
// only until the level has been completed once (docs/challenge-rules.md).
const PartialXP = PartialXPUntilCompleted

// Apply applies a finished run's Outcome to the Progress under the
// PartialXP policy, returning the new Progress and what the run earned.
func (p Progress) Apply(o Outcome) (Progress, Reward, error) {
	return p.ApplyWith(o, PartialXP)
}

// ApplyWith is Apply under an explicit partial-XP policy.
//
// A run that ended in time earns its full XP (with the Combo) when it sets
// a new Personal Record or is the first completion of the level, and 0
// otherwise. Only a clearing run (Outcome.Clears: flawless, or recorded
// under the old rule) counts as a completion: it alone unlocks the next
// level and earns the Coins, on the first completion. A run with mistakes
// may set the record but completes nothing. A timed-out run earns its
// partial XP as the policy says, no Coins, unlocks nothing and changes no record.
func (p Progress) ApplyWith(o Outcome, policy PartialXPPolicy) (Progress, Reward, error) {
	ch := o.Challenge
	if err := ch.Validate(); err != nil {
		return p, Reward{}, err
	}
	if ch.Kind != p.Kind || ch.Topic != p.Topic {
		return p, Reward{}, fmt.Errorf("%w: %s/%s into %s/%s", ErrOtherProgress, ch.Kind, ch.Topic, p.Kind, p.Topic)
	}
	if !p.Unlocked(ch.Level) {
		return p, Reward{}, fmt.Errorf("%w: level %d", ErrLevelLocked, ch.Level)
	}
	lp := &p.Levels[ch.Level-1]
	lp.noteScore(o)
	if !o.Completed {
		var r Reward
		if policy == PartialXPEveryRun || lp.Completions == 0 {
			r.XP = o.RunXP
		} else {
			r.PartialXPWithheld = o.RunXP > 0
		}
		return p, r, nil
	}

	var r Reward
	clears := o.Clears()
	r.FirstCompletion = clears && lp.Completions == 0
	r.NewRecord = lp.Record == nil || lp.Record.beats(o.Combo, o.Questions, o.TimeLeft)
	if r.FirstCompletion || r.NewRecord {
		r.XP = o.RunXP
	}
	if r.FirstCompletion {
		r.Coins = FirstCompletionCoins
		if ch.Level < Level3 {
			r.Unlocked = ch.Level + 1
		}
	}
	if clears {
		lp.Completions++
	}
	if r.NewRecord {
		lp.Record = &Record{
			Combo:      o.Combo,
			Questions:  o.Questions,
			Multiplier: o.Multiplier,
			TimeLeft:   o.TimeLeft,
		}
	}
	return p, r, nil
}
