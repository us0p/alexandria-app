package workspace_test

import (
	"errors"
	"testing"

	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func (e *reviewEnv) rereadCount() int {
	e.t.Helper()
	days, err := e.w.Rereads(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	n := 0
	for _, d := range days {
		n += len(d.Items)
	}
	return n
}

func TestSkipIsAWrongAnswerWithoutAModelCall(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	b := e.start()
	_, _, before := e.llm.counts()

	c, err := e.w.Skip(t.Context(), b.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	a := c.Answer
	if !a.Skipped || a.Verdict != review.Wrong || a.Answer != "" || a.Explanation != "" || a.Model != "" || a.Usage.Total != 0 {
		t.Errorf("skip = %+v", a)
	}
	if c.Question.Answer == "" || c.Claim.Quote == "" || c.Claim.NotePath != "a.md" {
		t.Errorf("the Correction must carry the expected answer and the passage: %+v", c)
	}
	if _, _, after := e.llm.counts(); after != before {
		t.Errorf("a skip called the model %d times", after-before)
	}

	// Scheduled like a wrong answer: the same card a real wrong answer gets.
	skipped, _ := e.w.ClaimCard(t.Context(), b.Items[0].ClaimID)
	wrong, err := e.w.Answer(t.Context(), b.ID, 1, "não sei")
	if err != nil || wrong.Answer.Verdict != review.Wrong || wrong.Answer.Skipped {
		t.Fatalf("wrong answer = %+v, %v", wrong.Answer, err)
	}
	other, _ := e.w.ClaimCard(t.Context(), b.Items[1].ClaimID)
	if skipped.Reps != 1 || skipped.Due != other.Due || skipped.Stability != other.Stability || skipped.Difficulty != other.Difficulty {
		t.Errorf("a skip must schedule like a wrong answer: %+v vs %+v", skipped, other)
	}

	// Skipping again returns the stored skip, and a skip cannot be disputed.
	if again, err := e.w.Skip(t.Context(), b.ID, 0); err != nil || again.Answer.ID != a.ID {
		t.Errorf("skipping twice: %v", err)
	}
	if d, err := e.w.Dispute(t.Context(), a.ID, "motivo", false); err != nil || d.Answer.Disputed {
		t.Errorf("dispute of a skip: %+v %v", d.Answer, err)
	}
}

func TestSkipAddsAReread(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	b := e.start()
	if e.rereadCount() != 0 {
		t.Fatal("rereads before the skip")
	}
	if _, err := e.w.Skip(t.Context(), b.ID, 0); err != nil {
		t.Fatal(err)
	}
	days, _ := e.w.Rereads(t.Context())
	if e.rereadCount() != 1 || days[0].Items[0].NotePath != "a.md" || days[0].Items[0].Verdict != review.Wrong {
		t.Errorf("rereads = %+v", days)
	}
}

func TestSkipOfAnAnsweredOrReportedPosition(t *testing.T) {
	e := newReviewEnv(t, 3, map[string]int{"a.md": 3})
	failingRewrites(e)
	b := e.start()
	ans, err := e.w.Answer(t.Context(), b.ID, 0, "certo")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.w.Skip(t.Context(), b.ID, 0); err != nil || got.Answer.ID != ans.Answer.ID || got.Answer.Skipped {
		t.Errorf("skip of an answered position: %+v %v", got.Answer, err)
	}
	if _, err := e.w.ReportQuestion(t.Context(), b.ID, 1, questions.ReasonAmbiguous, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.w.Skip(t.Context(), b.ID, 1); !errors.Is(err, workspace.ErrReported) {
		t.Errorf("skip of a reported position: %v", err)
	}
	if _, err := e.w.Skip(t.Context(), b.ID, 9); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("skip out of range: %v", err)
	}
	if _, err := e.w.Skip(t.Context(), "nope", 0); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("skip in an unknown block: %v", err)
	}
}

// A skip closes its position, but a block with no real answer earns nothing
// and does not count for the Streak or the Missions.
func TestBlocksWithSkipsCountOnlyWithARealAnswer(t *testing.T) {
	const (
		answer = "a"
		skip   = "s"
		report = "r"
	)
	tests := []struct {
		name       string
		plan       []string
		wantXP     int
		wantStreak int
		wantBlocks int
	}{
		{"all skipped", []string{skip, skip}, 0, 0, 0},
		{"skipped and reported", []string{skip, report}, 0, 0, 0},
		{"mixed: answer then skip", []string{answer, skip}, 20, 1, 1},
		{"mixed: skip then answer", []string{skip, answer}, 20, 1, 1},
		{"mixed: report, skip and answer", []string{report, skip, answer}, 20, 1, 1},
		{"all answered", []string{answer, answer}, 20, 1, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReviewEnv(t, len(tt.plan), map[string]int{"a.md": len(tt.plan)})
			failingRewrites(e)
			e.missions()
			b := e.start()
			for i, what := range tt.plan {
				var err error
				switch what {
				case answer:
					_, err = e.w.Answer(t.Context(), b.ID, i, "certo")
				case skip:
					_, err = e.w.Skip(t.Context(), b.ID, i)
				case report:
					_, err = e.w.ReportQuestion(t.Context(), b.ID, i, questions.ReasonIrrelevant, "")
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			got, err := e.w.Block(t.Context(), b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Completed || got.XP != tt.wantXP || got.Next() != -1 {
				t.Errorf("block = %+v, want closed with %d XP", got.Block, tt.wantXP)
			}
			td := e.today()
			if td.Streak.Days != tt.wantStreak || td.BlocksToday != tt.wantBlocks || td.XPToday != tt.wantXP || td.Open != nil {
				t.Errorf("today = streak %+v, %d blocks, %d XP, open %v", td.Streak, td.BlocksToday, td.XPToday, td.Open)
			}
		})
	}
}

func TestSkipSurvivesARebuild(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	b := e.start()
	for i := range b.Items {
		if _, err := e.w.Skip(t.Context(), b.ID, i); err != nil {
			t.Fatal(err)
		}
	}
	e.reopen()
	got, err := e.w.Block(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Real() != 0 || got.Answered() != 2 || !got.Answers[0].Skipped || got.XP != 0 || e.today().BlocksToday != 0 {
		t.Errorf("after reopen: %+v", got.Block)
	}
}
