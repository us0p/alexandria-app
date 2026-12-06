package workspace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/translation"
	"github.com/us0p/alexandria-app/internal/workspace"
)

var (
	itemTag     = regexp.MustCompile(`(?s)<item n="(\d+)" kind="(\w+)">\n(.*?)\n</item>`)
	langHeader  = regexp.MustCompile(`<app_language>(.*?)</app_language>`)
	optionTag   = regexp.MustCompile(`<option>(.*?)</option>`)
	fieldFormat = `(?s)<%s>(.*?)</%s>`
)

func field(s, name string) string {
	m := regexp.MustCompile(fmt.Sprintf(fieldFormat, name, name)).FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return m[1]
}

// langLLM is the fakeLLM plus a Translator: it "translates" by prefixing
// every text with the target language ("[en] ...") and records the calls.
type langLLM struct {
	*fakeLLM
	tmu sync.Mutex
	// calls lists the number of items of each translation call.
	calls []int
	// users are the user contents of the translation calls.
	users []string
	// fail makes the n-th translation call (1-based) fail with the error.
	fail map[int]error
	// langs are the App Languages the other prompts were asked for.
	langs []string
}

func (l *langLLM) translations() []int {
	l.tmu.Lock()
	defer l.tmu.Unlock()
	return append([]int(nil), l.calls...)
}

func (l *langLLM) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if m := langHeader.FindStringSubmatch(req.User); m != nil && req.System != translation.SystemPrompt {
		l.tmu.Lock()
		l.langs = append(l.langs, m[1])
		l.tmu.Unlock()
	}
	if req.System != translation.SystemPrompt {
		return l.fakeLLM.Generate(ctx, req)
	}
	l.tmu.Lock()
	defer l.tmu.Unlock()
	items := itemTag.FindAllStringSubmatch(req.User, -1)
	l.calls = append(l.calls, len(items))
	l.users = append(l.users, req.User)
	if err := l.fail[len(l.calls)]; err != nil {
		return llm.Response{}, err
	}
	prefix := "[pt] "
	if strings.Contains(langHeader.FindString(req.User), "English") {
		prefix = "[en] "
	}
	type out struct {
		N       int      `json:"n"`
		Text    string   `json:"text"`
		Prompt  string   `json:"prompt"`
		Answer  string   `json:"answer"`
		Options []string `json:"options"`
	}
	var res []out
	for _, it := range items {
		var n int
		_, _ = fmt.Sscan(it[1], &n)
		o := out{N: n, Options: []string{}}
		if it[2] == "claim" {
			o.Text = prefix + field(it[3], "text")
		} else {
			o.Prompt, o.Answer = prefix+field(it[3], "prompt"), prefix+field(it[3], "answer")
			for _, m := range optionTag.FindAllStringSubmatch(it[3], -1) {
				o.Options = append(o.Options, prefix+m[1])
			}
		}
		res = append(res, o)
	}
	data, _ := json.Marshal(map[string]any{"items": res})
	return llm.Response{Text: string(data), Model: "tr", Usage: llm.Usage{Total: 10 * len(items)}}, nil
}

// langEnv is a reviewEnv whose LLM also translates.
type langEnv struct {
	*reviewEnv
	tr *langLLM
}

// newLangEnv is newReviewEnv with Translations on. machineLang is the
// machine's App Language setting (nil: none).
func newLangEnv(t *testing.T, perDay int, notes map[string]int, machineLang func() applang.Language) *langEnv {
	t.Helper()
	base := &fakeLLM{}
	tr := &langLLM{fakeLLM: base, fail: map[int]error{}}
	e := &reviewEnv{t: t, root: t.TempDir(), m: newMachine(t), clock: &testClock{t: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}, llm: base}
	for path, n := range notes {
		var sb strings.Builder
		fmt.Fprintf(&sb, "---\ntags: [t]\n---\n# %s\n\n", path)
		for i := range n {
			fmt.Fprintf(&sb, "O fato %d da nota %s é %s.\n", i+1, path, factAdjectives[i%len(factAdjectives)])
		}
		writeNote(t, e.root, path, sb.String())
	}
	e.cfg = e.m.cfg()
	e.cfg.Clock = e.clock
	e.cfg.AppLanguage = machineLang
	e.cfg.Extraction = workspace.ExtractionConfig{
		NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: tr}, nil },
		Recheck:      10 * time.Millisecond,
	}
	e.cfg.Review = workspace.ReviewConfig{
		NewGenerator:    func(context.Context) (questions.Generator, error) { return questions.Generator{LLM: tr}, nil },
		NewCorrector:    func(context.Context) (review.Corrector, error) { return review.Corrector{LLM: tr}, nil },
		NewTranslator:   func(context.Context) (translation.Translator, error) { return translation.Translator{LLM: tr}, nil },
		NewClaimsPerDay: func() int { return perDay },
		Location:        time.UTC,
	}
	e.cfg.NoteEdits = workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return tr, nil }}
	e.w = openWith(t, e.root, e.cfg)
	if len(notes) > 0 {
		if err := e.w.ApplyScan(t.Context(), scan(t, e.root, library.Snapshot{})); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "extraction", allDone(t, e.w))
	}
	return &langEnv{reviewEnv: e, tr: tr}
}

