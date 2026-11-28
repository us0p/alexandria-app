package challenge_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
)

// seen returns n seen, auto-checked Questions about Claims, q00 to q(n-1).
func seen(n int) []challenge.Question {
	qs := make([]challenge.Question, n)
	for i := range qs {
		qs[i] = challenge.Question{
			ID:     fmt.Sprintf("q%02d", i),
			Source: challenge.SourceClaim,
			Format: challenge.FormatMultipleChoice,
			Seen:   true,
			Text:   "What does this question ask about?",
		}
	}
	return qs
}

func ids(qs []challenge.Question) []string {
	out := make([]string, len(qs))
	for i, q := range qs {
		out[i] = q.ID
	}
	return out
}

func TestFormatAutoChecked(t *testing.T) {
	tests := []struct {
		f    challenge.Format
		want bool
	}{
		{challenge.FormatMultipleChoice, true},
		{challenge.FormatCloze, true},
		{challenge.FormatTrueFalse, true},
		{challenge.FormatOpen, false},
		{"", false},
	}
	for _, tt := range tests {
		if got := tt.f.AutoChecked(); got != tt.want {
			t.Errorf("%q.AutoChecked() = %v, want %v", tt.f, got, tt.want)
		}
	}
}

func TestEligible(t *testing.T) {
	q := func(id string, src challenge.Source, f challenge.Format, s bool) challenge.Question {
		return challenge.Question{ID: id, Source: src, Format: f, Seen: s}
	}
	claim, link := challenge.SourceClaim, challenge.SourceLink
	mc := challenge.FormatMultipleChoice
	all := []challenge.Question{
		q("c", claim, mc, true),
		q("a", claim, challenge.FormatCloze, true),
		q("b", claim, challenge.FormatTrueFalse, true),
		q("unseen", claim, mc, false),
		q("open", claim, challenge.FormatOpen, true),
		q("l1", link, mc, true),
		q("l2", link, challenge.FormatOpen, true),
		q("a", claim, mc, true), // duplicate ID
	}
	tests := []struct {
		name string
		kind challenge.Kind
		in   []challenge.Question
		want []string
	}{
		{"timed keeps seen auto-checked claim questions, sorted, deduped", challenge.KindTimed, all, []string{"a", "b", "c"}},
		{"connection keeps link questions", challenge.KindConnection, all, []string{"l1"}},
		{"none", challenge.KindTimed, nil, []string{}},
		{"only unseen", challenge.KindTimed, []challenge.Question{q("x", claim, mc, false)}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ids(challenge.Eligible(tt.kind, tt.in))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Eligible() = %v, want %v", got, tt.want)
			}
		})
	}
	if got := challenge.Eligible(challenge.KindTimed, all)[0].Format; got != challenge.FormatCloze {
		t.Errorf("duplicate ID kept %q, want the first occurrence (cloze)", got)
	}
}

func TestMissing(t *testing.T) {
	tests := []struct {
		eligible int
		level    challenge.Level
		want     int
	}{
		{0, 1, 10},
		{9, 1, 1},
		{10, 1, 0},
		{50, 1, 0},
		{10, 2, 5},
		{14, 2, 1},
		{15, 2, 0},
		{15, 3, 5},
		{20, 3, 0},
	}
	for _, tt := range tests {
		if got := challenge.Missing(tt.eligible, tt.level); got != tt.want {
			t.Errorf("Missing(%d, %d) = %d, want %d", tt.eligible, tt.level, got, tt.want)
		}
	}
}

func TestDrawBlockedReason(t *testing.T) {
	tests := []struct {
		missing int
		blocked bool
		want    string
	}{
		{0, false, ""},
		{1, true, "falta 1 pergunta vista"},
		{2, true, "faltam 2 perguntas vistas"},
		{10, true, "faltam 10 perguntas vistas"},
	}
	for _, tt := range tests {
		d := challenge.Draw{Missing: tt.missing}
		if d.Blocked() != tt.blocked || d.BlockedReason() != tt.want {
			t.Errorf("Missing %d: Blocked() = %v, BlockedReason() = %q", tt.missing, d.Blocked(), d.BlockedReason())
		}
	}
}

func TestDrawQuestions(t *testing.T) {
	timed := func(l challenge.Level) challenge.Challenge {
		return challenge.Challenge{Kind: challenge.KindTimed, Topic: "golang", Level: l}
	}
	tests := []struct {
		name    string
		ch      challenge.Challenge
		pool    []challenge.Question
		want    int
		missing int
	}{
		{"level 1 exact", timed(1), seen(10), 10, 0},
		{"level 1 from many", timed(1), seen(40), 10, 0},
		{"level 1 one short", timed(1), seen(9), 0, 1},
		{"level 1 empty topic", timed(1), nil, 0, 10},
		{"level 2", timed(2), seen(15), 15, 0},
		{"level 2 short", timed(2), seen(12), 0, 3},
		{"level 3", timed(3), seen(25), 20, 0},
		{"level 3 short", timed(3), seen(19), 0, 1},
		{"duplicates do not count", timed(1), append(seen(9), seen(9)...), 0, 1},
		{"connection draws no claim questions", challenge.Challenge{Kind: challenge.KindConnection, Topic: "golang", Level: 1}, seen(20), 0, 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := challenge.DrawQuestions(tt.ch, tt.pool, rand.New(rand.NewPCG(1, 2)))
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Questions) != tt.want || d.Missing != tt.missing {
				t.Fatalf("got %d questions, missing %d; want %d, missing %d", len(d.Questions), d.Missing, tt.want, tt.missing)
			}
			got := ids(d.Questions)
			slices.Sort(got)
			if len(slices.Compact(got)) != len(d.Questions) {
				t.Errorf("a Question repeats within the run: %v", ids(d.Questions))
			}
		})
	}
}

