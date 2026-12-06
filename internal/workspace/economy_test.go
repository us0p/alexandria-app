package workspace_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	prog "github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// otherDevice is a device whose log a sync brought in.
const otherDevice = "0194b3a0-0000-7000-8000-00000000c0de"

// grantCoins writes a coins.earned into another device's log, as if a
// sync brought it, and reopens the workspace so it is read.
func (e *reviewEnv) grantCoins(amount int) {
	e.t.Helper()
	dir := filepath.Join(eventlog.EventsDir(e.root), otherDevice)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		e.t.Fatal(err)
	}
	path := filepath.Join(dir, "2026-11.jsonl")
	old, _ := os.ReadFile(path)
	seq := strings.Count(string(old), "\n") + 1
	data, _ := json.Marshal(prog.CoinsEarned{Amount: amount, Source: "test", Day: "2026-11-01"})
	line, _ := json.Marshal(eventlog.Event{
		ID: fmt.Sprintf("0194b3a0-0000-7000-8000-%012d", seq), Device: otherDevice, Seq: uint64(seq),
		At: time.Date(2026, 11, 1, 8, 0, seq, 0, time.UTC), Type: prog.CoinsEarnedKind.Type(), V: 1, Data: data,
	})
	if err := os.WriteFile(path, append(old, append(line, '\n')...), 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.reopen()
}

func (e *reviewEnv) reopen() {
	e.t.Helper()
	if err := e.w.Close(); err != nil {
		e.t.Fatal(err)
	}
	e.w = openWith(e.t, e.root, e.cfg)
}

func (e *reviewEnv) missions() workspace.DailyMissions {
	e.t.Helper()
	m, err := e.w.DailyMissions(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return m
}

func missionIDs(m workspace.DailyMissions) []economy.MissionID {
	var out []economy.MissionID
	for _, x := range m.Missions {
		out = append(out, x.ID)
	}
	return out
}

func TestDailyMissionsAreDrawnOnceAndTheDailyReviewMeetsTheFirst(t *testing.T) {
	e := newReviewEnv(t, 10, map[string]int{"a.md": 12})
	m := e.missions()
	ids := missionIDs(m)
	// Only "add knowledge" is eligible besides the Daily Review, and the
	// extraction of a.md (12 new Claims today) already met it.
	if !slices.Equal(ids, []economy.MissionID{economy.MissionDailyReview, economy.MissionAddKnowledge}) || !m.Missions[1].Done || m.Coins != economy.MissionCoins {
		t.Fatalf("missions = %+v", m)
	}
	// 10 due is short of the 20 two blocks need; no level is playable yet.
	for _, id := range ids {
		if id == economy.MissionTwoBlocks || id == economy.MissionAnyLevel || id == economy.MissionRechecks || id == economy.MissionCloseGap {
			t.Errorf("ineligible mission drawn: %v", ids)
		}
	}
	if again := missionIDs(e.missions()); !slices.Equal(again, ids) {
		t.Errorf("the draw changed: %v then %v", ids, again)
	}
	// A rebuild keeps the recorded draw, even if the day changed since.
	e.reopen()
	if again := missionIDs(e.missions()); !slices.Equal(again, ids) {
		t.Errorf("after a reopen: %v", again)
	}

	e.answerAll(e.start(), allCorrect)
	m = e.missions()
	// Both missions of the day are done: 10 each and the bonus.
	if !m.Missions[0].Done || m.Coins != 2*economy.MissionCoins+economy.AllMissionsBonus || !m.AllDone() || !m.Bonus {
		t.Fatalf("after the Daily Review: %+v", m)
	}

	// The next day has nothing due: the Daily Review counts as done when
	// shown.
	e.nextDay()
	e.answerAll(e.start(), allCorrect) // the 2 Claims left in the queue
	e.clock.advance(time.Hour)
	if td := e.today(); td.Due != 0 {
		t.Fatalf("due = %d", td.Due)
	}
	m = e.missions()
	if !m.Missions[0].Done || m.Coins < economy.MissionCoins {
		t.Errorf("a day with nothing left: %+v", m)
	}
}

func TestSwapAMissionOnceADay(t *testing.T) {
	e := newReviewEnv(t, 10, map[string]int{"a.md": 2})
	// Only "add knowledge" is eligible besides the Daily Review: nothing
	// to swap to.
	m := e.missions()
	if len(m.Missions) != 2 || m.Missions[1].CanSwap || m.CanSwap() {
		t.Fatalf("missions = %+v", m)
	}
	if _, err := e.w.SwapMission(t.Context(), m.Missions[1].ID); !errors.Is(err, workspace.ErrCannotSwap) {
		t.Errorf("swap with nothing left: %v", err)
	}

	// With 25 due and a Knowledge Gap, three missions are eligible
	// besides the Daily Review: one drawn can be swapped, once.
	e2 := newReviewEnv(t, 25, map[string]int{"a.md": 25})
	prev, _ := e2.w.Applied()
	writeNote(t, e2.root, "g.md", "---\ntags: [t]\n---\n# G\n\nSee [the stack](stack.md).\n")
	if err := e2.w.ApplyScan(t.Context(), scan(t, e2.root, prev)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, e2.w))
	m = e2.missions()
	if len(m.Missions) != 3 {
		t.Fatalf("missions = %+v", m)
	}
	var from economy.MissionID
	for _, x := range m.Missions {
		if x.CanSwap {
			from = x.ID
		}
	}
	if from == "" {
		t.Fatalf("nothing to swap: %+v", m)
	}
	if _, err := e2.w.SwapMission(t.Context(), economy.MissionDailyReview); !errors.Is(err, workspace.ErrCannotSwap) {
		t.Errorf("swapping the Daily Review: %v", err)
	}
	after, err := e2.w.SwapMission(t.Context(), from)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(missionIDs(after), from) || !after.Swapped || len(after.Missions) != 3 {
		t.Fatalf("after the swap: %+v", after)
	}
	for _, x := range after.Missions {
		if x.CanSwap {
			t.Errorf("a second swap is offered: %+v", after)
		}
	}
	again, err := e2.w.SwapMission(t.Context(), after.Missions[1].ID)
	if err != nil || !slices.Equal(missionIDs(again), missionIDs(after)) {
		t.Errorf("a second swap changed the missions: %v %v", missionIDs(again), err)
	}
}

