package challenge_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
)

func TestResumeReplaysTheRecordedAnswers(t *testing.T) {
	live := newRun(t, challenge.Level1)
	play(t, &live, allRight(10, 4)[:6])

	resumed, err := challenge.Resume(live.Challenge, live.QuestionIDs, live.Budget, live.Answers)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Status != challenge.StatusInProgress || len(resumed.Answers) != 6 || resumed.Combo() != live.Combo() {
		t.Fatalf("resumed = %+v", resumed)
	}
	// The resumed run goes on exactly like the live one.
	play2 := func(r *challenge.Run) challenge.Outcome {
		for i := 6; i < 10; i++ {
			if err := r.Answer(true, time.Duration(i+1)*time.Second); err != nil {
				t.Fatal(err)
			}
		}
		o, err := r.Outcome()
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	a, b := play2(&live), play2(&resumed)
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Errorf("resumed outcome %s != live %s", jb, ja)
	}
}

func TestResumeCompletesAFullRun(t *testing.T) {
	live := newRun(t, challenge.Level1)
	play(t, &live, allRight(10))
	r, err := challenge.Resume(live.Challenge, live.QuestionIDs, live.Budget, live.Answers)
	if err != nil || r.Status != challenge.StatusCompleted {
		t.Fatalf("status = %s, err = %v", r.Status, err)
	}
}

func TestResumeRejectsInconsistentRecords(t *testing.T) {
	live := newRun(t, challenge.Level1)
	play(t, &live, allRight(10))
	cases := map[string]struct {
		ids     []string
		answers []challenge.Answer
		want    error
	}{
		"no questions":         {ids: nil, want: challenge.ErrWrongDraw},
		"wrong question":       {ids: live.QuestionIDs, answers: []challenge.Answer{{QuestionID: "other", Correct: true, At: time.Second}}, want: challenge.ErrWrongDraw},
		"late answer":          {ids: live.QuestionIDs, answers: []challenge.Answer{{Correct: true, At: live.Budget + time.Second}}, want: challenge.ErrTimeUp},
		"answer after the end": {ids: live.QuestionIDs[:1], answers: []challenge.Answer{{Correct: true, At: time.Second}, {Correct: true, At: 2 * time.Second}}, want: challenge.ErrRunOver},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := challenge.Resume(live.Challenge, c.ids, live.Budget, c.answers); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
	if _, err := challenge.Resume(challenge.Challenge{}, live.QuestionIDs, live.Budget, nil); !errors.Is(err, challenge.ErrInvalidChallenge) {
		t.Errorf("invalid challenge: %v", err)
	}
}

func TestRemaining(t *testing.T) {
	r := newRun(t, challenge.Level1)
	if got := r.Remaining(0); got != r.Budget {
		t.Errorf("at the start: %v", got)
	}
	if got := r.Remaining(r.Budget); got != 0 {
		t.Errorf("on the edge: %v", got)
	}
	if got := r.Remaining(r.Budget + time.Minute); got != 0 {
		t.Errorf("late: %v", got)
	}
}
