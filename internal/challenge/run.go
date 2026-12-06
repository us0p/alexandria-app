package challenge

import (
	"fmt"
	"time"
)

// Status is where a Run stands.
type Status string

// Run statuses.
const (
	StatusInProgress Status = "in-progress"
	StatusCompleted  Status = "completed"
	StatusTimedOut   Status = "timed-out"
)

// Answer is one answered Question of a Run.
type Answer struct {
	QuestionID string `json:"questionId"`
	Correct    bool   `json:"correct"`
	// At is the time elapsed since the run started.
	At time.Duration `json:"at"`
}

// Run is one attempt at a Challenge. Questions are answered in the drawn
// order. The caller drives it with Answer and Timeout; it never reads a
// clock.
type Run struct {
	Challenge   Challenge     `json:"challenge"`
	QuestionIDs []string      `json:"questionIds"`
	Budget      time.Duration `json:"budget"`
	Answers     []Answer      `json:"answers,omitempty"`
	Status      Status        `json:"status"`
}

// NewRun starts a run of ch over the drawn Questions, with the time budget
// they allow. The draw must hold exactly the level's number of distinct
// Questions.
func NewRun(ch Challenge, drawn []Question) (Run, error) {
	if err := ch.Validate(); err != nil {
		return Run{}, err
	}
	if len(drawn) != ch.Level.Spec().Questions {
		return Run{}, fmt.Errorf("%w: %d questions for level %d", ErrWrongDraw, len(drawn), ch.Level)
	}
	ids := make([]string, len(drawn))
	seen := make(map[string]bool, len(drawn))
	for i, q := range drawn {
		if seen[q.ID] {
			return Run{}, fmt.Errorf("%w: question %q repeats", ErrWrongDraw, q.ID)
		}
		seen[q.ID] = true
		ids[i] = q.ID
	}
	return Run{
		Challenge:   ch,
		QuestionIDs: ids,
		Budget:      TimeBudget(drawn, ch.Level),
		Status:      StatusInProgress,
	}, nil
}

// Answer records the answer to the next Question, given at time at since
// the run started. An answer at exactly the budget is in time. An answer
// after it ends the run as timed out, is not recorded, and returns
// ErrTimeUp. The last answer in time completes the run.
func (r *Run) Answer(correct bool, at time.Duration) error {
	if r.Status != StatusInProgress {
		return ErrRunOver
	}
	if at < r.elapsed() {
		return fmt.Errorf("%w: %v after %v", ErrTimeBackwards, at, r.elapsed())
	}
	if at > r.Budget {
		r.Status = StatusTimedOut
		return ErrTimeUp
	}
	r.Answers = append(r.Answers, Answer{
		QuestionID: r.QuestionIDs[len(r.Answers)],
		Correct:    correct,
		At:         at,
	})
	if len(r.Answers) == len(r.QuestionIDs) {
		r.Status = StatusCompleted
	}
	return nil
}

// Timeout ends the run because time ran out.
func (r *Run) Timeout() error {
	if r.Status != StatusInProgress {
		return ErrRunOver
	}
	r.Status = StatusTimedOut
	return nil
}

func (r *Run) elapsed() time.Duration {
	if len(r.Answers) == 0 {
		return 0
	}
	return r.Answers[len(r.Answers)-1].At
}

// Combo is the run of consecutive correct answers the answers so far end on.
func (r *Run) Combo() int {
	n := 0
	for i := len(r.Answers) - 1; i >= 0 && r.Answers[i].Correct; i-- {
		n++
	}
	return n
}

