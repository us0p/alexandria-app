package projection_test

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

var economyTables = []string{
	"economy_state", "economy_credits", "economy_freezes", "economy_mission_draws", "economy_mission_swaps",
	"economy_mission_done", "economy_achievements", "economy_gaps_closed", "economy_topic_levels", "economy_celebrations",
}

func economyState(t *testing.T, db *sql.DB) string {
	t.Helper()
	var sb strings.Builder
	for _, table := range economyTables {
		sb.WriteString("## " + table + "\n")
		dumpTable(t, db, table, &sb)
	}
	return sb.String()
}

func (h *reviewHarness) checkEconomyRebuild(step string) {
	h.t.Helper()
	fresh := h.openCache()
	if got, want := economyState(h.t, h.db()), economyState(h.t, fresh.DB()); got != want {
		h.t.Fatalf("after %s, incremental != full rebuild:\n--- incremental\n%s\n--- rebuild\n%s", step, got, want)
	}
}

// at moves the clock to hour h of day (UTC, the projector's default).
func (h *reviewHarness) at(day string, hour int) {
	h.t.Helper()
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		h.t.Fatal(err)
	}
	next := d.Add(time.Duration(hour) * time.Hour)
	if next.After(h.clock.t) {
		h.clock.t = next
	}
}

// block records a completed block of day with the Claims answered
// correctly, and returns its id.
func (h *reviewHarness) block(day string, claimIDs ...string) string {
	h.t.Helper()
	b := review.BlockStarted{Day: day}
	for _, id := range claimIDs {
		b.Items = append(b.Items, review.BlockItem{ClaimID: id, QuestionID: "q-" + id, Kind: review.KindDue})
	}
	if len(b.Items) == 0 {
		b.Items = []review.BlockItem{{ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindDue}}
	}
	id := put(h, review.BlockStartedKind, b)
	for i, it := range b.Items {
		// A block counts only with at least one real answer.
		put(h, review.AnsweredKind, review.Answered{BlockID: id, Position: i, ClaimID: it.ClaimID, QuestionID: it.QuestionID, Kind: it.Kind, Verdict: review.Correct})
	}
	put(h, review.BlockCompletedKind, review.BlockCompleted{BlockID: id, Day: day, XP: progress.XPPerBlock})
	return id
}

func (h *reviewHarness) draw(day string, missions ...economy.MissionID) string {
	h.t.Helper()
	missions = slices.Compact(missions)
	return put(h, economy.MissionsDrawnKind, economy.MissionsDrawn{Day: day, Missions: missions, Order: missions[1:]})
}

