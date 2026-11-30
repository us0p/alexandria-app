// Package translation writes Translations of Claims and Questions (ADR 0007).
//
// A Translation is the same Claim or Question in another App Language: it
// keeps the original's id, so its schedule, answers and Feedback stay where
// they are, and only the displayed text varies by language. It is recorded as
// an event that points at the original, so every device sees the same link.
// The Translator asks an LLM for many items in one call; the package is pure
// otherwise: the LLM comes in as an llm.Provider and the facts it produces
// are returned as event payloads for the caller to record.
package translation

import (
	"slices"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/questions"
)

// Purpose names the LLM calls of this package in usage records ("translation").
const Purpose = "translation"

// ClaimText is the Translation of a Claim's statement. The Claim's quoted
// source passage is never translated: it stays in the Note's own words.
type ClaimText struct {
	// ClaimID is the original Claim, the one the Translation belongs to.
	ClaimID  string           `json:"claimId"`
	Language applang.Language `json:"language"`
	Text     string           `json:"text"`
	// PromptVersion and Model say how it was translated.
	PromptVersion int       `json:"promptVersion"`
	Model         string    `json:"model,omitempty"`
	Usage         llm.Usage `json:"usage"`
}

// QuestionText is the Translation of the text of a Question. Everything that
// is not text (format, tier, which option is right, whether a statement is
// true) stays with the original.
type QuestionText struct {
	// QuestionID is the original Question, the one the Translation belongs
	// to.
	QuestionID string           `json:"questionId"`
	Language   applang.Language `json:"language"`
	Prompt     string           `json:"prompt"`
	Answer     string           `json:"answer"`
	// Options are the translated options of a multiple-choice Question, in
	// the original's order, so the original's Correct index still points at
	// the right one.
	Options       []string  `json:"options,omitempty"`
	PromptVersion int       `json:"promptVersion"`
	Model         string    `json:"model,omitempty"`
	Usage         llm.Usage `json:"usage"`
}

// The translation events. When two devices translate the same item into the
// same language before their logs sync, the one that sorts first in event
// order (eventlog.Compare) is the Translation, on every device.
var (
	ClaimKind    = eventlog.NewKind[ClaimText]("claim.translated", 1)
	QuestionKind = eventlog.NewKind[QuestionText]("question.translated", 1)
)

// Needed reports whether an item written in the language written must be
// translated to be shown in lang. An unknown written language (empty: items
// from before the App Language existed) never matches, so it is translated
// once; a Translation of text already in lang just comes back unchanged.
func Needed(written, lang applang.Language) bool {
	return !written.Valid() || written != lang
}

// Apply returns q shown in t's language. Only the text changes: the id, the
// Claim, the format, the tier and the right option are the original's.
func (t QuestionText) Apply(q questions.Question) questions.Question {
	q.Prompt, q.Answer = t.Prompt, t.Answer
	if len(t.Options) == len(q.Options) {
		q.Options = slices.Clone(t.Options)
	}
	q.Language = t.Language
	return q
}
