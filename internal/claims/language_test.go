package claims_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
)

// A Claim is written in the App Language whatever the Note's language is, and
// the grounding check compares the Note's words with the model's rendering of
// the statement in the Note's own language.
func TestExtractWritesInTheAppLanguageAndGroundsOnTheNotesWords(t *testing.T) {
	n := library.ParseNote("notes/recursao.md", []byte("# Recursão\n\nUma função recursiva precisa de um caso base que encerra a recursão.\n"), library.FileMeta{})
	tests := []struct {
		name       string
		lang       applang.Language
		answer     string
		wantClaims int
		wantLang   applang.Language
		wantDrop   string
	}{
		{
			"English Claim from a Portuguese Note, grounded on its wording", applang.EN,
			`{"claims":[{"statement":"A recursive function needs a base case that ends the recursion.","source_statement":"Uma função recursiva precisa de um caso base que encerra a recursão.","start_line":3,"end_line":3}]}`,
			1, applang.EN, "",
		},
		{
			"English Claim without the Note's wording cannot be grounded", applang.EN,
			`{"claims":[{"statement":"A recursive function needs a base case that ends the recursion.","source_statement":"","start_line":3,"end_line":3}]}`,
			0, "", claims.DropUnsupported,
		},
		{
			"Portuguese Claim needs no second wording", applang.PTBR,
			`{"claims":[{"statement":"Uma função recursiva precisa de um caso base.","start_line":3,"end_line":3}]}`,
			1, applang.PTBR, "",
		},
		{
			"no language given is Portuguese", "",
			`{"claims":[{"statement":"Uma função recursiva precisa de um caso base.","start_line":3,"end_line":3}]}`,
			1, applang.PTBR, "",
		},
		{
			"an invented source_statement does not back a wrong range", applang.EN,
			`{"claims":[{"statement":"Go has goroutines.","source_statement":"Go tem goroutines.","start_line":3,"end_line":3}]}`,
			0, "", claims.DropUnsupported,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: tt.answer}}}}
			res, err := claims.Extractor{LLM: fake, Model: "m", Language: tt.lang}.Extract(t.Context(), n)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Claims) != tt.wantClaims || res.Drops[tt.wantDrop] != 1-tt.wantClaims {
				t.Fatalf("claims %+v, drops %v", res.Claims, res.Drops)
			}
			for _, c := range res.Claims {
				if c.Language != tt.wantLang {
					t.Errorf("Language = %q, want %q", c.Language, tt.wantLang)
				}
				if c.Quote != "Uma função recursiva precisa de um caso base que encerra a recursão." {
					t.Errorf("the quote stays in the Note's own words: %q", c.Quote)
				}
			}
		})
	}
}