func (h *reviewHarness) missions(day string) projection.DayMissions {
	h.t.Helper()
	m, err := projection.DailyMissionsOn(h.t.Context(), h.db(), review.Day(day))
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

func (h *reviewHarness) balance() int {
	h.t.Helper()
	n, err := projection.CoinBalance(h.t.Context(), h.db())
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *reviewHarness) unlocked() []economy.AchievementID {
	h.t.Helper()
	m, err := projection.UnlockedAchievements(h.t.Context(), h.db())
	if err != nil {
		h.t.Fatal(err)
	}
	var out []economy.AchievementID
	for id := range m {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func (h *reviewHarness) fund(n int) {
	h.t.Helper()
	put(h, progress.CoinsEarnedKind, progress.CoinsEarned{Amount: n, Source: "test", Day: "2026-11-02"})
}

func ach(ids ...economy.AchievementID) []economy.AchievementID {
	slices.Sort(ids)
	return ids
}

const day1 = "2026-11-02"

func TestDailyMissionsPayEachDoneMissionAndTheBonus(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	h.draw(day1, economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAnyLevel)
	h.checkEconomyRebuild("a draw")

	h.block(day1)
	if m := h.missions(day1); len(m.Done) != 0 || m.Rewards.Coins() != 0 {
		t.Fatalf("after one block: %+v", m)
	}
	h.block(day1)
	if m := h.missions(day1); !m.Done[economy.MissionTwoBlocks] || m.Rewards.Coins() != economy.MissionCoins {
		t.Fatalf("after two blocks: %+v", m)
	}
	h.checkEconomyRebuild("two blocks")
	put(h, economy.ReviewClearedKind, economy.ReviewCleared{Day: day1})
	put(h, economy.ReviewClearedKind, economy.ReviewCleared{Day: day1}) // another device saw it too
	if m := h.missions(day1); !m.Done[economy.MissionDailyReview] || m.Rewards.Coins() != 2*economy.MissionCoins || m.Rewards.Bonus {
		t.Fatalf("after the Daily Review: %+v", m)
	}
	// A run in time with a mistake (Combo 6) completes no level: only the
	// "combo of half" mission counts it.
	finish(t, h, startRun(h, level1("go"), 10), 3)
	if m := h.missions(day1); m.Done[economy.MissionAnyLevel] || !m.Done[economy.MissionComboLevel] || m.Rewards.Bonus {
		t.Fatalf("after a run with a mistake: %+v", m)
	}
	finish(t, h, startRun(h, level1("go"), 10)) // flawless
	m := h.missions(day1)
	if !m.Done[economy.MissionAnyLevel] || !m.Done[economy.MissionComboLevel] || !m.Rewards.Bonus || m.Rewards.Coins() != 40 {
		t.Fatalf("after a level: %+v", m)
	}
	h.checkEconomyRebuild("all three missions")
	// 40 from the missions, 50 from the level's first completion, 25
	// from the first level Achievement and 50 from the flawless one.
	if got := h.balance(); got != 40+challenge.FirstCompletionCoins+25+50 {
		t.Errorf("balance = %d", got)
	}
	// A mission met on another day pays nothing on this one.
	h.at("2026-11-03", 9)
	h.block("2026-11-03")
	h.block("2026-11-03")
	if m := h.missions("2026-11-03"); m.Rewards.Coins() != 0 || !m.Done[economy.MissionTwoBlocks] {
		t.Errorf("a day without a draw: %+v", m)
	}
	// Its draw comes later in the day: the mission already met pays.
	h.draw("2026-11-03", economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAddKnowledge)
	if m := h.missions("2026-11-03"); m.Rewards.Coins() != economy.MissionCoins {
		t.Errorf("a draw after the mission: %+v", m)
	}
	h.checkEconomyRebuild("a second day")
}

func TestEachMissionIsDetected(t *testing.T) {
	type step func(h *reviewHarness)
	for _, tc := range []struct {
		name    string
		mission economy.MissionID
		not     step // must not meet it
		meet    step
	}{
		{
			"two blocks", economy.MissionTwoBlocks,
			func(h *reviewHarness) { h.block(day1); h.at("2026-11-03", 9); h.block("2026-11-03") },
			func(h *reviewHarness) { h.block(day1) },
		},
		{
			"the Daily Review", economy.MissionDailyReview,
			func(h *reviewHarness) { put(h, economy.ReviewClearedKind, economy.ReviewCleared{Day: "2026-11-01"}) },
			func(h *reviewHarness) { put(h, economy.ReviewClearedKind, economy.ReviewCleared{Day: day1}) },
		},
		{
			"any level", economy.MissionAnyLevel,
			func(h *reviewHarness) { timeout(t, h); finish(t, h, startRun(h, level1("go"), 10), 0) }, // in time, with a mistake
			func(h *reviewHarness) { finish(t, h, startRun(h, level1("go"), 10)) },
		},
		{
			"combo of half", economy.MissionComboLevel,
			func(h *reviewHarness) { finish(t, h, startRun(h, level1("go"), 10), 5) }, // Combo 4 of 10
			func(h *reviewHarness) { finish(t, h, startRun(h, level1("go"), 10), 4) }, // Combo 5 of 10
		},
		{
			"Connection level", economy.MissionConnection,
			func(h *reviewHarness) { finish(t, h, startRun(h, level1("go"), 10)) },
			func(h *reviewHarness) {
				finish(t, h, startRun(h, challenge.Challenge{Kind: challenge.KindConnection, Topic: "go", Level: challenge.Level1}, 10))
			},
		},
		{
			"every Recheck", economy.MissionRechecks,
			func(h *reviewHarness) {
				put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "b1", Source: "challenge"})
				put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "b2", Source: "challenge"})
				h.block(day1, "b1") // one of two
			},
			func(h *reviewHarness) { h.block(day1, "b2") },
		},
		{
			"a Knowledge Gap", economy.MissionCloseGap,
			func(h *reviewHarness) {
				put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("c.md", "h")}})
			},
			func(h *reviewHarness) {
				put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("d.md", "h")}, ClosedGaps: []string{"d.md"}})
			},
		},
		{
			"new knowledge", economy.MissionAddKnowledge,
			func(h *reviewHarness) {
				extract(h, "c.md", "h1", "one", "two") // two Claims
				// A changed version whose Claims are the same text is not new knowledge.
				extract(h, "a.md", "h2", "text a1", "x")
				extract(h, "a.md", "h3", "text a1", "x", "y")
			},
			func(h *reviewHarness) { extract(h, "c.md", "h2", "one", "three", "four", "five") },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newReviewHarness(t)
			setup(h)
			other := economy.MissionAddKnowledge
			if tc.mission == other {
				other = economy.MissionTwoBlocks
			}
			h.draw(day1, economy.MissionDailyReview, tc.mission, other)
			tc.not(h)
			if m := h.missions(day1); m.Done[tc.mission] || m.Rewards.Coins() != 0 {
				t.Fatalf("met too early: %+v", m)
			}
			tc.meet(h)
			if m := h.missions(day1); !m.Done[tc.mission] || m.Rewards.Coins() != economy.MissionCoins {
				t.Fatalf("not met: %+v", m)
			}
			h.checkEconomyRebuild(tc.name)
		})
	}
}

