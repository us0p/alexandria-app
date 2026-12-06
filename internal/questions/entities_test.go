package questions_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/questions"
)

func TestRewriteDecodesHTMLEntities(t *testing.T) {
	claim := claims.Claim{ID: "c1", Text: "A água ferve a 100 °C.", Quote: "A água ferve a 100 °C."}
	old := questions.Question{ID: "old", ClaimID: "c1", Format: questions.FormatOpen, Tier: questions.TierDefinition, Prompt: "x?", Answer: "y"}
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"prompt":"Qual a defini&ccedil;&atilde;o?","answer":"Fun&ccedil;&atilde;o &amp; mais","options":[],"correct_index":0}`}}}}
	q, err := questions.Generator{LLM: fake}.Rewrite(t.Context(), claim, old, nil)
	if err != nil {
		t.Fatal(err)
	}
	if q.Prompt != "Qual a definição?" || q.Answer != "Função & mais" {
		t.Errorf("rewritten = %q / %q", q.Prompt, q.Answer)
	}
}

func TestGenerateDecodesHTMLEntities(t *testing.T) {
	fake := answering(
		item(1, "Qual a defini&ccedil;&atilde;o?", "Fun&ccedil;&atilde;o &amp; mais", nil, 0),
	)
	res, err := questions.Generator{LLM: fake}.Generate(t.Context(), []questions.Need{
		{Claim: recursion, Format: questions.FormatOpen, Tier: questions.TierDefinition},
	})
	if err != nil {
		t.Fatal(err)
	}
	if q := res.Questions[0]; q == nil || q.Prompt != "Qual a definição?" || q.Answer != "Função & mais" {
		t.Errorf("question = %+v", q)
	}
	mc := answering(item(1, "Qual?", "", []string{"Fun&ccedil;&atilde;o", "Pilha &amp; fila", "Árvore", "Grafo"}, 0))
	res, err = questions.Generator{LLM: mc}.Generate(t.Context(), []questions.Need{
		{Claim: recursion, Format: questions.FormatMultipleChoice, Tier: questions.TierDefinition},
	})
	if err != nil {
		t.Fatal(err)
	}
	q := res.Questions[0]
	if q == nil || q.Options[0] != "Função" || q.Options[1] != "Pilha & fila" || q.Answer != "Função" {
		t.Errorf("multiple choice = %+v", q)
	}
}
