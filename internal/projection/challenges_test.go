package projection_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

var challengeTables = []string{"challenge_runs", "challenge_run_items", "challenge_answers", "challenge_progress", "challenge_impecavel", "coins_ledger"}

func (h *reviewHarness) checkChallengeRebuild(step string) {
	h.t.Helper()
	fresh := h.openCache()
	var got, want strings.Builder
	for _, table := range challengeTables {
		got.WriteString("## " + table + "\n")
		dumpTable(h.t, h.db(), table, &got)
		want.WriteString("## " + table + "\n")
		dumpTable(h.t, fresh.DB(), table, &want)
	}
	if got.String() != want.String() {
		h.t.Fatalf("after %s, incremental != full rebuild:\n--- incremental\n%s\n--- rebuild\n%s", step, got.String(), want.String())
	}
}

func level1(topic string) challenge.Challenge {
	return challenge.Challenge{Kind: challenge.KindTimed, Topic: topic, Level: challenge.Level1}
}

// startRun records a run over n items of Claim "b1" and Questions q0…
func startRun(h *reviewHarness, ch challenge.Challenge, n int) string {
	items := make([]challenge.Item, n)
	for i := range items {
		items[i] = challenge.Item{ClaimID: "b1", QuestionID: "q" + string(rune('a'+i))}
	}
	return put(h, challenge.StartedKind, challenge.Started{Challenge: ch, Items: items, Budget: time.Minute, StartedAt: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC), Seed: 7})
}

// finish plays the run through the rules with every answer right except
// those in wrong, records the answers and its end, and returns the Reward.
func finish(t *testing.T, h *reviewHarness, id string, wrong ...int) challenge.Reward {
	t.Helper()
	r, ok, err := projection.ChallengeRunByID(t.Context(), h.db(), id)
	if err != nil || !ok {
		t.Fatalf("run %s: %v %v", id, ok, err)
	}
	live, err := r.Run()
	if err != nil {
		t.Fatal(err)
	}
	for i, it := range r.Items {
		ok := !slices.Contains(wrong, i)
		if err := live.Answer(ok, time.Duration(i+1)*time.Second); err != nil {
			t.Fatal(err)
		}
		put(h, challenge.AnsweredKind, challenge.Answered{RunID: id, Position: i, ClaimID: it.ClaimID, QuestionID: it.QuestionID, Response: "x", Correct: ok, At: time.Duration(i+1) * time.Second})
	}
	o, err := live.Outcome()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projection.ChallengeProgress(t.Context(), h.db(), challenge.KindTimed, r.Challenge.Topic)
	if err != nil {
		t.Fatal(err)
	}
	_, reward, err := p.Apply(o)
	if err != nil {
		t.Fatal(err)
	}
	put(h, challenge.FinishedKind, challenge.Finished{RunID: id, Day: "2026-11-02", Outcome: o, Reward: reward})
	return reward
}

