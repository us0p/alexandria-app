package challenge_test

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
)

func timed(l challenge.Level) challenge.Challenge {
	return challenge.Challenge{Kind: challenge.KindTimed, Topic: "golang", Level: l}
}

// newRun starts a run of level l over the first Questions of seen(), whose
// budget is that of the level.
func newRun(t *testing.T, l challenge.Level) challenge.Run {
	t.Helper()
	r, err := challenge.NewRun(timed(l), seen(l.Spec().Questions))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// play answers the run one second apart; pattern[i] is whether answer i is
// correct.
func play(t *testing.T, r *challenge.Run, pattern []bool) {
	t.Helper()
	for i, ok := range pattern {
		if err := r.Answer(ok, time.Duration(i+1)*time.Second); err != nil {
			t.Fatalf("answer %d: %v", i+1, err)
		}
	}
}

// allRight returns n correct answers, with the 1-based positions in wrong
// answered wrong.
func allRight(n int, wrong ...int) []bool {
	p := make([]bool, n)
	for i := range p {
		p[i] = !slices.Contains(wrong, i+1)
	}
	return p
}

func TestNewRun(t *testing.T) {
	dup := seen(10)
	dup[9].ID = dup[0].ID
	tests := []struct {
		name string
		ch   challenge.Challenge
		qs   []challenge.Question
		err  error
	}{
		{"level 1", timed(1), seen(10), nil},
		{"too few", timed(1), seen(9), challenge.ErrWrongDraw},
		{"too many", timed(1), seen(11), challenge.ErrWrongDraw},
		{"repeat within a run", timed(1), dup, challenge.ErrWrongDraw},
		{"invalid", timed(5), seen(10), challenge.ErrInvalidChallenge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := challenge.NewRun(tt.ch, tt.qs)
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			if err != nil {
				return
			}
			if r.Status != challenge.StatusInProgress || len(r.QuestionIDs) != 10 {
				t.Errorf("run = %+v", r)
			}
			if r.Budget != challenge.TimeBudget(tt.qs, tt.ch.Level) {
				t.Errorf("Budget = %v", r.Budget)
			}
		})
	}
}

