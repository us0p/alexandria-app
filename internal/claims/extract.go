package claims

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
)

// Extractor extracts the Claims of a Note version with an LLM.
type Extractor struct {
	LLM llm.Provider
	// Model names the model in the recorded Claims when the provider does
	// not report one.
	Model string
	// Language is the App Language the statements are written in; unknown
	// means applang.Default.
	Language applang.Language
}

// Why a statement from the model did not become a Claim.
const (
	// DropEmpty: the statement is blank.
	DropEmpty = "empty"
	// DropDuplicate: the same statement came earlier in the answer.
	DropDuplicate = "duplicate"
	// DropBadRange: a line number is not in the Note, or start_line is
	// after end_line.
	DropBadRange = "bad-range"
	// DropTooLong: the range has more than MaxRangeLines lines.
	DropTooLong = "too-long"
	// DropMeta: the range touches a meta section (Questions, References…).
	DropMeta = "meta-section"
	// DropNoContent: the range holds only headings and blank lines.
	DropNoContent = "no-content"
	// DropUnsupported: the lines do not back the statement (see Support).
	DropUnsupported = "unsupported"
	// DropKnown: the statement repeats a Claim the Note already keeps.
	DropKnown = "known"
)

// Result is the outcome of extracting one Note version.
type Result struct {
	Claims []Claim
	// Dropped counts the statements that did not become Claims, and Drops
	// breaks that count down by reason (the Drop… constants).
	Dropped int
	Drops   map[string]int
	Usage   llm.Usage
	Model   string
}

func (r *Result) drop(reason string) {
	if r.Drops == nil {
		r.Drops = map[string]int{}
	}
	r.Drops[reason]++
	r.Dropped++
}

// Event returns the claim.note_extracted payload of r for note n.
func (r Result) Event(n library.Note) NoteExtracted {
	ids := make([]string, 0, len(r.Claims))
	for _, c := range r.Claims {
		ids = append(ids, c.ID)
	}
	return NoteExtracted{
		NotePath: n.Path, NoteID: n.ID, NoteHash: n.Hash,
		Claims: len(r.Claims), Dropped: r.Dropped, Drops: r.Drops, ClaimIDs: ids,
		PromptVersion: PromptVersion, Model: r.Model, Usage: r.Usage,
	}
}

// maxOutputTokens bounds one answer: 20 Claims with their line numbers fit
// well within it.
const maxOutputTokens = 4096

type answer struct {
	Claims []struct {
		Statement string `json:"statement"`
		// SourceStatement is the statement in the note's language, for
		// the grounding check only; it is never stored.
		SourceStatement string `json:"source_statement"`
		StartLine       int    `json:"start_line"`
		EndLine         int    `json:"end_line"`
	} `json:"claims"`
}

// Extract asks the LLM for the Claims of n and keeps the grounded ones: a
// statement becomes a Claim only when its line range is valid, outside meta
// sections, holds content and lexically supports it. The quote is taken
// from those lines, so it is always exact. A Note with nothing outside meta
// sections is not sent at all.
func (x Extractor) Extract(ctx context.Context, n library.Note) (Result, error) {
	return x.ExtractNew(ctx, n, nil)
}