// Outcome is the result of a finished run, before the Progress rules decide
// what it earns. Apply it to the Topic's Progress to get the Reward.
type Outcome struct {
	Challenge Challenge `json:"challenge"`
	Completed bool      `json:"completed"`
	Questions int       `json:"questions"`
	Answered  int       `json:"answered"`
	Correct   int       `json:"correct"`
	// Combo is the final Combo of a completed run, and 0 on a timeout.
	Combo int `json:"combo"`
	// Multiplier is 1 + Combo/Questions on a completed run, and 1 on a
	// timeout, where no multiplier applies.
	Multiplier float64 `json:"multiplier"`
	// RunXP is what the run is worth: base XP × Multiplier when completed,
	// Answered/Questions × base XP on a timeout. Progress.Apply decides how
	// much of it is earned.
	RunXP int `json:"runXp"`
	// TimeLeft is the budget left after the last answer of a completed
	// run, and 0 on a timeout.
	TimeLeft time.Duration `json:"timeLeft"`
	// Rechecks lists the Questions answered wrong, in the order asked, for
	// the caller to raise a Recheck on each. A Challenge never changes FSRS
	// schedules itself.
	Rechecks []string `json:"rechecks,omitempty"`
	// Flawless is a completed run with every answer correct.
	Flawless bool `json:"flawless"`
	// FlawlessRule is set on every Outcome written under the M12 rule:
	// only a flawless run completes a level. An Outcome without it comes
	// from an older event, under the old rule, where any run that ended in
	// time completed the level (see Clears).
	FlawlessRule bool `json:"flawlessRule,omitempty"`
}

// Clears reports whether the run completes its level: it unlocks the next
// level and earns the first-completion Coins. Under the M12 rule only a
// flawless run clears. A run recorded under the old rule keeps its
// completion, because the rule is not retroactive.
func (o Outcome) Clears() bool {
	return o.Completed && (o.Flawless || !o.FlawlessRule)
}

// Outcome returns the result of a finished run, or ErrRunNotOver while it
// is in progress.
func (r *Run) Outcome() (Outcome, error) {
	if r.Status == StatusInProgress {
		return Outcome{}, ErrRunNotOver
	}
	o := Outcome{
		Challenge:    r.Challenge,
		Completed:    r.Status == StatusCompleted,
		Questions:    len(r.QuestionIDs),
		Answered:     len(r.Answers),
		Multiplier:   1,
		FlawlessRule: true,
	}
	for _, a := range r.Answers {
		if a.Correct {
			o.Correct++
		} else {
			o.Rechecks = append(o.Rechecks, a.QuestionID)
		}
	}
	base := r.Challenge.Level.Spec().BaseXP
	if o.Completed {
		o.Combo = r.Combo()
		o.Multiplier = Multiplier(o.Combo, o.Questions)
		o.RunXP = CompletionXP(base, o.Combo, o.Questions)
		o.TimeLeft = r.Budget - r.elapsed()
		o.Flawless = o.Correct == o.Questions
	} else {
		o.RunXP = TimeoutXP(base, o.Answered, o.Questions)
	}
	return o, nil
}

// Multiplier is 1 + combo/questions: 2.0 for a flawless run.
func Multiplier(combo, questions int) float64 {
	if questions <= 0 {
		return 1
	}
	return 1 + float64(combo)/float64(questions)
}

// CompletionXP is base × (1 + combo/questions), rounded to the nearest
// whole XP (halves round up). It uses integer arithmetic so it is exact.
func CompletionXP(base, combo, questions int) int {
	if questions <= 0 {
		return base
	}
	return roundDiv(base*(questions+combo), questions)
}

// TimeoutXP is answered/questions × base, rounded to the nearest whole XP.
// Wrong answers count as answered.
func TimeoutXP(base, answered, questions int) int {
	if questions <= 0 {
		return 0
	}
	return roundDiv(base*answered, questions)
}

func roundDiv(n, d int) int { return (2*n + d) / (2 * d) }

// EarnsImpecavel reports whether o meets the "Impecável" Achievement
// condition: level 3 completed with every answer correct.
func EarnsImpecavel(o Outcome) bool {
	return o.Challenge.Level == Level3 && o.Completed && o.Flawless
}
