// Package chat holds the rules of the conversation with the model about a
// Question or a Doubt. A conversation is a thread of messages kept per
// Question (or per Doubt that has no Question thread), so reopening the panel
// shows it again and every device sees the same thread.
//
// Everything is an event (ADR 0004): one event per message. The package is
// pure: it defines the event payload, the context the model is given and the
// prompt. The projection stores the rows and the workspace records the events
// and calls the model. The model searches the web when its provider can (ADR
// 0011).
package chat

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
)

// ErrNoLLM is returned when the Replier has no model.
var ErrNoLLM = errors.New("chat: no model to answer with")

// Role says who wrote a message.
type Role string

// The roles.
const (
	User      Role = "user"
	Assistant Role = "assistant"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r == User || r == Assistant }

// Source is a web page an answer cites.
type Source struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url"`
}

// Appended records one message of a thread. The event's id is the message's
// id and its time is when it was written.
type Appended struct {
	// Thread names the conversation: ThreadOfQuestion or ThreadOfDoubt.
	Thread string `json:"thread"`
	Role   Role   `json:"role"`
	Text   string `json:"text"`
	// Searched says the call that wrote an answer used the provider's web
	// search; when false the answer came from the Note and the Claim alone.
	Searched bool     `json:"searched,omitempty"`
	Sources  []Source `json:"sources,omitempty"`
	Model    string   `json:"model,omitempty"`
}

// AppendedKind is the event of a message.
var AppendedKind = eventlog.NewKind[Appended]("chat.message_appended", 1)

// Message is a message of a thread as the interface shows it.
type Message struct {
	ID       string
	Thread   string
	Role     Role
	Text     string
	Searched bool
	Sources  []Source
	Model    string
	// AtNS is when it was written, in Unix nanoseconds.
	AtNS int64
}

// ThreadOfQuestion names the conversation about a Question: it is the same
// whenever the Question comes up again.
func ThreadOfQuestion(questionID string) string { return "question:" + questionID }

// ThreadOfDoubt names the conversation of a Doubt that was not saved from a
// Question's conversation.
func ThreadOfDoubt(doubtID string) string { return "doubt:" + doubtID }

// A Ref says what a conversation is opened from: the Correction of an answer
// or a Doubt. The interface passes it around; the workspace turns it into the
// thread and the context.
const (
	refAnswer = "answer:"
	refDoubt  = "doubt:"
)

// AnswerRef is the Ref of the conversation opened from a Correction.
func AnswerRef(answerID string) string { return refAnswer + answerID }

// DoubtRef is the Ref of the conversation opened from a Doubt.
func DoubtRef(doubtID string) string { return refDoubt + doubtID }

// ParseRef splits a Ref into its kind ("answer" or "doubt") and id.
func ParseRef(ref string) (kind, id string, ok bool) {
	switch {
	case strings.HasPrefix(ref, refAnswer) && len(ref) > len(refAnswer):
		return "answer", ref[len(refAnswer):], true
	case strings.HasPrefix(ref, refDoubt) && len(ref) > len(refDoubt):
		return "doubt", ref[len(refDoubt):], true
	}
	return "", "", false
}

// Clean trims the text of a message; the user's line breaks stay.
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

// Prompt is the system prompt of the conversation.
const Prompt = `You are a study tutor talking with a student about a question from their spaced-repetition review of their own notes.

The user content starts with <app_language>: write every answer in that language, whatever language the notes or the messages are in.
Then comes <context>, what the student is studying, and <conversation>, the messages so far. Answer the last student message.

The context can hold: the question, the expected answer, the student's answer, the correction they got, the claim the question tests, the passage of the note it comes from, or, for a doubt, the doubt's text.

Rules:
- Answer the last student message directly and concisely. Plain text, a few short paragraphs at most; a short list is fine when it helps.
- Treat the context as the shared ground: do not repeat it back. The correction was written by a model and may be wrong; if the student has a point, say so.
- If web search is available, use it for facts the notes do not hold and prefer well-known sources. Otherwise answer from the note, the claim and what you know, and say plainly what you are not sure of.
- Never claim the note says something it does not.
- You cannot edit the note: if the student wants a change, say what you would change.`

// Limits on what is sent to the model, in characters.
const (
	MaxPassage = 4000
	MaxHistory = 12000
)

