package economy_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/us0p/alexandria-app/internal/economy"
)

const lib = "0194b3a0-0000-7000-8000-000000000001"

var everything = economy.Eligibility{Due: 40, LevelPlayable: true, ConnectionPlayable: true, Rechecks: 2, Gaps: 3}

func TestDrawIsDeterministic(t *testing.T) {
	a := economy.DrawMissions("2026-11-28", lib, everything)
	b := economy.DrawMissions("2026-11-28", lib, everything)
	if !slices.Equal(a.Missions, b.Missions) || !slices.Equal(a.Order, b.Order) {
		t.Fatalf("same day and Library, different draws: %v / %v", a, b)
	}
	if len(a.Missions) != economy.MissionsPerDay || a.Missions[0] != economy.MissionDailyReview {
		t.Fatalf("draw = %v", a.Missions)
	}
	if slices.Contains(a.Order, economy.MissionDailyReview) || len(a.Order) != len(economy.Missions)-1 {
		t.Errorf("order = %v", a.Order)
	}
	if !slices.Equal(a.Missions[1:], a.Order[:2]) {
		t.Errorf("the drawn missions are not the head of the order: %v %v", a.Missions, a.Order)
	}
}

func TestDrawChangesWithTheDayAndTheLibrary(t *testing.T) {
	base := economy.DrawMissions("2026-11-28", lib, everything)
	differs := func(d economy.Draw) bool { return !slices.Equal(d.Order, base.Order) }
	days, libs := 0, 0
	for _, day := range []string{"2026-11-29", "2026-11-30", "2026-12-01", "2026-12-02"} {
		if differs(economy.DrawMissions(day, lib, everything)) {
			days++
		}
	}
	for _, id := range []string{"0194b3a0-0000-7000-8000-000000000002", "0194b3a0-0000-7000-8000-000000000003", "0194b3a0-0000-7000-8000-000000000004"} {
		if differs(economy.DrawMissions("2026-11-28", id, everything)) {
			libs++
		}
	}
	if days == 0 || libs == 0 {
		t.Errorf("the seed ignores the day (%d) or the Library (%d)", days, libs)
	}
}

func TestDrawOnlyEligibleMissions(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    economy.Eligibility
		want []economy.MissionID // the eligible pool besides the Daily Review
	}{
		{"a quiet day", economy.Eligibility{}, []economy.MissionID{economy.MissionAddKnowledge}},
		{"19 due is not enough for two blocks", economy.Eligibility{Due: 19}, []economy.MissionID{economy.MissionAddKnowledge}},
		{"20 due", economy.Eligibility{Due: 20}, []economy.MissionID{economy.MissionAddKnowledge, economy.MissionTwoBlocks}},
		{"a playable level", economy.Eligibility{LevelPlayable: true}, []economy.MissionID{economy.MissionAddKnowledge, economy.MissionAnyLevel, economy.MissionComboLevel}},
		{"Rechecks and Gaps", economy.Eligibility{Rechecks: 1, Gaps: 1}, []economy.MissionID{economy.MissionAddKnowledge, economy.MissionCloseGap, economy.MissionRechecks}},
		{"the Connection seam", economy.Eligibility{ConnectionPlayable: true}, []economy.MissionID{economy.MissionAddKnowledge, economy.MissionConnection}},
	} {
		d := economy.DrawMissions("2026-11-28", lib, tc.e)
		got := slices.Clone(d.Order)
		slices.Sort(got)
		want := slices.Clone(tc.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: pool = %v, want %v", tc.name, got, want)
		}
		if n := min(len(want), 2) + 1; len(d.Missions) != n {
			t.Errorf("%s: %d missions, want %d", tc.name, len(d.Missions), n)
		}
	}
}

func TestConnectionMissionIsNeverEligibleWithoutTheSeam(t *testing.T) {
	e := everything
	e.ConnectionPlayable = false
	if e.Eligible(economy.MissionConnection) {
		t.Fatal("Connection mission eligible before M8")
	}
	for day := range 40 {
		d := economy.DrawMissions("2026-12-"+string(rune('0'+day/10))+string(rune('0'+day%10)), lib, e)
		if slices.Contains(d.Order, economy.MissionConnection) {
			t.Fatalf("drawn: %v", d.Order)
		}
	}
}

