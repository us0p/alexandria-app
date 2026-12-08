package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// testClock is a wall clock the test sets.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeLLM answers the three prompts: extraction quotes each line, generation
// echoes the statement, and correction grades by the answer's first word
// ("certo", "meio", anything else is wrong).
// factAdjectives vary the vocabulary of the Claims of a test Note, so a
// cloze finds other words of the Topic to offer beside its answer.
var factAdjectives = []string{
	"verdadeiro", "comprovado", "documentado", "confirmado", "observado", "validado", "registrado", "demonstrado",
	"conhecido", "estudado", "revisado", "testado",
}

type fakeLLM struct {
	mu          sync.Mutex
	generations int
	generated   int
	corrections int
	fail        error
	// fixed makes generation repeat the same Question for a Claim.
	fixed    bool
	lastUser string
	// fixes counts content corrections; lastFix is the last one asked.
	fixes   int
	lastFix string
	// extractions are the user contents of extraction requests;
	// revalidations and judgements count those calls.
	extractions   []string
	revalidations int
	judgements    int
	// hold, when set, blocks extraction until it is closed.
	hold chan struct{}
	// inferences counts the Link relations inferred (M8).
	inferences int
	// lastCorr is the user content of the last Correction.
	lastCorr string
	// rewrite answers the rewrite of reported Questions (Question Report).
	rewrite llm.Provider
	// chat answers the conversation about a Question (T12); the fake
	// reports the web search capability of this provider.
	chat llm.Provider
	// change answers the proposal of a change to a Note from a
	// conversation (T15).
	change llm.Provider
}

// SupportsWebSearch implements llm.WebSearcher with the chat provider's.
func (f *fakeLLM) SupportsWebSearch() bool { return f.chat != nil && llm.CanSearch(f.chat) }

func (f *fakeLLM) lastCorrection() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastCorr
}

var (
	claimTag  = regexp.MustCompile(`<claim n="(\d+)" kind="(\w+)" tier="(\w+)">\n<statement>(.*?)</statement>`)
	answerTag = regexp.MustCompile(`(?s)<answer>\n(.*)\n</answer>`)
)

func (f *fakeLLM) Generate(_ context.Context, req llm.Request) (llm.Response, error) {
	f.mu.Lock()
	if hold := f.hold; hold != nil && req.System == claims.SystemPrompt {
		f.mu.Unlock()
		<-hold
		f.mu.Lock()
	}
	defer f.mu.Unlock()
	switch req.System {
	case claims.SystemPrompt:
		f.extractions = append(f.extractions, req.User)
		return quoting(req)
	case claims.RevalidationPrompt:
		f.revalidations++
		return revalidating(req)
	case claims.ContradictionPrompt:
		f.judgements++
		return judging(req)
	case questions.SystemPrompt:
		if f.fail != nil {
			return llm.Response{}, f.fail
		}
		f.generations++
		f.lastUser = req.User
		var items []map[string]any
		for _, m := range claimTag.FindAllStringSubmatch(req.User, -1) {
			f.generated++
			var n int
			_, _ = fmt.Sscan(m[1], &n)
			prompt := fmt.Sprintf("[%s #%d] O que diz: %s", m[3], f.generated, m[4])
			if f.fixed {
				prompt = "Sempre a mesma: " + m[4]
			}
			it := map[string]any{"claim": n, "prompt": prompt, "answer": m[4], "options": []string{}, "correct_index": 0}
			switch m[2] {
			case "multiple_choice":
				it["options"], it["prompt"] = []string{m[4], "errada 1", "errada 2", "errada 3"}, "Qual é verdade?"
			case "false_statement":
				it["prompt"] = "Não: " + m[4]
			}
			items = append(items, it)
		}
		data, _ := json.Marshal(map[string]any{"questions": items})
		return llm.Response{Text: string(data), Model: "gen", Usage: llm.Usage{Total: 100}}, nil
	case chat.Prompt:
		if f.chat == nil {
			return llm.Response{}, errors.New("no chat provider")
		}
		return f.chat.Generate(context.Background(), req)
	case noteedit.ChatEditPrompt, noteedit.ChatEditPrompt + noteedit.RejectionPrompt:
		if f.change == nil {
			return llm.Response{}, errors.New("no note change provider")
		}
		return f.change.Generate(context.Background(), req)
	case questions.RewritePrompt:
		if f.rewrite == nil {
			return llm.Response{}, errors.New("no rewrite provider")
		}
		return f.rewrite.Generate(context.Background(), req)
	case noteedit.CorrectionPrompt:
		if f.fail != nil {
			return llm.Response{}, f.fail
		}
		f.fixes++
		f.lastFix = req.User
		return llm.Response{Text: `{"changed": true, "lines": ["O fato corrigido."], "reason": "Estava errado."}`, Usage: llm.Usage{Total: 30}}, nil
	case links.InferPrompt:
		f.inferences++
		return llm.Response{Text: `{"relation":"expands","rationale":"O hub aprofunda o assunto da nota ligada."}`, Model: "inf", Usage: llm.Usage{Total: 40}}, nil
	case review.CorrectionPrompt:
		f.corrections++
		f.lastCorr = req.User
		answer := ""
		if m := answerTag.FindStringSubmatch(req.User); m != nil {
			answer = m[1]
		}
		v := review.Wrong
		switch {
		case strings.HasPrefix(answer, "certo"):
			v = review.Correct
		case strings.HasPrefix(answer, "meio"):
			v = review.Partial
		}
		return llm.Response{Text: fmt.Sprintf(`{"verdict":%q,"explanation":"Explicação de %s."}`, v, v), Model: "corr", Usage: llm.Usage{Total: 50}}, nil
	}
	return llm.Response{}, errors.New("unexpected prompt")
}

