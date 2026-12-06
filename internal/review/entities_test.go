package review_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/review"
)

func TestCorrectDecodesHTMLEntitiesInTheExplanation(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"verdict":"wrong","explanation":"Falta a defini&ccedil;&atilde;o &amp; o caso base."}`}}}}
	c, err := review.Corrector{LLM: fake}.Correct(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if c.Explanation != "Falta a definição & o caso base." {
		t.Errorf("explanation = %q", c.Explanation)
	}
}
