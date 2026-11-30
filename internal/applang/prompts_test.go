package applang_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

func TestParseAndNames(t *testing.T) {
	tests := []struct {
		in   string
		want applang.Language
		ok   bool
	}{
		{"pt-BR", applang.PTBR, true},
		{"pt", applang.PTBR, true},
		{"PT_br", applang.PTBR, true},
		{"en", applang.EN, true},
		{"en-US", applang.EN, true},
		{" EN ", applang.EN, true},
		{"fr", "", false},
		{"", "", false},
		{"english", "", false},
	}
	for _, tt := range tests {
		got, ok := applang.Parse(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Parse(%q) = %q, %v", tt.in, got, ok)
		}
	}
	if applang.Language("").Name() != "Brazilian Portuguese" || applang.EN.Name() != "English" || applang.Language("xx").OrDefault() != applang.PTBR {
		t.Error("an unknown language is the default, Brazilian Portuguese")
	}
}

// Every prompt that writes text for the user starts its user content with the
// App Language, and says in its system prompt to write in it.
func TestEveryPromptCarriesTheAppLanguage(t *testing.T) {
	note := []byte("# Slices\n\nA slice is a view over an array.\n")
	n := library.ParseNote("a.md", note, library.FileMeta{})
	claim := claims.Claim{ID: "c1", NotePath: "a.md", NoteHash: noteedit.Hash(note), Text: "A slice is a view.", Quote: "A slice is a view over an array.", StartLine: 3, EndLine: 3}
	other := claims.Claim{ID: "c2", Text: "Arrays have a fixed size."}

	type call func(ctx context.Context, p llm.Provider, l applang.Language) error
	prompts := []struct {
		name   string
		system string
		call   call
	}{
		{"Claim extraction", claims.SystemPrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, err := claims.Extractor{LLM: p, Language: l}.Extract(ctx, n)
			return err
		}},
		{"Question and distractor generation", questions.SystemPrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, err := questions.Generator{LLM: p, Language: l}.Generate(ctx, []questions.Need{{Claim: claim, Format: questions.FormatMultipleChoice, Tier: questions.TierDefinition}})
			return err
		}},
		{"Correction and explanation", review.CorrectionPrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, err := review.Corrector{LLM: p}.Correct(ctx, review.CorrectionInput{Claim: "c", Question: "q", Expected: "e", Answer: "a", Language: l})
			return err
		}},
		{"Contradiction explanation", claims.ContradictionPrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, err := claims.Judge{LLM: p, Language: l}.Judge(ctx, claim, other, "A", "B", 0.9)
			return err
		}},
		{"Link rationale", links.InferPrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, err := links.Inferrer{LLM: p, Language: l}.Infer(ctx, links.InferInput{SourceTitle: "A", TargetTitle: "B"})
			return err
		}},
		{"Note correction explanation", noteedit.CorrectionPrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, _, err := noteedit.Corrector{LLM: p, Language: l}.ProposeCorrection(ctx, claim, note, "", time.Now())
			return err
		}},
		{"Warning fix: Topics", noteedit.TopicsPrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, _, err := noteedit.WarningFixer{LLM: p, Language: l}.ProposeTopics(ctx, "a.md", []byte("# A\n"), nil, func([]string) string { return "" }, time.Now())
			return err
		}},
		{"Warning fix: type", noteedit.TypePrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, _, err := noteedit.WarningFixer{LLM: p, Language: l}.ProposeType(ctx, "a.md", []byte("---\ntype: x\n---\n# A\n"), func(library.NoteType) string { return "" }, time.Now())
			return err
		}},
		{"Warning fix: frontmatter", noteedit.FrontmatterPrompt, func(ctx context.Context, p llm.Provider, l applang.Language) error {
			_, _, err := noteedit.WarningFixer{LLM: p, Language: l}.ProposeFrontmatter(ctx, "a.md", []byte("---\nid: a: b\n---\n# A\n"), "", time.Now())
			return err
		}},
	}
	langs := []struct {
		set  applang.Language
		name string
	}{
		{applang.PTBR, "Brazilian Portuguese"}, {applang.EN, "English"}, {"", "Brazilian Portuguese"},
	}
	for _, pr := range prompts {
		for _, l := range langs {
			t.Run(pr.name+"/"+string(l.set), func(t *testing.T) {
				fake := &llmtest.Fake{}
				_ = pr.call(t.Context(), fake, l.set) // the answer is empty JSON: only the request matters
				calls := fake.Calls()
				if len(calls) != 1 {
					t.Fatalf("calls = %d", len(calls))
				}
				req := calls[0]
				if want := "<app_language>" + l.name + "</app_language>\n"; !strings.HasPrefix(req.User, want) {
					t.Errorf("user content does not start with %q:\n%.80s", want, req.User)
				}
				if req.System != pr.system {
					t.Error("the system prompt changed with the language: the language belongs to the user content")
				}
				if !strings.Contains(pr.system, "<app_language>") || strings.Contains(strings.ToLower(pr.system), "same language as the statement") {
					t.Errorf("the system prompt does not tell the model to use the App Language")
				}
			})
		}
	}
}

// Quoted passages stay in the Note's words, Corrections accept any language
// and a Note edit's lines stay in the Note's language.
func TestPromptsKeepSourceTextAndAcceptAnyAnswerLanguage(t *testing.T) {
	if !strings.Contains(review.CorrectionPrompt, "Accept any language") {
		t.Error("Corrections must still accept answers in any language")
	}
	if !strings.Contains(noteedit.CorrectionPrompt, "same language as the note, never in the App Language") {
		t.Error("corrected lines of a Note stay in the Note's language")
	}
	if strings.Contains(claims.SystemPrompt, "Do not translate") {
		t.Error("extraction no longer keeps the Note's language")
	}
}
