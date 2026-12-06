package noteedit

import (
	"strings"
	"testing"
)

func TestProposeCorrectionDecodesEntitiesInTheReasonOnly(t *testing.T) {
	fake := reply(`{"changed": true, "lines": ["4| - Each call uses stack &amp; frames."], "reason": "Chamadas usam a pilha &amp; n&atilde;o o heap."}`)
	e, _, err := Corrector{LLM: fake}.ProposeCorrection(t.Context(), recursionClaim(), []byte(recursionNote), "", day)
	if err != nil {
		t.Fatal(err)
	}
	if e.Reason != "Chamadas usam a pilha & não o heap." {
		t.Errorf("reason = %q", e.Reason)
	}
	out, err := e.Patch.Apply([]byte(recursionNote))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "stack &amp; frames.") {
		t.Errorf("Note content must stay verbatim:\n%s", out)
	}
}

func TestOrFallbackDecodesEntities(t *testing.T) {
	if got := orFallback("Falta o t&iacute;tulo", "x"); got != "Falta o título" {
		t.Errorf("got %q", got)
	}
	if got := orFallback("  ", "x"); got != "x" {
		t.Errorf("got %q", got)
	}
}