func TestChallengeProjectionIncrementalEqualsRebuild(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	ctx := t.Context()
	db := h.db()

	run := startRun(h, level1("go"), 10)
	h.checkChallengeRebuild("a started run")
	if open, _ := projection.OpenChallengeRuns(ctx, db); !slices.Equal(open, []string{run}) {
		t.Errorf("open runs = %v", open)
	}
	reward := finish(t, h, run, 3)
	if !reward.FirstCompletion || reward.Coins != challenge.FirstCompletionCoins || reward.Unlocked != challenge.Level2 {
		t.Fatalf("reward = %+v", reward)
	}
	put(h, progress.CoinsEarnedKind, progress.CoinsEarned{Amount: reward.Coins, Source: progress.CoinSourceChallenge, Ref: run, Day: "2026-11-02"})
	h.checkChallengeRebuild("a completed run")

	r, ok, err := projection.ChallengeRunByID(ctx, db, run)
	if err != nil || !ok || r.Status != challenge.StatusCompleted || r.Outcome == nil || r.Outcome.Combo != 6 || r.Reward.XP != reward.XP || len(r.Answers) != 10 || r.Answers[3].Correct {
		t.Fatalf("run = %+v", r)
	}
	if open, _ := projection.OpenChallengeRuns(ctx, db); len(open) != 0 {
		t.Errorf("open runs after the end = %v", open)
	}
	p, _ := projection.ChallengeProgress(ctx, db, challenge.KindTimed, "go")
	if p.Levels[0].Completions != 1 || p.Levels[0].Record == nil || p.Levels[0].Record.Combo != 6 || !p.Unlocked(challenge.Level2) {
		t.Errorf("progress = %+v", p)
	}

	// A replay that does not beat the record earns nothing and keeps it.
	again := startRun(h, level1("go"), 10)
	if r := finish(t, h, again, 0, 1, 2, 3, 4, 5); r.XP != 0 || r.Coins != 0 || r.NewRecord {
		t.Errorf("replay reward = %+v", r)
	}
	h.checkChallengeRebuild("a replay")
	better := startRun(h, level1("go"), 10)
	if r := finish(t, h, better); !r.NewRecord || r.XP != 60 || r.Coins != 0 {
		t.Errorf("new record reward = %+v", r)
	}
	h.checkChallengeRebuild("a new record")

	// A timeout at level 2.
	l2 := startRun(h, challenge.Challenge{Kind: challenge.KindTimed, Topic: "go", Level: challenge.Level2}, 15)
	put(h, challenge.AnsweredKind, challenge.Answered{RunID: l2, Position: 0, ClaimID: "b1", QuestionID: "qa", Correct: true, At: time.Second})
	rr, _, _ := projection.ChallengeRunByID(ctx, db, l2)
	live, _ := rr.Run()
	_ = live.Timeout()
	o, _ := live.Outcome()
	put(h, challenge.FinishedKind, challenge.Finished{RunID: l2, Day: "2026-11-03", Outcome: o, Reward: challenge.Reward{XP: o.RunXP}, Abandoned: true})
	h.checkChallengeRebuild("an abandoned run")
	if rr, _, _ := projection.ChallengeRunByID(ctx, db, l2); rr.Status != challenge.StatusTimedOut || !rr.Abandoned || rr.Reward.XP != 4 {
		t.Errorf("timed-out run = %+v", rr)
	}
	// A second end, or an answer after the end, changes nothing.
	put(h, challenge.FinishedKind, challenge.Finished{RunID: l2, Day: "2026-11-03", Outcome: challenge.Outcome{Challenge: o.Challenge, Completed: true}, Reward: challenge.Reward{XP: 999}})
	put(h, challenge.AnsweredKind, challenge.Answered{RunID: l2, Position: 1, ClaimID: "b1", QuestionID: "qb", Correct: true, At: 2 * time.Second})
	if rr, _, _ := projection.ChallengeRunByID(ctx, db, l2); rr.Reward.XP != 4 || len(rr.Answers) != 1 {
		t.Errorf("after a second end = %+v", rr)
	}
	h.checkChallengeRebuild("a second end")

	put(h, challenge.ImpecavelMetKind, challenge.ImpecavelMet{RunID: better, Challenge: level1("go")})
	h.checkChallengeRebuild("Impecável")
	if ids, _ := projection.ImpecavelRuns(ctx, db); !slices.Equal(ids, []string{better}) {
		t.Errorf("impecável runs = %v", ids)
	}

	xp, _ := projection.ChallengeXPOn(ctx, db, "2026-11-02")
	total, _ := projection.ChallengeXPTotal(ctx, db)
	coins, _ := projection.CoinBalance(ctx, db)
	if xp != reward.XP+60 || total != xp+4 || coins != 50 {
		t.Errorf("xp today = %d, total = %d, coins = %d", xp, total, coins)
	}
	all, _ := projection.AllChallengeProgress(ctx, db, challenge.KindTimed)
	if len(all) != 1 || all["go"].Levels[0].Completions != 3 || all["go"].Levels[0].Record.Combo != 10 || all["go"].Levels[1].Completions != 0 {
		t.Errorf("all progress = %+v", all)
	}
}

func TestChallengeEventsForUnknownRunsAreSkipped(t *testing.T) {
	h := newReviewHarness(t)
	for _, d := range []func() error{
		func() error {
			d, _ := challenge.AnsweredKind.Draft(challenge.Answered{RunID: "nope"})
			_, err := h.log.Append(d)
			return err
		},
		func() error {
			d, _ := challenge.FinishedKind.Draft(challenge.Finished{RunID: "nope", Outcome: challenge.Outcome{Challenge: level1("go")}})
			_, err := h.log.Append(d)
			return err
		},
		func() error {
			d, _ := challenge.StartedKind.Draft(challenge.Started{})
			_, err := h.log.Append(d)
			return err
		},
		func() error {
			d, _ := progress.CoinsEarnedKind.Draft(progress.CoinsEarned{Amount: 0})
			_, err := h.log.Append(d)
			return err
		},
	} {
		if err := d(); err != nil {
			t.Fatal(err)
		}
	}
	r, err := h.cache.CatchUp(t.Context())
	if err != nil || len(r.Skipped) != 4 {
		t.Errorf("report = %+v, %v", r, err)
	}
}

func TestChallengeTopicsCountSeenClaims(t *testing.T) {
	h := newReviewHarness(t)
	setup(h) // a.md and b.md, both tagged go and x; Claims a1, b1, b2
	block := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: []review.BlockItem{
		{ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew},
		{ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindNew},
	}})
	// a1 is answered (even wrong); b1 is only in the block, not answered.
	put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 1, ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindNew, Verdict: review.Wrong})
	topics, err := projection.ChallengeTopics(t.Context(), h.db())
	if err != nil {
		t.Fatal(err)
	}
	if len(topics) != 2 || topics[0].Topic != "go" || topics[1].Topic != "x" {
		t.Fatalf("topics = %+v", topics)
	}
	for _, tc := range topics {
		if tc.Claims != 3 || !slices.Equal(tc.Seen, []string{"a1"}) {
			t.Errorf("%s: %+v", tc.Topic, tc)
		}
	}
}
