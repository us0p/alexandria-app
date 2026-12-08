// Package review holds the rules of the Daily Review: which Claims are due
// today, how new Claims enter review, how blocks are cut, how a Correction
// maps to FSRS, and how a Claim's schedule is replayed from its answers.
//
// The unit of scheduling and knowledge is the Claim. Each Claim that has
// entered review (it has at least one answer) has an FSRS card, and the card
// is never stored as truth: it is replayed from the Claim's answers every
// time one of them changes. A Dispute or a voided answer therefore changes
// the history and the schedule is recomputed from it, never patched.
//
// The package is pure: the clock, the LLM and the stored answers come in as
// values and interfaces, and the facts it produces are returned as event
// payloads for the caller to record.
package review

import (
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
)

// Verdict is the Correction of an answer.
type Verdict string

// The verdicts.
const (
	Correct Verdict = "correct"
	Partial Verdict = "partial"
	Wrong   Verdict = "wrong"
)

// Valid reports whether v is a known verdict.
func (v Verdict) Valid() bool { return v == Correct || v == Partial || v == Wrong }

// ItemKind says why a Claim is in today's Daily Review.
type ItemKind string

// The item kinds.
const (
	// KindDue: FSRS says the Claim is due today.
	KindDue ItemKind = "due"
	// KindNew: the Claim enters review today, within the daily intake.
	KindNew ItemKind = "new"
	// KindRecheck: the Claim is not due, but a Recheck flag brought it in.
	// Its answer changes the schedule only when it confirms the mistake
	// (see Counts).
	KindRecheck ItemKind = "recheck"
	// KindSeen: a Focus Session item that is not due: a Claim already in
	// review, drawn for its weak retention. It schedules like any answer.
	KindSeen ItemKind = "seen"
)

// BlockKind says what started a block.
type BlockKind string

// The block kinds. The zero value is the Daily Review's block.
const (
	BlockDaily BlockKind = ""
	// BlockFocus is a Focus Session: a block started on purpose, over the
	// Focus or a selection, of up to Size Questions.
	BlockFocus BlockKind = "focus"
)

// BlockSize is how many Questions a block shows.
const BlockSize = 10

// BlockStarted records a block of the Daily Review: the Questions it shows,
// in order. The block's id is the id of this event. Its items are fixed
// when it starts, so a restart resumes the same block.
type BlockStarted struct {
	// Day is the local day the block belongs to ("2006-01-02").
	Day   string      `json:"day"`
	Items []BlockItem `json:"items"`
	// Kind is BlockDaily ("") or BlockFocus.
	Kind BlockKind `json:"kind,omitempty"`
	// Size is the size the user asked of a Focus Session (10, 20 or 30);
	// the block may hold fewer items. 0 for a Daily Review block.
	Size int `json:"size,omitempty"`
}

// BlockItem is one Question of a block.
type BlockItem struct {
	ClaimID    string   `json:"claimId"`
	QuestionID string   `json:"questionId"`
	Kind       ItemKind `json:"kind"`
	// Recheck is true when a Recheck flag is on the Claim; the answer clears
	// it.
	Recheck bool `json:"recheck,omitempty"`
}

// Answered records an open answer and its Correction. Its id is the id of
// this event.
type Answered struct {
	BlockID    string   `json:"blockId"`
	Position   int      `json:"position"`
	ClaimID    string   `json:"claimId"`
	QuestionID string   `json:"questionId"`
	Kind       ItemKind `json:"kind"`
	Answer     string   `json:"answer"`
	// Skip is true when the user skipped the Question ("Pular"): the answer
	// is empty, the verdict is Wrong and no model corrected it. It tells a
	// skip from a real wrong answer in the statistics.
	Skip    bool    `json:"skip,omitempty"`
	Verdict Verdict `json:"verdict"`
	// Explanation says what is wrong and why, in Portuguese.
	Explanation   string    `json:"explanation"`
	PromptVersion int       `json:"promptVersion"`
	Model         string    `json:"model,omitempty"`
	Usage         llm.Usage `json:"usage"`
}

// Disputed records the user's objection to a Correction: the answer counts
// as correct from then on, and it is evidence against the Question's
// Correctness.
type Disputed struct {
	AnswerID string `json:"answerId"`
	// Reason is why the Correction is wrong, in the user's words. It goes to
	// the model in every later Correction of the Question and of its
	// rewrites. Events from before the reason was asked for have none.
	Reason string `json:"reason,omitempty"`
	// Rewrite asks for the Question to be rewritten in the background, the
	// Reason taken into account.
	Rewrite bool `json:"rewrite,omitempty"`
}

// BlockCompleted records that every Question of a block was answered.
type BlockCompleted struct {
	BlockID string `json:"blockId"`
	Day     string `json:"day"`
	XP      int    `json:"xp"`
}

// RecheckFlagged records a Recheck: the Claim shows up in the next Daily
// Review without its schedule changing. A Challenge raises it when the user
// gets a Question wrong (M5).
type RecheckFlagged struct {
	ClaimID string `json:"claimId"`
	// QuestionID is the Question that was missed, or "".
	QuestionID string `json:"questionId,omitempty"`
	// Source names what raised it, for example "challenge".
	Source string `json:"source,omitempty"`
}

// The review events.
var (
	BlockStartedKind   = eventlog.NewKind[BlockStarted]("review.block_started", 1)
	AnsweredKind       = eventlog.NewKind[Answered]("review.answered", 1)
	DisputedKind       = eventlog.NewKind[Disputed]("review.disputed", 1)
	BlockCompletedKind = eventlog.NewKind[BlockCompleted]("review.block_completed", 1)
	RecheckFlaggedKind = eventlog.NewKind[RecheckFlagged]("review.recheck_flagged", 1)
)
