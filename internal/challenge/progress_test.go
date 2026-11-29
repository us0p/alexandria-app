package challenge_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
)

func completed(l challenge.Level, combo int, left time.Duration) challenge.Outcome {
	n := l.Spec().Questions
	return challenge.Outcome{
		Challenge:  timed(l),
		Completed:  true,
		Questions:  n,
		Answered:   n,
		Combo:      combo,
		Multiplier: challenge.Multiplier(combo, n),
		RunXP:      challenge.CompletionXP(l.Spec().BaseXP, combo, n),
		TimeLeft:   left,
		Flawless:   combo == n,
	}
}

func timedOut(l challenge.Level, answered int) challenge.Outcome {
	n := l.Spec().Questions
	return challenge.Outcome{
		Challenge:  timed(l),
		Questions:  n,
		Answered:   answered,
		Multiplier: 1,
		RunXP:      challenge.TimeoutXP(l.Spec().BaseXP, answered, n),
	}
}

// replay applies outcomes in order and returns the final Progress and every
// Reward.
func replay(t *testing.T, policy challenge.PartialXPPolicy, outcomes ...challenge.Outcome) (challenge.Progress, []challenge.Reward) {
	t.Helper()
	p := challenge.NewProgress(challenge.KindTimed, "golang")
	var rewards []challenge.Reward
	for i, o := range outcomes {
		var r challenge.Reward
		var err error
		p, r, err = p.ApplyWith(o, policy)
		if err != nil {
			t.Fatalf("outcome %d: %v", i+1, err)
		}
		rewards = append(rewards, r)
	}
	return p, rewards
}

