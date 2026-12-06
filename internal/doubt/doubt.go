// Package doubt holds the rules of Doubts: questions or open points the user
// writes down to come back to later, optionally linked to a Note or to a
// Question. A Doubt is not part of the knowledge base: it never becomes a
// Claim or a Question and is never corrected. The model answers it only when
// the user asks (ADR 0011 for the web search it may use).
//
// Everything is an event (ADR 0004), so every device converges on the same
// list. The package is pure: it defines the event payloads and the prompt of
// the answer; the projection stores the rows and the workspace records the
// events and calls the model.
package doubt

import (
	"strings"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
)

// State is whether a Doubt still waits for the user.
type State string

// The states of a Doubt.
const (
	Open     State = "open"
	Resolved State = "resolved"
)

// Valid reports whether s is a known state.
func (s State) Valid() bool { return s == Open || s == Resolved }

// Snapshot is what a Doubt saved from a Correction: the Question, the user's
// answer and the Correction, as they were when the Doubt was written down.
type Snapshot struct {
	Prompt     string `json:"prompt,omitempty"`
	Answer     string `json:"answer,omitempty"`
	Correction string `json:"correction,omitempty"`
}

// Empty reports whether the snapshot holds nothing.
func (s Snapshot) Empty() bool { return s == Snapshot{} }

// Created records a new Doubt. The event's id is the Doubt's id and its time
// is when it was created.
type Created struct {
	Text string `json:"text"`
	// NotePath links the Doubt to a Note, "" for none. Topics are the
	// Note's Topics at that time: the Doubt's Topics.
	NotePath string   `json:"notePath,omitempty"`
	Topics   []string `json:"topics,omitempty"`
	// QuestionID links the Doubt to a Question, "" for none. Snapshot keeps
	// what the Question and its Correction said.
	QuestionID string    `json:"questionId,omitempty"`
	Snapshot   *Snapshot `json:"snapshot,omitempty"`
	// Thread links the Doubt to a conversation (package chat) it was saved
	// from: the Doubt shows that thread and goes on with it, so the thread is
	// shared, not copied. "" for a Doubt with no conversation of its own yet.
	Thread string `json:"thread,omitempty"`
}

// Edited replaces the text and the Note link of a Doubt. The Question link
// and the snapshot stay as they were.
type Edited struct {
	DoubtID  string   `json:"doubtId"`
	Text     string   `json:"text"`
	NotePath string   `json:"notePath,omitempty"`
	Topics   []string `json:"topics,omitempty"`
}

// StateChanged marks a Doubt resolved or reopens it. The last one in log
// order wins on every device.
type StateChanged struct {
	DoubtID string `json:"doubtId"`
}

// Deleted removes a Doubt for good.
type Deleted struct {
	DoubtID string `json:"doubtId"`
}

// Source is a web page an answer cites.
type Source struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url"`
}

// AnswerRecorded keeps the model's answer to a Doubt. A later one replaces
// the earlier one ("Pedir para a IA responder" again).
type AnswerRecorded struct {
	DoubtID string `json:"doubtId"`
	Text    string `json:"text"`
	// Searched says the call used the provider's web search; when false the
	// answer came from the Note alone.
	Searched bool     `json:"searched,omitempty"`
	Sources  []Source `json:"sources,omitempty"`
	Model    string   `json:"model,omitempty"`
}

// The event kinds.
var (
	CreatedKind        = eventlog.NewKind[Created]("doubt.created", 1)
	EditedKind         = eventlog.NewKind[Edited]("doubt.edited", 1)
	ResolvedKind       = eventlog.NewKind[StateChanged]("doubt.resolved", 1)
	ReopenedKind       = eventlog.NewKind[StateChanged]("doubt.reopened", 1)
	DeletedKind        = eventlog.NewKind[Deleted]("doubt.deleted", 1)
	AnswerRecordedKind = eventlog.NewKind[AnswerRecorded]("doubt.answer_recorded", 1)
)

// Doubt is a Doubt as the interface shows it.
type Doubt struct {
	ID    string
	Text  string
	State State
	// NotePath and Topics are the linked Note and its Topics; QuestionID
	// and Snapshot the linked Question.
	NotePath   string
	Topics     []string
	QuestionID string
	Snapshot   Snapshot
	// Thread is the conversation the Doubt was saved from, or "".
	Thread string
	// CreatedAtNS is the creation time in Unix nanoseconds.
	CreatedAtNS int64
	// Answer is the model's answer, or nil when none was asked for.
	Answer *Answer
}

// Answer is the model's answer to a Doubt.
type Answer struct {
	Text     string
	Searched bool
	Sources  []Source
	Model    string
}

// Clean trims a Doubt's text and collapses nothing else: the user's line
// breaks stay.
func Clean(text string) string { return strings.TrimSpace(text) }

// FromLLM converts the sources a provider returned.
func FromLLM(in []llm.Source) []Source {
	var out []Source
	for _, s := range in {
		if s.URL != "" {
			out = append(out, Source{Title: s.Title, URL: s.URL})
		}
	}
	return out
}