func (f *fakeLLM) counts() (generations, generated, corrections int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.generations, f.generated, f.corrections
}

type reviewEnv struct {
	t     *testing.T
	root  string
	m     machine
	clock *testClock
	llm   *fakeLLM
	cfg   workspace.Config
	w     *workspace.Workspace
}

// newReviewEnv opens a Library whose Notes yield one Claim per content line
// and extracts them.
func newReviewEnv(t *testing.T, perDay int, notes map[string]int) *reviewEnv {
	t.Helper()
	e := &reviewEnv{t: t, root: t.TempDir(), m: newMachine(t), clock: &testClock{t: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}, llm: &fakeLLM{}}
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
	e.cfg.Extraction = workspace.ExtractionConfig{
		NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: e.llm}, nil },
		Recheck:      10 * time.Millisecond,
	}
	e.cfg.Review = workspace.ReviewConfig{
		NewGenerator:    func(context.Context) (questions.Generator, error) { return questions.Generator{LLM: e.llm}, nil },
		NewCorrector:    func(context.Context) (review.Corrector, error) { return review.Corrector{LLM: e.llm}, nil },
		NewClaimsPerDay: func() int { return perDay },
		Location:        time.UTC,
	}
	e.cfg.NoteEdits = workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return e.llm, nil }}
	e.w = openWith(t, e.root, e.cfg)
	if len(notes) > 0 {
		if err := e.w.ApplyScan(t.Context(), scan(t, e.root, library.Snapshot{})); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "extraction", allDone(t, e.w))
	}
	return e
}

