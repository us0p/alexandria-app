package projection_test

import (
	"slices"
	"testing"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/translation"
)

// translationTables are the App Language and Translation tables.
var translationTables = []string{"app_language", "written_language", "claim_translations", "question_translations"}

func qtext(qid string, lang applang.Language, prompt string) translation.QuestionText {
	return translation.QuestionText{QuestionID: qid, Language: lang, Prompt: prompt, Answer: "A: " + prompt, PromptVersion: 1, Model: "m"}
}

func TestTranslationIsTheSameQuestionWithItsHistory(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	ctx := t.Context()
	answer(h, "a1", "q-a1", review.Correct)
	before, err := projection.CardOf(ctx, h.db(), "a1")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := projection.QuestionPool(ctx, h.db(), "a1")
	if err != nil {
		t.Fatal(err)
	}

	put(h, translation.QuestionKind, translation.QuestionText{QuestionID: "q-a1", Language: applang.EN, Prompt: "What is a1?", Answer: "It is a1.", PromptVersion: 1})
	put(h, translation.ClaimKind, translation.ClaimText{ClaimID: "a1", Language: applang.EN, Text: "a1 is a fact.", PromptVersion: 1})

	// The id, the Claim and the schedule are the original's: nothing moved.
	after, err := projection.CardOf(ctx, h.db(), "a1")
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("the card changed with the Translation: %+v -> %+v", before, after)
	}
	pool2, err := projection.QuestionPool(ctx, h.db(), "a1")
	if err != nil || !slices.EqualFunc(pool, pool2, func(a, b questions.Stored) bool { return a.ID == b.ID && a.Prompt == b.Prompt && a.Uses == b.Uses }) {
		t.Errorf("the pool changed with the Translation: %v -> %v (%v)", pool, pool2, err)
	}
	if pool2[0].Uses != 1 {
		t.Errorf("the answer given before is the Translation's too: uses = %d", pool2[0].Uses)
	}

	s, _, _ := projection.QuestionByID(ctx, h.db(), "q-a1")
	pending, err := projection.LocalizeQuestion(ctx, h.db(), &s, applang.EN)
	if err != nil || pending || s.ID != "q-a1" || s.ClaimID != "a1" || s.Prompt != "What is a1?" || s.Answer != "It is a1." || s.Language != applang.EN {
		t.Errorf("translated = %+v, pending %v, %v", s.Question, pending, err)
	}
	c := rclaim("a1", "a.md")
	pending, err = projection.LocalizeClaim(ctx, h.db(), &c, applang.EN)
	if err != nil || pending || c.Text != "a1 is a fact." || c.Quote != "quote a1" {
		t.Errorf("translated claim = %+v, pending %v, %v (the quote stays)", c, pending, err)
	}
	h.checkRebuild("a Translation")
}

func TestLocalizeQuestion(t *testing.T) {
	tests := []struct {
		name        string
		written     applang.Language
		translated  []applang.Language
		show        applang.Language
		wantPrompt  string
		wantPending bool
	}{
		{"written in the App Language", applang.PTBR, nil, applang.PTBR, "Q q1", false},
		{"written in the App Language, a Translation to the other exists", applang.PTBR, []applang.Language{applang.EN}, applang.PTBR, "Q q1", false},
		{"other language, translated", applang.PTBR, []applang.Language{applang.EN}, applang.EN, "en: Q q1", false},
		{"other language, not translated yet", applang.PTBR, nil, applang.EN, "Q q1", true},
		{"unknown language matches neither", "", nil, applang.PTBR, "Q q1", true},
		{"unknown language, translated", "", []applang.Language{applang.PTBR}, applang.PTBR, "pt-BR: Q q1", false},
		{"unknown language, translated to the other only", "", []applang.Language{applang.EN}, applang.PTBR, "Q q1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newReviewHarness(t)
			put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h")}})
			put(h, claims.ExtractedKind, rclaim("a1", "a.md"))
			q := open("q1", "a1")
			q.Language = tt.written
			put(h, questions.GeneratedKind, q)
			for _, l := range tt.translated {
				put(h, translation.QuestionKind, qtext("q1", l, string(l)+": Q q1"))
			}
			s, _, err := projection.QuestionByID(t.Context(), h.db(), "q1")
			if err != nil {
				t.Fatal(err)
			}
			pending, err := projection.LocalizeQuestion(t.Context(), h.db(), &s, tt.show)
			if err != nil || pending != tt.wantPending || s.Prompt != tt.wantPrompt {
				t.Errorf("prompt %q, pending %v, %v; want %q, %v", s.Prompt, pending, err, tt.wantPrompt, tt.wantPending)
			}
			h.checkRebuild(tt.name)
		})
	}
}

