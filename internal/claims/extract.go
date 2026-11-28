package claims

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
)

// Extractor extracts the Claims of a Note version with an LLM.
type Extractor struct {
	LLM llm.Provider
	// Model names the model in the recorded Claims when the provider does
	// not report one.
	Model string
}

// Result is the outcome of extracting one Note version.
type Result struct {
	Claims []Claim
	// Dropped counts the statements whose quote was not found in the Note,
	// or that came from a meta section; they are not Claims.
	Dropped int
	Usage   llm.Usage
	Model   string
}

// Event returns the claim.note_extracted payload of r for note n.
func (r Result) Event(n library.Note) NoteExtracted {
	return NoteExtracted{
		NotePath: n.Path, NoteID: n.ID, NoteHash: n.Hash,
		Claims: len(r.Claims), Dropped: r.Dropped,
		PromptVersion: PromptVersion, Model: r.Model, Usage: r.Usage,
	}
}

// maxOutputTokens bounds one answer: 20 Claims with their quotes fit well
// within it.
const maxOutputTokens = 4096

type answer struct {
	Claims []struct {
		Statement string `json:"statement"`
		Quote     string `json:"quote"`
	} `json:"claims"`
}

// Extract asks the LLM for the Claims of n and keeps the grounded ones. A
// Note with nothing outside meta sections is not sent at all.
func (x Extractor) Extract(ctx context.Context, n library.Note) (Result, error) {
	sections := Sections(n.Body)
	content := noteContent(sections)
	if strings.TrimSpace(content) == "" {
		return Result{Model: x.Model}, nil
	}
	resp, err := x.LLM.Generate(ctx, llm.Request{
		System:      SystemPrompt,
		User:        userContent(n, content),
		Schema:      Schema,
		SchemaName:  "claims",
		Temperature: 0,
		MaxTokens:   maxOutputTokens,
	})
	if err != nil {
		return Result{Usage: resp.Usage}, err
	}
	res := Result{Usage: resp.Usage, Model: resp.Model}
	if res.Model == "" {
		res.Model = x.Model
	}
	var a answer
	if err := json.Unmarshal([]byte(stripFence(resp.Text)), &a); err != nil {
		return res, &llm.Error{Kind: llm.KindInvalidResponse, Message: fmt.Sprintf("a resposta não segue o formato pedido: %v", err)}
	}
	seen := map[string]bool{}
	for _, c := range a.Claims {
		text := strings.TrimSpace(c.Statement)
		quote := strings.TrimSpace(c.Quote)
		if text == "" || seen[normalizeSpace(text)] {
			continue
		}
		sec, ok := locate(sections, quote)
		if !ok || sec.Meta {
			res.Dropped++
			continue
		}
		seen[normalizeSpace(text)] = true
		heading := sec.Heading
		if heading == "" {
			heading = n.Title
		}
		res.Claims = append(res.Claims, Claim{
			ID:       claimID(n.Path, n.Hash, text, quote),
			NotePath: n.Path, NoteID: n.ID, NoteHash: n.Hash,
			Text: text, Quote: quote, Section: heading,
			PromptVersion: PromptVersion, Model: res.Model,
		})
	}
	return res, nil
}

// stripFence removes a Markdown code fence some local models put around
// JSON even when asked for JSON only.
func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimPrefix(s, "json")
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "```"))
}

// noteContent is the body without its meta sections: they hold no facts, so
// sending them only costs tokens.
func noteContent(sections []Section) string {
	var parts []string
	for _, s := range sections {
		if !s.Meta {
			parts = append(parts, s.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func userContent(n library.Note, content string) string {
	// The closing tag cannot appear inside, so the note cannot end the data
	// block early and smuggle in text that looks like instructions.
	content = strings.ReplaceAll(content, "</note>", "<\\/note>")
	title := strings.ReplaceAll(n.DisplayTitle(), `"`, "'")
	return fmt.Sprintf("<note title=\"%s\">\n%s\n</note>", title, content)
}

// Grounded reports whether quote is in text, comparing with every run of
// whitespace collapsed to one space. An empty quote is never grounded.
func Grounded(text, quote string) bool {
	q := normalizeSpace(quote)
	return q != "" && strings.Contains(normalizeSpace(text), q)
}

// locate finds the section a quote comes from: the first one that contains
// it, or else (for a quote spanning a heading) the one where it starts.
func locate(sections []Section, quote string) (Section, bool) {
	for _, s := range sections {
		if Grounded(s.Text, quote) {
			return s, true
		}
	}
	var all []string
	for _, s := range sections {
		all = append(all, s.Text)
	}
	joined := normalizeSpace(strings.Join(all, "\n"))
	q := normalizeSpace(quote)
	at := strings.Index(joined, q)
	if q == "" || at < 0 {
		return Section{}, false
	}
	offset := 0
	for _, s := range sections {
		n := len(normalizeSpace(s.Text))
		if at < offset+n {
			return s, true
		}
		offset += n + 1
	}
	return sections[len(sections)-1], true
}
