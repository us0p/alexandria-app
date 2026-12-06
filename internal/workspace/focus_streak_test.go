package workspace_test

import (
	"os"
	"testing"

	"github.com/us0p/alexandria-app/internal/focus"
)

// streakDays reads the Streak shown on Hoje.
func (e *reviewEnv) streakDays() (int, bool) {
	e.t.Helper()
	s := e.today().Streak
	return s.Days, s.Today
}

// rebuild deletes the cache so the next open replays the log.
func (e *reviewEnv) rebuild() {
	e.t.Helper()
	if err := e.w.Close(); err != nil {
		e.t.Fatal(err)
	}
	if err := os.RemoveAll(e.m.cache); err != nil {
		e.t.Fatal(err)
	}
	e.w = openWith(e.t, e.root, e.cfg)
}

// A Focus Session is resumed from Hoje whatever the day, so one started on
// an earlier day can be finished today. The exercise counts on the day it
// was completed: the user who finishes it today must see today's Streak go
// up, not a past day (already counted) get a second exercise.
func TestStreakCountsAFocusSessionOnTheDayItWasFinished(t *testing.T) {
	e := focusEnv(t, 4)
	e.answerAll(e.start(), allCorrect) // day 1 counts through the Daily Review
	e.nextDay()

	b := e.session(focus.Focus{}, 10) // day 2: started, one answer
	if _, err := e.w.Answer(t.Context(), b.ID, 0, "certo"); err != nil {
		t.Fatal(err)
	}
	if d, today := e.streakDays(); d != 1 || today {
		t.Fatalf("an unfinished session counted: streak = %d today=%v", d, today)
	}
	e.nextDay()

	b = e.session(focus.Focus{}, 10) // day 3: resumed and finished
	e.answerAll(b, allCorrect)
	// Day 2 had nothing completed, so the Streak starts again today.
	if d, today := e.streakDays(); d != 1 || !today {
		t.Errorf("streak = %d today=%v, want 1 true", d, today)
	}
	if td := e.today(); td.XPToday == 0 {
		t.Errorf("the XP of the session was not earned today: %+v", td)
	}
	e.rebuild()
	if d, today := e.streakDays(); d != 1 || !today {
		t.Errorf("after rebuild streak = %d today=%v, want 1 true", d, today)
	}
}

func TestStreakCountsAFocusedDailyReview(t *testing.T) {
	for _, skip := range []bool{false, true} {
		name, want := "answered", 1
		if skip {
			name, want = "all skipped", 0
		}
		t.Run(name, func(t *testing.T) {
			e := focusEnv(t, 4)
			e.setFocus(focus.Focus{Topics: []string{"go"}})
			b := e.start()
			if skip {
				for i := range b.Items {
					if _, err := e.w.Skip(t.Context(), b.ID, i); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				e.answerAll(b, allCorrect)
			}
			if d, today := e.streakDays(); d != want || today != (want > 0) {
				t.Errorf("streak = %d today=%v, want %d", d, today, want)
			}
			e.rebuild()
			if d, _ := e.streakDays(); d != want {
				t.Errorf("after rebuild streak = %d, want %d", d, want)
			}
		})
	}
}

func TestStreakCountsAFocusSession(t *testing.T) {
	for _, skip := range []bool{false, true} {
		name, want := "answered", 1
		if skip {
			name, want = "all skipped", 0
		}
		t.Run(name, func(t *testing.T) {
			e := focusEnv(t, 4)
			e.setFocus(focus.Focus{Topics: []string{"go"}})
			b := e.session(focus.Focus{Topics: []string{"go"}}, 10)
			if skip {
				for i := range b.Items {
					if _, err := e.w.Skip(t.Context(), b.ID, i); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				e.answerAll(b, allCorrect)
			}
			if got, _ := e.w.Block(t.Context(), b.ID); !got.Completed {
				t.Fatalf("session not completed: %+v", got.Block)
			}
			if d, _ := e.streakDays(); d != want {
				t.Errorf("streak = %d, want %d", d, want)
			}
			e.rebuild()
			if d, _ := e.streakDays(); d != want {
				t.Errorf("after rebuild streak = %d, want %d", d, want)
			}
		})
	}
}
