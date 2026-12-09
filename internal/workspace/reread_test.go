package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func (e *reviewEnv) rereads() []projection.RereadDay {
	e.t.Helper()
	days, err := e.w.Rereads(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return days
}

// openCount is how many Rereads are open, merged or not.
func (e *reviewEnv) openCount() int {
	n := 0
	for _, d := range e.rereads() {
		for _, it := range d.Items {
			n += it.Count
		}
	}
	return n
}

func TestRereadsFromTheDailyReviewMergeAndAreMarked(t *testing.T) {
	e := newChallengeEnv(t, 10)
	b := e.start()
	cs := e.answerAll(b, func(i int) string {
		switch i {
		case 0:
			return "errado"
		case 1:
			return "meio certo"
		}
		return "certo"
	})
	if cs[0].Answer.Verdict != review.Wrong || cs[1].Answer.Verdict != review.Partial {
		t.Fatalf("verdicts = %v %v", cs[0].Answer.Verdict, cs[1].Answer.Verdict)
	}

	days := e.rereads()
	if len(days) != 1 || len(days[0].Items) != 1 || days[0].Day != "2026-11-02" {
		t.Fatalf("list = %+v", days)
	}
	it := days[0].Items[0]
	if it.NotePath != "a.md" || it.Section != "a.md" || it.Count != 2 || it.Verdict != review.Wrong || it.NoteTitle == "" || it.StartLine == 0 || it.EndLine < it.StartLine {
		t.Fatalf("item = %+v", it)
	}
	if len(it.Sources) != 1 || it.Sources[0] != (reread.Source{Kind: reread.SourceReview}) {
		t.Errorf("sources = %+v", it.Sources)
	}

	// The reader gets the Question and the user's answer behind each.
	of, err := e.w.RereadsOfNote(t.Context(), "a.md")
	if err != nil || len(of) != 1 || len(of[0].Rereads) != 2 {
		t.Fatalf("of note = %+v, %v", of, err)
	}
	byQuestion := map[string]reread.Record{}
	for _, r := range of[0].Rereads {
		byQuestion[r.QuestionID] = r
	}
	for i, response := range []string{"errado", "meio certo"} {
		r, ok := byQuestion[cs[i].Question.ID]
		if !ok || r.Prompt != cs[i].Question.Prompt || r.Response != response || r.Verdict != cs[i].Answer.Verdict {
			t.Errorf("reread of answer %d = %+v", i, r)
		}
		if r.Expected != cs[i].Question.Answer || r.Explanation != cs[i].Answer.Explanation || r.Explanation == "" {
			t.Errorf("reread %d expected %q (want %q), explanation %q (want %q)", i, r.Expected, cs[i].Question.Answer, r.Explanation, cs[i].Answer.Explanation)
		}
	}
	if other, _ := e.w.RereadsOfNote(t.Context(), "nope.md"); len(other) != 0 {
		t.Errorf("another Note has %+v", other)
	}

	// Marking the item clears both merged Rereads.
	if err := e.w.MarkReread(t.Context(), it.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.openCount(); n != 0 {
		t.Errorf("%d open after marking", n)
	}
	if err := e.w.MarkReread(t.Context(), it.ID); !errors.Is(err, workspace.ErrUnknownReread) {
		t.Errorf("marking twice: %v", err)
	}
}

func TestACorrectOrDisputedAnswerClearsTheClaimsRereads(t *testing.T) {
	for _, tc := range []struct {
		name  string
		clear func(e *reviewEnv, c workspace.Correction)
	}{
		{"disputing the Correction", func(e *reviewEnv, c workspace.Correction) {
			if _, err := e.w.Dispute(e.t.Context(), c.Answer.ID, "motivo", false); err != nil {
				e.t.Fatal(err)
			}
		}},
		{"a correct answer in a later Daily Review", func(e *reviewEnv, c workspace.Correction) {
			for range 14 {
				e.nextDay()
				b, err := e.w.StartBlock(e.t.Context())
				if err != nil {
					continue
				}
				found := false
				for _, it := range b.Items {
					found = found || it.ClaimID == c.Answer.ClaimID
				}
				e.answerAll(b, allCorrect)
				if found {
					return
				}
			}
			e.t.Fatal("the Claim never came back in a Daily Review")
		}},
		{"a correct answer in a Challenge", func(e *reviewEnv, _ workspace.Correction) {
			r := e.startChallenge(challenge.Level1)
			e.play(r, time.Second)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newChallengeEnv(t, 10)
			b := e.start()
			cs := e.answerAll(b, func(i int) string {
				if i == 0 {
					return "errado"
				}
				return "certo"
			})
			if n := e.openCount(); n != 1 {
				t.Fatalf("open after a wrong answer = %d", n)
			}
			tc.clear(e, cs[0])
			if n := e.openCount(); n != 0 {
				t.Errorf("%d Rereads still open", n)
			}
		})
	}
}

func TestChallengeWrongAnswersAddRereadsWithTheirSource(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	if n := e.openCount(); n != 0 {
		t.Fatalf("correct answers added %d Rereads", n)
	}
	r := e.startChallenge(challenge.Level1)
	e.play(r, time.Second, 0, 2)

	days := e.rereads()
	if len(days) != 1 || len(days[0].Items) != 1 {
		t.Fatalf("list = %+v", days)
	}
	it := days[0].Items[0]
	want := reread.Source{Kind: reread.SourceChallenge, Topic: "t", Level: 1}
	if it.Count != 2 || it.Verdict != review.Wrong || len(it.Sources) != 1 || it.Sources[0] != want {
		t.Fatalf("item = %+v", it)
	}
	if of, _ := e.w.RereadsOfNote(t.Context(), "a.md"); len(of) != 1 || of[0].Rereads[0].Prompt == "" || of[0].Rereads[0].Response == "" {
		t.Errorf("reader lookup = %+v", of)
	}

	// Answering the same Claims right in another run clears them; the
	// Challenge never touches the Daily Review's schedule.
	e.play(e.startChallenge(challenge.Level1), time.Second)
	if n := e.openCount(); n != 0 {
		t.Errorf("%d Rereads open after the Claims were answered right", n)
	}
}

func TestLinkQuestionsAddARereadForEachNote(t *testing.T) {
	e := newLinkEnv(t, 5, 2, 3)
	b := e.start()
	pos := -1
	for i, l := range b.Links {
		if l != nil {
			pos = i
			break
		}
	}
	if pos < 0 {
		t.Fatal("no Link question in the block")
	}
	l := b.Links[pos]
	c, err := e.w.Answer(t.Context(), b.ID, pos, "não sei")
	if err != nil || c.Answer.Verdict != review.Wrong {
		t.Fatalf("answer = %+v, %v", c.Answer, err)
	}
	for _, p := range []string{l.Source, l.Target} {
		of, err := e.w.RereadsOfNote(t.Context(), p)
		if err != nil || len(of) != 1 || of[0].Count != 1 || of[0].Rereads[0].ClaimID != l.ID || of[0].Rereads[0].Prompt != b.Questions[pos].Prompt {
			t.Errorf("%s: %+v, %v", p, of, err)
		}
	}
	if n := e.openCount(); n != 2 {
		t.Errorf("open = %d, want one per Note", n)
	}
	if _, err := e.w.Dispute(t.Context(), c.Answer.ID, "motivo", false); err != nil {
		t.Fatal(err)
	}
	if n := e.openCount(); n != 0 {
		t.Errorf("%d open after the dispute", n)
	}
}

func TestRereadsGroupByLocalDayAcrossMidnightAndDropRemovedNotes(t *testing.T) {
	e := newReviewEnv(t, 10, map[string]int{"a.md": 5, "b.md": 5})
	b := e.start()
	e.clock.advance(13*time.Hour + 50*time.Minute) // 23:50
	missed := map[string]bool{}
	for i := range b.Items {
		note := b.Claims[i].NotePath
		answer := "certo"
		if !missed[note] {
			answer, missed[note] = "errado", true
			if len(missed) == 2 {
				e.clock.advance(20 * time.Minute) // 00:10 on the next day
			}
		}
		if _, err := e.w.Answer(t.Context(), b.ID, i, answer); err != nil {
			t.Fatal(err)
		}
	}
	days := e.rereads()
	if len(days) != 2 || days[0].Day != "2026-11-03" || days[1].Day != "2026-11-02" || len(days[0].Items) != 1 || len(days[1].Items) != 1 {
		t.Fatalf("days = %+v", days)
	}
	first, second := days[1].Items[0], days[0].Items[0]
	if first.NotePath == second.NotePath || !first.FirstAt.Before(second.FirstAt) {
		t.Errorf("items = %+v / %+v", first, second)
	}

	// The Note goes away: its Reread disappears from the list.
	if err := os.Remove(filepath.Join(e.root, second.NotePath)); err != nil {
		t.Fatal(err)
	}
	e.rescan()
	days = e.rereads()
	if len(days) != 1 || days[0].Items[0].NotePath != first.NotePath {
		t.Errorf("after removing %s: %+v", second.NotePath, days)
	}
}

func TestRereadsRecordedWithoutExpectedAnswerOrExplanationStillShowThem(t *testing.T) {
	e := newChallengeEnv(t, 10)
	b := e.start()
	cs := e.answerAll(b, func(int) string { return "errado" })
	c := cs[0]
	// A Reread as an older version wrote it: no expected answer, no explanation.
	old := reread.Added{
		Source: reread.Source{Kind: reread.SourceReview}, QuestionID: c.Question.ID, ClaimID: c.Answer.ClaimID,
		NotePath: "a.md", Section: "legacy", StartLine: 1, EndLine: 1, Verdict: review.Wrong, Prompt: "OLD", Response: "x", Day: "2026-11-02",
	}
	if err := workspace.RecordReread(t.Context(), e.w, old); err != nil {
		t.Fatal(err)
	}
	of, err := e.w.RereadsOfNote(t.Context(), "a.md")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range of {
		for _, r := range it.Rereads {
			if r.Prompt != "OLD" {
				continue
			}
			found = true
			if r.Expected != c.Question.Answer || r.Explanation != c.Answer.Explanation || r.Explanation == "" {
				t.Errorf("old reread = expected %q (want %q), explanation %q (want %q)", r.Expected, c.Question.Answer, r.Explanation, c.Answer.Explanation)
			}
		}
	}
	if !found {
		t.Fatal("old-style reread not listed")
	}
}
