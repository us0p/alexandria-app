package challenge

import (
	"fmt"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// Item is one drawn Question of a run, with the Claim it is about.
type Item struct {
	ClaimID    string `json:"claimId"`
	QuestionID string `json:"questionId"`
}

// Started records the start of a run: what it is, the Questions drawn in the
// order they are asked, and the time budget. The run's id is the id of this
// event. It is recorded only once every Question is ready, so the clock
// starts at StartedAt and every answer is timed against it.
type Started struct {
	Challenge Challenge     `json:"challenge"`
	Items     []Item        `json:"items"`
	Budget    time.Duration `json:"budget"`
	// StartedAt is the server's clock when the run started.
	StartedAt time.Time `json:"startedAt"`
	// Seed is the seed of the draw, so the draw can be explained later.
	Seed uint64 `json:"seed"`
}

// Answered records an answer given in time. At is measured by the server
// from Started.StartedAt.
type Answered struct {
	RunID      string `json:"runId"`
	Position   int    `json:"position"`
	ClaimID    string `json:"claimId"`
	QuestionID string `json:"questionId"`
	// Response is what the user answered, as shown back on the outcome
	// screen: the option, the word typed, or "true"/"false".
	Response string        `json:"response"`
	Correct  bool          `json:"correct"`
	At       time.Duration `json:"at"`
}

// Finished records the end of a run: its Outcome. Day is the local day the
// XP counts on. Abandoned is a run the user left, or that was still open
// when the app closed: it always ends as a timeout.
//
// The Reward (XP, Coins, new record, unlock) is not recorded. The
// projection derives it by applying the Outcomes to Progress.Apply in log
// order, so the Reward is a function of the merged log: when two devices
// first-complete the same level offline, only the run that sorts first is
// the first completion once they sync. Events written before this rule
// carry a "reward" field, which is ignored.
type Finished struct {
	RunID     string  `json:"runId"`
	Day       string  `json:"day"`
	Outcome   Outcome `json:"outcome"`
	Abandoned bool    `json:"abandoned,omitempty"`
}

// ImpecavelMet records that a run met the "Impecável" condition
// (EarnsImpecavel), for the Achievements to project (M9).
type ImpecavelMet struct {
	RunID     string    `json:"runId"`
	Challenge Challenge `json:"challenge"`
}

// The Challenge events.
var (
	StartedKind      = eventlog.NewKind[Started]("challenge.started", 1)
	AnsweredKind     = eventlog.NewKind[Answered]("challenge.answered", 1)
	FinishedKind     = eventlog.NewKind[Finished]("challenge.finished", 1)
	ImpecavelMetKind = eventlog.NewKind[ImpecavelMet]("challenge.impecavel_met", 1)
)

// Resume rebuilds a Run from what was recorded: its Challenge, the drawn
// Question ids, the budget and the answers given in time, in order. It
// replays the answers through Run.Answer, so a resumed run follows exactly
// the rules of a live one.
func Resume(ch Challenge, questionIDs []string, budget time.Duration, answers []Answer) (Run, error) {
	if err := ch.Validate(); err != nil {
		return Run{}, err
	}
	r := Run{Challenge: ch, QuestionIDs: questionIDs, Budget: budget, Status: StatusInProgress}
	if len(questionIDs) == 0 {
		return r, fmt.Errorf("%w: no questions", ErrWrongDraw)
	}
	for i, a := range answers {
		if r.Status != StatusInProgress {
			return r, fmt.Errorf("%w: answer %d after the end", ErrRunOver, i+1)
		}
		if a.QuestionID != "" && a.QuestionID != questionIDs[i] {
			return r, fmt.Errorf("%w: answer %d is to %q, not %q", ErrWrongDraw, i+1, a.QuestionID, questionIDs[i])
		}
		if err := r.Answer(a.Correct, a.At); err != nil {
			return r, err
		}
	}
	return r, nil
}

// Remaining is the time left to answer at elapsed time since the run
// started, never below zero.
func (r *Run) Remaining(elapsed time.Duration) time.Duration {
	return max(r.Budget-elapsed, 0)
}
