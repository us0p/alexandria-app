package workspace

import (
	"context"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
)

// shownQuestion returns a Question of a run as the run shows it (M12):
// a cloze offered as four word choices, and the options of a multiple
// choice or a cloze shuffled with the run's seed. The order depends only
// on the seed and the Question, so a reload keeps it, and the stored
// Question is not changed. Answers are checked against this Question, so
// Correct and Options always agree with what was on screen. A Question
// purged with its Claim comes back empty.
func (w *Workspace) shownQuestion(ctx context.Context, seed uint64, id string) (questions.Stored, error) {
	q, ok, err := w.questionByID(ctx, id)
	if err != nil || !ok {
		return q, err
	}
	if q.Format == questions.FormatCloze && len(q.Options) == 0 {
		words, err := projection.ClozeDistractors(ctx, w.cache.DB(), q.ID, q.Language)
		if err != nil {
			return q, err
		}
		q.Question = questions.WithChoices(q.Question, words)
	}
	if (q.Format == questions.FormatMultipleChoice || q.Format == questions.FormatCloze) && len(q.Options) > 1 {
		q.Options, q.Correct = challenge.ShuffleOptions(seed, q.ID, q.Options, q.Correct)
	}
	return q, nil
}

// prepareClozeChoices gives each cloze Question drawn for a Timed Challenge
// its three wrong words, before the clock starts. The words come from the
// question pool when an earlier run stored them. Otherwise they are
// derived from the other Claims of the Topic (questions.DeriveClozeDistractors,
// no LLM, so a failing LLM still leaves a playable run) and stored with a
// question.distractors_added event, so the pool keeps them and the choices
// are the same in every later run. A cloze that finds fewer than three
// words (a Topic with almost no text) is swapped for a true/false Question
// of the same Claim, or dropped, which makes the draw try another Claim.
func (w *Workspace) prepareClozeChoices(ctx context.Context, ch challenge.Challenge, lang applang.Language, qs []*questions.Question) error {
	db := w.cache.DB()
	var topicTexts, allTexts []string
	for i, q := range qs {
		if q == nil || q.Format != questions.FormatCloze || len(q.Options) > 0 {
			continue
		}
		have, err := projection.ClozeDistractors(ctx, db, q.ID, q.Language)
		if err != nil {
			return err
		}
		if len(have) >= questions.ClozeDistractorCount {
			continue
		}
		if topicTexts == nil {
			if topicTexts, err = projection.TopicClaimTexts(ctx, db, ch.Topic); err != nil {
				return err
			}
		}
		words := questions.DeriveClozeDistractors(q.Answer, q.Prompt, topicTexts, questions.ClozeDistractorCount)
		if len(words) < questions.ClozeDistractorCount {
			if allTexts == nil {
				if allTexts, err = projection.TopicClaimTexts(ctx, db, ""); err != nil {
					return err
				}
			}
			words = questions.DeriveClozeDistractors(q.Answer, q.Prompt, append(append([]string{}, topicTexts...), allTexts...), questions.ClozeDistractorCount)
		}
		if len(words) >= questions.ClozeDistractorCount {
			if _, err := record(ctx, w, questions.DistractorsKind, questions.ClozeDistractors{QuestionID: q.ID, Language: q.Language, Words: words}); err != nil {
				return err
			}
			continue
		}
		qs[i] = w.trueFalseInstead(ctx, ch.Topic, lang, q.ClaimID)
	}
	return nil
}

// trueFalseInstead returns a true/false Question of a Claim, shown in lang,
// or nil when none can be made.
func (w *Workspace) trueFalseInstead(ctx context.Context, topic string, lang applang.Language, claimID string) *questions.Question {
	w.rv.mu.Lock()
	got, err := w.questionsFor(ctx, []QuestionRequest{{ClaimID: claimID, Format: questions.FormatTrueFalse, Topic: topic}})
	w.rv.mu.Unlock()
	if err != nil || len(got) != 1 || got[0] == nil || !challengeFormat(got[0].Format).AutoChecked() {
		return nil
	}
	one := []*questions.Question{got[0]}
	_ = w.translateBest(ctx, nil, []string{got[0].ID})
	if err := w.showQuestions(ctx, lang, one); err != nil {
		return nil
	}
	return one[0]
}