func (e *langEnv) setLanguage(l applang.Language) {
	e.t.Helper()
	if err := e.w.SetAppLanguage(e.t.Context(), l); err != nil {
		e.t.Fatal(err)
	}
}

func TestAppLanguageSettingOnlyRecordsTheChoice(t *testing.T) {
	tests := []struct {
		name    string
		machine func() applang.Language
		set     applang.Language
		want    applang.Language
	}{
		{"nothing set, no machine default: pt-BR for existing installs", nil, "", applang.PTBR},
		{"machine default applies while the Library has no choice", func() applang.Language { return applang.EN }, "", applang.EN},
		{"the Library's choice wins over the machine's", func() applang.Language { return applang.EN }, applang.PTBR, applang.PTBR},
		{"switching to English", nil, applang.EN, applang.EN},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newLangEnv(t, 3, map[string]int{"a.md": 3}, tt.machine)
			b := e.start() // pt-BR or en: Questions generated in it
			e.answerAll(b, func(int) string { return "não sei" })
			callsBefore := len(e.tr.translations())
			if tt.set != "" {
				e.setLanguage(tt.set)
			}
			got, err := e.w.AppLanguage(t.Context())
			if err != nil || got != tt.want {
				t.Errorf("AppLanguage = %q, %v; want %q", got, err, tt.want)
			}
			if n := len(e.tr.translations()); n != callsBefore {
				t.Errorf("switching language made %d translation calls; it must only record the setting", n-callsBefore)
			}
		})
	}

	e := newLangEnv(t, 3, nil, nil)
	if err := e.w.SetAppLanguage(t.Context(), "fr"); err == nil {
		t.Error("an unknown language was accepted")
	}
	if l, _ := e.w.AppLanguage(t.Context()); l != applang.PTBR {
		t.Errorf("the failed choice changed the language to %q", l)
	}
}

func TestNewContentIsWrittenInTheAppLanguage(t *testing.T) {
	e := newLangEnv(t, 3, map[string]int{"a.md": 3}, nil)
	e.setLanguage(applang.EN)
	b := e.start()
	// The Claims were extracted in pt-BR before the switch, so the three of
	// the block are translated in one call; the Questions are written in
	// English from the start and need nothing.
	if calls := e.tr.translations(); len(calls) != 1 || calls[0] != 3 {
		t.Errorf("translation calls = %v, want one call with the 3 Claims", calls)
	}
	for i, q := range b.Questions {
		if q.Language != applang.EN || strings.HasPrefix(q.Prompt, "[en]") {
			t.Errorf("question %d written in %q: %q", i, q.Language, q.Prompt)
		}
	}
	e.tr.tmu.Lock()
	langs := strings.Join(e.tr.langs, ",")
	e.tr.tmu.Unlock()
	if !strings.Contains(langs, "English") {
		t.Errorf("no prompt was asked in English: %v", langs)
	}
	e.answerAll(b, func(int) string { return "certo" })
	if !strings.Contains(e.llm.lastCorrection(), "<app_language>English</app_language>") {
		t.Errorf("the Correction was not asked in English:\n%s", e.llm.lastCorrection())
	}
}

