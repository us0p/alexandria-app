package llm_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/llm"
)

func TestDecodeEntities(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"plain", "plain"},
		{"fun&ccedil;&atilde;o", "função"},
		{"a &amp; b", "a & b"},
		{"&lt;b&gt;", "<b>"},
		{"&#231;", "ç"},
		{"já ç", "já ç"},
		{"&bogus;", "&bogus;"},
	} {
		if got := llm.DecodeEntities(tc.in); got != tc.want {
			t.Errorf("DecodeEntities(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