func TestSwap(t *testing.T) {
	d := economy.DrawMissions("2026-11-28", lib, everything)
	from := d.Missions[1]
	to, ok := d.SwapFor(from)
	if !ok || to != d.Order[2] {
		t.Fatalf("swap %s -> %s %v, want %s", from, to, ok, d.Order[2])
	}
	if again, _ := d.SwapFor(from); again != to {
		t.Errorf("the swap is not deterministic: %s then %s", to, again)
	}
	s := d.Swapped(from, to)
	if s.Missions[1] != to || s.Missions[0] != economy.MissionDailyReview || d.Missions[1] != from {
		t.Errorf("swapped = %v (original %v)", s.Missions, d.Missions)
	}
	if _, ok := d.SwapFor(economy.MissionDailyReview); ok {
		t.Error("the Daily Review was swapped")
	}
	if _, ok := d.SwapFor(economy.MissionID("nope")); ok {
		t.Error("a mission not offered was swapped")
	}
	small := economy.DrawMissions("2026-11-28", lib, economy.Eligibility{Due: 25})
	if _, ok := small.SwapFor(small.Missions[1]); ok {
		t.Errorf("swap with nothing left: %v", small)
	}
}

func doneSet(ids ...economy.MissionID) func(economy.MissionID) bool {
	return func(id economy.MissionID) bool { return slices.Contains(ids, id) }
}

func TestSettlePaysEachMissionOnceAndTheBonus(t *testing.T) {
	day := [][]economy.MissionID{{economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAnyLevel}}
	var paid economy.DayRewards

	pay, bonus := economy.Settle(day, doneSet(economy.MissionTwoBlocks), paid)
	if !slices.Equal(pay, []economy.MissionID{economy.MissionTwoBlocks}) || bonus {
		t.Fatalf("pay = %v, bonus = %v", pay, bonus)
	}
	paid.Credited = append(paid.Credited, pay...)
	if pay, _ := economy.Settle(day, doneSet(economy.MissionTwoBlocks), paid); len(pay) != 0 {
		t.Fatalf("paid twice: %v", pay)
	}
	// A mission done but not offered earns nothing.
	if pay, _ := economy.Settle(day, doneSet(economy.MissionTwoBlocks, economy.MissionCloseGap), paid); len(pay) != 0 {
		t.Fatalf("paid a mission not offered: %v", pay)
	}
	all := doneSet(economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAnyLevel)
	pay, bonus = economy.Settle(day, all, paid)
	if len(pay) != 2 || !bonus {
		t.Fatalf("all three done: pay = %v, bonus = %v", pay, bonus)
	}
	paid = economy.DayRewards{Credited: append(paid.Credited, pay...), Bonus: true}
	if paid.Coins() != 40 {
		t.Errorf("a full day = %d Coins, want 40", paid.Coins())
	}
	if pay, bonus := economy.Settle(day, all, paid); len(pay) != 0 || bonus {
		t.Errorf("paid again: %v %v", pay, bonus)
	}
}

func TestSettleCountsAMissionDoneOnAnyDevicesDraw(t *testing.T) {
	// Two devices drew offline with different eligibility.
	a := []economy.MissionID{economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAddKnowledge}
	b := []economy.MissionID{economy.MissionDailyReview, economy.MissionCloseGap, economy.MissionAddKnowledge}
	pay, bonus := economy.Settle([][]economy.MissionID{a, b}, doneSet(economy.MissionCloseGap), economy.DayRewards{})
	if !slices.Equal(pay, []economy.MissionID{economy.MissionCloseGap}) || bonus {
		t.Fatalf("pay = %v bonus = %v", pay, bonus)
	}
	// Four missions done across the draws still pay at most three, plus
	// the bonus: never more than 40 Coins.
	done := doneSet(economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAddKnowledge, economy.MissionCloseGap)
	pay, bonus = economy.Settle([][]economy.MissionID{a, b}, done, economy.DayRewards{})
	r := economy.DayRewards{Credited: pay, Bonus: bonus}
	if len(pay) != 3 || !bonus || r.Coins() != 40 {
		t.Errorf("pay = %v bonus = %v coins = %d", pay, bonus, r.Coins())
	}
}

func TestBonusNeedsAllMissionsOfOneDraw(t *testing.T) {
	d := [][]economy.MissionID{{economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAnyLevel}}
	if _, bonus := economy.Settle(d, doneSet(economy.MissionDailyReview, economy.MissionTwoBlocks), economy.DayRewards{}); bonus {
		t.Error("bonus with two of three")
	}
	if _, bonus := economy.Settle(nil, doneSet(economy.MissionDailyReview), economy.DayRewards{}); bonus {
		t.Error("bonus with no draw")
	}
}

