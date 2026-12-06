package challenge_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
)

// underFlawlessRule is o as the M12 code records it: stamped with the rule
// and with its score.
func underFlawlessRule(o challenge.Outcome, correct int) challenge.Outcome {
	o.FlawlessRule, o.Correct = true, correct
	o.Flawless = o.Completed && correct == o.Questions
	return o
}

func TestFlawlessCompletion(t *testing.T) {
	const s = time.Second
	flawless := underFlawlessRule(completed(1, 10, 30*s), 10)
	// 9 right, the 5th wrong: the Combo ends on 5.
	mistakes := underFlawlessRule(completed(1, 5, 30*s), 9)
	legacy := completed(1, 5, 30*s)
	legacy.Correct = 9
	tests := []struct {
		name       string
		outcomes   []challenge.Outcome
		want       []challenge.Reward
		completed  int
		unlocked2  bool
		best       [2]int
		hasRecord  bool
		recordMult float64
	}{
		{
			name:      "a flawless run completes the level and unlocks the next",
			outcomes:  []challenge.Outcome{flawless},
			want:      []challenge.Reward{{XP: 60, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2}},
			completed: 1, unlocked2: true, best: [2]int{10, 10}, hasRecord: true, recordMult: 2,
		},
		{
			name:     "a run in time with mistakes earns XP and a record but completes nothing",
			outcomes: []challenge.Outcome{mistakes},
			want:     []challenge.Reward{{XP: 45, NewRecord: true}},
			best:     [2]int{9, 10}, hasRecord: true, recordMult: 1.5,
		},
		{
			name:      "the first flawless run after mistakes is still the first completion",
			outcomes:  []challenge.Outcome{mistakes, flawless},
			want:      []challenge.Reward{{XP: 45, NewRecord: true}, {XP: 60, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2}},
			completed: 1, unlocked2: true, best: [2]int{10, 10}, hasRecord: true, recordMult: 2,
		},
		{
			name:     "a worse run with mistakes earns nothing and keeps the best score",
			outcomes: []challenge.Outcome{mistakes, underFlawlessRule(completed(1, 2, 30*s), 8)},
			want:     []challenge.Reward{{XP: 45, NewRecord: true}, {}},
			best:     [2]int{9, 10}, hasRecord: true, recordMult: 1.5,
		},
		{
			name:      "a run recorded under the old rule keeps its completion",
			outcomes:  []challenge.Outcome{legacy},
			want:      []challenge.Reward{{XP: 45, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2}},
			completed: 1, unlocked2: true, best: [2]int{9, 10}, hasRecord: true, recordMult: 1.5,
		},
		{
			name:     "a timeout scores its right answers without completing",
			outcomes: []challenge.Outcome{withCorrect(timedOut(1, 7), 6)},
			want:     []challenge.Reward{{XP: 21}},
			best:     [2]int{6, 10},
		},
		{
			name:     "a timeout never lowers the best score",
			outcomes: []challenge.Outcome{mistakes, withCorrect(timedOut(1, 7), 6)},
			want:     []challenge.Reward{{XP: 45, NewRecord: true}, {XP: 21}},
			best:     [2]int{9, 10}, hasRecord: true, recordMult: 1.5,
		},
		{
			name:     "a run with no right answer leaves no best score",
			outcomes: []challenge.Outcome{timedOut(1, 0)},
			want:     []challenge.Reward{{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, rewards := replay(t, challenge.PartialXPEveryRun, tt.outcomes...)
			if !reflect.DeepEqual(rewards, tt.want) {
				t.Errorf("rewards = %+v, want %+v", rewards, tt.want)
			}
			lp := p.Level(1)
			if lp.Completions != tt.completed {
				t.Errorf("completions = %d, want %d", lp.Completions, tt.completed)
			}
			if got := p.Unlocked(2); got != tt.unlocked2 {
				t.Errorf("level 2 unlocked = %v, want %v", got, tt.unlocked2)
			}
			if got := [2]int{lp.BestCorrect, lp.BestQuestions}; got != tt.best {
				t.Errorf("best = %v, want %v", got, tt.best)
			}
			if (lp.Record != nil) != tt.hasRecord {
				t.Fatalf("record = %+v, want present %v", lp.Record, tt.hasRecord)
			}
			if lp.Record != nil && lp.Record.Multiplier != tt.recordMult {
				t.Errorf("record multiplier = %v, want %v", lp.Record.Multiplier, tt.recordMult)
			}
		})
	}
}

func withCorrect(o challenge.Outcome, n int) challenge.Outcome {
	o.FlawlessRule, o.Correct = true, n
	return o
}

func TestBestScoreComparesAsFractions(t *testing.T) {
	// A level drawn with 10 Questions, then with 15: 8/10 beats 11/15.
	p := challenge.NewProgress(challenge.KindTimed, "golang")
	a := withCorrect(timedOut(1, 9), 8)
	b := withCorrect(timedOut(1, 9), 8)
	b.Questions = 15
	for _, o := range []challenge.Outcome{a, b} {
		var err error
		if p, _, err = p.Apply(o); err != nil {
			t.Fatal(err)
		}
	}
	if lp := p.Level(1); lp.BestCorrect != 8 || lp.BestQuestions != 10 {
		t.Errorf("best = %d/%d, want 8/10", lp.BestCorrect, lp.BestQuestions)
	}
}

func TestOutcomeClears(t *testing.T) {
	tests := []struct {
		name string
		o    challenge.Outcome
		want bool
	}{
		{"flawless under the rule", underFlawlessRule(completed(1, 10, 0), 10), true},
		{"mistakes under the rule", underFlawlessRule(completed(1, 5, 0), 9), false},
		{"mistakes under the old rule", completed(1, 5, 0), true},
		{"a timeout", underFlawlessRule(timedOut(1, 3), 3), false},
	}
	for _, tt := range tests {
		if got := tt.o.Clears(); got != tt.want {
			t.Errorf("%s: Clears = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestRunOutcomeCarriesTheRule(t *testing.T) {
	r := newRun(t, 1)
	play(t, &r, allRight(10, 4))
	o, err := r.Outcome()
	if err != nil {
		t.Fatal(err)
	}
	if !o.Completed || o.Flawless || !o.FlawlessRule || o.Correct != 9 || o.Clears() {
		t.Errorf("outcome = %+v, want a completed, mistaken run under the flawless rule that does not clear", o)
	}
}

func TestShuffleOptions(t *testing.T) {
	opts := []string{"a", "b", "c", "d"}
	t.Run("deterministic per seed and question", func(t *testing.T) {
		a, ca := challenge.ShuffleOptions(7, "q1", opts, 2)
		b, cb := challenge.ShuffleOptions(7, "q1", opts, 2)
		if !slices.Equal(a, b) || ca != cb {
			t.Errorf("same seed gave %v/%d then %v/%d", a, ca, b, cb)
		}
	})
	t.Run("the right option follows its text", func(t *testing.T) {
		for seed := range uint64(50) {
			for correct := range opts {
				got, c := challenge.ShuffleOptions(seed, "q1", opts, correct)
				if got[c] != opts[correct] {
					t.Fatalf("seed %d: option %d is %q, want %q", seed, c, got[c], opts[correct])
				}
				g := slices.Clone(got)
				slices.Sort(g)
				if !slices.Equal(g, opts) {
					t.Fatalf("seed %d: %v is not a permutation of %v", seed, got, opts)
				}
			}
		}
	})
	t.Run("does not change its input", func(t *testing.T) {
		in := slices.Clone(opts)
		challenge.ShuffleOptions(3, "q1", in, 0)
		if !slices.Equal(in, opts) {
			t.Errorf("input changed to %v", in)
		}
	})
	t.Run("varies with the seed and the question", func(t *testing.T) {
		orders := map[string]bool{}
		for seed := range uint64(20) {
			got, _ := challenge.ShuffleOptions(seed, "q1", opts, 0)
			orders[got[0]+got[1]+got[2]+got[3]] = true
		}
		if len(orders) < 5 {
			t.Errorf("20 seeds gave only %d orders", len(orders))
		}
		a, _ := challenge.ShuffleOptions(1, "q1", opts, 0)
		same := true
		for _, id := range []string{"q2", "q3", "q4", "q5", "q6"} {
			b, _ := challenge.ShuffleOptions(1, id, opts, 0)
			same = same && slices.Equal(a, b)
		}
		if same {
			t.Error("six questions got the same order")
		}
	})
	t.Run("empty and single option lists", func(t *testing.T) {
		if got, c := challenge.ShuffleOptions(1, "q", nil, 0); len(got) != 0 || c != -1 {
			t.Errorf("empty: %v/%d", got, c)
		}
		if got, c := challenge.ShuffleOptions(1, "q", []string{"x"}, 0); !slices.Equal(got, []string{"x"}) || c != 0 {
			t.Errorf("single: %v/%d", got, c)
		}
	})
}