// timeout records a level 1 run of "go" that ran out of time.
func timeout(t *testing.T, h *reviewHarness) {
	t.Helper()
	id := startRun(h, level1("go"), 10)
	o := challenge.Outcome{Challenge: level1("go"), Questions: 10, Answered: 3, Correct: 3, Multiplier: 1, RunXP: 9}
	put(h, challenge.FinishedKind, challenge.Finished{RunID: id, Day: day1, Outcome: o})
}

// extract records the extraction of a Note version with one Claim per text.
func extract(h *reviewHarness, path, hash string, texts ...string) {
	h.t.Helper()
	var ids []string
	for _, text := range texts {
		id := path + "@" + hash + ":" + text
		put(h, claims.ExtractedKind, claims.Claim{ID: id, NotePath: path, NoteHash: hash, Text: text, Quote: text, PromptVersion: 2})
		ids = append(ids, id)
	}
	put(h, claims.NoteExtractedKind, claims.NoteExtracted{NotePath: path, NoteHash: hash, Claims: len(ids), ClaimIDs: ids, PromptVersion: 2})
}

func TestOneSwapADay(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	drawID := put(h, economy.MissionsDrawnKind, economy.MissionsDrawn{
		Day:      day1,
		Missions: []economy.MissionID{economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAnyLevel},
		Order:    []economy.MissionID{economy.MissionTwoBlocks, economy.MissionAnyLevel, economy.MissionAddKnowledge, economy.MissionCloseGap},
	})
	h.block(day1)
	h.block(day1) // two_blocks is done
	swap := func(from, to economy.MissionID) bool {
		id := put(h, economy.MissionSwappedKind, economy.MissionSwapped{Day: day1, DrawID: drawID, From: from, To: to})
		valid, known, err := projection.SwapValid(t.Context(), h.db(), id)
		if err != nil || !known {
			t.Fatal(known, err)
		}
		return valid
	}
	for _, bad := range [][2]economy.MissionID{
		{economy.MissionTwoBlocks, economy.MissionAddKnowledge},   // already done
		{economy.MissionDailyReview, economy.MissionAddKnowledge}, // the Daily Review stays
		{economy.MissionAnyLevel, economy.MissionTwoBlocks},       // already offered
		{economy.MissionCloseGap, economy.MissionAddKnowledge},    // not offered
		{economy.MissionAnyLevel, economy.MissionID("nonsense")},  // unknown
		{economy.MissionAnyLevel, economy.MissionDailyReview},     // the Daily Review is not a replacement
	} {
		if swap(bad[0], bad[1]) {
			t.Errorf("swap %s -> %s accepted", bad[0], bad[1])
		}
	}
	if m := h.missions(day1); m.Swapped {
		t.Fatal("an invalid swap used the day's swap")
	}
	if !swap(economy.MissionAnyLevel, economy.MissionAddKnowledge) {
		t.Fatal("a valid swap was refused")
	}
	if swap(economy.MissionAddKnowledge, economy.MissionCloseGap) {
		t.Error("a second swap was accepted")
	}
	m := h.missions(day1)
	want := []economy.MissionID{economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAddKnowledge}
	if !m.Swapped || !slices.Equal(m.Draws[0].Missions, want) {
		t.Fatalf("after the swap: %+v", m)
	}
	// The mission swapped out pays nothing; the one swapped in does.
	finish(t, h, startRun(h, level1("go"), 10))
	extract(h, "c.md", "h1", "one", "two", "three")
	if m := h.missions(day1); m.Rewards.Coins() != 2*economy.MissionCoins {
		t.Errorf("rewards = %+v", m.Rewards)
	}
	h.checkEconomyRebuild("swaps")
}

