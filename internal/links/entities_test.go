package links_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
)

func TestInferDecodesHTMLEntitiesInTheRationale(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"relation":"depends-on","rationale":"Recurs&atilde;o depende da pilha &amp; dos frames."}`}}}}
	got, err := links.Inferrer{LLM: fake}.Infer(t.Context(), links.InferInput{ItemID: "link:1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Rationale != "Recursão depende da pilha & dos frames." {
		t.Errorf("rationale = %q", got.Rationale)
	}
}