func (e *reviewEnv) today() workspace.ReviewToday {
	e.t.Helper()
	td, err := e.w.ReviewToday(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return td
}

func (e *reviewEnv) start() workspace.ReviewBlock {
	e.t.Helper()
	b, err := e.w.StartBlock(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

// answerAll answers every open Question of b with what(i).
func (e *reviewEnv) answerAll(b workspace.ReviewBlock, what func(i int) string) []workspace.Correction {
	e.t.Helper()
	var out []workspace.Correction
	for i := range b.Items {
		if b.Answers[i] != nil {
			continue
		}
		c, err := e.w.Answer(e.t.Context(), b.ID, i, what(i))
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func allCorrect(int) string { return "certo" }

func (e *reviewEnv) nextDay() { e.clock.advance(24 * time.Hour) }

func TestDailyReviewBlockWithCorrections(t *testing.T) {
	e := newReviewEnv(t, 10, map[string]int{"a.md": 12})
	td := e.today()
	if !td.Enabled || td.Due != 10 || td.New != 10 || td.Blocks != 1 || td.Queue != 2 || td.Streak.Days != 0 || !td.Streak.AtRisk {
		t.Fatalf("today = %+v", td)
	}

	b := e.start()
	if len(b.Items) != review.BlockSize || b.Questions[0].Format != questions.FormatOpen || b.Questions[0].Tier != questions.TierDefinition {
		t.Fatalf("block = %+v", b.Block)
	}
	if gens, generated, _ := e.llm.counts(); gens != 1 || generated != 10 {
		t.Errorf("generation calls = %d for %d Questions, want one batch of 10", gens, generated)
	}
	if again := e.start(); again.ID != b.ID {
		t.Error("starting again must resume the open block")
	}
	if td := e.today(); td.Open == nil || td.Blocks != 1 || td.Due != 10 {
		t.Errorf("with the block open: %+v", td)
	}

	verdicts := []string{"certo", "certo", "certo", "certo", "certo", "certo", "certo", "certo", "meio", "não sei"}
	cs := e.answerAll(b, func(i int) string { return verdicts[i] })
	if cs[0].Answer.Verdict != review.Correct || cs[8].Answer.Verdict != review.Partial || cs[9].Answer.Verdict != review.Wrong {
		t.Errorf("verdicts = %s %s %s", cs[0].Answer.Verdict, cs[8].Answer.Verdict, cs[9].Answer.Verdict)
	}
	last := cs[9]
	if last.Answer.Explanation != "Explicação de wrong." || last.Claim.NotePath != "a.md" || last.Claim.StartLine == 0 || last.Question.Prompt == "" {
		t.Errorf("correction = %+v", last)
	}
	if !last.Block.Completed || last.Block.XP != 20 {
		t.Errorf("the last answer completes the block: %+v", last.Block)
	}
	// Answering again returns the stored Correction without a call.
	_, _, before := e.llm.counts()
	if again, err := e.w.Answer(t.Context(), b.ID, 0, "outra"); err != nil || again.Answer.ID != cs[0].Answer.ID {
		t.Errorf("answering twice: %+v %v", again.Answer, err)
	}
	if _, _, after := e.llm.counts(); after != before {
		t.Error("a second answer called the LLM")
	}

	td = e.today()
	if td.Due != 0 || td.XPToday != 20 || td.XPTotal != 20 || td.BlocksToday != 1 || td.Streak.Days != 1 || !td.Streak.Today || td.Streak.AtRisk || td.InReview != 10 {
		t.Errorf("after the block: %+v", td)
	}
	if _, err := e.w.StartBlock(t.Context()); !errors.Is(err, workspace.ErrNothingDue) {
		t.Errorf("StartBlock with nothing due: %v", err)
	}
}

func TestIntakeLimitAcrossDays(t *testing.T) {
	e := newReviewEnv(t, 4, map[string]int{"a.md": 6, "b.md": 3})
	day1 := e.start()
	if len(day1.Items) != 4 {
		t.Fatalf("day 1 block = %d items, want the intake of 4", len(day1.Items))
	}
	e.answerAll(day1, allCorrect)
	if td := e.today(); td.Due != 0 || td.Queue != 5 {
		t.Errorf("day 1 after the block: %+v", td)
	}

	e.nextDay()
	td := e.today()
	if td.New != 4 {
		t.Errorf("day 2 offers %d new Claims, want 4: %+v", td.New, td)
	}
	day2 := e.start()
	e.answerAll(day2, allCorrect)

	e.nextDay()
	if td := e.today(); td.New != 1 || td.Queue != 0 {
		t.Errorf("day 3 offers the last new Claim: %+v", td)
	}
}

func TestPoolReuseVersusGeneration(t *testing.T) {
	e := newReviewEnv(t, 3, map[string]int{"a.md": 3})
	b := e.start()
	e.answerAll(b, func(int) string { return "não sei" })
	gens, generated, _ := e.llm.counts()
	if gens != 1 || generated != 3 {
		t.Fatalf("generated %d in %d calls", generated, gens)
	}

	// Tomorrow the same Claims are due at the same tier: the pool is
	// reused, nothing is generated.
	e.nextDay()
	b2 := e.start()
	if len(b2.Items) != 3 {
		t.Fatalf("day 2 block = %d", len(b2.Items))
	}
	if g, _, _ := e.llm.counts(); g != 1 {
		t.Errorf("generation calls = %d, want the pool reused", g)
	}
	for i := range b2.Items {
		if b2.Items[i].QuestionID != b.Items[i].QuestionID && b2.Items[i].ClaimID == b.Items[i].ClaimID {
			t.Errorf("item %d asks a new Question though the pool had one", i)
		}
	}
	e.answerAll(b2, func(int) string { return "não sei" })

	// Low Correctness on one Question removes it: the next block
	// generates a replacement for that Claim only.
	bad := b2.Items[0]
	if n, err := e.w.RateQuestions(t.Context(), b2.ID, []questions.Feedback{
		{QuestionID: bad.QuestionID, Correctness: 2, Clarity: 5, Relevance: 5},
		{QuestionID: b2.Items[1].QuestionID, Clarity: 4},
		{QuestionID: b2.Items[2].QuestionID},
		{QuestionID: "not-in-block", Correctness: 1},
		{QuestionID: b2.Items[1].QuestionID, Correctness: 9},
	}); err != nil || n != 2 {
		t.Fatalf("rated %d, %v", n, err)
	}
	e.nextDay()
	b3 := e.start()
	gens, generated, _ = e.llm.counts()
	if gens != 2 || generated != 4 {
		t.Errorf("after removing one Question: %d calls, %d Questions; want one more of each", gens, generated)
	}
	for i, it := range b3.Items {
		if it.ClaimID == bad.ClaimID && it.QuestionID == bad.QuestionID {
			t.Errorf("item %d asks the removed Question again", i)
		}
	}
}

func TestDisputeRecomputesTheSchedule(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	b := e.start()
	cs := e.answerAll(b, func(i int) string { return []string{"certo", "errado"}[i] })
	wrong := cs[1]
	right := cs[0]

	before, err := e.w.ClaimCard(t.Context(), wrong.Answer.ClaimID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.w.Dispute(t.Context(), wrong.Answer.ID, "motivo", false)
	if err != nil || !c.Answer.Disputed || c.Answer.Effective() != review.Correct {
		t.Fatalf("dispute = %+v, %v", c.Answer, err)
	}
	after, _ := e.w.ClaimCard(t.Context(), wrong.Answer.ClaimID)
	twin, _ := e.w.ClaimCard(t.Context(), right.Answer.ClaimID)
	if after == before || !after.Due.Equal(twin.Due) || after.Stability != twin.Stability {
		t.Errorf("after the Dispute the card = %+v, want the same as a correct answer %+v (before %+v)", after, twin, before)
	}
	if c.Question.Disputes != 1 {
		t.Errorf("the Question has no evidence against it: %+v", c.Question)
	}
	// A correct answer cannot be disputed.
	if c, err := e.w.Dispute(t.Context(), right.Answer.ID, "motivo", false); err != nil || c.Answer.Disputed {
		t.Errorf("disputing a correct answer: %+v %v", c.Answer, err)
	}
	if _, err := e.w.Dispute(t.Context(), "nope", "motivo", false); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("unknown answer: %v", err)
	}
}

func TestReportNoteErrorProposesACorrectionForTheClaim(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	b := e.start()
	wrong := e.answerAll(b, func(int) string { return "errado" })[0]

	c, edit, err := e.w.ReportNoteError(t.Context(), wrong.Answer.ID, "  o fato é falso  ")
	if err != nil {
		t.Fatal(err)
	}
	if c.Answer.ID != wrong.Answer.ID || c.Answer.Disputed {
		t.Errorf("the answer changed: %+v", c.Answer)
	}
	if edit.Kind != noteedit.KindCorrection || edit.ClaimID != wrong.Claim.ID || edit.Path != "a.md" || edit.Comment != "o fato é falso" {
		t.Errorf("edit = %+v", edit)
	}
	if !strings.Contains(e.llm.lastFix, "o fato é falso") || !strings.Contains(e.llm.lastFix, wrong.Claim.Quote) {
		t.Errorf("the correction did not get the comment and the passage:\n%s", e.llm.lastFix)
	}
	pending, err := e.w.PendingEdits(t.Context())
	if err != nil || len(pending) != 1 || pending[0].ID != edit.ID {
		t.Fatalf("Change Review = %+v, %v", pending, err)
	}

	// Reporting again replaces the pending correction; it never doubles.
	if _, _, err := e.w.ReportNoteError(t.Context(), wrong.Answer.ID, ""); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := e.w.EditCounts(t.Context()); n != 1 {
		t.Errorf("pending corrections = %d, want 1", n)
	}

	// A failed proposal still returns the Correction to show again.
	e.llm.mu.Lock()
	e.llm.fail = &llm.Error{Kind: llm.KindQuota, Message: "devagar"}
	e.llm.mu.Unlock()
	c, _, err = e.w.ReportNoteError(t.Context(), wrong.Answer.ID, "")
	if llm.KindOf(err) != llm.KindQuota || c.Answer.ID != wrong.Answer.ID {
		t.Errorf("failed proposal = %+v, %v", c.Answer, err)
	}
	if _, _, err := e.w.ReportNoteError(t.Context(), "nope", ""); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("unknown answer: %v", err)
	}
}

func TestReportNoteErrorWithCorrectionsOff(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	wrong := e.answerAll(e.start(), func(int) string { return "errado" })[0]
	cfg := e.cfg
	cfg.NoteEdits = workspace.NoteEditConfig{}
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	off := openWith(t, e.root, cfg)
	if _, _, err := off.ReportNoteError(t.Context(), wrong.Answer.ID, ""); !errors.Is(err, workspace.ErrCorrectionOff) {
		t.Errorf("corrections off: %v", err)
	}
}

func TestLowCorrectnessVoidsTheAnswer(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	b := e.start()
	cs := e.answerAll(b, func(int) string { return "errado" })
	claimID := cs[0].Answer.ClaimID
	if card, _ := e.w.ClaimCard(t.Context(), claimID); card.Reps != 1 {
		t.Fatalf("card = %+v", card)
	}
	if _, err := e.w.RateQuestions(t.Context(), b.ID, []questions.Feedback{{QuestionID: b.Items[0].QuestionID, Correctness: 1}}); err != nil {
		t.Fatal(err)
	}
	card, _ := e.w.ClaimCard(t.Context(), claimID)
	if card.Reps != 0 || review.LevelOf(card) != review.LevelNew {
		t.Errorf("the voided answer still counts: %+v", card)
	}
	// With its only answer voided, the Claim is due again today, with a
	// new Question.
	if td := e.today(); td.Due != 1 {
		t.Errorf("today = %+v", td)
	}
	next := e.start()
	if next.Items[0].QuestionID == b.Items[0].QuestionID {
		t.Error("the removed Question was asked again")
	}
	e.llm.mu.Lock()
	user := e.llm.lastUser
	e.llm.mu.Unlock()
	if !strings.Contains(user, "<avoid>"+b.Questions[0].Prompt+"</avoid>") {
		t.Errorf("the generator was not told to avoid the removed Question:\n%s", user)
	}
	if c, _ := e.w.Correction(t.Context(), cs[0].Answer.ID); !c.Answer.Voided {
		t.Error("the Correction does not show the answer as voided")
	}
}

func TestRecheckShowsUpWithoutChangingTheSchedule(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	b := e.start()
	cs := e.answerAll(b, allCorrect)
	claimID, questionID := cs[0].Answer.ClaimID, cs[0].Answer.QuestionID
	card, _ := e.w.ClaimCard(t.Context(), claimID)

	if err := e.w.FlagRecheck(t.Context(), claimID, questionID, "challenge"); err != nil {
		t.Fatal(err)
	}
	if after, _ := e.w.ClaimCard(t.Context(), claimID); after != card {
		t.Error("flagging a Recheck changed the schedule")
	}
	td := e.today()
	if td.Due != 1 || td.Rechecks != 1 {
		t.Fatalf("today = %+v", td)
	}
	rb := e.start()
	if rb.Items[0].Kind != review.KindRecheck || !rb.Items[0].Recheck || rb.Items[0].QuestionID != questionID {
		t.Errorf("recheck item = %+v", rb.Items[0])
	}
	// A right answer dismisses the Recheck and leaves the schedule.
	e.answerAll(rb, allCorrect)
	if after, _ := e.w.ClaimCard(t.Context(), claimID); after != card {
		t.Errorf("a dismissed Recheck changed the schedule: %+v vs %+v", after, card)
	}
	if td := e.today(); td.Due != 0 || td.Rechecks != 0 {
		t.Errorf("the Recheck is still open: %+v", td)
	}

	// A wrong answer confirms it: the schedule takes the lapse.
	if err := e.w.FlagRecheck(t.Context(), claimID, questionID, "challenge"); err != nil {
		t.Fatal(err)
	}
	e.answerAll(e.start(), func(int) string { return "errado" })
	if after, _ := e.w.ClaimCard(t.Context(), claimID); after.Lapses != 1 {
		t.Errorf("a confirmed Recheck did not count: %+v", after)
	}
}

func TestStreakEdgeCases(t *testing.T) {
	t.Run("zero due", func(t *testing.T) {
		e := newReviewEnv(t, 10, nil)
		td := e.today()
		if td.Due != 0 || td.Blocks != 0 || td.Streak.Days != 0 || td.Streak.AtRisk {
			t.Errorf("an empty Library: %+v", td)
		}
	})

	t.Run("fewer than a block due, then a day with nothing due breaks it, then a missed day", func(t *testing.T) {
		// One Claim: the block holds it alone, and completing it counts.
		e := newReviewEnv(t, 10, map[string]int{"a.md": 1})
		e.answerAll(e.start(), allCorrect)
		td := e.today()
		if td.Streak.Days != 1 || !td.Streak.Today {
			t.Fatalf("day 1: %+v", td)
		}
		card, _ := e.w.ClaimCard(t.Context(), mustClaim(t, e))
		dueDays := int(card.Due.Sub(e.clock.Now()).Hours() / 24)
		if dueDays < 2 {
			t.Fatalf("the Claim is due again after %d days; the test needs a free day in between", dueDays)
		}
		// The next day has nothing due, and the Streak is at risk: since
		// M12 nothing done is a missed day.
		e.nextDay()
		if td := e.today(); td.Due != 0 || td.Streak.Days != 1 || !td.Streak.AtRisk {
			t.Errorf("a day with nothing due: %+v", td)
		}
		// Letting it pass breaks the Streak, even though nothing was due.
		e.clock.advance(card.Due.Sub(e.clock.Now()) + time.Hour)
		td = e.today()
		if td.Due != 1 || td.Streak.Days != 0 || !td.Streak.AtRisk {
			t.Fatalf("due day: %+v", td)
		}
		e.answerAll(e.start(), allCorrect)
		if td := e.today(); td.Streak.Days != 1 {
			t.Errorf("after the second block: %+v", td)
		}

		// Skip the next due day entirely: the Streak breaks.
		card, _ = e.w.ClaimCard(t.Context(), mustClaim(t, e))
		e.clock.advance(card.Due.Sub(e.clock.Now()) + 48*time.Hour)
		if td := e.today(); td.Streak.Days != 0 || !td.Streak.AtRisk {
			t.Errorf("after a missed day: %+v", td)
		}
		e.answerAll(e.start(), allCorrect)
		if td := e.today(); td.Streak.Days != 1 {
			t.Errorf("starting over: %+v", td)
		}
	})
}

func mustClaim(t *testing.T, e *reviewEnv) string {
	t.Helper()
	cs := noteClaims(t, e.w, "a.md")
	if len(cs) == 0 {
		t.Fatal("no Claims")
	}
	return cs[0].ID
}

func TestOpenBlockSurvivesARestartAndARebuild(t *testing.T) {
	e := newReviewEnv(t, 3, map[string]int{"a.md": 3})
	b := e.start()
	if _, err := e.w.Answer(t.Context(), b.ID, 0, "certo"); err != nil {
		t.Fatal(err)
	}
	want := e.today()
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(e.m.cache); err != nil {
		t.Fatal(err)
	}
	e.w = openWith(t, e.root, e.cfg)
	got := e.today()
	if got.Open == nil || got.Open.ID != b.ID || got.Open.Next() != 1 || got.Due != want.Due || got.Blocks != want.Blocks || got.InReview != want.InReview {
		t.Errorf("after a rebuild: %+v\nwant %+v", got, want)
	}
	resumed := e.start()
	if resumed.ID != b.ID || resumed.Answers[0] == nil {
		t.Errorf("resumed block = %+v", resumed.Block)
	}
}

func TestReviewOffAndFailures(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	e.llm.fail = &llm.Error{Kind: llm.KindQuota}
	if _, err := e.w.StartBlock(t.Context()); llm.KindOf(err) != llm.KindQuota {
		t.Errorf("a failed generation: %v", err)
	}
	if td := e.today(); td.Open != nil {
		t.Error("a failed start left a block")
	}
	e.llm.fail = nil
	b := e.start()
	if _, err := e.w.Answer(t.Context(), b.ID, 7, "x"); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("bad position: %v", err)
	}
	if _, err := e.w.Answer(t.Context(), "nope", 0, "x"); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("bad block: %v", err)
	}

	cfg := e.cfg
	cfg.Review = workspace.ReviewConfig{Location: time.UTC}
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	w := openWith(t, e.root, cfg)
	td, err := w.ReviewToday(t.Context())
	if err != nil || td.Enabled {
		t.Errorf("review off: %+v %v", td, err)
	}
	if _, err := w.Answer(t.Context(), b.ID, 1, "x"); !errors.Is(err, workspace.ErrReviewOff) {
		t.Errorf("answer with review off: %v", err)
	}
}

func TestQuestionsInEveryFormat(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	id := mustClaim(t, e)
	ask := func(f questions.Format) *questions.Question {
		t.Helper()
		qs, err := e.w.Questions(t.Context(), []workspace.QuestionRequest{{ClaimID: id, Format: f}})
		if err != nil {
			t.Fatal(err)
		}
		return qs[0]
	}
	cloze := ask(questions.FormatCloze)
	if cloze == nil || !strings.Contains(cloze.Prompt, questions.Blank) {
		t.Fatalf("cloze = %+v", cloze)
	}
	tf := ask(questions.FormatTrueFalse)
	if tf == nil || tf.Truth == nil || !*tf.Truth {
		t.Fatalf("first true/false = %+v", tf)
	}
	if g, _, _ := e.llm.counts(); g != 0 {
		t.Errorf("cloze and true statements cost %d calls", g)
	}
	if again := ask(questions.FormatCloze); again.ID != cloze.ID {
		t.Error("the stored cloze is not reused")
	}
	mc := ask(questions.FormatMultipleChoice)
	if mc == nil || len(mc.Options) != 4 {
		t.Fatalf("multiple choice = %+v", mc)
	}
	if g, _, _ := e.llm.counts(); g != 1 {
		t.Errorf("multiple choice calls = %d", g)
	}
	if qs, err := e.w.Questions(t.Context(), []workspace.QuestionRequest{{ClaimID: "missing", Format: questions.FormatOpen}}); err != nil || qs[0] != nil {
		t.Errorf("unknown Claim: %+v %v", qs, err)
	}
}

func TestARegeneratedRemovedQuestionStaysOut(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	e.llm.fixed = true
	b := e.start()
	e.answerAll(b, allCorrect)
	if _, err := e.w.RateQuestions(t.Context(), b.ID, []questions.Feedback{{QuestionID: b.Items[0].QuestionID, Correctness: 1}}); err != nil {
		t.Fatal(err)
	}
	// The model writes the very same Question again: it is not used.
	if _, err := e.w.StartBlock(t.Context()); llm.KindOf(err) != llm.KindInvalidResponse {
		t.Errorf("StartBlock = %v, want no usable Question", err)
	}
	e.llm.fixed = false
	if next := e.start(); next.Items[0].QuestionID == b.Items[0].QuestionID {
		t.Error("the removed Question came back")
	}
}