func TestTranslationIsLazyBatchedAndKeepsTheHistory(t *testing.T) {
	e := newLangEnv(t, 3, map[string]int{"a.md": 3}, nil)
	ctx := t.Context()
	day1 := e.start()
	e.answerAll(day1, func(int) string { return "não sei" })
	cardBefore := map[string]review.Card{}
	for _, it := range day1.Items {
		c, err := e.w.ClaimCard(ctx, it.ClaimID)
		if err != nil {
			t.Fatal(err)
		}
		cardBefore[it.ClaimID] = c
	}
	if gens, _, _ := e.llm.counts(); gens != 1 {
		t.Fatalf("generation calls = %d", gens)
	}

	e.setLanguage(applang.EN)
	if n := len(e.tr.translations()); n != 0 {
		t.Fatalf("the switch translated %d times; translation is lazy", n)
	}

	e.nextDay()
	day2 := e.start()
	// One batched call: the 3 Questions and their 3 Claims.
	if calls := e.tr.translations(); len(calls) != 1 || calls[0] != 6 {
		t.Fatalf("translation calls = %v, want one call of 6 items", calls)
	}
	if gens, _, _ := e.llm.counts(); gens != 1 {
		t.Errorf("the pool was reused, but generation calls = %d", gens)
	}
	for i := range day2.Items {
		// The same item: same ids, same schedule, only the text changed.
		if day2.Items[i].QuestionID != day1.Items[i].QuestionID || day2.Items[i].ClaimID != day1.Items[i].ClaimID {
			t.Fatalf("item %d is a different item after the Translation", i)
		}
		if !strings.HasPrefix(day2.Questions[i].Prompt, "[en] ") || !strings.HasPrefix(day2.Claims[i].Text, "[en] ") || day2.Questions[i].Language != applang.EN {
			t.Errorf("item %d shown as %q / %q", i, day2.Questions[i].Prompt, day2.Claims[i].Text)
		}
		if day2.Claims[i].Quote != day1.Claims[i].Quote || !strings.HasPrefix(day1.Claims[i].Text, "O fato") {
			t.Errorf("the quoted passage stays in the Note's words: %q", day2.Claims[i].Quote)
		}
		card, _ := e.w.ClaimCard(ctx, day2.Items[i].ClaimID)
		if card != cardBefore[day2.Items[i].ClaimID] {
			t.Errorf("item %d: the schedule changed with the Translation", i)
		}
	}
	if day2.TranslationErr != nil {
		t.Errorf("TranslationErr = %v", day2.TranslationErr)
	}

	// A second display costs nothing: the Translations are cached.
	again := e.start()
	if _, err := e.w.Block(ctx, day2.ID); err != nil {
		t.Fatal(err)
	}
	if again.Questions[0].Prompt != day2.Questions[0].Prompt || len(e.tr.translations()) != 1 {
		t.Errorf("second display: %q, translation calls %v", again.Questions[0].Prompt, e.tr.translations())
	}

	// The Correction sees what the user saw, in the App Language.
	c, err := e.w.Answer(ctx, day2.ID, 0, "certo")
	if err != nil {
		t.Fatal(err)
	}
	user := e.llm.lastCorrection()
	if !strings.Contains(user, "<question>\n[en] ") || !strings.Contains(user, "<app_language>English</app_language>") || !strings.HasPrefix(c.Question.Prompt, "[en] ") {
		t.Errorf("Correction input:\n%s", user)
	}
	// The history of the original answer is on the same Question.
	if c.Question.ID != day1.Items[0].QuestionID || c.Question.Uses != 2 {
		t.Errorf("the answer is on %s with %d uses; want the same Question with both answers", c.Question.ID, c.Question.Uses)
	}

	// Switching back needs nothing: they were written in Portuguese.
	e.setLanguage(applang.PTBR)
	back, err := e.w.Block(ctx, day2.ID)
	if err != nil || !strings.HasPrefix(back.Claims[0].Text, "O fato") || strings.HasPrefix(back.Questions[0].Prompt, "[en]") || len(e.tr.translations()) != 1 {
		t.Errorf("back in pt-BR: %q / %q, %v, calls %v", back.Claims[0].Text, back.Questions[0].Prompt, err, e.tr.translations())
	}
}