func TestMalformedTranslationsAreIgnored(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	put(h, translation.QuestionKind, translation.QuestionText{QuestionID: "q-a1", Language: "fr", Prompt: "Quoi?"})
	put(h, translation.QuestionKind, translation.QuestionText{QuestionID: "q-a1", Language: applang.EN, Prompt: "  "})
	put(h, translation.ClaimKind, translation.ClaimText{ClaimID: "a1", Language: applang.EN})
	put(h, applang.SetKind, applang.Set{Language: "fr"})
	if _, ok, _ := projection.AppLanguage(t.Context(), h.db()); ok {
		t.Error("an unknown language was taken as the App Language")
	}
	if _, ok, _ := projection.QuestionTranslation(t.Context(), h.db(), "q-a1", applang.EN); ok {
		t.Error("a blank Translation was kept")
	}
	h.checkRebuild("malformed Translations")
}

// openLanguageCache opens a cache of the projections an App Language touches.
func openLanguageCache(t *testing.T, src cache.Source) *cache.Cache {
	t.Helper()
	c, _, err := cache.Open(t.Context(), cache.Config{
		BaseDir: t.TempDir(), LibraryID: "0194b3a0-0000-7000-8000-000000000001", Source: src,
		Projectors: []cache.Projector{projection.Notes{}, projection.Claims{}, projection.Review{}, projection.Translations{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestTwoDevicesConvergeOnTheSameTranslation(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	base := []eventlog.Event{
		event(a, 1, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h")}}),
		event(a, 2, claims.ExtractedKind, rclaim("a1", "a.md")),
		event(a, 3, questions.GeneratedKind, open("q1", "a1")),
	}
	// Both devices translate q1 into English, B a second later than A, and
	// both choose English before the logs meet; B chose Portuguese first.
	tA := event(a, 10, translation.QuestionKind, qtext("q1", applang.EN, "from A"))
	tB := event(b, 11, translation.QuestionKind, qtext("q1", applang.EN, "from B"))
	cA := event(a, 12, translation.ClaimKind, translation.ClaimText{ClaimID: "a1", Language: applang.EN, Text: "claim from A"})
	cB := event(b, 12, translation.ClaimKind, translation.ClaimText{ClaimID: "a1", Language: applang.EN, Text: "claim from B"})
	lB := event(b, 9, applang.SetKind, applang.Set{Language: applang.PTBR})
	lA := event(a, 13, applang.SetKind, applang.Set{Language: applang.EN})

	// Reader 1 sees A's events first, reader 2 sees B's first, and reader 3
	// everything at once: they must all agree.
	read := func(first, second []eventlog.Event) (string, string, applang.Language) {
		src := &syncedSource{arrived: map[string][]eventlog.Event{}}
		c := openLanguageCache(t, src)
		src.deliver(base...)
		for _, part := range [][]eventlog.Event{first, second} {
			src.deliver(part...)
			if _, err := c.CatchUp(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		q, _, err := projection.QuestionTranslation(t.Context(), c.DB(), "q1", applang.EN)
		if err != nil {
			t.Fatal(err)
		}
		cl, _, err := projection.ClaimTranslation(t.Context(), c.DB(), "a1", applang.EN)
		if err != nil {
			t.Fatal(err)
		}
		lang, _, err := projection.AppLanguage(t.Context(), c.DB())
		if err != nil {
			t.Fatal(err)
		}
		return q.Prompt, cl.Text, lang
	}
	evA, evB := []eventlog.Event{tA, cA, lA}, []eventlog.Event{lB, tB, cB}
	for name, order := range map[string][2][]eventlog.Event{"A first": {evA, evB}, "B first": {evB, evA}, "all at once": {slices.Concat(evA, evB), nil}} {
		q, c, lang := read(order[0], order[1])
		// Ties on At are broken by device name, so "dev-a" wins the claim.
		if q != "from A" || c != "claim from A" || lang != applang.EN {
			t.Errorf("%s: question %q, claim %q, language %q; want A's Translations and the latest language", name, q, c, lang)
		}
	}
}