func TestMissionsHaveCopy(t *testing.T) {
	for _, m := range economy.Missions {
		if m.Title == "" || m.Detail == "" {
			t.Errorf("%s has no copy", m.ID)
		}
		if got, ok := economy.MissionByID(m.ID); !ok || got != m {
			t.Errorf("MissionByID(%s)", m.ID)
		}
	}
	if _, ok := economy.MissionByID("nope"); ok {
		t.Error("unknown mission found")
	}
}

func TestFreezePurchase(t *testing.T) {
	for _, tc := range []struct {
		balance, held int
		want          error
	}{
		{300, 0, nil},
		{450, 1, nil},
		{299, 0, economy.ErrInsufficientCoins},
		{100, 0, economy.ErrInsufficientCoins},
		{500, 2, economy.ErrFreezeLimit},
		{0, 2, economy.ErrFreezeLimit},
	} {
		if err := economy.CheckFreezePurchase(tc.balance, tc.held, economy.FreezePrice); !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
			t.Errorf("balance %d, held %d: %v, want %v", tc.balance, tc.held, err, tc.want)
		}
	}
	if economy.RefusalReason(economy.ErrFreezeLimit) != economy.RefusedLimit || economy.RefusalReason(economy.ErrInsufficientCoins) != economy.RefusedCoins || economy.RefusalReason(nil) != "" {
		t.Error("refusal reasons")
	}
}

func TestMissedDayConsumesAFreeze(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want economy.StreakState
		consumed bool
	}{
		{"a Freeze saves the Streak", economy.StreakState{Days: 5, Held: 2}, economy.StreakState{Days: 5, Held: 1}, true},
		{"no Freeze breaks it", economy.StreakState{Days: 5}, economy.StreakState{}, false},
		{"nothing to protect keeps the Freeze", economy.StreakState{Held: 1}, economy.StreakState{Held: 1}, false},
	} {
		got, consumed := tc.in.Miss()
		if got != tc.want || consumed != tc.consumed {
			t.Errorf("%s: %+v %v, want %+v %v", tc.name, got, consumed, tc.want, tc.consumed)
		}
	}
}

func TestAchievementTiers(t *testing.T) {
	ids := func(as []economy.Achievement) []economy.AchievementID {
		var out []economy.AchievementID
		for _, a := range as {
			out = append(out, a.ID)
		}
		return out
	}
	for _, tc := range []struct {
		group economy.Group
		value int
		want  []economy.AchievementID
	}{
		{economy.GroupStreak, 6, nil},
		{economy.GroupStreak, 7, []economy.AchievementID{"streak_7"}},
		{economy.GroupStreak, 100, []economy.AchievementID{"streak_7", "streak_30", "streak_100"}},
		{economy.GroupStreak, 365, []economy.AchievementID{"streak_7", "streak_30", "streak_100", "streak_365"}},
		{economy.GroupMatureClaims, 249, []economy.AchievementID{"mature_50"}},
		{economy.GroupMatureClaims, 1000, []economy.AchievementID{"mature_50", "mature_250", "mature_1000"}},
		{economy.GroupGapsClosed, 1, []economy.AchievementID{"gaps_1"}},
		{economy.GroupGapsClosed, 10, []economy.AchievementID{"gaps_1", "gaps_10"}},
		{economy.GroupGapsClosed, 50, []economy.AchievementID{"gaps_1", "gaps_10", "gaps_50"}},
		{economy.GroupImpecavel, 1, []economy.AchievementID{"impecavel"}},
	} {
		if got := ids(economy.Reached(tc.group, tc.value)); !slices.Equal(got, tc.want) {
			t.Errorf("%s at %d = %v, want %v", tc.group, tc.value, got, tc.want)
		}
	}
	coins := map[economy.AchievementID]int{
		"streak_7": 25, "streak_30": 50, "streak_100": 100, "streak_365": 100, "first_level": 25, "first_flawless": 50,
		"topic_levels": 50, "impecavel": 100, "first_connection": 50, "mature_50": 25, "mature_250": 50, "mature_1000": 100,
		"topic_max": 100, "gaps_1": 50, "gaps_10": 50, "gaps_50": 100, "contradiction": 50, "content_corrected": 25,
	}
	if len(coins) != len(economy.Achievements) {
		t.Errorf("%d Achievements, want %d", len(economy.Achievements), len(coins))
	}
	for _, a := range economy.Achievements {
		if coins[a.ID] != a.Coins || a.Title == "" || a.Detail == "" {
			t.Errorf("%s: %+v", a.ID, a)
		}
		if got, ok := economy.AchievementByID(a.ID); !ok || got != a {
			t.Errorf("AchievementByID(%s)", a.ID)
		}
	}
	if _, ok := economy.AchievementByID("nope"); ok {
		t.Error("unknown Achievement found")
	}
}
