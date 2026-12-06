package workspace_test

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/eventlog"
	progresspkg "github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// newChallengeEnv opens a Library with one Note of n Claims in Topic "t"
// and a Daily Review that takes them all in on the first day.
func newChallengeEnv(t *testing.T, n int) *reviewEnv {
	t.Helper()
	e := newReviewEnv(t, n, map[string]int{"a.md": n})
	return e
}

// review answers Daily Review blocks until k Claims have been answered,
// with what(i) for the i-th answer.
func (e *reviewEnv) review(k int, what func(i int) string) {
	e.t.Helper()
	answered := 0
	for answered < k {
		b := e.start()
		for i := range b.Items {
			if answered == k {
				return
			}
			if b.Answers[i] != nil {
				continue
			}
			if _, err := e.w.Answer(e.t.Context(), b.ID, i, what(answered)); err != nil {
				e.t.Fatal(err)
			}
			answered++
		}
	}
}

func (e *reviewEnv) topic() workspace.TopicChallenge {
	e.t.Helper()
	ts, err := e.w.ChallengeTopics(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	if len(ts) != 1 || ts[0].Topic != "t" {
		e.t.Fatalf("topics = %+v", ts)
	}
	return ts[0]
}

func (e *reviewEnv) startChallenge(l challenge.Level) workspace.ChallengeRun {
	e.t.Helper()
	r, err := e.w.StartChallenge(e.t.Context(), "t", l)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

// right is the right answer to q, and wrong a wrong one.
func right(q questions.Stored) questions.Response {
	switch q.Format {
	case questions.FormatMultipleChoice:
		return questions.Response{Choice: q.Correct}
	case questions.FormatTrueFalse:
		return questions.Response{True: *q.Truth}
	case questions.FormatCloze:
		if len(q.Options) > 0 {
			return questions.Response{Choice: q.Correct}
		}
	}
	return questions.Response{Text: q.Answer}
}

func wrong(q questions.Stored) questions.Response {
	switch q.Format {
	case questions.FormatMultipleChoice:
		return questions.Response{Choice: (q.Correct + 1) % len(q.Options)}
	case questions.FormatTrueFalse:
		return questions.Response{True: !*q.Truth}
	case questions.FormatCloze:
		if len(q.Options) > 0 {
			return questions.Response{Choice: (q.Correct + 1) % len(q.Options)}
		}
	}
	return questions.Response{Text: "nada disso"}
}

// play answers the rest of the run step apart, wrongly at the positions in
// miss, and returns the run after the last answer.
func (e *reviewEnv) play(r workspace.ChallengeRun, step time.Duration, miss ...int) workspace.ChallengeRun {
	e.t.Helper()
	for pos := r.Next(); pos >= 0; pos = r.Next() {
		e.clock.advance(step)
		resp := right(r.Questions[pos])
		if slices.Contains(miss, pos) {
			resp = wrong(r.Questions[pos])
		}
		var err error
		if r, err = e.w.AnswerChallenge(e.t.Context(), r.ID, pos, resp); err != nil {
			e.t.Fatal(err)
		}
	}
	return r
}

func TestChallengeEligibilityCountsOnlyClaimsAnsweredInTheDailyReview(t *testing.T) {
	e := newChallengeEnv(t, 12)
	tc := e.topic()
	if tc.Claims != 12 || tc.Seen != 0 {
		t.Fatalf("topic = %+v", tc)
	}
	l1, l2 := tc.Levels[0], tc.Levels[1]
	if !l1.Unlocked || l1.Playable() || l1.Missing != 10 || l1.Blocked != "faltam 10 perguntas vistas" || l2.Unlocked {
		t.Errorf("levels = %+v / %+v", l1, l2)
	}
	var blocked *workspace.BlockedError
	if _, err := e.w.StartChallenge(t.Context(), "t", challenge.Level1); !errors.As(err, &blocked) || blocked.Missing != 10 {
		t.Fatalf("start before any review: %v", err)
	}

	// A block started but not answered does not count; a wrong answer
	// does.
	b := e.start()
	for i := range 9 {
		verdict := "certo"
		if i == 0 {
			verdict = "errado"
		}
		if _, err := e.w.Answer(t.Context(), b.ID, i, verdict); err != nil {
			t.Fatal(err)
		}
	}
	if tc := e.topic(); tc.Seen != 9 || tc.Levels[0].Blocked != "falta 1 pergunta vista" {
		t.Errorf("after 9 answers: %+v", tc)
	}
	if _, err := e.w.Answer(t.Context(), b.ID, 9, "certo"); err != nil {
		t.Fatal(err)
	}
	tc = e.topic()
	if tc.Seen != 10 || !tc.Levels[0].Playable() || tc.Levels[1].Missing != 5 || tc.Levels[1].Unlocked {
		t.Errorf("after 10 answers: %+v", tc)
	}
	if _, err := e.w.StartChallenge(t.Context(), "t", challenge.Level2); !errors.Is(err, challenge.ErrLevelLocked) {
		t.Errorf("level 2 before level 1: %v", err)
	}
	if _, err := e.w.StartChallenge(t.Context(), "nope", challenge.Level1); !errors.As(err, &blocked) || blocked.Missing != 10 {
		t.Errorf("unknown Topic: %v", err)
	}
}

func TestChallengePreparationGeneratesInOneBatchBeforeTheClockStarts(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	gensBefore, _, corrBefore := e.llm.counts()
	start := e.clock.Now()

	r := e.startChallenge(challenge.Level1)
	gens, _, corr := e.llm.counts()
	if gens != gensBefore+1 || corr != corrBefore {
		t.Errorf("preparation made %d generation calls and %d corrections, want one batch", gens-gensBefore, corr-corrBefore)
	}
	if !r.StartedAt.Equal(start) || r.Remaining != r.Budget || r.Budget <= 0 || r.Next() != 0 || len(r.Items) != 10 {
		t.Fatalf("run = %+v", r.ChallengeRun)
	}
	ids, claimIDs := map[string]bool{}, map[string]bool{}
	formats := map[questions.Format]int{}
	for i, q := range r.Questions {
		if q.Format == questions.FormatOpen {
			t.Errorf("question %d is open", i)
		}
		card, _ := e.w.ClaimCard(t.Context(), q.ClaimID)
		if q.Tier != questions.TierFor(review.LevelOf(card)) || q.ClaimID != r.Items[i].ClaimID {
			t.Errorf("question %d: tier %s for a %v Claim", i, q.Tier, review.LevelOf(card))
		}
		ids[q.ID], claimIDs[q.ClaimID] = true, true
		formats[q.Format]++
	}
	if len(ids) != 10 || len(claimIDs) != 10 || len(formats) != 3 {
		t.Errorf("a run asks 10 distinct Questions on 10 Claims in every format: %v", formats)
	}

	// Starting the same Challenge again resumes the run.
	if again := e.startChallenge(challenge.Level1); again.ID != r.ID {
		t.Error("starting again must resume the run in progress")
	}

	// A later run reuses the pool: nothing to generate.
	e.play(r, time.Second)
	e.startChallenge(challenge.Level1)
	if g, _, _ := e.llm.counts(); g != gens {
		t.Errorf("a second run generated %d times", g-gens)
	}
}

func TestChallengePreparationSurvivesAFailingLLM(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	e.llm.mu.Lock()
	e.llm.fail = errors.New("offline")
	e.llm.mu.Unlock()
	r := e.startChallenge(challenge.Level1)
	for i, q := range r.Questions {
		if q.Format != questions.FormatCloze && q.Format != questions.FormatTrueFalse {
			t.Errorf("question %d is %s without the LLM", i, q.Format)
		}
	}
}

func TestChallengeServerSideTiming(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	r := e.startChallenge(challenge.Level1)
	budget := r.Budget

	// An early answer is timed from the run's start on the server.
	e.clock.advance(3 * time.Second)
	r, err := e.w.AnswerChallenge(t.Context(), r.ID, 0, right(r.Questions[0]))
	if err != nil || len(r.Answers) != 1 || r.Answers[0].At != 3*time.Second || !r.Answers[0].Correct || r.Remaining != budget-3*time.Second || r.Combo != 1 {
		t.Fatalf("early answer: %+v %v", r.Answers, err)
	}
	// Answering a position twice changes nothing.
	if again, _ := e.w.AnswerChallenge(t.Context(), r.ID, 0, wrong(r.Questions[0])); len(again.Answers) != 1 || !again.Answers[0].Correct {
		t.Errorf("a second answer to position 0 counted: %+v", again.Answers)
	}

	// An answer exactly at the budget is in time.
	e.clock.advance(budget - 3*time.Second)
	if r, err = e.w.AnswerChallenge(t.Context(), r.ID, 1, wrong(r.Questions[1])); err != nil || len(r.Answers) != 2 || r.Answers[1].At != budget || r.Finished() || r.Remaining != 0 {
		t.Fatalf("answer on the edge: %+v %v", r.ChallengeRun, err)
	}

	// A later one is not recorded and ends the run as a timeout.
	e.clock.advance(time.Millisecond)
	r, err = e.w.AnswerChallenge(t.Context(), r.ID, 2, right(r.Questions[2]))
	if err != nil || r.Status != challenge.StatusTimedOut || len(r.Answers) != 2 || r.Abandoned {
		t.Fatalf("late answer: %+v %v", r.ChallengeRun, err)
	}
	o := r.Outcome
	if o.Completed || o.Answered != 2 || o.RunXP != challenge.TimeoutXP(30, 2, 10) || r.Reward.XP != 6 || r.Reward.Coins != 0 || r.Reward.Unlocked != 0 {
		t.Errorf("timeout outcome = %+v reward = %+v", o, r.Reward)
	}
	if tc := e.topic(); tc.Levels[1].Unlocked || tc.Levels[0].Completed() {
		t.Error("a timeout unlocks nothing")
	}
	// The wrong answer raised a Recheck.
	if td := e.today(); td.Rechecks != 1 || td.XPToday != 20+6 || td.Coins != 0 {
		t.Errorf("today = %+v", td)
	}
}

func TestLookingAtARunPastItsBudgetTimesItOut(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	r := e.startChallenge(challenge.Level1)
	e.clock.advance(r.Budget)
	if r, _ = e.w.ChallengeRun(t.Context(), r.ID); r.Finished() {
		t.Fatal("a run on the edge of its budget is still open")
	}
	e.clock.advance(time.Second)
	if open, ok, err := e.w.OpenChallenge(t.Context()); ok || err != nil {
		t.Fatalf("open run past the budget: %+v %v", open.ChallengeRun, err)
	}
	r, _ = e.w.ChallengeRun(t.Context(), r.ID)
	if r.Status != challenge.StatusTimedOut || r.Abandoned || r.Reward.XP != 0 {
		t.Errorf("run = %+v reward = %+v", r.ChallengeRun, r.Reward)
	}
}

func TestAbandonedRunsEndAsTimeouts(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)

	// Leaving focus mode.
	r := e.startChallenge(challenge.Level1)
	e.clock.advance(time.Second)
	r, _ = e.w.AnswerChallenge(t.Context(), r.ID, 0, right(r.Questions[0]))
	r, err := e.w.AbandonChallenge(t.Context(), r.ID)
	if err != nil || r.Status != challenge.StatusTimedOut || !r.Abandoned || r.Reward.XP != 3 {
		t.Fatalf("left run = %+v %+v %v", r.ChallengeRun, r.Reward, err)
	}
	if r2, _ := e.w.AnswerChallenge(t.Context(), r.ID, 1, right(r.Questions[1])); len(r2.Answers) != 1 {
		t.Error("an abandoned run took an answer")
	}

	// Closing the app mid-run: the run ends as a timeout when it is next
	// looked at, even within its budget, never as a completion.
	r = e.startChallenge(challenge.Level1)
	for pos := range 9 {
		r, _ = e.w.AnswerChallenge(t.Context(), r.ID, pos, right(r.Questions[pos]))
	}
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	e.w = openWith(t, e.root, e.cfg)
	if _, ok, _ := e.w.OpenChallenge(t.Context()); ok {
		t.Fatal("a run left open when the app closed is still open")
	}
	r, _ = e.w.ChallengeRun(t.Context(), r.ID)
	if r.Status != challenge.StatusTimedOut || !r.Abandoned || r.Outcome.Answered != 9 || r.Reward.Coins != 0 {
		t.Errorf("run after a restart = %+v %+v", r.ChallengeRun, r.Outcome)
	}
	if _, err := e.w.ChallengeRun(t.Context(), "nope"); !errors.Is(err, workspace.ErrUnknownRun) {
		t.Errorf("unknown run: %v", err)
	}
}

func TestChallengeRewardsAcrossReplays(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	before := e.today()

	// A run in time with the 4th answer wrong (Combo 6) earns its XP and
	// sets the record, but completes nothing: no Coins, no unlock.
	r := e.play(e.startChallenge(challenge.Level1), time.Second, 3)
	if r.Status != challenge.StatusCompleted || r.Outcome.Combo != 6 || r.Outcome.TimeLeft != r.Budget-10*time.Second || r.Outcome.Clears() {
		t.Fatalf("first run = %+v", r.Outcome)
	}
	mistaken := *r.Reward
	if mistaken.FirstCompletion || !mistaken.NewRecord || mistaken.XP != challenge.CompletionXP(30, 6, 10) || mistaken.Coins != 0 || mistaken.Unlocked != 0 {
		t.Errorf("reward of the run with a mistake = %+v", mistaken)
	}
	if l := r.Levels[0]; l.Completed() || l.BestCorrect != 9 || l.BestQuestions != 10 || r.Levels[1].Unlocked {
		t.Errorf("levels after the run with a mistake = %+v", r.Levels)
	}
	if td := e.today(); td.Coins != 0 || td.XPToday != before.XPToday+mistaken.XP || td.Rechecks != 1 {
		t.Errorf("today after the run with a mistake = %+v", td)
	}

	// The first flawless run is the first completion: full XP, 50 Coins,
	// and the next level unlocks.
	r = e.play(e.startChallenge(challenge.Level1), time.Second)
	first := *r.Reward
	if !r.Outcome.Flawless || !first.FirstCompletion || !first.NewRecord || first.XP != challenge.CompletionXP(30, 10, 10) || first.Coins != 50 || first.Unlocked != challenge.Level2 {
		t.Errorf("first completion = %+v %+v", r.Outcome, first)
	}
	// The ended run says where the Topic's levels stand now: level 2 is
	// unlocked but 10 seen Claims are short of its 15.
	if l2 := r.Levels[1]; !l2.Unlocked || l2.Playable() || l2.Missing != 5 || !r.Levels[0].Playable() || r.Levels[0].BestCorrect != 10 {
		t.Errorf("levels after the run = %+v", r.Levels)
	}
	tc := e.topic()
	if !tc.Levels[1].Unlocked || tc.Levels[0].Completions != 1 || tc.Levels[0].Record.Combo != 10 {
		t.Errorf("after the first completion: %+v", tc.Levels)
	}
	td := e.today()
	// 50 Coins for the level, 25 for the "first level" Achievement and 50
	// for the flawless one.
	if td.Coins != 125 || td.XPToday != before.XPToday+mistaken.XP+first.XP || td.XPTotal != before.XPTotal+mistaken.XP+first.XP || td.Rechecks != 1 {
		t.Errorf("today = %+v", td)
	}

	// A replay with mistakes earns nothing.
	r = e.play(e.startChallenge(challenge.Level1), time.Second, 6)
	if *r.Reward != (challenge.Reward{}) {
		t.Errorf("replay below the record = %+v", r.Reward)
	}
	// The same multiplier with more time left is a new record: full XP, no
	// Coins.
	r = e.play(e.startChallenge(challenge.Level1), time.Second/2)
	if !r.Reward.NewRecord || r.Reward.XP != first.XP || r.Reward.Coins != 0 || r.Reward.FirstCompletion {
		t.Errorf("faster replay = %+v", r.Reward)
	}
	if td := e.today(); td.Coins != 125 || td.XPToday != before.XPToday+mistaken.XP+2*first.XP {
		t.Errorf("today after replays = %+v", td)
	}
	tc = e.topic()
	if tc.Levels[0].Completions != 2 || tc.Levels[0].Record.TimeLeft != r.Budget-5*time.Second {
		t.Errorf("record = %+v", tc.Levels[0].Record)
	}

	// Each run's end is one event: its Reward and Coins are derived from
	// it, so no crash can record one without the other.
	b, err := eventlog.ReadAll(e.root)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]int{}
	for _, ev := range b.Events {
		types[ev.Type]++
	}
	if types[challenge.FinishedKind.Type()] != 4 || types[challenge.StartedKind.Type()] != 4 || types[progresspkg.CoinsEarnedKind.Type()] != 0 {
		t.Errorf("events = %v", types)
	}

	// Rebuilding the cache from the log gives the same Progress, XP and
	// Coins.
	td = e.today()
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(e.m.cache); err != nil {
		t.Fatal(err)
	}
	e.w = openWith(t, e.root, e.cfg)
	if rebuilt := e.topic(); !reflect.DeepEqual(rebuilt, tc) {
		t.Errorf("rebuilt topic = %+v, want %+v", rebuilt, tc)
	}
	if rebuilt := e.today(); rebuilt.Coins != td.Coins || rebuilt.XPToday != td.XPToday || rebuilt.XPTotal != td.XPTotal {
		t.Errorf("rebuilt today = %+v, want %+v", rebuilt, td)
	}
}

