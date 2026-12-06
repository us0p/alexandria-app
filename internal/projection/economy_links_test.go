package projection_test

import (
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

// How the economy (M9) meets Link items and the Connection Challenge (M8).

// linkedNotes records a.md and b.md with one Claim each, answered in a
// block of day1 so neither Claim is due for days.
func linkedNotes(h *reviewHarness) {
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "A."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "B."))
}

func TestItemHistoriesCoverAskableLinkItems(t *testing.T) {
	h := newReviewHarness(t)
	linkedNotes(h)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h1"), facts("b.md", "h1"), facts("c.md", "h1")}})
	typed := linked(h, "a.md", "b.md", library.LinkDependsOn)
	untyped := linked(h, "b.md", "a.md", library.LinkUntyped)
	linked(h, "a.md", "c.md", library.LinkExpands) // c.md has no Claim: never askable
	ids := func() []string {
		hs, err := projection.ItemHistories(t.Context(), h.db())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range hs {
			out = append(out, x.ClaimID)
		}
		return out
	}
	if got := ids(); !slices.Equal(got, []string{"a1", "b1", typed}) {
		t.Fatalf("histories = %v, want the Claims and the typed Link item", got)
	}
	put(h, links.InferredKind, links.Inferred{ItemID: untyped, SourceHash: "h1", TargetHash: "h1", Relation: links.RelationRelated, Rationale: "r"})
	if got := ids(); !slices.Equal(got, []string{"a1", "b1", typed, untyped}) {
		t.Fatalf("histories = %v, want the inferred Link item too", got)
	}
	// ClaimHistories stays Claim-only.
	cs, _ := projection.ClaimHistories(t.Context(), h.db())
	if len(cs) != 2 {
		t.Errorf("claim histories = %+v", cs)
	}
}

func TestAMissedDayConsumesAFreezeWhateverWasDue(t *testing.T) {
	for _, tc := range []struct {
		name     string
		link     func(h *reviewHarness)
		consumed bool // since M12 every missed day is one, due or not
	}{
		{"no Link", func(*reviewHarness) {}, true},
		{"an untyped Link never inferred", func(h *reviewHarness) { linked(h, "a.md", "b.md", library.LinkUntyped) }, true},
		{"a typed Link waiting to enter review", func(h *reviewHarness) { linked(h, "a.md", "b.md", library.LinkDependsOn) }, true},
		{"an inferred Link waiting to enter review", func(h *reviewHarness) {
			id := linked(h, "a.md", "b.md", library.LinkUntyped)
			put(h, links.InferredKind, links.Inferred{ItemID: id, SourceHash: "h1", TargetHash: "h1", Relation: links.RelationRelated, Rationale: "r"})
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newReviewHarness(t)
			linkedNotes(h)
			tc.link(h)
			h.block(day1, "a1", "b1") // the Claims are not due on the next days
			h.fund(300)
			put(h, economy.FreezeBoughtKind, economy.FreezeBought{Day: day1, Price: economy.FreezePrice})
			// 2026-11-03 is missed; the block of 2026-11-04 closes it.
			h.at("2026-11-04", 9)
			h.block("2026-11-04")
			l, err := projection.StreakFreezes(t.Context(), h.db())
			if err != nil {
				t.Fatal(err)
			}
			if tc.consumed {
				if !l.Frozen["2026-11-03"] || l.Held != 0 || l.Streak != 2 {
					t.Errorf("only a Link item was due: ledger = %+v, want the Freeze consumed", l)
				}
			} else if len(l.Frozen) != 0 || l.Held != 1 || l.Streak != 2 {
				t.Errorf("nothing was due: ledger = %+v, want the Freeze kept", l)
			}
			h.checkEconomyRebuild(tc.name)
		})
	}
}

func TestADayWithOnlyLinkItemsDueBreaksTheStreakWithoutAFreeze(t *testing.T) {
	h := newReviewHarness(t)
	linkedNotes(h)
	id := linked(h, "a.md", "b.md", library.LinkDependsOn)
	h.block(day1, "a1", "b1", id) // the Link item enters review: due again in days
	// The Link item is flagged for Recheck: it is due on the next day.
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: id, QuestionID: "q-" + id, Source: "challenge"})
	h.at("2026-11-04", 9)
	h.block("2026-11-04")
	if l, _ := projection.StreakFreezes(t.Context(), h.db()); l.Streak != 1 {
		t.Errorf("ledger = %+v, want the Streak broken by the missed Recheck", l)
	}
	h.checkEconomyRebuild("a missed Link Recheck")
}

// offlineConnectionCompletion is a first completion of Connection level 1
// of "go" on 2026-11-01, as one device records it offline.
func offlineConnectionCompletion(d *device, start, end int) []eventlog.Event {
	ch := challenge.Challenge{Kind: challenge.KindConnection, Topic: "go", Level: challenge.Level1}
	started := event(d, start, challenge.StartedKind, challenge.Started{
		Challenge: ch, Items: []challenge.Item{{ClaimID: "link:a>b", QuestionID: "q1"}}, Budget: time.Minute, StartedAt: epoch,
	})
	o := challenge.Outcome{
		Challenge: ch, Completed: true, Questions: 10, Answered: 10, Correct: 9, Combo: 5, Multiplier: 1,
		RunXP: challenge.CompletionXP(30, 5, 10), TimeLeft: 30 * time.Second,
	}
	return []eventlog.Event{started, event(d, end, challenge.FinishedKind, challenge.Finished{RunID: started.ID, Day: "2026-11-01", Outcome: o})}
}

