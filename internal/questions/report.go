package questions

import "github.com/us0p/alexandria-app/internal/eventlog"

// ReportReason is why the user reported a Question, before or after
// answering it.
type ReportReason string

// The report reasons.
const (
	// ReasonAmbiguous: the Question can be read in more than one way.
	ReasonAmbiguous ReportReason = "ambiguous"
	// ReasonGivesAnswerAway: the Question already contains its answer.
	ReasonGivesAnswerAway ReportReason = "gives_answer_away"
	// ReasonIrrelevant: the Question tests trivia, not something worth
	// remembering.
	ReasonIrrelevant ReportReason = "irrelevant"
	// ReasonMissingContext: the Question cannot be answered without
	// context it does not give.
	ReasonMissingContext ReportReason = "missing_context"
	// ReasonWrongAnswer: the expected answer is wrong; the rewrite fixes it
	// against the Claim and its Note.
	ReasonWrongAnswer ReportReason = "wrong_answer"
)

// Valid reports whether r is a known reason.
func (r ReportReason) Valid() bool {
	switch r {
	case ReasonAmbiguous, ReasonGivesAnswerAway, ReasonIrrelevant, ReasonMissingContext, ReasonWrongAnswer:
		return true
	}
	return false
}

// LowScore is the score a Report counts as in Question Feedback.
const LowScore = 1

// Evidence is what a Report says in Question Feedback terms: ambiguous,
// gives-away and missing-context are evidence against Clarity, a wrong
// expected answer against Correctness, irrelevant against Relevance. The
// caller fills in QuestionID. The evidence is only stored: a Report never
// removes a Question or voids an answer the way rating Correctness low does;
// the Question is rewritten instead and the answer keeps its verdict.
func (r ReportReason) Evidence() Feedback {
	switch r {
	case ReasonIrrelevant:
		return Feedback{Relevance: LowScore}
	case ReasonWrongAnswer:
		return Feedback{Correctness: LowScore}
	}
	return Feedback{Clarity: LowScore}
}

// Reported records a Question Report: the user flagged the Question at a
// position of a block as flawed. Before answering, the Question is skipped,
// no answer is recorded and the Claim's schedule is untouched; after
// answering, the answer keeps its verdict and only the Question is rewritten. The event's time is the
// time of the Report.
type Reported struct {
	BlockID    string       `json:"blockId"`
	Position   int          `json:"position"`
	ClaimID    string       `json:"claimId"`
	QuestionID string       `json:"questionId"`
	Reason     ReportReason `json:"reason"`
	// Comment is the user's optional free text.
	Comment string `json:"comment,omitempty"`
}

// Rewritten records the outcome of a Report: New is the Question written
// from the same Claim to replace Old, which becomes Retired. New joins the
// Claim's pool linked to Old. Its Usage is the rewrite call's.
type Rewritten struct {
	OldID string   `json:"oldId"`
	New   Question `json:"new"`
}

// Retired records that a reported Question was retired without a
// replacement, because it cannot be rewritten: derived Questions (cloze,
// true statements and those about Links) are not written by the LLM.
type Retired struct {
	QuestionID string `json:"questionId"`
	Reason     string `json:"reason"`
}

// More reasons a Question left its pool.
const (
	// RemovedReplaced: it was reported and a rewritten Question replaced it.
	RemovedReplaced = "replaced-after-report"
	// RemovedReported: it was reported and cannot be rewritten.
	RemovedReported = "reported"
)

// The Question Report events.
var (
	ReportedKind  = eventlog.NewKind[Reported]("question.reported", 1)
	RewrittenKind = eventlog.NewKind[Rewritten]("question.rewritten", 1)
	RetiredKind   = eventlog.NewKind[Retired]("question.retired", 1)
)
