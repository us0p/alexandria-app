package workspace_test

import (
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// How the economy (M9) meets the Connection Challenge and Link items (M8).

func TestConnectionMissionAndAchievement(t *testing.T) {
	e := newLinkEnv(t, 12, 1, 12)
	eligible := func() economy.Eligibility {
		t.Helper()
		el, err := workspace.MissionEligibility(e.w)
		if err != nil {
			t.Fatal(err)
		}
		return el
	}
	if eligible().ConnectionPlayable {
		t.Fatal("the Connection mission is eligible with no Link item seen")
	}
	e.review(13, allCorrect)
	if !eligible().ConnectionPlayable {
		t.Fatal("a Connection level is playable, but its mission is not eligible")
	}
	today := e.today().Day
	if dm, _ := projection.DailyMissionsOn(t.Context(), workspace.ProjectionDB(e.w), today); dm.Done[economy.MissionConnection] {
		t.Fatal("met before any run")
	}
	r, err := e.w.StartConnectionChallenge(t.Context(), "t", challenge.Level1)
	if err != nil {
		t.Fatal(err)
	}
	r = e.play(r, time.Second, 4)
	if r.Outcome == nil || !r.Outcome.Completed {
		t.Fatalf("outcome = %+v", r.Outcome)
	}
	dm, err := projection.DailyMissionsOn(t.Context(), workspace.ProjectionDB(e.w), today)
	if err != nil || !dm.Done[economy.MissionConnection] {
		t.Errorf("after a completed Connection run: %+v %v", dm, err)
	}
	// A Timed run would not meet it, and the Connection run does not meet
	// the Timed mission.
	if dm.Done[economy.MissionAnyLevel] {
		t.Errorf("a Connection run met the Timed mission: %+v", dm)
	}
	as, err := e.w.Achievements(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range as {
		if a.ID == "first_connection" && (!a.Unlocked || a.Coins != 50) {
			t.Errorf("first_connection = %+v", a)
		}
	}
	// It stays met and unlocked after a rebuild.
	e.reopen()
	if dm, _ := projection.DailyMissionsOn(t.Context(), workspace.ProjectionDB(e.w), today); !dm.Done[economy.MissionConnection] {
		t.Errorf("after a reopen: %+v", dm)
	}
}

// reviewAllDue answers every block until nothing is left due today.
func (e *reviewEnv) reviewAllDue() {
	e.t.Helper()
	for range 10 {
		if e.today().Due == 0 {
			return
		}
		e.answerAll(e.start(), allCorrect)
	}
	e.t.Fatalf("still due: %+v", e.today())
}

func TestAMissedDayWithOnlyLinkItemsDueCountsForTheStreak(t *testing.T) {
	for _, withFreeze := range []bool{false, true} {
		name := "without a Freeze"
		if withFreeze {
			name = "with a Freeze"
		}
		t.Run(name, func(t *testing.T) {
			// Every Claim enters review on the first day; one Link item a
			// day, so the next day only Link items wait.
			e := newLinkEnv(t, 3, 50, 1)
			if withFreeze {
				e.grantCoins(300)
			}
			e.reviewAllDue()
			if withFreeze {
				if _, err := e.w.BuyFreeze(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if td := e.today(); td.Streak.Days != 1 {
				t.Fatalf("day 1: %+v", td.Streak)
			}
			e.nextDay()
			// The missed day had only Link items due.
			if td := e.today(); td.Due == 0 || td.NewLinks != td.Due {
				t.Fatalf("day 2: due %d, new Link items %d: want only Link items", td.Due, td.NewLinks)
			}
			e.nextDay()
			check := func(when string) {
				t.Helper()
				td := e.today()
				if withFreeze && (td.Streak.Days != 1 || td.Freezes != 0) {
					t.Errorf("%s: %+v, %d Freezes: want the Freeze consumed", when, td.Streak, td.Freezes)
				}
				if !withFreeze && td.Streak.Days != 0 {
					t.Errorf("%s: %+v: want the Streak broken", when, td.Streak)
				}
			}
			check("on the dashboard") // settled by the Freezer, nothing recorded
			e.missions()              // the day's first event closes the day
			check("after the day's first event")
		})
	}
}
