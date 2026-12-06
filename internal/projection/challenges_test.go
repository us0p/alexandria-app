package projection_test

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

var challengeTables = []string{"challenge_runs", "challenge_run_items", "challenge_answers", "challenge_progress", "challenge_impecavel", "coins_ledger"}

func (h *reviewHarness) checkChallengeRebuild(step string) {
	h.t.Helper()
	h.checkRebuild(step)
}

// challengeCoins is the balance without the economy's credits (the
// Achievements a run also unlocks), so the Challenge's own Coins are seen.
func challengeCoins(t *testing.T, db *sql.DB) int {
	t.Helper()
	balance, err := projection.CoinBalance(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	var credits int
	if err := db.QueryRowContext(t.Context(), `SELECT COALESCE(SUM(amount), 0) FROM economy_credits`).Scan(&credits); err != nil {
		t.Fatal(err)
	}
	return balance - credits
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
	put(h, challenge.FinishedKind, challenge.Finished{RunID: id, Day: "2026-11-02", Outcome: o})
	r, _, err = projection.ChallengeRunByID(t.Context(), h.db(), id)
	if err != nil || r.Reward == nil {
		t.Fatalf("run %s has no Reward: %v", id, err)
	}
	return *r.Reward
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
	// A run in time with a mistake earns XP and a record, but completes
	// nothing: no Coins, no unlock.
	mistaken := finish(t, h, run, 3)
	if mistaken.FirstCompletion || mistaken.Coins != 0 || mistaken.Unlocked != 0 || !mistaken.NewRecord || mistaken.XP != 48 {
		t.Fatalf("reward of a run with a mistake = %+v", mistaken)
	}
	h.checkChallengeRebuild("a run with a mistake")
	if p, _ := projection.ChallengeProgress(ctx, db, challenge.KindTimed, "go"); p.Levels[0].Completions != 0 || p.Unlocked(challenge.Level2) ||
		p.Levels[0].BestCorrect != 9 || p.Levels[0].BestQuestions != 10 {
		t.Errorf("progress after a run with a mistake = %+v", p.Levels[0])
	}
	flawlessRun := startRun(h, level1("go"), 10)
	reward := finish(t, h, flawlessRun)
	if !reward.FirstCompletion || reward.Coins != challenge.FirstCompletionCoins || reward.Unlocked != challenge.Level2 || reward.XP != 60 {
		t.Fatalf("reward = %+v", reward)
	}
	// A coins.earned for the run, as older versions recorded it, is not
	// counted again: the run's Coins are derived from its end.
	put(h, progress.CoinsEarnedKind, progress.CoinsEarned{Amount: reward.Coins, Source: progress.CoinSourceChallenge, Ref: run, Day: "2026-11-02"})
	h.checkChallengeRebuild("a flawless run")
	if coins := challengeCoins(t, db); coins != challenge.FirstCompletionCoins {
		t.Errorf("coins after the first completion = %d", coins)
	}

	r, ok, err := projection.ChallengeRunByID(ctx, db, run)
	if err != nil || !ok || r.Status != challenge.StatusCompleted || r.Outcome == nil || r.Outcome.Combo != 6 || r.Reward.XP != mistaken.XP || len(r.Answers) != 10 || r.Answers[3].Correct {
		t.Fatalf("run = %+v", r)
	}
	if open, _ := projection.OpenChallengeRuns(ctx, db); len(open) != 0 {
		t.Errorf("open runs after the end = %v", open)
	}
	p, _ := projection.ChallengeProgress(ctx, db, challenge.KindTimed, "go")
	if p.Levels[0].Completions != 1 || p.Levels[0].Record == nil || p.Levels[0].Record.Combo != 10 || !p.Unlocked(challenge.Level2) ||
		p.Levels[0].BestCorrect != 10 {
		t.Errorf("progress = %+v", p)
	}

	// A replay that does not beat the record earns nothing and keeps it.
	again := startRun(h, level1("go"), 10)
	if r := finish(t, h, again, 0, 1, 2, 3, 4, 5); r.XP != 0 || r.Coins != 0 || r.NewRecord {
		t.Errorf("replay reward = %+v", r)
	}
	h.checkChallengeRebuild("a replay")
	better := startRun(h, level1("go"), 10)
	// A second flawless run at the same pace is no new record.
	if r := finish(t, h, better); r.NewRecord || r.XP != 0 || r.Coins != 0 {
		t.Errorf("second flawless run reward = %+v", r)
	}
	h.checkChallengeRebuild("a second flawless run")

	// A timeout at level 2.
	l2 := startRun(h, challenge.Challenge{Kind: challenge.KindTimed, Topic: "go", Level: challenge.Level2}, 15)
	put(h, challenge.AnsweredKind, challenge.Answered{RunID: l2, Position: 0, ClaimID: "b1", QuestionID: "qa", Correct: true, At: time.Second})
	rr, _, _ := projection.ChallengeRunByID(ctx, db, l2)
	live, _ := rr.Run()
	_ = live.Timeout()
	o, _ := live.Outcome()
	put(h, challenge.FinishedKind, challenge.Finished{RunID: l2, Day: "2026-11-03", Outcome: o, Abandoned: true})
	h.checkChallengeRebuild("an abandoned run")
	if rr, _, _ := projection.ChallengeRunByID(ctx, db, l2); rr.Status != challenge.StatusTimedOut || !rr.Abandoned || rr.Reward.XP != 4 {
		t.Errorf("timed-out run = %+v", rr)
	}
	// A second end, or an answer after the end, changes nothing.
	put(h, challenge.FinishedKind, challenge.Finished{RunID: l2, Day: "2026-11-03", Outcome: challenge.Outcome{Challenge: o.Challenge, Completed: true, RunXP: 999}})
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
	coins := challengeCoins(t, db)
	if xp != mistaken.XP+reward.XP || total != xp+4 || coins != 50 {
		t.Errorf("xp today = %d, total = %d, coins = %d", xp, total, coins)
	}
	all, _ := projection.AllChallengeProgress(ctx, db, challenge.KindTimed)
	if len(all) != 1 || all["go"].Levels[0].Completions != 2 || all["go"].Levels[0].Record.Combo != 10 || all["go"].Levels[1].Completions != 0 {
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

// offlineFirstCompletion is the events a device writes when it plays level
// 1 of "go" from start to end, at the seconds given: one challenge.started
// and one challenge.finished, with no coins.earned.
func offlineFirstCompletion(d *device, start, end int) (run string, events []eventlog.Event) {
	started := event(d, start, challenge.StartedKind, challenge.Started{
		Challenge: level1("go"), Items: []challenge.Item{{ClaimID: "c1", QuestionID: "q1"}}, Budget: time.Minute, StartedAt: epoch,
	})
	o := challenge.Outcome{
		Challenge: level1("go"), Completed: true, Questions: 10, Answered: 10, Correct: 10, Combo: 10, Multiplier: 2,
		RunXP: challenge.CompletionXP(30, 10, 10), TimeLeft: 30 * time.Second,
	}
	finished := event(d, end, challenge.FinishedKind, challenge.Finished{RunID: started.ID, Day: "2026-11-01", Outcome: o})
	return started.ID, []eventlog.Event{started, finished}
}

func challengeState(t *testing.T, db *sql.DB) string {
	t.Helper()
	var sb strings.Builder
	for _, table := range challengeTables {
		sb.WriteString("## " + table + "\n")
		dumpTable(t, db, table, &sb)
	}
	return sb.String()
}

func TestTwoDevicesFirstCompletingALevelOfflineEarnItsCoinsOnce(t *testing.T) {
	for _, c := range []struct {
		name         string
		aStart, aEnd int
		bStart, bEnd int
		firstIsA     bool
	}{
		{"A ends first", 10, 40, 20, 50, true},
		{"B ends first", 10, 60, 20, 50, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
			runA, fromA := offlineFirstCompletion(a, c.aStart, c.aEnd)
			runB, fromB := offlineFirstCompletion(b, c.bStart, c.bEnd)
			first, second := runA, runB
			if !c.firstIsA {
				first, second = runB, runA
			}
			open := func(src cache.Source) *cache.Cache {
				cc, _, err := cache.Open(t.Context(), cache.Config{
					BaseDir: t.TempDir(), LibraryID: "0194b3a0-0000-7000-8000-000000000002", Source: src, Projectors: allProjectors(),
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = cc.Close() })
				return cc
			}

			// Each device alone: its own run is the first completion.
			src := &syncedSource{arrived: map[string][]eventlog.Event{}}
			merged := open(src)
			src.deliver(fromA...)
			if _, err := merged.CatchUp(t.Context()); err != nil {
				t.Fatal(err)
			}
			if r, _, _ := projection.ChallengeRunByID(t.Context(), merged.DB(), runA); !r.Reward.FirstCompletion || r.Reward.Coins != challenge.FirstCompletionCoins {
				t.Fatalf("A alone: %+v", r.Reward)
			}

			// After the sync, only the run that sorts first is.
			src.deliver(fromB...)
			if _, err := merged.CatchUp(t.Context()); err != nil {
				t.Fatal(err)
			}
			db := merged.DB()
			want := challenge.Reward{XP: 60, Coins: challenge.FirstCompletionCoins, FirstCompletion: true, NewRecord: true, Unlocked: challenge.Level2}
			if r, _, _ := projection.ChallengeRunByID(t.Context(), db, first); *r.Reward != want {
				t.Errorf("first run %s: %+v, want %+v", first, *r.Reward, want)
			}
			if r, _, _ := projection.ChallengeRunByID(t.Context(), db, second); *r.Reward != (challenge.Reward{}) {
				t.Errorf("second run %s: %+v, want nothing", second, *r.Reward)
			}
			coins := challengeCoins(t, db)
			xp, _ := projection.ChallengeXPTotal(t.Context(), db)
			p, _ := projection.ChallengeProgress(t.Context(), db, challenge.KindTimed, "go")
			if coins != challenge.FirstCompletionCoins || xp != 60 || p.Levels[0].Completions != 2 {
				t.Errorf("coins = %d, xp = %d, progress = %+v", coins, xp, p)
			}

			// Every order of arrival gives the same state as a full replay.
			all := append(append([]eventlog.Event{}, fromA...), fromB...)
			eventlog.Sort(all)
			src2 := &syncedSource{arrived: map[string][]eventlog.Event{}}
			interleaved := open(src2)
			for _, e := range all {
				src2.deliver(e)
				if _, err := interleaved.CatchUp(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			incremental := challengeState(t, db)
			if _, err := merged.Rebuild(t.Context()); err != nil {
				t.Fatal(err)
			}
			if rebuilt := challengeState(t, merged.DB()); rebuilt != incremental || rebuilt != challengeState(t, interleaved.DB()) {
				t.Errorf("states differ\nincremental:\n%s\nrebuilt:\n%s", incremental, rebuilt)
			}
		})
	}
}

func TestAnEndTheRulesRefuseEndsTheRunWithNothing(t *testing.T) {
	h := newReviewHarness(t)
	l2 := challenge.Challenge{Kind: challenge.KindTimed, Topic: "go", Level: challenge.Level2}
	run := startRun(h, l2, 15)
	put(h, challenge.FinishedKind, challenge.Finished{RunID: run, Day: "2026-11-02", Outcome: challenge.Outcome{Challenge: l2, Completed: true, Questions: 15, RunXP: 60}})
	r, _, _ := projection.ChallengeRunByID(t.Context(), h.db(), run)
	if r.Status != challenge.StatusCompleted || r.Reward == nil || *r.Reward != (challenge.Reward{}) {
		t.Errorf("run at a locked level = %+v", r)
	}
	if p, _ := projection.ChallengeProgress(t.Context(), h.db(), challenge.KindTimed, "go"); p != challenge.NewProgress(challenge.KindTimed, "go") {
		t.Errorf("progress = %+v", p)
	}
	h.checkChallengeRebuild("an end at a locked level")
}

// timeOut records answered right answers to run id, times it out and
// returns the Reward the projection derived.
func timeOut(t *testing.T, h *reviewHarness, id string, answered int) challenge.Reward {
	t.Helper()
	r, ok, err := projection.ChallengeRunByID(t.Context(), h.db(), id)
	if err != nil || !ok {
		t.Fatalf("run %s: %v %v", id, ok, err)
	}
	live, err := r.Run()
	if err != nil {
		t.Fatal(err)
	}
	for i := range answered {
		it := r.Items[i]
		if err := live.Answer(true, time.Duration(i+1)*time.Second); err != nil {
			t.Fatal(err)
		}
		put(h, challenge.AnsweredKind, challenge.Answered{RunID: id, Position: i, ClaimID: it.ClaimID, QuestionID: it.QuestionID, Response: "x", Correct: true, At: time.Duration(i+1) * time.Second})
	}
	if err := live.Timeout(); err != nil {
		t.Fatal(err)
	}
	o, err := live.Outcome()
	if err != nil {
		t.Fatal(err)
	}
	put(h, challenge.FinishedKind, challenge.Finished{RunID: id, Day: "2026-11-02", Outcome: o})
	r, _, err = projection.ChallengeRunByID(t.Context(), h.db(), id)
	if err != nil || r.Reward == nil {
		t.Fatalf("run %s has no Reward: %v", id, err)
	}
	return *r.Reward
}

func TestPartialXPIsPaidOnlyUntilTheLevelIsCompleted(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	timed := level1("go")
	connection := challenge.Challenge{Kind: challenge.KindConnection, Topic: "go", Level: challenge.Level1}

	if r := timeOut(t, h, startRun(h, timed, 10), 4); r != (challenge.Reward{XP: 12}) {
		t.Errorf("timeout before the first completion = %+v, want 12 XP", r)
	}
	h.checkChallengeRebuild("a timeout before the first completion")
	if r := finish(t, h, startRun(h, timed, 10)); !r.FirstCompletion {
		t.Fatalf("first completion = %+v", r)
	}
	if r := timeOut(t, h, startRun(h, timed, 10), 9); r != (challenge.Reward{PartialXPWithheld: true}) {
		t.Errorf("timeout after the first completion = %+v, want 0 XP", r)
	}
	h.checkChallengeRebuild("a timeout after the first completion")

	// The Connection Challenge of the same Topic has its own Progress: its
	// level 1 has never been completed, so its timeout still pays.
	if r := timeOut(t, h, startRun(h, connection, 10), 5); r != (challenge.Reward{XP: 15}) {
		t.Errorf("Connection timeout before its first completion = %+v, want 15 XP", r)
	}
	if r := finish(t, h, startRun(h, connection, 10)); !r.FirstCompletion {
		t.Fatalf("Connection first completion = %+v", r)
	}
	if r := timeOut(t, h, startRun(h, connection, 10), 5); r != (challenge.Reward{PartialXPWithheld: true}) {
		t.Errorf("Connection timeout after its first completion = %+v, want 0 XP", r)
	}
	h.checkChallengeRebuild("Connection timeouts")

	// Only the two timeouts before each first completion paid partial XP.
	if total, _ := projection.ChallengeXPTotal(t.Context(), h.db()); total != 12+60+15+60 {
		t.Errorf("total XP = %d", total)
	}
}

// offlineTimeout is the events a device writes when it plays level 1 of
// "go" and lets 9 of its 10 Questions answered time out.
func offlineTimeout(d *device, start, end int) (run string, events []eventlog.Event) {
	started := event(d, start, challenge.StartedKind, challenge.Started{
		Challenge: level1("go"), Items: []challenge.Item{{ClaimID: "c1", QuestionID: "q1"}}, Budget: time.Minute, StartedAt: epoch,
	})
	o := challenge.Outcome{
		Challenge: level1("go"), Questions: 10, Answered: 9, Correct: 9, Combo: 9, Multiplier: 1,
		RunXP: challenge.TimeoutXP(30, 9, 10),
	}
	finished := event(d, end, challenge.FinishedKind, challenge.Finished{RunID: started.ID, Day: "2026-11-01", Outcome: o})
	return started.ID, []eventlog.Event{started, finished}
}

func TestAMergedTimeoutAfterTheOtherDevicesFirstCompletionPaysNothing(t *testing.T) {
	for _, c := range []struct {
		name          string
		timeoutEnd    int
		wantTimeoutXP challenge.Reward
		wantTotalXP   int
	}{
		{"the timeout sorts after the completion", 50, challenge.Reward{PartialXPWithheld: true}, 60},
		{"the timeout sorts before the completion", 30, challenge.Reward{XP: 27}, 27 + 60},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
			runA, fromA := offlineFirstCompletion(a, 10, 40)
			runB, fromB := offlineTimeout(b, 20, c.timeoutEnd)
			open := func(src cache.Source) *cache.Cache {
				cc, _, err := cache.Open(t.Context(), cache.Config{
					BaseDir: t.TempDir(), LibraryID: "0194b3a0-0000-7000-8000-000000000003", Source: src, Projectors: allProjectors(),
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = cc.Close() })
				return cc
			}

			// Device B alone has never completed the level: its timeout pays.
			src := &syncedSource{arrived: map[string][]eventlog.Event{}}
			merged := open(src)
			src.deliver(fromB...)
			if _, err := merged.CatchUp(t.Context()); err != nil {
				t.Fatal(err)
			}
			if r, _, _ := projection.ChallengeRunByID(t.Context(), merged.DB(), runB); *r.Reward != (challenge.Reward{XP: 27}) {
				t.Fatalf("B alone: %+v", *r.Reward)
			}

			// After the sync, the log order decides.
			src.deliver(fromA...)
			if _, err := merged.CatchUp(t.Context()); err != nil {
				t.Fatal(err)
			}
			db := merged.DB()
			if r, _, _ := projection.ChallengeRunByID(t.Context(), db, runB); *r.Reward != c.wantTimeoutXP {
				t.Errorf("timeout %s: %+v, want %+v", runB, *r.Reward, c.wantTimeoutXP)
			}
			if r, _, _ := projection.ChallengeRunByID(t.Context(), db, runA); !r.Reward.FirstCompletion || r.Reward.XP != 60 {
				t.Errorf("completion %s: %+v", runA, *r.Reward)
			}
			if xp, _ := projection.ChallengeXPTotal(t.Context(), db); xp != c.wantTotalXP {
				t.Errorf("total XP = %d, want %d", xp, c.wantTotalXP)
			}

			// Every order of arrival gives the same state as a full replay.
			all := append(append([]eventlog.Event{}, fromA...), fromB...)
			eventlog.Sort(all)
			src2 := &syncedSource{arrived: map[string][]eventlog.Event{}}
			interleaved := open(src2)
			for _, e := range all {
				src2.deliver(e)
				if _, err := interleaved.CatchUp(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			incremental := challengeState(t, db)
			if _, err := merged.Rebuild(t.Context()); err != nil {
				t.Fatal(err)
			}
			if rebuilt := challengeState(t, merged.DB()); rebuilt != incremental || rebuilt != challengeState(t, interleaved.DB()) {
				t.Errorf("states differ\nincremental:\n%s\nrebuilt:\n%s", incremental, rebuilt)
			}
		})
	}
}
