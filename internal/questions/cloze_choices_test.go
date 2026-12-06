package questions

import (
	"slices"
	"testing"
)

func TestDeriveClozeDistractors(t *testing.T) {
	sources := []string{
		"Goroutines são agendadas pelo runtime em threads do sistema",
		"Channels sincronizam goroutines e transportam valores",
		"O compilador verifica interfaces implícitas",
	}
	tests := []struct {
		name           string
		answer, prompt string
		sources        []string
		n              int
		want           []string
	}{
		{
			name:    "closest in length and capitalization first, never the answer or the prompt's words",
			answer:  "runtime",
			prompt:  "_____ agenda goroutines",
			sources: sources, n: 3,
			want: []string{"sistema", "threads", "valores"},
		},
		{name: "a capitalized answer prefers capitalized words", answer: "Channels", prompt: "_____ sincronizam", sources: sources, n: 1, want: []string{"Goroutines"}},
		{name: "fewer candidates than asked", answer: "x", prompt: "_____", sources: []string{"só um"}, n: 3, want: nil},
		{name: "no sources", answer: "runtime", prompt: "_____", n: 3, want: nil},
		{name: "stop words and short words are never offered", answer: "runtime", prompt: "_____", sources: []string{"o a de para com que"}, n: 3, want: nil},
		{name: "accents and case do not make a duplicate", answer: "função", prompt: "_____", sources: []string{"Funcao FUNÇÃO"}, n: 3, want: nil},
		{name: "a repeated word counts once", answer: "runtime", prompt: "_____", sources: []string{"canais canais Canais"}, n: 3, want: []string{"canais"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DeriveClozeDistractors(tt.answer, tt.prompt, tt.sources, tt.n)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			if again := DeriveClozeDistractors(tt.answer, tt.prompt, tt.sources, tt.n); !slices.Equal(got, again) {
				t.Errorf("not deterministic: %v then %v", got, again)
			}
		})
	}
}

func TestWithChoices(t *testing.T) {
	cloze := Question{Format: FormatCloze, Prompt: "_____ é rápido", Answer: "Go"}
	tests := []struct {
		name  string
		words []string
		want  []string
	}{
		{"answer plus three words", []string{"Rust", "Java", "Ruby"}, []string{"Go", "Rust", "Java", "Ruby"}},
		{"extra words are cut", []string{"Rust", "Java", "Ruby", "Zig"}, []string{"Go", "Rust", "Java", "Ruby"}},
		{"the answer and repeats are skipped", []string{"go", "Rust", "rust", "Java", "Ruby"}, []string{"Go", "Rust", "Java", "Ruby"}},
		{"too few distinct words keeps the text field", []string{"Rust", "Java"}, nil},
		{"none", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := WithChoices(cloze, tt.words)
			if !slices.Equal(got.Options, tt.want) {
				t.Errorf("options = %v, want %v", got.Options, tt.want)
			}
			if got.Correct != 0 || got.Answer != "Go" {
				t.Errorf("correct = %d, answer = %q", got.Correct, got.Answer)
			}
		})
	}
	if len(cloze.Options) != 0 {
		t.Error("the stored Question changed")
	}
}

func TestCheckClozeAsChoices(t *testing.T) {
	typed := Question{Format: FormatCloze, Answer: "Go"}
	if !Check(typed, Response{Choice: -1, Text: " go. "}) || Check(typed, Response{Choice: 0}) {
		t.Error("a cloze without options is still checked by the word typed")
	}
	chosen := WithChoices(typed, []string{"Rust", "Java", "Ruby"})
	chosen.Options, chosen.Correct = []string{"Rust", "Ruby", "Go", "Java"}, 2
	if !Check(chosen, Response{Choice: 2}) {
		t.Error("the right choice was refused")
	}
	for _, c := range []int{0, 1, 3, -1, 9} {
		if Check(chosen, Response{Choice: c, Text: "Go"}) {
			t.Errorf("choice %d was accepted", c)
		}
	}
}
