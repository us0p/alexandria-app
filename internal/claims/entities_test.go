package claims_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
)

func TestJudgeDecodesHTMLEntitiesInTheExplanation(t *testing.T) {
	a := claims.Claim{ID: "a", Text: "x"}
	b := claims.Claim{ID: "b", Text: "y"}
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"contradicts":true,"wrong":"a","explanation":"Uma exige ordena&ccedil;&atilde;o &amp; a outra n&atilde;o."}`}}}}
	j, err := claims.Judge{LLM: fake}.Judge(t.Context(), a, b, "", "", 0.7)
	if err != nil {
		t.Fatal(err)
	}
	if j.Explanation != "Uma exige ordenação & a outra não." {
		t.Errorf("explanation = %q", j.Explanation)
	}
}