func TestRunAnswerErrors(t *testing.T) {
	r := newRun(t, 1)
	if _, err := r.Outcome(); !errors.Is(err, challenge.ErrRunNotOver) {
		t.Errorf("Outcome() in progress = %v, want ErrRunNotOver", err)
	}
	if err := r.Answer(true, -time.Second); !errors.Is(err, challenge.ErrTimeBackwards) {
		t.Errorf("negative time = %v, want ErrTimeBackwards", err)
	}
	if err := r.Answer(true, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := r.Answer(true, 4*time.Second); !errors.Is(err, challenge.ErrTimeBackwards) {
		t.Errorf("earlier time = %v, want ErrTimeBackwards", err)
	}
	if err := r.Answer(true, 5*time.Second); err != nil {
		t.Errorf("same time as previous answer = %v", err)
	}
	if err := r.Answer(true, r.Budget); err != nil {
		t.Errorf("answer at exactly the budget = %v", err)
	}
	if err := r.Answer(true, r.Budget+time.Nanosecond); !errors.Is(err, challenge.ErrTimeUp) {
		t.Errorf("late answer = %v, want ErrTimeUp", err)
	}
	if r.Status != challenge.StatusTimedOut || len(r.Answers) != 3 {
		t.Errorf("after late answer: status %s, %d answers", r.Status, len(r.Answers))
	}
	if err := r.Answer(true, r.Budget); !errors.Is(err, challenge.ErrRunOver) {
		t.Errorf("answer after timeout = %v, want ErrRunOver", err)
	}
	if err := r.Timeout(); !errors.Is(err, challenge.ErrRunOver) {
		t.Errorf("second timeout = %v, want ErrRunOver", err)
	}

	done := newRun(t, 1)
	play(t, &done, allRight(10))
	if err := done.Answer(true, 11*time.Second); !errors.Is(err, challenge.ErrRunOver) {
		t.Errorf("answer after completion = %v, want ErrRunOver", err)
	}
	if err := done.Timeout(); !errors.Is(err, challenge.ErrRunOver) {
		t.Errorf("timeout after completion = %v, want ErrRunOver", err)
	}
}

func TestRunCombo(t *testing.T) {
	tests := []struct {
		name    string
		pattern []bool
		want    int
	}{
		{"none", nil, 0},
		{"right", []bool{true}, 1},
		{"wrong breaks", []bool{true, true, false}, 0},
		{"rebuilds", []bool{true, true, false, true, true}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRun(t, 1)
			play(t, &r, tt.pattern)
			if got := r.Combo(); got != tt.want {
				t.Errorf("Combo() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRunOutcome(t *testing.T) {
	tests := []struct {
		name      string
		level     challenge.Level
		pattern   []bool
		timeout   bool
		completed bool
		correct   int
		combo     int
		mult      float64
		xp        int
		rechecks  []string
		flawless  bool
	}{
		{
			name: "level 1 flawless doubles XP", level: 1, pattern: allRight(10),
			completed: true, correct: 10, combo: 10, mult: 2, xp: 60, flawless: true,
		},
		{
			// The product owner's example: wrong on the 10th of 15 leaves
			// answers 11–15, five in a row, so the final Combo is 5 (not 4):
			// multiplier 1 + 5/15 = 1.333…, XP 60 × 20/15 = 80.
			name: "level 2 wrong on the 10th ends on a Combo of 5", level: 2, pattern: allRight(15, 10),
			completed: true, correct: 14, combo: 5, mult: 1 + 5.0/15, xp: 80, rechecks: []string{"q09"},
		},
		{
			name: "late mistake costs the whole Combo", level: 1, pattern: allRight(10, 10),
			completed: true, correct: 9, combo: 0, mult: 1, xp: 30, rechecks: []string{"q09"},
		},
		{
			name: "early mistake costs little", level: 1, pattern: allRight(10, 1),
			completed: true, correct: 9, combo: 9, mult: 1.9, xp: 57, rechecks: []string{"q00"},
		},
		{
			name: "every answer wrong still completes", level: 1, pattern: make([]bool, 10),
			completed: true, correct: 0, combo: 0, mult: 1, xp: 30,
			rechecks: []string{"q00", "q01", "q02", "q03", "q04", "q05", "q06", "q07", "q08", "q09"},
		},
		{
			// 90 × (20+7)/20 = 121.5, rounds up to 122.
			name: "level 3 rounds half up", level: 3, pattern: allRight(20, 13),
			completed: true, correct: 19, combo: 7, mult: 1.35, xp: 122, rechecks: []string{"q12"},
		},
		{
			name: "level 3 flawless", level: 3, pattern: allRight(20),
			completed: true, correct: 20, combo: 20, mult: 2, xp: 180, flawless: true,
		},
		{
			// 4 of 10 answered, a wrong one included: 30 × 4/10 = 12.
			name: "timeout gives partial XP, wrong answers count", level: 1, pattern: []bool{true, false, true, true}, timeout: true,
			correct: 3, mult: 1, xp: 12, rechecks: []string{"q01"},
		},
		{
			// 60 × 7/15 = 28.
			name: "timeout level 2", level: 2, pattern: allRight(7), timeout: true,
			correct: 7, mult: 1, xp: 28,
		},
		{
			name: "timeout with nothing answered", level: 3, timeout: true,
			mult: 1, xp: 0,
		},
		{
			name: "timeout one short of the end is not completed", level: 1, pattern: allRight(9), timeout: true,
			correct: 9, mult: 1, xp: 27,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRun(t, tt.level)
			play(t, &r, tt.pattern)
			if tt.timeout {
				if err := r.Timeout(); err != nil {
					t.Fatal(err)
				}
			}
			o, err := r.Outcome()
			if err != nil {
				t.Fatal(err)
			}
			if o.Completed != tt.completed || o.Correct != tt.correct || o.Combo != tt.combo ||
				o.RunXP != tt.xp || o.Flawless != tt.flawless {
				t.Errorf("Outcome() = %+v", o)
			}
			if math.Abs(o.Multiplier-tt.mult) > 1e-9 {
				t.Errorf("Multiplier = %v, want %v", o.Multiplier, tt.mult)
			}
			if !slices.Equal(o.Rechecks, tt.rechecks) {
				t.Errorf("Rechecks = %v, want %v", o.Rechecks, tt.rechecks)
			}
			if o.Questions != tt.level.Spec().Questions || o.Answered != len(tt.pattern) {
				t.Errorf("Questions/Answered = %d/%d", o.Questions, o.Answered)
			}
			wantLeft := time.Duration(0)
			if tt.completed {
				wantLeft = r.Budget - time.Duration(len(tt.pattern))*time.Second
			}
			if o.TimeLeft != wantLeft {
				t.Errorf("TimeLeft = %v, want %v", o.TimeLeft, wantLeft)
			}
		})
	}
}

func TestRunLateLastAnswerTimesOut(t *testing.T) {
	r := newRun(t, 1)
	play(t, &r, allRight(9))
	if err := r.Answer(true, r.Budget+time.Second); !errors.Is(err, challenge.ErrTimeUp) {
		t.Fatalf("err = %v, want ErrTimeUp", err)
	}
	o, _ := r.Outcome()
	if o.Completed || o.Answered != 9 || o.RunXP != 27 || o.Combo != 0 {
		t.Errorf("Outcome() = %+v", o)
	}
}

func TestXPMath(t *testing.T) {
	tests := []struct {
		base, combo, answered, questions int
		completion, timeout              int
		mult                             float64
	}{
		{30, 10, 10, 10, 60, 30, 2},
		{30, 0, 0, 10, 30, 0, 1},
		{30, 5, 5, 10, 45, 15, 1.5},
		{60, 5, 14, 15, 80, 56, 1 + 5.0/15},
		{60, 1, 1, 15, 64, 4, 1 + 1.0/15},
		{90, 1, 1, 20, 95, 5, 1.05}, // 94.5 and 4.5 round up
		{30, 0, 0, 0, 30, 0, 1},     // degenerate: no questions
	}
	for _, tt := range tests {
		if got := challenge.CompletionXP(tt.base, tt.combo, tt.questions); got != tt.completion {
			t.Errorf("CompletionXP(%d, %d, %d) = %d, want %d", tt.base, tt.combo, tt.questions, got, tt.completion)
		}
		if got := challenge.TimeoutXP(tt.base, tt.answered, tt.questions); got != tt.timeout {
			t.Errorf("TimeoutXP(%d, %d, %d) = %d, want %d", tt.base, tt.answered, tt.questions, got, tt.timeout)
		}
		if got := challenge.Multiplier(tt.combo, tt.questions); math.Abs(got-tt.mult) > 1e-9 {
			t.Errorf("Multiplier(%d, %d) = %v, want %v", tt.combo, tt.questions, got, tt.mult)
		}
	}
}

func TestEarnsImpecavel(t *testing.T) {
	tests := []struct {
		name string
		o    challenge.Outcome
		want bool
	}{
		{"level 3 flawless", challenge.Outcome{Challenge: timed(3), Completed: true, Flawless: true}, true},
		{"level 2 flawless", challenge.Outcome{Challenge: timed(2), Completed: true, Flawless: true}, false},
		{"level 3 one wrong", challenge.Outcome{Challenge: timed(3), Completed: true}, false},
		{"level 3 timeout", challenge.Outcome{Challenge: timed(3), Flawless: true}, false},
	}
	for _, tt := range tests {
		if got := challenge.EarnsImpecavel(tt.o); got != tt.want {
			t.Errorf("%s: EarnsImpecavel() = %v, want %v", tt.name, got, tt.want)
		}
	}
	r := newRun(t, 3)
	play(t, &r, allRight(20))
	o, _ := r.Outcome()
	if !challenge.EarnsImpecavel(o) {
		t.Error("a played flawless level 3 does not earn Impecável")
	}
}

func TestRunRoundTripsAsJSON(t *testing.T) {
	r := newRun(t, 1)
	play(t, &r, allRight(4, 2))
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var back challenge.Run
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	play(t, &back, nil)
	if err := back.Answer(true, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if back.Combo() != 3 || len(back.Answers) != 5 {
		t.Errorf("resumed run = %+v", back)
	}
}
