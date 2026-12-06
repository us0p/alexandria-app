package projection_test

import (
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

// runOn plays a Challenge run on day with the given number of answers and
// ends it as completed, timed out or abandoned.
func runOn(h *reviewHarness, day string, answers int, completed, abandoned bool) {
	h.at(day, 10)
	ch := challenge.Challenge{Kind: challenge.KindTimed, Topic: "go", Level: challenge.Level1}
	id := put(h, challenge.StartedKind, challenge.Started{
		Challenge: ch, Items: []challenge.Item{{ClaimID: "c1", QuestionID: "q1"}}, Budget: time.Minute, StartedAt: h.clock.t,
	})
	for i := range answers {
		put(h, challenge.AnsweredKind, challenge.Answered{RunID: id, Position: i, ClaimID: "c1", QuestionID: "q1", Response: "x", Correct: true})
	}
	o := challenge.Outcome{Challenge: ch, Completed: completed, Questions: 10, Answered: answers, Correct: answers, Combo: answers, Multiplier: 1}
	put(h, challenge.FinishedKind, challenge.Finished{RunID: id, Day: day, Outcome: o, Abandoned: abandoned})
}

func TestTheStreakCountsEveryKindOfExercise(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(h *reviewHarness)
		want int
	}{
		{"a Daily Review block", func(h *reviewHarness) { h.block("2026-11-02") }, 1},
		{"a Challenge-only day", func(h *reviewHarness) { runOn(h, "2026-11-02", 3, true, false) }, 1},
		{"a timed-out Challenge with answers", func(h *reviewHarness) { runOn(h, "2026-11-02", 2, false, false) }, 1},
		{"a Challenge with no answers", func(h *reviewHarness) { runOn(h, "2026-11-02", 0, false, false) }, 0},
		{"an abandoned Challenge", func(h *reviewHarness) { runOn(h, "2026-11-02", 2, false, true) }, 0},
		{"a block and a Challenge count the day once", func(h *reviewHarness) {
			h.block("2026-11-02")
			runOn(h, "2026-11-02", 3, true, false)
		}, 1},
		{"a Challenge then a block count the day once", func(h *reviewHarness) {
			runOn(h, "2026-11-02", 3, true, false)
			h.block("2026-11-02")
		}, 1},
		{"two Challenges count the day once", func(h *reviewHarness) {
			runOn(h, "2026-11-02", 3, true, false)
			runOn(h, "2026-11-02", 3, false, false)
		}, 1},
		{"a Challenge with no answers after a block", func(h *reviewHarness) {
			h.block("2026-11-02")
			runOn(h, "2026-11-02", 0, false, false)
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newReviewHarness(t)
			tc.do(h)
			l, err := projection.StreakFreezes(t.Context(), h.db())
			if err != nil {
				t.Fatal(err)
			}
			if l.Streak != tc.want {
				t.Errorf("Streak = %d, want %d", l.Streak, tc.want)
			}
			days, first, err := projection.CompletedDays(t.Context(), h.db())
			if err != nil {
				t.Fatal(err)
			}
			if got := len(days); got != tc.want || (tc.want > 0 && (!days["2026-11-02"] || first != "2026-11-02")) {
				t.Errorf("completed days = %v, first = %q", days, first)
			}
			h.checkEconomyRebuild(tc.name)
		})
	}
}

func TestChallengeDaysMakeAStreakAndItsAchievement(t *testing.T) {
	h := newReviewHarness(t)
	day := review.Day("2026-11-02")
	for i := range 7 {
		runOn(h, string(day), 2, i%2 == 0, false)
		day = day.Next()
	}
	l, _ := projection.StreakFreezes(t.Context(), h.db())
	if l.Streak != 7 || !slices.Contains(h.unlocked(), "streak_7") {
		t.Errorf("ledger = %+v, unlocked = %v", l, h.unlocked())
	}
	h.checkEconomyRebuild("a Challenge Streak")
}

func TestADayWithNothingDoneBreaksTheStreakUnlessAFreezeCoversIt(t *testing.T) {
	for _, withFreeze := range []bool{false, true} {
		h := newReviewHarness(t) // no Claims: nothing is ever due
		runOn(h, "2026-11-02", 2, true, false)
		if withFreeze {
			h.fund(300)
			put(h, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-02", Price: economy.FreezePrice})
		}
		// 2026-11-03: nothing due, nothing done.
		runOn(h, "2026-11-04", 2, true, false)
		l, _ := projection.StreakFreezes(t.Context(), h.db())
		switch {
		case withFreeze && (l.Streak != 2 || l.Held != 0 || !l.Frozen["2026-11-03"]):
			t.Errorf("with a Freeze: %+v", l)
		case !withFreeze && l.Streak != 1:
			t.Errorf("without a Freeze: %+v", l)
		}
		h.checkEconomyRebuild("nothing done")
	}
}

func TestOldPurchasesKeepTheirPrice(t *testing.T) {
	h := newReviewHarness(t)
	h.fund(100)
	// A purchase recorded before M12 has no price: it costs 100 and is valid.
	old := put(h, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-02"})
	if p, ok, _ := projection.FreezePurchase(t.Context(), h.db(), old); !ok || !p.Valid {
		t.Fatalf("old purchase: %+v", p)
	}
	if got := h.balance(); got != 0 {
		t.Errorf("balance = %d, want 0", got)
	}
	// A new one costs 300: 299 is refused, and refused costs nothing.
	h.fund(299)
	refused := put(h, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-02", Price: economy.FreezePrice})
	if p, _, _ := projection.FreezePurchase(t.Context(), h.db(), refused); p.Valid || p.Refused != economy.RefusedCoins {
		t.Errorf("299 Coins: %+v", p)
	}
	h.fund(1)
	// The refused purchase stays refused (it sorts before the new Coins),
	// so buy again.
	bought := put(h, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-02", Price: economy.FreezePrice})
	if p, _, _ := projection.FreezePurchase(t.Context(), h.db(), bought); !p.Valid {
		t.Errorf("300 Coins: %+v", p)
	}
	if got := h.balance(); got != 0 {
		t.Errorf("balance = %d, want 0", got)
	}
	h.checkEconomyRebuild("old and new prices")
}

func TestTwoDevicesConvergeOnAChallengeOnlyStreak(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	run := func(d *device, at int, day string) []eventlog.Event {
		ch := challenge.Challenge{Kind: challenge.KindTimed, Topic: "go", Level: challenge.Level1}
		s := event(d, at, challenge.StartedKind, challenge.Started{Challenge: ch, Items: []challenge.Item{{ClaimID: "c1", QuestionID: "q1"}}, Budget: time.Minute, StartedAt: epoch})
		ans := event(d, at+1, challenge.AnsweredKind, challenge.Answered{RunID: s.ID, Position: 0, ClaimID: "c1", QuestionID: "q1", Response: "x", Correct: true})
		f := event(d, at+2, challenge.FinishedKind, challenge.Finished{RunID: s.ID, Day: day, Outcome: challenge.Outcome{Challenge: ch, Answered: 1, Questions: 10}})
		return []eventlog.Event{s, ans, f}
	}
	fromA := run(a, 100, "2026-11-01")
	fromB := run(b, 200, "2026-11-01")
	fromA = append(fromA, run(a, 86400+100, "2026-11-02")...)
	fromB = append(fromB, run(b, 2*86400+100, "2026-11-03")...)
	merged := mergeChecks(t, fromA, fromB)
	l, _ := projection.StreakFreezes(t.Context(), merged.DB())
	if l.Streak != 3 {
		t.Errorf("ledger = %+v, want a Streak of 3 from both devices", l)
	}
}