func TestShopSellsAtMostTwoFreezes(t *testing.T) {
	e := newReviewEnv(t, 10, map[string]int{"a.md": 2})
	s, err := e.w.Shop(t.Context())
	if err != nil || s.CanBuy() || !errors.Is(s.Refusal, economy.ErrInsufficientCoins) || s.Price != 300 || s.Max != 2 {
		t.Fatalf("shop = %+v %v", s, err)
	}
	if _, err := e.w.BuyFreeze(t.Context()); !errors.Is(err, economy.ErrInsufficientCoins) {
		t.Fatalf("buying without Coins: %v", err)
	}
	e.grantCoins(650)
	for i := range 2 {
		s, err := e.w.BuyFreeze(t.Context())
		if err != nil || s.Held != i+1 {
			t.Fatalf("purchase %d: %+v %v", i+1, s, err)
		}
	}
	s, err = e.w.BuyFreeze(t.Context())
	if !errors.Is(err, economy.ErrFreezeLimit) || s.Coins != 50 || s.Held != 2 {
		t.Errorf("a third: %+v %v", s, err)
	}
	if td := e.today(); td.Freezes != 2 || td.Coins != 50 {
		t.Errorf("today = %+v", td)
	}
}

func TestAFreezeProtectsAMissedDay(t *testing.T) {
	e := newReviewEnv(t, 5, map[string]int{"a.md": 12})
	e.grantCoins(300)
	e.answerAll(e.start(), allCorrect)
	if _, err := e.w.BuyFreeze(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Miss a day with Claims due, and look on the day after: the Freeze
	// covers the missed day before any event of the new day is recorded.
	e.nextDay()
	e.nextDay()
	td := e.today()
	if td.Streak.Days != 1 || td.Freezes != 0 || !td.Streak.AtRisk {
		t.Fatalf("with a Freeze: %+v", td)
	}
	// Recording the day's first event settles the same.
	e.missions()
	if td := e.today(); td.Streak.Days != 1 || td.Freezes != 0 {
		t.Fatalf("after the day's first event: %+v", td)
	}
	e.answerAll(e.start(), allCorrect)
	if td := e.today(); td.Streak.Days != 2 {
		t.Errorf("after a block: %+v", td)
	}
	// Another missed day with no Freeze left breaks it.
	e.nextDay()
	e.nextDay()
	if td := e.today(); td.Streak.Days != 0 {
		t.Errorf("without a Freeze: %+v", td)
	}
}

func TestClosingAKnowledgeGapIsRewarded(t *testing.T) {
	e := newReviewEnv(t, 10, nil)
	writeNote(t, e.root, "a.md", "---\ntags: [t]\n---\n# A\n\nSee [the stack](stack.md).\n")
	if err := e.w.ApplyScan(t.Context(), scan(t, e.root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	m := e.missions()
	if !slices.Contains(missionIDs(m), economy.MissionCloseGap) && len(m.Missions) == 3 {
		// The Gap is eligible; whether it is drawn depends on the seed.
		t.Logf("close_gap not drawn: %v", missionIDs(m))
	}
	prev, _ := e.w.Applied()
	writeNote(t, e.root, "stack.md", "---\ntags: [t]\n---\n# Stack\n\nLIFO.\n")
	if err := e.w.ApplyScan(t.Context(), scan(t, e.root, prev)); err != nil {
		t.Fatal(err)
	}
	as, err := e.w.Achievements(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range as {
		if a.ID == "gaps_1" && (!a.Unlocked || a.Progress != 1) {
			t.Errorf("gaps_1 = %+v", a)
		}
		if a.ID == "gaps_10" && (a.Unlocked || a.Progress != 1 || a.Goal != 10) {
			t.Errorf("gaps_10 = %+v", a)
		}
	}
	m = e.missions()
	for _, x := range m.Missions {
		if x.ID == economy.MissionCloseGap && !x.Done {
			t.Errorf("close_gap drawn and not done: %+v", m)
		}
	}
	cs, err := e.w.Celebrations(t.Context())
	if err != nil || len(cs) != 1 || !strings.Contains(cs[0].Title, "lacuna") || cs[0].Coins != 50 {
		t.Fatalf("celebrations = %+v %v", cs, err)
	}
	if err := e.w.DismissCelebrations(t.Context(), []string{cs[0].Key, "unknown"}); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if cs, _ := e.w.Celebrations(t.Context()); len(cs) != 0 {
		t.Errorf("after dismissal: %+v", cs)
	}
}

func TestAchievementsListEveryOneWithProgress(t *testing.T) {
	e := newReviewEnv(t, 10, map[string]int{"a.md": 3})
	as, err := e.w.Achievements(t.Context())
	if err != nil || len(as) != len(economy.Achievements) {
		t.Fatalf("achievements = %d %v", len(as), err)
	}
	e.answerAll(e.start(), allCorrect)
	as, _ = e.w.Achievements(t.Context())
	for _, a := range as {
		if a.Unlocked {
			t.Errorf("unlocked too early: %+v", a)
		}
		if a.ID == "streak_7" && (a.Progress != 1 || a.Goal != 7) {
			t.Errorf("streak_7 = %+v", a)
		}
		if a.ID == "topic_max" && (a.Progress != 1 || a.Goal != prog.MaxTopicLevel) {
			t.Errorf("topic_max = %+v", a)
		}
	}
	levels, err := e.w.TopicLevels(t.Context())
	if err != nil || levels["t"].Level != 1 || levels["t"].Claims != 3 {
		t.Errorf("topic levels = %+v %v", levels, err)
	}
}

func TestTheDailyReviewMissionWaitsForExtraction(t *testing.T) {
	e := newReviewEnv(t, 10, nil)
	block := make(chan struct{})
	e.llm.mu.Lock()
	e.llm.hold = block
	e.llm.mu.Unlock()
	writeNote(t, e.root, "a.md", "---\ntags: [t]\n---\n# A\n\nO fato 1 da nota a.md é verdadeiro.\n")
	if err := e.w.ApplyScan(t.Context(), scan(t, e.root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	// Nothing is due yet, but extraction is running: not done.
	if m := e.missions(); m.Missions[0].Done {
		t.Fatalf("done while extracting: %+v", m)
	}
	close(block)
	waitFor(t, "extraction", allDone(t, e.w))
	e.answerAll(e.start(), allCorrect)
	if m := e.missions(); !m.Missions[0].Done {
		t.Errorf("after the Daily Review: %+v", m)
	}
}