func TestAchievementsUnlockOnceAndCreditTheirCoins(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	if got := h.unlocked(); len(got) != 0 {
		t.Fatalf("unlocked at the start: %v", got)
	}
	finish(t, h, startRun(h, level1("go"), 10), 2)
	if got := h.unlocked(); len(got) != 0 {
		t.Fatalf("after a run with a mistake: %v", got)
	}
	finish(t, h, startRun(h, level1("go"), 10))
	if got := h.unlocked(); !slices.Equal(got, ach("first_level", "first_flawless")) {
		t.Fatalf("after a flawless level: %v", got)
	}
	for _, l := range []challenge.Level{challenge.Level2, challenge.Level3} {
		n := challenge.Levels[l-1].Questions
		finish(t, h, startRun(h, challenge.Challenge{Kind: challenge.KindTimed, Topic: "go", Level: l}, n))
	}
	if got := h.unlocked(); !slices.Equal(got, ach("first_level", "first_flawless", "topic_levels")) {
		t.Fatalf("after the three levels: %v", got)
	}
	put(h, challenge.ImpecavelMetKind, challenge.ImpecavelMet{RunID: "r", Challenge: level1("go")})
	finish(t, h, startRun(h, challenge.Challenge{Kind: challenge.KindConnection, Topic: "go", Level: challenge.Level1}, 10))
	fix := proposal(noteedit.KindCorrection, "b.md", "wrong\n", "right\n")
	put(h, noteedit.AppliedKind, noteedit.ApplyEdits([]byte("wrong\n"), []noteedit.Edit{fix}).Applied[0])
	put(h, noteedit.AppliedKind, noteedit.Applied{EditID: "e2", Path: "b.md", Kind: noteedit.KindCorrection, Source: noteedit.SourceContradiction})
	put(h, noteedit.AppliedKind, noteedit.Applied{EditID: "e3", Path: "b.md", Kind: noteedit.KindAddID})
	want := ach("first_level", "first_flawless", "topic_levels", "impecavel", "first_connection", "content_corrected", "contradiction")
	if got := h.unlocked(); !slices.Equal(got, want) {
		t.Fatalf("unlocked = %v, want %v", got, want)
	}
	h.checkEconomyRebuild("challenge and Note Edit Achievements")

	var sum int
	for _, id := range want {
		a, _ := economy.AchievementByID(id)
		sum += a.Coins
	}
	var credited int
	if err := h.db().QueryRowContext(t.Context(), `SELECT SUM(amount) FROM economy_credits WHERE source = 'achievement'`).Scan(&credited); err != nil {
		t.Fatal(err)
	}
	if credited != sum {
		t.Errorf("credited %d, want %d", credited, sum)
	}
	cs, _ := projection.PendingCelebrations(t.Context(), h.db())
	if len(cs) != len(want) {
		t.Errorf("celebrations = %+v", cs)
	}
}

func TestGapAchievementTiers(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	closeGaps := func(n, from int) {
		var paths []string
		var notes []library.NoteFacts
		for i := range n {
			p := fmt.Sprintf("gap%02d.md", from+i)
			paths, notes = append(paths, p), append(notes, facts(p, "h"))
		}
		put(h, library.ScanAppliedKind, library.ScanApplied{Notes: notes, ClosedGaps: paths})
	}
	closeGaps(1, 0)
	if got := h.unlocked(); !slices.Equal(got, ach("gaps_1")) {
		t.Fatalf("one Gap: %v", got)
	}
	closeGaps(8, 1)
	if got := h.unlocked(); !slices.Equal(got, ach("gaps_1")) {
		t.Fatalf("nine Gaps: %v", got)
	}
	closeGaps(1, 9)
	if got := h.unlocked(); !slices.Equal(got, ach("gaps_1", "gaps_10")) {
		t.Fatalf("ten Gaps: %v", got)
	}
	closeGaps(40, 10)
	if got := h.unlocked(); !slices.Equal(got, ach("gaps_1", "gaps_10", "gaps_50")) {
		t.Fatalf("fifty Gaps: %v", got)
	}
	h.checkEconomyRebuild("Gaps")
}

