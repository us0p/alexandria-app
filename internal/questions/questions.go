// Package questions builds the Questions asked about Claims and keeps their
// Question Pools.
//
// A Question is generated from one Claim at a difficulty tier that follows
// the Claim's Knowledge Level (ADR 0002). Questions are stored and reused:
// a new one is generated only when the Claim's pool has no usable Question
// of the format and tier needed. Cloze and true statements are derived from
// the Claim without the LLM; open, multiple-choice and false statements need
// it, and the Generator asks for several Claims in one call.
//
// The package is pure: the LLM comes in as an llm.Provider, and the facts it
// produces are returned as event payloads for the caller to record.
package questions

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/review"
)

// Format is how a Question is asked and answered.
type Format string

// The formats.
const (
	// FormatOpen: answered in free text and corrected by the LLM. The Daily
	// Review uses it.
	FormatOpen Format = "open"
	// FormatMultipleChoice: one right option among four, auto-checked.
	FormatMultipleChoice Format = "multiple_choice"
	// FormatCloze: the Claim with a key word blanked, auto-checked.
	FormatCloze Format = "cloze"
	// FormatTrueFalse: a statement to judge, auto-checked.
	FormatTrueFalse Format = "true_false"
)

// Valid reports whether f is a known format.
func (f Format) Valid() bool {
	switch f {
	case FormatOpen, FormatMultipleChoice, FormatCloze, FormatTrueFalse:
		return true
	}
	return false
}

// Tier is a Question's difficulty, which follows the Claim's Knowledge
// Level.
type Tier string

// The tiers.
const (
	// TierDefinition: "what is X", for new and young Claims.
	TierDefinition Tier = "definition"
	// TierMechanism: how something works or what it is for, for Claims
	// that hold for a week or more.
	TierMechanism Tier = "mechanism"
	// TierApplication: "why does…", "what happens if…" and contrasts, with
	// close distractors, for Mature Claims.
	TierApplication Tier = "application"
)

// TierFor returns the tier of the Questions asked about a Claim at level l.
func TierFor(l review.Level) Tier {
	switch l {
	case review.LevelMature:
		return TierApplication
	case review.LevelYoung:
		return TierMechanism
	default:
		return TierDefinition
	}
}

// Question is one stored review prompt about a Claim.
type Question struct {
	ID      string `json:"id"`
	ClaimID string `json:"claimId"`
	Format  Format `json:"format"`
	Tier    Tier   `json:"tier"`
	// Prompt is what the user sees: the question, the cloze text or the
	// statement to judge.
	Prompt string `json:"prompt"`
	// Answer is the expected answer: free text for open Questions, the
	// blanked word for cloze, the correct option for multiple choice, and
	// the true statement for true/false.
	Answer string `json:"answer"`
	// Options and Correct are the choices of a multiple-choice Question.
	Options []string `json:"options,omitempty"`
	Correct int      `json:"correct,omitempty"`
	// Truth is whether a true/false statement is true.
	Truth *bool `json:"truth,omitempty"`
	// PromptVersion is the generation prompt's version, or 0 for a
	// Question derived without the LLM.
	PromptVersion int       `json:"promptVersion"`
	Model         string    `json:"model,omitempty"`
	Usage         llm.Usage `json:"usage"`
	// Language is the App Language the Question was written in. It is empty
	// for Questions stored before the App Language existed (unknown: it
	// matches no App Language until a Translation exists). A Question the
	// app shows in another language carries that language here and the
	// Translation's text in its other fields (see package translation).
	Language applang.Language `json:"language,omitempty"`
}

// newID derives a stable id from the Question's content, so the same
// Question generated twice (on two devices) is one Question.
func newID(q Question) string {
	h := sha256.New()
	parts := []string{q.ClaimID, string(q.Format), string(q.Tier), q.Prompt, q.Answer, strconv.Itoa(q.PromptVersion)}
	parts = append(parts, q.Options...)
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func withID(q Question) Question {
	q.ID = newID(q)
	return q
}

// Feedback is the user's optional evaluation of a Question after a block,
// each score from 1 to 5. A Question with no Feedback counts as good.
type Feedback struct {
	QuestionID string `json:"questionId"`
	// AnswerID is the answer the Feedback was given after; a low
	// Correctness voids it.
	AnswerID    string `json:"answerId,omitempty"`
	BlockID     string `json:"blockId,omitempty"`
	Correctness int    `json:"correctness,omitempty"`
	Clarity     int    `json:"clarity,omitempty"`
	Relevance   int    `json:"relevance,omitempty"`
}

// LowCorrectness is the highest Correctness score that removes a Question
// from its pool and voids the answer it was rated after.
const LowCorrectness = 2

// ValidScore reports whether s is a score from 1 to 5, or 0 for unrated.
func ValidScore(s int) bool { return s >= 0 && s <= 5 }

// Low reports whether f rates the Question's Correctness low.
func (f Feedback) Low() bool { return f.Correctness >= 1 && f.Correctness <= LowCorrectness }

// Empty reports whether f rates nothing.
func (f Feedback) Empty() bool { return f.Correctness == 0 && f.Clarity == 0 && f.Relevance == 0 }

// Why a Question left its pool.
const (
	// RemovedLowCorrectness: Question Feedback rated its Correctness low.
	RemovedLowCorrectness = "low-correctness"
)

// The question events.
var (
	GeneratedKind = eventlog.NewKind[Question]("question.generated", 1)
	FeedbackKind  = eventlog.NewKind[Feedback]("question.feedback", 1)
)

// Response is an answer to an auto-checked Question.
type Response struct {
	// Choice is the chosen option of a multiple-choice Question.
	Choice int
	// Text is the word typed into a cloze.
	Text string
	// True is the judgement of a true/false statement.
	True bool
}

// Check reports whether r answers an auto-checked Question rightly. Open
// Questions are never auto-checked, so Check returns false for them.
func Check(q Question, r Response) bool {
	switch q.Format {
	case FormatMultipleChoice:
		return r.Choice == q.Correct
	case FormatCloze:
		if len(q.Options) > 0 {
			// A cloze offered as choices (see WithChoices).
			return r.Choice == q.Correct
		}
		return normalize(r.Text) != "" && normalize(r.Text) == normalize(q.Answer)
	case FormatTrueFalse:
		return q.Truth != nil && r.True == *q.Truth
	}
	return false
}

var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ç", "c", "ñ", "n",
)

// normalize folds case, accents and surrounding punctuation and space.
func normalize(s string) string {
	s = accents.Replace(strings.ToLower(strings.TrimSpace(s)))
	return strings.Trim(s, " .,;:!?\"'`*_()[]")
}

// Stamp gives a Question built outside this package (the derived Questions
// about Links) its stable id, derived from its content like every other.
func Stamp(q Question) Question { return withID(q) }
