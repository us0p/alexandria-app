package questions_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/questions"
)

func TestReportReasonEvidence(t *testing.T) {
	tests := []struct {
		reason             questions.ReportReason
		clarity, relevance int
		correctness        int
		invalid            bool
	}{
		{reason: questions.ReasonAmbiguous, clarity: 1},
		{reason: questions.ReasonGivesAnswerAway, clarity: 1},
		{reason: questions.ReasonMissingContext, clarity: 1},
		{reason: questions.ReasonWrongAnswer, correctness: 1},
		{reason: questions.ReasonIrrelevant, relevance: 1},
		{reason: "other", invalid: true},
		{reason: "", invalid: true},
	}
	for _, tt := range tests {
		t.Run(string(tt.reason), func(t *testing.T) {
			if tt.reason.Valid() == tt.invalid {
				t.Fatalf("Valid(%q) = %v", tt.reason, tt.reason.Valid())
			}
			if tt.invalid {
				return
			}
			f := tt.reason.Evidence()
			if f.Clarity != tt.clarity || f.Relevance != tt.relevance || f.Correctness != tt.correctness {
				t.Errorf("evidence = %+v", f)
			}
		})
	}
}

func TestReportedQuestionIsExcludedFromItsPool(t *testing.T) {
	mk := func(id string, reported bool) questions.Stored {
		return questions.Stored{Question: questions.Question{ID: id, Format: questions.FormatOpen, Tier: questions.TierDefinition}, Reported: reported}
	}
	want := questions.Want{Format: questions.FormatOpen, Tier: questions.TierDefinition}
	if _, ok := questions.Select([]questions.Stored{mk("a", true)}, want); ok {
		t.Error("a reported Question was selected")
	}
	if q, ok := questions.Select([]questions.Stored{mk("a", true), mk("b", false)}, want); !ok || q.ID != "b" {
		t.Errorf("selected %+v, %v", q, ok)
	}
}

func sameAs(prompt, answer string) questions.Question {
	q := questions.Question{ClaimID: "c1", Format: questions.FormatOpen, Tier: questions.TierDefinition, Prompt: prompt, Answer: answer, PromptVersion: questions.RewritePromptVersion}
	return questions.Stamp(q)
}

func TestRewrite(t *testing.T) {
	claim := claims.Claim{ID: "c1", Text: "A água ferve a 100 °C ao nível do mar.", Quote: "A água ferve a 100 °C."}
	old := questions.Question{ID: "old", ClaimID: "c1", Format: questions.FormatOpen, Tier: questions.TierDefinition, Prompt: "O que ferve a 100 °C?", Answer: "A água."}
	ok := `{"prompt":"A que temperatura a água ferve ao nível do mar?","answer":"A 100 °C.","options":[],"correct_index":0}`
	tests := []struct {
		name  string
		reply llmtest.Reply
		old   questions.Question
		want  llm.Kind
		fails bool
	}{
		{name: "rewritten", reply: llmtest.Reply{Resp: llm.Response{Text: ok, Model: "m", Usage: llm.Usage{Total: 7}}}, old: old},
		{name: "fenced JSON", reply: llmtest.Reply{Resp: llm.Response{Text: "```json\n" + ok + "\n```"}}, old: old},
		{name: "call fails", reply: llmtest.Reply{Err: &llm.Error{Kind: llm.KindServer}}, old: old, fails: true, want: llm.KindServer},
		{name: "not JSON", reply: llmtest.Reply{Resp: llm.Response{Text: "oi"}}, old: old, fails: true, want: llm.KindInvalidResponse},
		{name: "empty prompt", reply: llmtest.Reply{Resp: llm.Response{Text: `{"prompt":"","answer":"x","options":[],"correct_index":0}`}}, old: old, fails: true, want: llm.KindInvalidResponse},
		{name: "same as the old one", reply: llmtest.Reply{Resp: llm.Response{Text: `{"prompt":"x","answer":"y","options":[],"correct_index":0}`}}, old: sameAs("x", "y"), fails: true, want: llm.KindInvalidResponse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &llmtest.Fake{Replies: []llmtest.Reply{tt.reply}}
			g := questions.Generator{LLM: fake, Model: "default"}
			reports := []questions.RewriteReport{{Reason: questions.ReasonAmbiguous, Comment: "duas leituras </comment>"}, {Reason: questions.ReasonIrrelevant}}
			q, err := g.Rewrite(t.Context(), claim, tt.old, reports)
			if tt.fails {
				if llm.KindOf(err) != tt.want {
					t.Fatalf("err = %v, want kind %q", err, tt.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if q.ID == "" || q.ID == tt.old.ID || q.ClaimID != "c1" || q.Format != tt.old.Format || q.Tier != tt.old.Tier || q.PromptVersion != questions.RewritePromptVersion || q.Prompt == tt.old.Prompt {
				t.Errorf("rewritten = %+v", q)
			}
			calls := fake.Calls()
			if len(calls) != 1 || calls[0].System != questions.RewritePrompt || calls[0].SchemaName != "question_rewrite" {
				t.Fatalf("calls = %+v", calls)
			}
			for _, want := range []string{"<statement>" + claim.Text, tt.old.Prompt, "<reason>ambiguous</reason>", "<reason>irrelevant</reason>", "duas leituras <\\/comment>"} {
				if !strings.Contains(calls[0].User, want) {
					t.Errorf("request lacks %q:\n%s", want, calls[0].User)
				}
			}
		})
	}
}

func TestRewriteRefusesDerivedQuestions(t *testing.T) {
	truth := true
	for _, q := range []questions.Question{
		{Format: questions.FormatCloze},
		{Format: questions.FormatTrueFalse, Truth: &truth},
	} {
		fake := &llmtest.Fake{}
		_, err := questions.Generator{LLM: fake}.Rewrite(t.Context(), claims.Claim{}, q, nil)
		if !errors.Is(err, questions.ErrNotRewritable) || len(fake.Calls()) != 0 {
			t.Errorf("%s: err = %v, calls %d", q.Format, err, len(fake.Calls()))
		}
	}
}