func TestDrawQuestionsIsSeededAndOrderIndependent(t *testing.T) {
	ch := challenge.Challenge{Kind: challenge.KindTimed, Topic: "golang", Level: 1}
	pool := seen(30)
	reversed := slices.Clone(pool)
	slices.Reverse(reversed)

	a, _ := challenge.DrawQuestions(ch, pool, rand.New(rand.NewPCG(7, 7)))
	b, _ := challenge.DrawQuestions(ch, reversed, rand.New(rand.NewPCG(7, 7)))
	c, _ := challenge.DrawQuestions(ch, pool, rand.New(rand.NewPCG(8, 8)))
	if !slices.Equal(ids(a.Questions), ids(b.Questions)) {
		t.Errorf("same seed, different input order: %v vs %v", ids(a.Questions), ids(b.Questions))
	}
	if slices.Equal(ids(a.Questions), ids(c.Questions)) {
		t.Errorf("different seeds drew the same run: %v", ids(a.Questions))
	}
	if slices.IsSorted(ids(a.Questions)) {
		t.Errorf("draw is not shuffled: %v", ids(a.Questions))
	}
	if !slices.Equal(ids(pool), ids(seen(30))) {
		t.Error("draw changed the caller's slice")
	}
}

func TestDrawQuestionsCoversThePool(t *testing.T) {
	ch := challenge.Challenge{Kind: challenge.KindTimed, Topic: "golang", Level: 1}
	pool := seen(12)
	rng := rand.New(rand.NewPCG(3, 4))
	hit := map[string]bool{}
	for range 200 {
		d, _ := challenge.DrawQuestions(ch, pool, rng)
		for _, q := range d.Questions {
			hit[q.ID] = true
		}
	}
	if len(hit) != len(pool) {
		t.Errorf("200 draws reached %d of %d Questions", len(hit), len(pool))
	}
}

func TestDrawQuestionsInvalid(t *testing.T) {
	_, err := challenge.DrawQuestions(challenge.Challenge{Kind: challenge.KindTimed, Topic: "golang", Level: 9}, seen(30), rand.New(rand.NewPCG(1, 1)))
	if !errors.Is(err, challenge.ErrInvalidChallenge) {
		t.Errorf("err = %v, want ErrInvalidChallenge", err)
	}
}

func words(n int) string { return strings.TrimSpace(strings.Repeat("w ", n)) }

func TestQuestionWordsAndReadingTime(t *testing.T) {
	tests := []struct {
		name  string
		q     challenge.Question
		words int
		time  time.Duration
	}{
		{"empty", challenge.Question{}, 0, 5 * time.Second},
		{"prompt only", challenge.Question{Text: "Is a slice a view over an array?"}, 8, 5*time.Second + 8*300*time.Millisecond},
		{"extra whitespace", challenge.Question{Text: "  a\tb\n c  "}, 3, 5*time.Second + 900*time.Millisecond},
		{"options count", challenge.Question{Text: words(12), Options: []string{words(3), words(3), words(3), words(3)}}, 24, 12200 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.q.Words(); got != tt.words {
				t.Errorf("Words() = %d, want %d", got, tt.words)
			}
			if got := tt.q.ReadingTime(); got != tt.time {
				t.Errorf("ReadingTime() = %v, want %v", got, tt.time)
			}
		})
	}
}

func TestTimeBudget(t *testing.T) {
	typical := func(n int) []challenge.Question {
		qs := make([]challenge.Question, n)
		for i := range qs {
			qs[i] = challenge.Question{Text: words(12), Options: []string{words(3), words(3), words(3), words(3)}}
		}
		return qs
	}
	tests := []struct {
		name  string
		qs    []challenge.Question
		level challenge.Level
		want  time.Duration
	}{
		// 10 × 12.2 s = 122 s at 100 %.
		{"typical level 1 lands near 2:00", typical(10), 1, 2*time.Minute + 2*time.Second},
		// 15 × 12.2 s = 183 s; 85 % = 155.55 s, truncated.
		{"typical level 2", typical(15), 2, 2*time.Minute + 35*time.Second},
		// 20 × 12.2 s = 244 s; 70 % = 170.8 s, truncated.
		{"typical level 3", typical(20), 3, 2*time.Minute + 50*time.Second},
		{"no questions", nil, 1, 0},
		// Ten bare true/false prompts of 6 words: 10 × 6.8 s = 68 s.
		{"short true/false", func() []challenge.Question {
			qs := make([]challenge.Question, 10)
			for i := range qs {
				qs[i] = challenge.Question{Text: words(6), Format: challenge.FormatTrueFalse}
			}
			return qs
		}(), 1, 68 * time.Second},
		{"longer questions get more time", []challenge.Question{{Text: words(100)}}, 1, 35 * time.Second},
		{"invalid level allows nothing", typical(10), 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := challenge.TimeBudget(tt.qs, tt.level); got != tt.want {
				t.Errorf("TimeBudget() = %v, want %v", got, tt.want)
			}
		})
	}
}
