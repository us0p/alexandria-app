package workspace_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// choiceOf returns the index of the right option of q as the run shows it.
func choiceOf(t *testing.T, q questions.Stored) int {
	t.Helper()
	i := slices.Index(q.Options, q.Answer)
	if i < 0 {
		t.Fatalf("answer %q is not among the options %v", q.Answer, q.Options)
	}
	return i
}

func distractorEvents(t *testing.T, e *reviewEnv) []questions.ClozeDistractors {
	t.Helper()
	b, err := eventlog.ReadAll(e.root)
	if err != nil {
		t.Fatal(err)
	}
	var out []questions.ClozeDistractors
	for _, ev := range b.Events {
		if d, ok, err := questions.DistractorsKind.Decode(ev); err != nil {
			t.Fatal(err)
		} else if ok {
			out = append(out, d)
		}
	}
	return out
}

func TestChallengeClozeOffersFourWordsAndStoresTheDistractors(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	r := e.startChallenge(challenge.Level1)

	clozes := 0
	for i, q := range r.Questions {
		if q.Format != questions.FormatCloze {
			continue
		}
		clozes++
		if len(q.Options) != 4 {
			t.Fatalf("question %d: cloze offers %v, want four words", i, q.Options)
		}
		right := choiceOf(t, q)
		if q.Correct != right {
			t.Errorf("question %d: Correct = %d, the answer is option %d", i, q.Correct, right)
		}
		seen := map[string]bool{}
		for _, o := range q.Options {
			if seen[strings.ToLower(o)] || strings.Contains(q.Prompt, o) && o != q.Answer {
				t.Errorf("question %d: option %q repeats or already shows in the prompt %q", i, o, q.Prompt)
			}
			seen[strings.ToLower(o)] = true
		}
		// The pool keeps the distractors: the stored Question has none of
		// its own, but its three words are recorded next to it.
		stored, _, err := projection.QuestionByID(t.Context(), workspace.ProjectionDB(e.w), q.ID)
		if err != nil || len(stored.Options) != 0 {
			t.Fatalf("question %d: the stored cloze changed: %+v %v", i, stored.Options, err)
		}
		words, err := projection.ClozeDistractors(t.Context(), workspace.ProjectionDB(e.w), q.ID, q.Language)
		if err != nil || len(words) != 3 {
			t.Fatalf("question %d: stored distractors = %v, %v", i, words, err)
		}
		for _, w := range words {
			if !slices.Contains(q.Options, w) {
				t.Errorf("question %d: stored word %q is not offered in %v", i, w, q.Options)
			}
		}
	}
	if clozes == 0 {
		t.Fatal("the run asked no cloze")
	}
	if got := distractorEvents(t, e); len(got) != clozes {
		t.Errorf("%d question.distractors_added events for %d clozes", len(got), clozes)
	}

	// Later runs reuse the stored words: no event is written twice.
	e.play(r, time.Second)
	e.play(e.startChallenge(challenge.Level1), time.Second)
	seen := map[string]bool{}
	for _, d := range distractorEvents(t, e) {
		key := d.QuestionID + "/" + string(d.Language)
		if seen[key] {
			t.Errorf("distractors of %s recorded twice", key)
		}
		seen[key] = true
	}
}