func TestChallengeNeverChangesSchedulesAndRaisesRechecks(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	r := e.startChallenge(challenge.Level1)
	cards := map[string]review.Card{}
	for _, it := range r.Items {
		cards[it.ClaimID], _ = e.w.ClaimCard(t.Context(), it.ClaimID)
	}
	r = e.play(r, time.Second, 0, 5)
	for id, c := range cards {
		if after, _ := e.w.ClaimCard(t.Context(), id); after != c {
			t.Errorf("Claim %s: schedule changed by a Challenge", id)
		}
	}
	if !slices.Equal(r.Outcome.Rechecks, []string{r.Items[0].QuestionID, r.Items[5].QuestionID}) {
		t.Errorf("rechecks = %v", r.Outcome.Rechecks)
	}
	if td := e.today(); td.Rechecks != 2 {
		t.Errorf("Rechecks in the next Daily Review = %d", td.Rechecks)
	}
	// The next block brings the two Claims back as Rechecks.
	b := e.start()
	var got []string
	for _, it := range b.Items {
		if it.Recheck {
			got = append(got, it.ClaimID)
		}
	}
	want := []string{r.Items[0].ClaimID, r.Items[5].ClaimID}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("rechecked Claims = %v, want %v", got, want)
	}
}

func TestFlawlessLevel3MeetsImpecavel(t *testing.T) {
	e := newChallengeEnv(t, 20)
	e.review(20, allCorrect)
	r := e.play(e.startChallenge(challenge.Level1), time.Second)
	if r.Outcome.Flawless != true {
		t.Fatal("level 1 not flawless")
	}
	e.play(e.startChallenge(challenge.Level2), time.Second)
	if ids, _ := e.w.ImpecavelRuns(t.Context()); len(ids) != 0 {
		t.Errorf("Impecável before level 3: %v", ids)
	}
	l3 := e.play(e.startChallenge(challenge.Level3), time.Second, 19)
	if ids, _ := e.w.ImpecavelRuns(t.Context()); len(ids) != 0 || l3.Reward.Unlocked != 0 {
		t.Errorf("Impecável with a mistake: %v", ids)
	}
	l3 = e.play(e.startChallenge(challenge.Level3), time.Second)
	if ids, _ := e.w.ImpecavelRuns(t.Context()); !slices.Equal(ids, []string{l3.ID}) || !l3.Outcome.Flawless {
		t.Errorf("Impecável runs = %v, want %s", ids, l3.ID)
	}
	// 150 for three levels, then the Achievements: first level (25), no
	// mistakes (50), the three levels (50) and Impecável (100).
	if td := e.today(); td.Coins != 150+25+50+50+100 {
		t.Errorf("coins after three first completions = %d", td.Coins)
	}
}