func TestProgressApply(t *testing.T) {
	const s = time.Second
	tests := []struct {
		name     string
		outcomes []challenge.Outcome
		want     []challenge.Reward
	}{
		{
			name:     "first completion earns full XP, Coins and unlocks level 2",
			outcomes: []challenge.Outcome{completed(1, 5, 30*s)},
			want:     []challenge.Reward{{XP: 45, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2}},
		},
		{
			name:     "a weaker replay earns nothing",
			outcomes: []challenge.Outcome{completed(1, 5, 30*s), completed(1, 3, 60*s)},
			want: []challenge.Reward{
				{XP: 45, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{},
			},
		},
		{
			name:     "an equal replay earns nothing",
			outcomes: []challenge.Outcome{completed(1, 5, 30*s), completed(1, 5, 30*s)},
			want: []challenge.Reward{
				{XP: 45, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{},
			},
		},
		{
			name:     "a higher multiplier is a new record with full XP and no Coins",
			outcomes: []challenge.Outcome{completed(1, 5, 30*s), completed(1, 8, 10*s)},
			want: []challenge.Reward{
				{XP: 45, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{XP: 54, NewRecord: true},
			},
		},
		{
			name:     "same multiplier with more time left is a new record",
			outcomes: []challenge.Outcome{completed(1, 10, 30*s), completed(1, 10, 31*s)},
			want: []challenge.Reward{
				{XP: 60, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{XP: 60, NewRecord: true},
			},
		},
		{
			name:     "partial XP before the first completion",
			outcomes: []challenge.Outcome{timedOut(1, 6), completed(1, 0, s)},
			want: []challenge.Reward{
				{XP: 18},
				{XP: 30, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
			},
		},
		{
			name:     "partial XP on every run by default",
			outcomes: []challenge.Outcome{completed(1, 10, s), timedOut(1, 9), timedOut(1, 9)},
			want: []challenge.Reward{
				{XP: 60, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{XP: 27},
				{XP: 27},
			},
		},
		{
			name:     "climbing all three levels",
			outcomes: []challenge.Outcome{completed(1, 10, s), completed(2, 5, s), completed(3, 20, s)},
			want: []challenge.Reward{
				{XP: 60, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{XP: 80, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 3},
				{XP: 180, Coins: 50, FirstCompletion: true, NewRecord: true},
			},
		},
		{
			name:     "a timeout unlocks nothing",
			outcomes: []challenge.Outcome{timedOut(1, 9)},
			want:     []challenge.Reward{{XP: 27}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got := replay(t, challenge.PartialXPEveryRun, tt.outcomes...)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("rewards = %+v\nwant      %+v", got, tt.want)
			}
		})
	}
}

func TestProgressPartialXPUntilCompleted(t *testing.T) {
	_, got := replay(t, challenge.PartialXPUntilCompleted,
		timedOut(1, 5), completed(1, 2, time.Second), timedOut(1, 9), timedOut(2, 3))
	want := []challenge.Reward{
		{XP: 15},
		{XP: 36, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
		{PartialXPWithheld: true}, // level 1 already completed: no partial XP
		{XP: 12},                  // level 2 never completed: partial XP
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rewards = %+v\nwant      %+v", got, want)
	}
	if challenge.PartialXP != challenge.PartialXPUntilCompleted {
		t.Error("Apply must follow the product owner's rule: partial XP only until the level is completed")
	}
}

func TestApplyPaysPartialXPOnlyUntilTheLevelIsCompleted(t *testing.T) {
	const s = time.Second
	tests := []struct {
		name     string
		outcomes []challenge.Outcome
		want     []challenge.Reward
	}{
		{
			name:     "timeouts before the first completion pay partial XP",
			outcomes: []challenge.Outcome{timedOut(1, 9), timedOut(1, 4)},
			want:     []challenge.Reward{{XP: 27}, {XP: 12}},
		},
		{
			name:     "a timeout after the first completion pays 0",
			outcomes: []challenge.Outcome{completed(1, 5, s), timedOut(1, 9)},
			want: []challenge.Reward{
				{XP: 45, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{PartialXPWithheld: true},
			},
		},
		{
			name:     "a timeout with nothing answered withholds nothing",
			outcomes: []challenge.Outcome{completed(1, 5, s), timedOut(1, 0)},
			want: []challenge.Reward{
				{XP: 45, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{},
			},
		},
		{
			name:     "only a new record earns XP after the first completion",
			outcomes: []challenge.Outcome{completed(1, 5, s), timedOut(1, 9), completed(1, 3, s), completed(1, 8, s)},
			want: []challenge.Reward{
				{XP: 45, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2},
				{PartialXPWithheld: true},
				{},
				{XP: 54, NewRecord: true},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := challenge.NewProgress(challenge.KindTimed, "golang")
			var got []challenge.Reward
			for i, o := range tt.outcomes {
				var r challenge.Reward
				var err error
				if p, r, err = p.Apply(o); err != nil {
					t.Fatalf("outcome %d: %v", i+1, err)
				}
				got = append(got, r)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("rewards = %+v\nwant      %+v", got, tt.want)
			}
		})
	}
}

func TestProgressRecordsAndCompletions(t *testing.T) {
	const s = time.Second
	p, _ := replay(t, challenge.PartialXP,
		completed(1, 5, 30*s), completed(1, 3, 90*s), timedOut(1, 9), completed(1, 7, 2*s), completed(1, 7, s))
	l1 := p.Level(1)
	if l1.Completions != 4 {
		t.Errorf("Completions = %d, want 4 (timeouts do not count)", l1.Completions)
	}
	want := &challenge.Record{Combo: 7, Questions: 10, Multiplier: 1.7, TimeLeft: 2 * s}
	if !reflect.DeepEqual(l1.Record, want) {
		t.Errorf("Record = %+v, want %+v", l1.Record, want)
	}
	if p.Level(2).Completions != 0 || p.Level(2).Record != nil {
		t.Errorf("level 2 = %+v", p.Level(2))
	}
}

func TestProgressTimeoutKeepsRecordAndUnlocks(t *testing.T) {
	p, _ := replay(t, challenge.PartialXP, timedOut(1, 9), timedOut(1, 2))
	if p.Level(1).Completions != 0 || p.Level(1).Record != nil || p.Unlocked(2) {
		t.Errorf("progress after timeouts = %+v", p)
	}
}

func TestProgressUnlocked(t *testing.T) {
	tests := []struct {
		name     string
		outcomes []challenge.Outcome
		unlocked [4]bool // levels 0..3; index 0 is an invalid level
	}{
		{"new", nil, [4]bool{false, true, false, false}},
		{"level 1 cleared", []challenge.Outcome{completed(1, 0, 0)}, [4]bool{false, true, true, false}},
		{"level 2 cleared", []challenge.Outcome{completed(1, 0, 0), completed(2, 0, 0)}, [4]bool{false, true, true, true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, _ := replay(t, challenge.PartialXP, tt.outcomes...)
			for l, want := range tt.unlocked {
				if got := p.Unlocked(challenge.Level(l)); got != want {
					t.Errorf("Unlocked(%d) = %v, want %v", l, got, want)
				}
			}
			if p.Unlocked(4) {
				t.Error("Unlocked(4) = true")
			}
		})
	}
}

func TestProgressApplyErrors(t *testing.T) {
	p := challenge.NewProgress(challenge.KindTimed, "golang")
	other := completed(1, 0, 0)
	other.Challenge.Topic = "rust"
	conn := completed(1, 0, 0)
	conn.Challenge.Kind = challenge.KindConnection
	bad := completed(1, 0, 0)
	bad.Challenge.Level = 7
	tests := []struct {
		name string
		o    challenge.Outcome
		err  error
	}{
		{"locked level 2", completed(2, 0, 0), challenge.ErrLevelLocked},
		{"locked level 3 timeout", timedOut(3, 1), challenge.ErrLevelLocked},
		{"other topic", other, challenge.ErrOtherProgress},
		{"other kind", conn, challenge.ErrOtherProgress},
		{"invalid level", bad, challenge.ErrInvalidChallenge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, r, err := p.Apply(tt.o)
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			if !reflect.DeepEqual(got, p) || r != (challenge.Reward{}) {
				t.Errorf("a failed Apply changed something: %+v, %+v", got, r)
			}
		})
	}
}

func TestProgressApplyDoesNotMutate(t *testing.T) {
	p, _ := replay(t, challenge.PartialXP, completed(1, 2, time.Second))
	before := *p.Level(1).Record
	next, _, err := p.Apply(completed(1, 9, time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if *p.Level(1).Record != before || p.Level(1).Completions != 1 {
		t.Errorf("Apply changed the receiver: %+v", p.Level(1))
	}
	if next.Level(1).Record.Combo != 9 || next.Level(1).Completions != 2 {
		t.Errorf("new Progress = %+v", next.Level(1))
	}
}

func TestConnectionChallengeSameRules(t *testing.T) {
	links := seen(10)
	for i := range links {
		links[i].Source = challenge.SourceLink
	}
	ch := challenge.Challenge{Kind: challenge.KindConnection, Topic: "golang", Level: 1}
	r, err := challenge.NewRun(ch, links)
	if err != nil {
		t.Fatal(err)
	}
	play(t, &r, allRight(10, 4))
	o, _ := r.Outcome()
	p, reward, err := challenge.NewProgress(challenge.KindConnection, "golang").Apply(o)
	if err != nil {
		t.Fatal(err)
	}
	// Wrong on the 4th of 10: Combo 6, 30 × 16/10 = 48.
	if reward != (challenge.Reward{XP: 48, Coins: 50, FirstCompletion: true, NewRecord: true, Unlocked: 2}) {
		t.Errorf("reward = %+v", reward)
	}
	if !p.Unlocked(2) {
		t.Error("level 2 of the Connection Challenge is still locked")
	}
}

func TestProgressRoundTripsAsJSON(t *testing.T) {
	p, _ := replay(t, challenge.PartialXP, completed(1, 4, 3*time.Second), completed(2, 15, time.Second))
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var back challenge.Progress
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round trip = %+v, want %+v", back, p)
	}
}