func TestChallengeShufflesOptionsAndChecksTheAnswerAgainstThem(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	r := e.startChallenge(challenge.Level1)

	// A reload shows the same order, and the stored Question is untouched.
	again, err := e.w.ChallengeRun(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	moved, optioned := 0, 0
	for i, q := range r.Questions {
		if !slices.Equal(q.Options, again.Questions[i].Options) || q.Correct != again.Questions[i].Correct {
			t.Fatalf("question %d changed on reload: %v/%d then %v/%d", i, q.Options, q.Correct, again.Questions[i].Options, again.Questions[i].Correct)
		}
		if len(q.Options) == 0 {
			continue
		}
		optioned++
		stored, _, err := projection.QuestionByID(t.Context(), workspace.ProjectionDB(e.w), q.ID)
		if err != nil {
			t.Fatal(err)
		}
		if q.Format == questions.FormatMultipleChoice {
			if !slices.Equal(slices.Sorted(slices.Values(stored.Options)), slices.Sorted(slices.Values(q.Options))) || stored.Options[stored.Correct] != q.Options[q.Correct] {
				t.Errorf("question %d: shuffled %v/%d from stored %v/%d", i, q.Options, q.Correct, stored.Options, stored.Correct)
			}
			if !slices.Equal(stored.Options, q.Options) {
				moved++
			}
		} else if q.Options[0] != q.Answer {
			moved++ // a cloze is stored with no options at all
		}
	}
	if optioned < 5 || moved == 0 {
		t.Errorf("%d questions with options, %d in another order than stored", optioned, moved)
	}

	// Answering by the position of the right word in what was shown is
	// right, in every format.
	for pos := r.Next(); pos >= 0; pos = r.Next() {
		q := r.Questions[pos]
		resp := right(q)
		if len(q.Options) > 0 {
			resp = questions.Response{Choice: choiceOf(t, q)}
		}
		e.clock.advance(time.Second)
		if r, err = e.w.AnswerChallenge(t.Context(), r.ID, pos, resp); err != nil {
			t.Fatal(err)
		}
	}
	if o := r.Outcome; o == nil || !o.Flawless || !o.Clears() || r.Reward.Coins != challenge.FirstCompletionCoins {
		t.Fatalf("answering by what was shown: %+v %+v", r.Outcome, r.Reward)
	}
}

func TestChallengeAnswerUsesTheShuffledMapping(t *testing.T) {
	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	r := e.startChallenge(challenge.Level1)
	// Find a question whose shown order differs from its stored one, then
	// answer with the stored (unshuffled) index of the right option.
	for pos, q := range r.Questions {
		if q.Format != questions.FormatMultipleChoice {
			continue
		}
		stored, _, err := projection.QuestionByID(t.Context(), workspace.ProjectionDB(e.w), q.ID)
		if err != nil || stored.Correct == q.Correct {
			continue
		}
		// Play the earlier Questions right, then answer pos by the stored index.
		for p := 0; p < pos; p++ {
			e.clock.advance(time.Second)
			if r, err = e.w.AnswerChallenge(t.Context(), r.ID, p, right(r.Questions[p])); err != nil {
				t.Fatal(err)
			}
		}
		e.clock.advance(time.Second)
		if r, err = e.w.AnswerChallenge(t.Context(), r.ID, pos, questions.Response{Choice: stored.Correct}); err != nil {
			t.Fatal(err)
		}
		if a := r.Answers[pos]; a.Correct || a.Response != q.Options[stored.Correct] {
			t.Errorf("answer by the stored index = %+v, want wrong, recorded as %q", a, q.Options[stored.Correct])
		}
		return
	}
	t.Skip("no multiple choice question was shuffled away from its stored order in this draw")
}

func TestChallengeClozeFallsBackToTrueFalseWithoutWordsToOffer(t *testing.T) {
	old := factAdjectives
	factAdjectives = []string{"verdadeiro"} // every Claim of the Topic says the same words
	t.Cleanup(func() { factAdjectives = old })

	e := newChallengeEnv(t, 10)
	e.review(10, allCorrect)
	r := e.startChallenge(challenge.Level1)
	if len(r.Items) != 10 {
		t.Fatalf("run = %+v", r.ChallengeRun)
	}
	for i, q := range r.Questions {
		if q.Format == questions.FormatCloze {
			t.Errorf("question %d is a cloze with %v, which the Topic's words cannot fill", i, q.Options)
		}
	}
	if n := len(distractorEvents(t, e)); n != 0 {
		t.Errorf("%d distractor events with nothing to offer", n)
	}
	// The run is still playable end to end.
	if r = e.play(r, time.Second); !r.Outcome.Clears() {
		t.Errorf("outcome = %+v", r.Outcome)
	}
}
