package review_test

import (
	"testing"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"

	"github.com/us0p/alexandria-app/internal/review"
)

var t0 = time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC)

func day(n int) time.Time { return t0.AddDate(0, 0, n) }

func ans(id string, at time.Time, v review.Verdict) review.Answer {
	return review.Answer{ID: id, At: at, Kind: review.KindDue, Verdict: v}
}

func TestRatingMapsVerdictsToFSRS(t *testing.T) {
	for v, want := range map[review.Verdict]fsrs.Rating{review.Wrong: fsrs.Again, review.Partial: fsrs.Hard, review.Correct: fsrs.Good} {
		if got := review.Rating(v); got != want {
			t.Errorf("Rating(%s) = %v, want %v", v, got, want)
		}
	}
}

func TestReplayWithNoAnswerIsNewAndDueAtOnce(t *testing.T) {
	c := review.Replay(nil)
	if c.State != fsrs.New || !c.Due.IsZero() || review.LevelOf(c) != review.LevelNew {
		t.Errorf("card = %+v", c)
	}
}

func TestReplayUsesWholeDays(t *testing.T) {
	// Short-term steps are off: a wrong first answer comes back tomorrow,
	// not in ten minutes.
	c := review.Replay([]review.Answer{ans("a", t0, review.Wrong)})
	if got := c.Due.Sub(t0); got < 24*time.Hour {
		t.Errorf("a wrong answer is due again after %v, want at least a day", got)
	}
	if review.LevelOf(c) != review.LevelLearning {
		t.Errorf("level = %v", review.LevelOf(c))
	}
}

func TestReplaySortsByTimeAndIsDeterministic(t *testing.T) {
	in := []review.Answer{ans("b", day(3), review.Correct), ans("a", t0, review.Correct)}
	a, b := review.Replay(in), review.Replay([]review.Answer{in[1], in[0]})
	if a != b {
		t.Errorf("replay depends on input order:\n%+v\n%+v", a, b)
	}
}

func TestLevelsGrowToMature(t *testing.T) {
	var hist []review.Answer
	at := t0
	seen := map[review.Level]bool{}
	for i := 0; i < 8; i++ {
		hist = append(hist, ans("x", at, review.Correct))
		c := review.Replay(hist)
		seen[review.LevelOf(c)] = true
		at = c.Due
	}
	c := review.Replay(hist)
	if !review.Mature(c) || c.Stability < review.MatureStability {
		t.Fatalf("after 8 correct answers on time: %+v, level %v", c, review.LevelOf(c))
	}
	if !seen[review.LevelLearning] || !seen[review.LevelYoung] {
		t.Errorf("levels seen = %v, want learning and young on the way", seen)
	}
}

func TestDisputeReplaysFromCorrectedHistory(t *testing.T) {
	wrong := []review.Answer{ans("a", t0, review.Correct), ans("b", day(3), review.Wrong), ans("c", day(4), review.Correct)}
	disputed := append([]review.Answer(nil), wrong...)
	disputed[1].Disputed = true
	asIfCorrect := append([]review.Answer(nil), wrong...)
	asIfCorrect[1].Verdict = review.Correct

	got, want := review.Replay(disputed), review.Replay(asIfCorrect)
	if got != want {
		t.Errorf("disputed replay = %+v\nwant the history with b correct = %+v", got, want)
	}
	if got == review.Replay(wrong) {
		t.Error("the Dispute changed nothing")
	}
	if got.Lapses != 0 {
		t.Errorf("lapses = %d, want 0 after the Dispute", got.Lapses)
	}
}

func TestVoidedAnswerIsReplayedWithout(t *testing.T) {
	hist := []review.Answer{ans("a", t0, review.Correct), ans("b", day(3), review.Wrong), ans("c", day(4), review.Correct)}
	hist[1].Voided = true
	want := review.Replay([]review.Answer{hist[0], hist[2]})
	if got := review.Replay(hist); got != want {
		t.Errorf("voided replay = %+v, want %+v", got, want)
	}
	// Voiding the only answer makes the Claim new again.
	only := []review.Answer{ans("a", t0, review.Wrong)}
	only[0].Voided = true
	if c := review.Replay(only); c.State != fsrs.New || !c.Due.IsZero() {
		t.Errorf("all voided: %+v", c)
	}
}

func TestRecheckAnswerCountsOnlyWhenItConfirmsTheMistake(t *testing.T) {
	base := []review.Answer{ans("a", t0, review.Correct)}
	recheck := func(v review.Verdict, disputed bool) review.Answer {
		return review.Answer{ID: "r", At: day(1), Kind: review.KindRecheck, Verdict: v, Disputed: disputed}
	}
	for _, tc := range []struct {
		name   string
		a      review.Answer
		counts bool
	}{
		{"right answer dismisses", recheck(review.Correct, false), false},
		{"partial dismisses", recheck(review.Partial, false), false},
		{"wrong confirms", recheck(review.Wrong, false), true},
		{"disputed wrong dismisses", recheck(review.Wrong, true), false},
	} {
		if tc.a.Counts() != tc.counts {
			t.Errorf("%s: Counts = %v", tc.name, tc.a.Counts())
		}
		got := review.Replay(append(append([]review.Answer(nil), base...), tc.a))
		unchanged := got == review.Replay(base)
		if unchanged == tc.counts {
			t.Errorf("%s: schedule unchanged = %v", tc.name, unchanged)
		}
	}
}

func TestEffectiveVerdict(t *testing.T) {
	a := ans("a", t0, review.Partial)
	if a.Effective() != review.Partial {
		t.Error(a.Effective())
	}
	a.Disputed = true
	if a.Effective() != review.Correct {
		t.Error(a.Effective())
	}
}

func TestReplayBefore(t *testing.T) {
	hist := []review.Answer{ans("a", t0, review.Correct), ans("b", day(5), review.Wrong)}
	if got, want := review.ReplayBefore(hist, day(1)), review.Replay(hist[:1]); got != want {
		t.Errorf("ReplayBefore = %+v, want %+v", got, want)
	}
}

func TestLevelStrings(t *testing.T) {
	for l, want := range map[review.Level]string{review.LevelNew: "nova", review.LevelLearning: "aprendendo", review.LevelYoung: "consolidando", review.LevelMature: "madura"} {
		if l.String() != want {
			t.Errorf("%d: %q", l, l.String())
		}
	}
	if !review.Correct.Valid() || review.Verdict("meh").Valid() {
		t.Error("Valid")
	}
}