func TestBudgetRunningOutMidTranslationKeepsWhatWasDone(t *testing.T) {
	budget := &llm.Error{Kind: llm.KindBudget, Message: "500 de 500 tokens usados hoje"}
	e := newLangEnv(t, 3, map[string]int{"a.md": 25}, nil)
	ctx := t.Context()
	e.setLanguage(applang.EN)

	// 25 Claims are two calls (20 + 5): the second runs out of Budget.
	e.tr.fail[2] = budget
	n, err := e.w.TranslateNoteClaims(ctx, "a.md")
	if llm.KindOf(err) != llm.KindBudget || n != 20 {
		t.Fatalf("translated %d, err %v; want 20 and the Budget error", n, err)
	}
	shown := func() (translated int) {
		cs, err := e.w.NoteClaims(ctx, "a.md")
		if err != nil || len(cs) != 25 {
			t.Fatalf("claims = %d, %v", len(cs), err)
		}
		for _, c := range cs {
			if strings.HasPrefix(c.Text, "[en] ") {
				translated++
			} else if !strings.HasPrefix(c.Text, "O fato") {
				t.Errorf("claim shown as %q", c.Text)
			}
		}
		return translated
	}
	if got := shown(); got != 20 {
		t.Errorf("%d Claims shown translated, want the 20 of the first call", got)
	}

	// Later (the day after, say) only the missing five are translated.
	n, err = e.w.TranslateNoteClaims(ctx, "a.md")
	if err != nil || n != 5 {
		t.Fatalf("second try translated %d, %v", n, err)
	}
	if calls := e.tr.translations(); len(calls) != 3 || calls[0] != 20 || calls[1] != 5 || calls[2] != 5 {
		t.Errorf("translation calls = %v, want [20 5 5]", calls)
	}
	if got := shown(); got != 25 {
		t.Errorf("%d Claims translated, want all", got)
	}
	// Nothing left: no more calls.
	if n, err := e.w.TranslateNoteClaims(ctx, "a.md"); err != nil || n != 0 || len(e.tr.translations()) != 3 {
		t.Errorf("third try: %d, %v, calls %v", n, err, e.tr.translations())
	}
}

func TestBlockStartsWithTheOriginalTextWhenTranslationFails(t *testing.T) {
	tests := []struct {
		name string
		err  error
		off  bool
		want llm.Kind
	}{
		{"Budget exhausted", &llm.Error{Kind: llm.KindBudget, Message: "no tokens left"}, false, llm.KindBudget},
		{"network down", &llm.Error{Kind: llm.KindNetwork, Message: "offline"}, false, llm.KindNetwork},
		{"translations off", nil, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newLangEnv(t, 3, map[string]int{"a.md": 3}, nil)
			day1 := e.start()
			e.answerAll(day1, func(int) string { return "não sei" })
			e.setLanguage(applang.EN)
			e.nextDay()
			if tt.off {
				e.cfg.Review.NewTranslator = nil
				e.w = reopen(t, e)
			} else {
				e.tr.fail[1] = tt.err
			}
			b, err := e.w.StartBlock(t.Context())
			if err != nil {
				t.Fatalf("the block must still start: %v", err)
			}
			if llm.KindOf(b.TranslationErr) != tt.want {
				t.Errorf("TranslationErr = %v", b.TranslationErr)
			}
			if len(b.Items) != 3 || strings.HasPrefix(b.Questions[0].Prompt, "[en]") || b.Questions[0].Language == applang.EN {
				t.Errorf("the block shows %q (%s), want the original", b.Questions[0].Prompt, b.Questions[0].Language)
			}
			if !tt.off {
				// The next start (the block is open) retries and succeeds.
				b2, err := e.w.StartBlock(t.Context())
				if err != nil || b2.ID != b.ID || b2.TranslationErr != nil || !strings.HasPrefix(b2.Questions[0].Prompt, "[en] ") {
					t.Errorf("retry: %q, %v, %v", b2.Questions[0].Prompt, b2.TranslationErr, err)
				}
			}
		})
	}
}

func TestChallengePreparationUsesAndCreatesTranslations(t *testing.T) {
	e := newLangEnv(t, 10, map[string]int{"a.md": 10}, nil)
	e.review(10, allCorrect)
	e.setLanguage(applang.EN)

	r := e.startChallenge(challenge.Level1)
	calls := e.tr.translations()
	if len(calls) != 1 {
		t.Fatalf("translation calls = %v, want one batch for the Questions derived from Claims written in Portuguese", calls)
	}
	for i, q := range r.Questions {
		if q.Language != applang.EN {
			t.Errorf("question %d is in %q", i, q.Language)
		}
		if q.Format == questions.FormatCloze && !strings.HasPrefix(q.Prompt, "[en] ") {
			t.Errorf("cloze %d shown as %q", i, q.Prompt)
		}
	}
	// What is shown is what is checked: a right answer in English is right.
	r = e.play(r, time.Second)
	if r.Outcome == nil || r.Outcome.Correct != len(r.Items) {
		t.Errorf("outcome = %+v; every answer given from the translated Question should be right", r.Outcome)
	}

	// The next run reuses the Translations.
	e.startChallenge(challenge.Level1)
	if got := e.tr.translations(); len(got) != 1 {
		t.Errorf("a second run translated again: %v", got)
	}
}

// reopen closes the workspace and opens the Library again with e's config.
func reopen(t *testing.T, e *langEnv) *workspace.Workspace {
	t.Helper()
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	return openWith(t, e.root, e.cfg)
}