func TestTwoDevicesCompletingAConnectionLevelOfflineAreCreditedOnce(t *testing.T) {
	a, b := &device{t: t, name: "dev-a"}, &device{t: t, name: "dev-b"}
	day := "2026-11-01"
	draw := event(a, 1, economy.MissionsDrawnKind, economy.MissionsDrawn{
		Day:      day,
		Missions: []economy.MissionID{economy.MissionDailyReview, economy.MissionConnection, economy.MissionAddKnowledge},
	})
	fromA := append([]eventlog.Event{draw}, offlineConnectionCompletion(a, 10, 40)...)
	fromB := offlineConnectionCompletion(b, 20, 50)
	merged := mergeChecks(t, fromA, fromB)
	db := merged.DB()
	m, err := projection.DailyMissionsOn(t.Context(), db, review.Day(day))
	if err != nil {
		t.Fatal(err)
	}
	if !m.Done[economy.MissionConnection] || m.Rewards.Coins() != economy.MissionCoins {
		t.Errorf("missions = %+v, want the Connection mission paid once", m)
	}
	for key, want := range map[string]int{"achievement:first_connection": 1, "achievement:first_level": 1, "mission:" + day + ":" + string(economy.MissionConnection): 1} {
		var n int
		if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM economy_credits WHERE key = ?`, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("%s credited %d times, want %d", key, n, want)
		}
	}
	unlocked, _ := projection.UnlockedAchievements(t.Context(), db)
	if _, ok := unlocked["first_connection"]; !ok {
		t.Errorf("unlocked = %v, want first_connection", unlocked)
	}
	// 10 the mission, 50 first_connection, 25 first_level, and the level's
	// first-completion Coins once.
	if coins, _ := projection.CoinBalance(t.Context(), db); coins != economy.MissionCoins+50+25+challenge.FirstCompletionCoins {
		t.Errorf("coins = %d", coins)
	}
}

func TestATimedOutConnectionRunMeetsNothing(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	h.draw(day1, economy.MissionDailyReview, economy.MissionConnection, economy.MissionAddKnowledge)
	ch := challenge.Challenge{Kind: challenge.KindConnection, Topic: "go", Level: challenge.Level1}
	id := startRun(h, ch, 10)
	o := challenge.Outcome{Challenge: ch, Questions: 10, Answered: 3, Correct: 3, Multiplier: 1, RunXP: 9}
	put(h, challenge.FinishedKind, challenge.Finished{RunID: id, Day: day1, Outcome: o})
	if m := h.missions(day1); m.Done[economy.MissionConnection] {
		t.Errorf("a timed-out run met the Connection mission: %+v", m)
	}
	if got := h.unlocked(); slices.Contains(got, "first_connection") {
		t.Errorf("unlocked = %v", got)
	}
	h.checkEconomyRebuild("a timed-out Connection run")
}

func TestTheRechecksMissionWaitsForLinkRechecks(t *testing.T) {
	h := newReviewHarness(t)
	linkedNotes(h)
	id := linked(h, "a.md", "b.md", library.LinkDependsOn)
	h.draw(day1, economy.MissionDailyReview, economy.MissionRechecks, economy.MissionAddKnowledge)
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "a1", QuestionID: "q-a1", Source: "challenge"})
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: id, QuestionID: "q-" + id, Source: "challenge"})
	h.block(day1, "a1")
	if m := h.missions(day1); m.Done[economy.MissionRechecks] {
		t.Fatalf("met with the Link item's Recheck open: %+v", m)
	}
	h.block(day1, id)
	if m := h.missions(day1); !m.Done[economy.MissionRechecks] {
		t.Fatalf("not met once the Link item's Recheck cleared: %+v", m)
	}
	h.checkEconomyRebuild("Link Rechecks")
}

func TestMatureLinkCardsCountForNoClaimMeasure(t *testing.T) {
	h := newReviewHarness(t)
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{topicNote("a.md", "h1"), topicNote("b.md", "h1")}})
	extracted(h, "a.md", "h1", cclaim("a1", "a.md", "h1", "A."))
	extracted(h, "b.md", "h1", cclaim("b1", "b.md", "h1", "B."))
	id := linked(h, "a.md", "b.md", library.LinkDependsOn)
	h.mature([3]string{"2026-11-02", "2026-11-05", "2026-11-12"}, id)
	if card, _ := projection.CardOf(t.Context(), h.db(), id); !review.Mature(card) {
		t.Fatalf("the Link card is not Mature: %+v", card)
	}
	if n := matureClaims(t, h); n != 0 {
		t.Errorf("Mature Claims = %d, want 0: a Link card is not a Claim", n)
	}
	if live := liveLevel(t, h, "t"); live.Claims != 2 || live.Mature != 0 || live.Level != 1 {
		t.Errorf("Topic Level = %+v, want Claim-based", live)
	}
	h.checkEconomyRebuild("a Mature Link card")
}
