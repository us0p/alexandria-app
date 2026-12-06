package doubt

import (
	"context"
	"errors"
	"strings"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/llm"
)

// ErrNoLLM is returned when the Answerer has no model.
var ErrNoLLM = errors.New("doubt: no model to answer with")

// AnswerPrompt is the system prompt of the answer to a Doubt.
const AnswerPrompt = `You answer a doubt a student wrote down while studying their own notes.

The user content starts with <app_language>: write the whole answer in that language, whatever language the doubt or the notes are in.
Then comes <doubt>, the student's doubt, and sometimes <note>, an excerpt of the note it is about, and <question>, a study question the student answered with the student's answer and the correction they got.

Rules:
- Answer the doubt directly and concisely. Plain text, no preamble, at most a few short paragraphs; a short list is fine when it helps.
- Use the note excerpt and the question as context. If the doubt is not a question (a reminder, a task), say briefly what would help: do not invent an answer.
- If web search is available, use it for facts the notes do not hold, and prefer well-known sources. Otherwise answer from the note and from what you know, and say plainly what you are not sure of.
- Never claim the note says something it does not.`

// Input is what the model is given besides the Doubt's text.
type Input struct {
	Text string
	// NoteTitle and NoteExcerpt are the linked Note, or empty.
	NoteTitle   string
	NoteExcerpt string
	// Question is the linked Question with the answer and the Correction,
	// or the zero Snapshot.
	Question Snapshot
}

// Answerer asks the model to answer a Doubt.
type Answerer struct {
	LLM      llm.Provider
	Language applang.Language
}

// CanSearch reports whether Answer will search the web with this model, so
// the interface can say so before the user asks.
func (a Answerer) CanSearch() bool { return llm.CanSearch(a.LLM) }

// Answer calls the model with the Doubt and, when it has them, the Note
// excerpt and the Question. It asks for web search when the provider has it
// and records whether it did.
func (a Answerer) Answer(ctx context.Context, in Input) (Answer, error) {
	if a.LLM == nil {
		return Answer{}, ErrNoLLM
	}
	search := a.CanSearch()
	resp, err := a.LLM.Generate(ctx, llm.Request{
		System:      AnswerPrompt,
		User:        applang.Header(a.Language) + userContent(in),
		Temperature: 0.3,
		WebSearch:   search,
		Purpose:     llm.PurposeDoubtAnswer,
	})
	if err != nil {
		return Answer{}, err
	}
	text := strings.TrimSpace(llm.DecodeEntities(resp.Text))
	if text == "" {
		return Answer{}, &llm.Error{Kind: llm.KindInvalidResponse, Message: "resposta vazia", Code: llm.CodeEmptyResponse}
	}
	out := Answer{Text: text, Searched: search, Model: resp.Model}
	if search {
		out.Sources = FromLLM(resp.Sources)
	}
	return out, nil
}

func userContent(in Input) string {
	var sb strings.Builder
	sb.WriteString("<doubt>\n" + in.Text + "\n</doubt>\n")
	if in.NoteExcerpt != "" {
		sb.WriteString("<note title=\"" + strings.ReplaceAll(in.NoteTitle, "\"", "'") + "\">\n" + in.NoteExcerpt + "\n</note>\n")
	}
	if !in.Question.Empty() {
		sb.WriteString("<question>\n")
		if in.Question.Prompt != "" {
			sb.WriteString("Question: " + in.Question.Prompt + "\n")
		}
		if in.Question.Answer != "" {
			sb.WriteString("Student's answer: " + in.Question.Answer + "\n")
		}
		if in.Question.Correction != "" {
			sb.WriteString("Correction: " + in.Question.Correction + "\n")
		}
		sb.WriteString("</question>\n")
	}
	return sb.String()
}