func TestStreakAchievementsAndFreezes(t *testing.T) {
	h := newReviewHarness(t)
	setup(h) // a1 never enters review, so every day has something due
	days := func(from string, n int) []string {
		d := review.Day(from)
		var out []string
		for range n {
			out = append(out, string(d))
			d = d.Next()
		}
		return out
	}
	week := days(day1, 7)
	for i, d := range week {
		h.at(d, 9)
		h.block(d)
		if got := h.unlocked(); (i < 6) != !slices.Contains(got, "streak_7") {
			t.Fatalf("day %d: %v", i+1, got)
		}
	}
	h.checkEconomyRebuild("a week")
	l, _ := projection.StreakFreezes(t.Context(), h.db())
	if l.Streak != 7 || l.Best != 7 || l.Held != 0 {
		t.Fatalf("ledger = %+v", l)
	}

	// Buy two Freezes: the balance has 25 from the Achievement.
	buy := func() projection.Purchase {
		id := put(h, economy.FreezeBoughtKind, economy.FreezeBought{Day: string(h.today()), Price: economy.FreezePrice})
		p, ok, err := projection.FreezePurchase(t.Context(), h.db(), id)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		return p
	}
	if p := buy(); p.Valid || p.Refused != economy.RefusedCoins {
		t.Fatalf("without the Coins: %+v", p)
	}
	h.fund(600)
	if p := buy(); !p.Valid {
		t.Fatalf("first: %+v", p)
	}
	if p := buy(); !p.Valid {
		t.Fatalf("second: %+v", p)
	}
	if p := buy(); p.Valid || p.Refused != economy.RefusedLimit {
		t.Fatalf("a third: %+v", p)
	}
	if got := h.balance(); got != 25+600-2*economy.FreezePrice {
		t.Errorf("balance = %d", got)
	}
	h.checkEconomyRebuild("purchases")

	// Miss two days: each consumes a Freeze and the Streak survives.
	next := days(week[6], 5)[1:] // the 4 days after the week
	h.at(next[2], 9)
	h.block(next[2])
	l, _ = projection.StreakFreezes(t.Context(), h.db())
	if l.Streak != 8 || l.Held != 0 || !l.Frozen[review.Day(next[0])] || !l.Frozen[review.Day(next[1])] {
		t.Fatalf("after two missed days: %+v", l)
	}
	// With the limit freed, a purchase is valid again.
	h.fund(300)
	if p := buy(); !p.Valid {
		t.Fatalf("after consumption: %+v", p)
	}
	// A missed day with nothing due consumes one like any other (M12).
	h.checkEconomyRebuild("consumed Freezes")

	// Two missed days with one Freeze: the second breaks the Streak, and
	// the Freeze is gone.
	later := days(next[2], 4)
	h.at(later[3], 9)
	h.block(later[3])
	l, _ = projection.StreakFreezes(t.Context(), h.db())
	if l.Streak != 1 || l.Best != 8 || l.Held != 0 || !l.Frozen[review.Day(later[1])] || l.Frozen[review.Day(later[2])] {
		t.Fatalf("after a break: %+v", l)
	}
	// A missed day ends the Streak of 1: no Freeze is held.
	h.at(days(later[3], 3)[2], 9)
	h.fund(300)
	if l, _ = projection.StreakFreezes(t.Context(), h.db()); l.Streak != 0 {
		t.Fatalf("after a missed day without a Freeze: %+v", l)
	}
	// With no Streak to protect, missed days keep the Freeze.
	if p := buy(); !p.Valid {
		t.Fatalf("buy: %+v", p)
	}
	h.at(days(later[3], 8)[7], 9)
	h.fund(1)
	if l, _ = projection.StreakFreezes(t.Context(), h.db()); l.Held != 1 || l.Streak != 0 {
		t.Errorf("a Freeze was consumed without a Streak: %+v", l)
	}
	h.checkEconomyRebuild("a broken Streak")
}

func (h *reviewHarness) today() review.Day { return review.DayOf(h.clock.t, time.UTC) }

func TestMatureClaimsAndTopicLevels(t *testing.T) {
	h := newReviewHarness(t)
	// One Note of Topic "go" with 50 Claims.
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{{Path: "go.md", Hash: "h", Title: "Go", Topics: []string{"go", "lang"}}}})
	var ids []string
	for i := range 50 {
		id := fmt.Sprintf("c%02d", i)
		ids = append(ids, id)
		put(h, claims.ExtractedKind, claims.Claim{ID: id, NotePath: "go.md", NoteHash: "h", Text: id, Quote: id})
	}
	levels := func() map[string]projection.TopicLevel {
		tl, err := projection.TopicLevels(t.Context(), h.db())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]projection.TopicLevel{}
		for _, l := range tl {
			out[l.Topic] = l
		}
		return out
	}
	if l := levels()["go"]; l.Level != 1 || l.Claims != 50 {
		t.Fatalf("level = %+v", l)
	}
	// Three correct answers 0, 3 and 10 days apart make a Claim Mature.
	// Mature the first 20, then the rest.
	for _, spec := range []struct{ day string }{{"2026-11-02"}, {"2026-11-05"}, {"2026-11-12"}} {
		h.at(spec.day, 9)
		h.block(spec.day, ids[:20]...)
	}
	if l := levels()["go"]; l.Mature != 20 || l.Level != 2 {
		t.Fatalf("20 of 50 Mature: %+v", l)
	}
	if got := h.unlocked(); slices.Contains(got, "mature_50") {
		t.Fatalf("unlocked = %v", got)
	}
	h.at("2026-11-12", 10)
	h.block("2026-11-12", ids[20:30]...) // not Mature yet, only answered
	for _, d := range []string{"2026-11-15", "2026-11-22"} {
		h.at(d, 9)
		h.block(d, ids[20:]...)
	}
	h.at("2026-11-22", 10)
	h.block("2026-11-22", ids[30:]...)
	h.at("2026-12-10", 9)
	h.block("2026-12-10", ids[30:]...)
	l := levels()["go"]
	if l.Mature != 50 || l.Level != progress.MaxTopicLevel {
		t.Fatalf("all Mature: %+v", l)
	}
	got := h.unlocked()
	for _, want := range []economy.AchievementID{"mature_50", "topic_max"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s not unlocked: %v", want, got)
		}
	}
	cs, _ := projection.PendingCelebrations(t.Context(), h.db())
	var topicUps []string
	for _, c := range cs {
		if c.Kind == projection.CelebrationTopicLevel {
			topicUps = append(topicUps, fmt.Sprintf("%s:%d", c.Ref, c.Level))
		}
	}
	slices.Sort(topicUps)
	if want := []string{"go:2", "go:3", "go:4", "go:5", "lang:2", "lang:3", "lang:4", "lang:5"}; !slices.Equal(topicUps, want) {
		t.Errorf("topic level-ups = %v, want %v", topicUps, want)
	}
	h.checkEconomyRebuild("Mature Claims")

	// A new Note in the Topic lowers its level; no celebration for that.
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{{Path: "go2.md", Hash: "h", Title: "Go 2", Topics: []string{"go"}}}})
	extract(h, "go2.md", "h", "n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8", "n9", "n10", "n11", "n12", "n13")
	if l := levels()["go"]; l.Claims != 63 || l.Level != 3 {
		t.Errorf("after a new Note: %+v", l)
	}

	// Dismissing celebrations is an event.
	var keys []string
	for _, c := range cs {
		keys = append(keys, c.Key)
	}
	put(h, economy.CelebrationsDismissedKind, economy.CelebrationsDismissed{Keys: keys})
	if cs, _ := projection.PendingCelebrations(t.Context(), h.db()); len(cs) != 0 {
		t.Errorf("after dismissal: %+v", cs)
	}
	h.checkEconomyRebuild("dismissed")
}