// ExtractNew is Extract for a Note that already keeps the Claims stated in
// known: the model is told not to repeat them, and a statement equal to one
// of them (ignoring case and spacing) is dropped as DropKnown. Callers drop
// reworded repeats with DropWhere.
func (x Extractor) ExtractNew(ctx context.Context, n library.Note, known []string) (Result, error) {
	b := newBody(n)
	content := b.numbered()
	if content == "" {
		return Result{Model: x.Model}, nil
	}
	resp, err := x.LLM.Generate(ctx, llm.Request{
		System:      SystemPrompt,
		Purpose:     llm.PurposeClaimExtraction,
		User:        applang.Header(x.Language) + userContent(n, content) + knownContent(known),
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
		return res, &llm.Error{Kind: llm.KindInvalidResponse, Message: fmt.Sprintf("a resposta não segue o formato pedido: %v", err), Code: llm.CodeBadFormat, Args: []any{"err", err}}
	}
	seen := map[string]bool{}
	isKnown := map[string]bool{}
	for _, k := range known {
		isKnown[strings.ToLower(normalizeSpace(k))] = true
	}
	for _, c := range a.Claims {
		text := strings.TrimSpace(html.UnescapeString(c.Statement))
		if text == "" {
			res.drop(DropEmpty)
			continue
		}
		if seen[normalizeSpace(text)] {
			res.drop(DropDuplicate)
			continue
		}
		if isKnown[strings.ToLower(normalizeSpace(text))] {
			res.drop(DropKnown)
			continue
		}
		p, reason := b.passage(c.StartLine, c.EndLine)
		if reason == "" && !Supported(groundingText(text, html.UnescapeString(c.SourceStatement)), p.quote, p.context) {
			reason = DropUnsupported
		}
		if reason != "" {
			res.drop(reason)
			continue
		}
		seen[normalizeSpace(text)] = true
		res.Claims = append(res.Claims, Claim{
			ID:       claimID(n.Path, n.Hash, text, p.quote),
			NotePath: n.Path, NoteID: n.ID, NoteHash: n.Hash,
			Text: text, Quote: p.quote, Section: p.section,
			StartLine: p.start, EndLine: p.end,
			PromptVersion: PromptVersion, Model: res.Model, Language: x.Language.OrDefault(),
		})
	}
	return res, nil
}

// body is a Note body split into numbered lines, each knowing its section.
type body struct {
	title    string
	lines    []string // lines[i] is line i+1
	sections []Section
	of       []int // of[i] is the index in sections of line i+1, or -1
}

func newBody(n library.Note) body {
	b := body{title: n.Title, lines: strings.Split(n.Body, "\n"), sections: Sections(n.Body)}
	b.of = make([]int, len(b.lines))
	for i := range b.of {
		b.of[i] = -1
	}
	for si, s := range b.sections {
		for l := s.Start; l <= s.End && l <= len(b.lines); l++ {
			b.of[l-1] = si
		}
	}
	return b
}

// meta reports whether line l (from 1) is in a meta section.
func (b body) meta(l int) bool {
	si := b.of[l-1]
	return si >= 0 && b.sections[si].Meta
}

// heading reports whether line l (from 1) is a section's heading line.
func (b body) heading(l int) bool {
	si := b.of[l-1]
	return si >= 0 && b.sections[si].Heading != "" && b.sections[si].Start == l
}

// content reports whether line l (from 1) holds text: not blank, not a
// heading.
func (b body) content(l int) bool {
	return strings.TrimSpace(b.lines[l-1]) != "" && !b.heading(l)
}

// numbered is the body without meta sections or blank lines, each line
// prefixed with its number: "12| text". It is "" when no content is left.
func (b body) numbered() string {
	var sb strings.Builder
	hasContent := false
	for l := 1; l <= len(b.lines); l++ {
		if b.meta(l) || strings.TrimSpace(b.lines[l-1]) == "" {
			continue
		}
		hasContent = hasContent || b.content(l)
		sb.WriteString(strconv.Itoa(l))
		sb.WriteString("| ")
		sb.WriteString(b.lines[l-1])
		sb.WriteByte('\n')
	}
	if !hasContent {
		return ""
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

// passage is the part of the Note a Claim rests on.
type passage struct {
	start, end int // the content lines, from 1
	quote      string
	section    string
	// context is the Note title and the headings above the passage.
	context string
}

// passage validates the range start..end and returns the passage it
// points at, trimmed of blank and heading lines at both ends. On failure
// it returns why (a Drop… reason).
func (b body) passage(start, end int) (passage, string) {
	switch {
	case start < 1 || end > len(b.lines) || start > end:
		return passage{}, DropBadRange
	case end-start+1 > MaxRangeLines:
		return passage{}, DropTooLong
	}
	for l := start; l <= end; l++ {
		if b.meta(l) {
			return passage{}, DropMeta
		}
	}
	for start <= end && !b.content(start) {
		start++
	}
	for end >= start && !b.content(end) {
		end--
	}
	if start > end {
		return passage{}, DropNoContent
	}
	p := passage{start: start, end: end, quote: strings.Join(b.lines[start-1:end], "\n")}
	ctx := []string{b.title}
	if si := b.of[start-1]; si >= 0 {
		p.section = b.sections[si].Heading
		ctx = append(ctx, b.headingPath(si)...)
	}
	if p.section == "" {
		p.section = b.title
	}
	p.context = strings.Join(ctx, "\n")
	return p, ""
}

// headingPath returns the heading of section si and of every section
// above it in the outline.
func (b body) headingPath(si int) []string {
	var out []string
	level := 7
	for i := si; i >= 0; i-- {
		s := b.sections[i]
		if s.Heading != "" && s.Level < level {
			out = append(out, s.Heading)
			level = s.Level
		}
	}
	return out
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

// DropWhere drops the Claims for which drop is true, counting them under
// reason.
func (r *Result) DropWhere(reason string, drop func(Claim) bool) {
	kept := r.Claims[:0]
	for _, c := range r.Claims {
		if drop(c) {
			r.drop(reason)
			continue
		}
		kept = append(kept, c)
	}
	r.Claims = kept
}

// knownContent lists the Claims a Note already keeps, as data.
func knownContent(known []string) string {
	if len(known) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n<known>\n")
	for _, k := range known {
		b.WriteString("- ")
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(k, "\n", " "), "</known>", "<\\/known>"))
		b.WriteByte('\n')
	}
	b.WriteString("</known>")
	return b.String()
}

func userContent(n library.Note, content string) string {
	// The closing tag cannot appear inside, so the note cannot end the data
	// block early and smuggle in text that looks like instructions.
	content = strings.ReplaceAll(content, "</note>", "<\\/note>")
	title := strings.ReplaceAll(n.DisplayTitle(), `"`, "'")
	return fmt.Sprintf("<note title=\"%s\">\n%s\n</note>", title, content)
}

// groundingText is the wording the grounding check compares with the note:
// the model's rendering of the statement in the note's own language when it
// gave one, since a statement in the App Language shares no words with a
// note in another.
func groundingText(statement, source string) string {
	if s := strings.TrimSpace(source); s != "" {
		return s
	}
	return statement
}