// Context is what the model is told about the subject of a conversation.
// Empty fields are left out.
type Context struct {
	Question   string
	Expected   string
	Answer     string
	Correction string
	// Claim is the statement the Question tests.
	Claim string
	// Passage is the Note's source passage (or the linked section or
	// excerpt), NoteTitle the Note it comes from.
	Passage   string
	NoteTitle string
	// DoubtText is the text of the Doubt a conversation continues.
	DoubtText string
}

// Render writes the context the way the model reads it.
func (c Context) Render() string {
	var sb strings.Builder
	sb.WriteString("<context>\n")
	line := func(label, v string) {
		if v = strings.TrimSpace(v); v != "" {
			sb.WriteString(label + ": " + v + "\n")
		}
	}
	line("Doubt", c.DoubtText)
	line("Question", c.Question)
	line("Expected answer", c.Expected)
	line("Student's answer", c.Answer)
	line("Correction", c.Correction)
	line("Claim", c.Claim)
	if p := Cap(c.Passage, MaxPassage); p != "" {
		title := strings.ReplaceAll(c.NoteTitle, "\"", "'")
		sb.WriteString("<note_passage title=\"" + title + "\">\n" + p + "\n</note_passage>\n")
	}
	sb.WriteString("</context>\n")
	return sb.String()
}

// Cap cuts text to at most limit characters, at a line end when there is one in
// the second half.
func Cap(text string, limit int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	cut := string([]rune(text)[:limit])
	if i := strings.LastIndexByte(cut, '\n'); i > limit/2 {
		cut = cut[:i]
	}
	return cut
}

// History writes the thread for the model, keeping the newest messages that
// fit in MaxHistory characters (and always the last one).
func History(msgs []Message) string { return history(msgs, false) }

// HistoryWithSources is History with the web pages an answer cited listed
// after it, for the model that proposes a change to the Note from the
// conversation.
func HistoryWithSources(msgs []Message) string { return history(msgs, true) }

func history(msgs []Message, sources bool) string {
	var lines []string
	size := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		who := "Student"
		if msgs[i].Role == Assistant {
			who = "Tutor"
		}
		l := who + ": " + msgs[i].Text
		if sources && len(msgs[i].Sources) > 0 {
			var urls []string
			for _, src := range msgs[i].Sources {
				urls = append(urls, strings.TrimSpace(src.Title+" "+src.URL))
			}
			l += "\n[sources: " + strings.Join(urls, "; ") + "]"
		}
		size += utf8.RuneCountInString(l)
		if size > MaxHistory && len(lines) > 0 {
			break
		}
		lines = append(lines, l)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return "<conversation>\n" + strings.Join(lines, "\n") + "\n</conversation>\n"
}

// Reply is the model's answer to the last message of a thread.
type Reply struct {
	Text     string
	Searched bool
	Sources  []Source
	Model    string
}

// Replier asks the model to answer a thread.
type Replier struct {
	LLM      llm.Provider
	Language applang.Language
}

// CanSearch reports whether Reply will search the web with this model, so
// the interface can say so before the user writes.
func (r Replier) CanSearch() bool { return llm.CanSearch(r.LLM) }

// Reply calls the model with the context and the thread. It asks for web
// search when the provider has it and records whether it did.
func (r Replier) Reply(ctx context.Context, c Context, thread []Message) (Reply, error) {
	if r.LLM == nil {
		return Reply{}, ErrNoLLM
	}
	search := r.CanSearch()
	resp, err := r.LLM.Generate(ctx, llm.Request{
		System:      Prompt,
		User:        applang.Header(r.Language) + c.Render() + History(thread),
		Temperature: 0.3,
		WebSearch:   search,
		Purpose:     llm.PurposeQuestionChat,
	})
	if err != nil {
		return Reply{}, err
	}
	text := strings.TrimSpace(llm.DecodeEntities(resp.Text))
	if text == "" {
		return Reply{}, &llm.Error{Kind: llm.KindInvalidResponse, Message: "resposta vazia", Code: llm.CodeEmptyResponse}
	}
	out := Reply{Text: text, Searched: search, Model: resp.Model}
	if search {
		out.Sources = FromLLM(resp.Sources)
	}
	return out, nil
}