// --- Two devices ---

func openMerged(t *testing.T, src cache.Source) *cache.Cache {
	t.Helper()
	cc, _, err := cache.Open(t.Context(), cache.Config{
		BaseDir: t.TempDir(), LibraryID: "0194b3a0-0000-7000-8000-000000000003", Source: src, Projectors: allProjectors(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cc.Close() })
	return cc
}

// mergeChecks delivers each device's events offline, then syncs them, and
// checks that every order of arrival gives the state of a full replay. It
// returns the merged cache.
func mergeChecks(t *testing.T, devices ...[]eventlog.Event) *cache.Cache {
	t.Helper()
	src := &syncedSource{arrived: map[string][]eventlog.Event{}}
	merged := openMerged(t, src)
	for _, events := range devices {
		src.deliver(events...)
		if _, err := merged.CatchUp(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var all []eventlog.Event
	for _, events := range devices {
		all = append(all, events...)
	}
	eventlog.Sort(all)
	src2 := &syncedSource{arrived: map[string][]eventlog.Event{}}
	interleaved := openMerged(t, src2)
	for _, e := range all {
		src2.deliver(e)
		if _, err := interleaved.CatchUp(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	incremental := economyState(t, merged.DB())
	if _, err := merged.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rebuilt := economyState(t, merged.DB()); rebuilt != incremental || rebuilt != economyState(t, interleaved.DB()) {
		t.Fatalf("states differ\nincremental:\n%s\nrebuilt:\n%s\ninterleaved:\n%s", incremental, rebuilt, economyState(t, interleaved.DB()))
	}
	return merged
}

func TestTwoDevicesBuyingTheLastFreezeOfflineMakeOneValidPurchase(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	// Both devices hold 600 Coins and one Freeze, synced.
	shared := []eventlog.Event{
		event(a, 1, progress.CoinsEarnedKind, progress.CoinsEarned{Amount: 600, Source: "test", Day: "2026-11-01"}),
		event(a, 2, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-01", Price: economy.FreezePrice}),
	}
	// Offline, each buys the second, last allowed.
	fromA := event(a, 10, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-01", Price: economy.FreezePrice})
	fromB := event(b, 20, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-01", Price: economy.FreezePrice})

	// Alone, each device sees its purchase as valid.
	for _, own := range []eventlog.Event{fromA, fromB} {
		src := &syncedSource{arrived: map[string][]eventlog.Event{}}
		c := openMerged(t, src)
		src.deliver(append(slices.Clone(shared), own)...)
		if _, err := c.CatchUp(t.Context()); err != nil {
			t.Fatal(err)
		}
		if p, _, _ := projection.FreezePurchase(t.Context(), c.DB(), own.ID); !p.Valid {
			t.Fatalf("%s alone: %+v", own.Device, p)
		}
	}

	merged := mergeChecks(t, append(slices.Clone(shared), fromA), []eventlog.Event{fromB})
	db := merged.DB()
	pa, _, _ := projection.FreezePurchase(t.Context(), db, fromA.ID)
	pb, _, _ := projection.FreezePurchase(t.Context(), db, fromB.ID)
	if !pa.Valid || pb.Valid || pb.Refused != economy.RefusedLimit {
		t.Errorf("A (first in the log) %+v, B %+v", pa, pb)
	}
	l, _ := projection.StreakFreezes(t.Context(), db)
	if coins, _ := projection.CoinBalance(t.Context(), db); coins != 600-2*economy.FreezePrice || l.Held != 2 {
		t.Errorf("coins = %d, held = %d", coins, l.Held)
	}
}

func TestTwoDevicesSpendingTheSameCoinsOfflineMakeOneValidPurchase(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	shared := []eventlog.Event{event(a, 1, progress.CoinsEarnedKind, progress.CoinsEarned{Amount: 450, Source: "test", Day: "2026-11-01"})}
	fromB := event(b, 10, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-01", Price: economy.FreezePrice})
	fromA := event(a, 20, economy.FreezeBoughtKind, economy.FreezeBought{Day: "2026-11-01", Price: economy.FreezePrice})
	merged := mergeChecks(t, append(slices.Clone(shared), fromA), []eventlog.Event{fromB})
	pa, _, _ := projection.FreezePurchase(t.Context(), merged.DB(), fromA.ID)
	pb, _, _ := projection.FreezePurchase(t.Context(), merged.DB(), fromB.ID)
	if !pb.Valid || pa.Valid || pa.Refused != economy.RefusedCoins {
		t.Errorf("B (first in the log) %+v, A %+v", pb, pa)
	}
	if coins, _ := projection.CoinBalance(t.Context(), merged.DB()); coins != 150 {
		t.Errorf("coins = %d, want 150: never below zero", coins)
	}
}

func TestTwoDevicesMeetingMissionsOfflineArePaidOnceAndAtMost40(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	day := "2026-11-01"
	block := func(d *device, at int) []eventlog.Event {
		s := event(d, at, review.BlockStartedKind, review.BlockStarted{Day: day, Items: []review.BlockItem{{ClaimID: "c", QuestionID: "q", Kind: review.KindDue}}})
		return []eventlog.Event{s, answered(d, at, s.ID), event(d, at+1, review.BlockCompletedKind, review.BlockCompleted{BlockID: s.ID, Day: day, XP: 20})}
	}
	// Different eligibility: A drew two blocks, B drew a Gap.
	var fromA, fromB []eventlog.Event
	fromA = append(fromA, event(a, 10, economy.MissionsDrawnKind, economy.MissionsDrawn{
		Day:      day,
		Missions: []economy.MissionID{economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAddKnowledge},
	}))
	fromB = append(fromB, event(b, 11, economy.MissionsDrawnKind, economy.MissionsDrawn{
		Day:      day,
		Missions: []economy.MissionID{economy.MissionDailyReview, economy.MissionCloseGap, economy.MissionAddKnowledge},
	}))
	// Both clear the Daily Review: the mission pays once.
	fromA = append(fromA, event(a, 20, economy.ReviewClearedKind, economy.ReviewCleared{Day: day}))
	fromB = append(fromB, event(b, 21, economy.ReviewClearedKind, economy.ReviewCleared{Day: day}))
	// A does two blocks; B closes a Gap, offered only on B.
	fromA = append(fromA, block(a, 30)...)
	fromA = append(fromA, block(a, 40)...)
	fromB = append(fromB, event(b, 50, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("g.md", "h")}, ClosedGaps: []string{"g.md"}}))
	// Both met an Achievement offline: first_level is paid once.
	_, runA := offlineFirstCompletion(a, 60, 70)
	_, runB := offlineFirstCompletion(b, 61, 71)
	fromA, fromB = append(fromA, runA...), append(fromB, runB...)

	merged := mergeChecks(t, fromA, fromB)
	m, err := projection.DailyMissionsOn(t.Context(), merged.DB(), review.Day(day))
	if err != nil {
		t.Fatal(err)
	}
	// Three missions done (Daily Review, two blocks, the Gap) and A's
	// draw is complete but for "add knowledge": 30, and no bonus.
	if len(m.Draws) != 2 || m.Rewards.Coins() != 30 || m.Rewards.Bonus {
		t.Errorf("missions = %+v", m)
	}
	unlocked, _ := projection.UnlockedAchievements(t.Context(), merged.DB())
	var n int
	if err := merged.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM economy_credits WHERE key = 'achievement:first_level'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if _, ok := unlocked["first_level"]; !ok || n != 1 {
		t.Errorf("first_level unlocked %v, credited %d times", ok, n)
	}
	if coins, _ := projection.CoinBalance(t.Context(), merged.DB()); coins != 30+25+50+challenge.FirstCompletionCoins+50 {
		// 30 missions, 25 first_level, 50 first_flawless, 50 level Coins
		// once, 50 gaps_1.
		t.Errorf("coins = %d", coins)
	}
}

func TestTwoDevicesSwappingOfflineKeepTheFirstSwap(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	day := "2026-11-01"
	d := event(a, 1, economy.MissionsDrawnKind, economy.MissionsDrawn{
		Day:      day,
		Missions: []economy.MissionID{economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAnyLevel},
		Order:    []economy.MissionID{economy.MissionTwoBlocks, economy.MissionAnyLevel, economy.MissionAddKnowledge, economy.MissionCloseGap},
	})
	sa := event(a, 10, economy.MissionSwappedKind, economy.MissionSwapped{Day: day, DrawID: d.ID, From: economy.MissionTwoBlocks, To: economy.MissionAddKnowledge})
	sb := event(b, 5, economy.MissionSwappedKind, economy.MissionSwapped{Day: day, DrawID: d.ID, From: economy.MissionAnyLevel, To: economy.MissionAddKnowledge})
	merged := mergeChecks(t, []eventlog.Event{d, sa}, []eventlog.Event{sb})
	va, _, _ := projection.SwapValid(t.Context(), merged.DB(), sa.ID)
	vb, _, _ := projection.SwapValid(t.Context(), merged.DB(), sb.ID)
	m, _ := projection.DailyMissionsOn(t.Context(), merged.DB(), review.Day(day))
	want := []economy.MissionID{economy.MissionDailyReview, economy.MissionTwoBlocks, economy.MissionAddKnowledge}
	if va || !vb || !slices.Equal(m.Draws[0].Missions, want) {
		t.Errorf("A %v B %v missions %v", va, vb, m.Draws[0].Missions)
	}
}

func TestTwoDevicesStreakAchievementIsPaidOnce(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	var shared []eventlog.Event
	day := review.Day("2026-11-01")
	for i := range 6 {
		s := event(a, i*86400+3600, review.BlockStartedKind, review.BlockStarted{Day: string(day), Items: []review.BlockItem{{ClaimID: "c", QuestionID: "q", Kind: review.KindDue}}})
		shared = append(shared, s, answered(a, i*86400+3600, s.ID), event(a, i*86400+3601, review.BlockCompletedKind, review.BlockCompleted{BlockID: s.ID, Day: string(day), XP: 20}))
		day = day.Next()
	}
	// On day 7 both devices complete a block offline.
	own := func(d *device, at int) []eventlog.Event {
		s := event(d, 6*86400+at, review.BlockStartedKind, review.BlockStarted{Day: string(day), Items: []review.BlockItem{{ClaimID: "c", QuestionID: "q", Kind: review.KindDue}}})
		return []eventlog.Event{s, answered(d, 6*86400+at, s.ID), event(d, 6*86400+at+1, review.BlockCompletedKind, review.BlockCompleted{BlockID: s.ID, Day: string(day), XP: 20})}
	}
	merged := mergeChecks(t, append(slices.Clone(shared), own(a, 100)...), own(b, 50))
	l, _ := projection.StreakFreezes(t.Context(), merged.DB())
	var n int
	if err := merged.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM economy_credits WHERE key = 'achievement:streak_7'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if l.Streak != 7 || n != 1 {
		t.Errorf("streak %d, streak_7 credited %d times", l.Streak, n)
	}
	if coins, _ := projection.CoinBalance(t.Context(), merged.DB()); coins != 25 {
		t.Errorf("coins = %d", coins)
	}
}

func TestAMissedDayWithNothingDueConsumesAFreeze(t *testing.T) {
	h := newReviewHarness(t) // no Claims: nothing is ever due
	h.block(day1)
	h.fund(300)
	put(h, economy.FreezeBoughtKind, economy.FreezeBought{Day: day1, Price: economy.FreezePrice})
	// 2026-11-03 had nothing due and nothing done: the Freeze covers it.
	h.at("2026-11-04", 9)
	h.block("2026-11-04")
	l, _ := projection.StreakFreezes(t.Context(), h.db())
	if l.Streak != 2 || l.Held != 0 || !l.Frozen["2026-11-03"] {
		t.Errorf("ledger = %+v, want the Freeze consumed by the day with nothing due", l)
	}
	// Two more days with nothing done and no Freeze: the Streak breaks.
	h.at("2026-11-07", 9)
	h.block("2026-11-07")
	if l, _ = projection.StreakFreezes(t.Context(), h.db()); l.Streak != 1 {
		t.Errorf("ledger = %+v, want the Streak broken", l)
	}
	h.checkEconomyRebuild("days with nothing due")
}

// answered is the answer to the only item of block, so the block counts.
func answered(d *device, at int, block string) eventlog.Event {
	return event(d, at, review.AnsweredKind, review.Answered{BlockID: block, Position: 0, ClaimID: "c", QuestionID: "q", Kind: review.KindDue, Verdict: review.Correct})
}
