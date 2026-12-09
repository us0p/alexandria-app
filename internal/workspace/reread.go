package workspace

import (
	"context"
	"errors"
	"fmt"

	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
)

// ErrUnknownReread is returned for a Reread list item that is not open
// (marked already, cleared by a correct answer, or its Note is gone).
var ErrUnknownReread = errors.New("workspace: unknown reread")

// answeredReread records what an answer means for the Reread list. A wrong
// or partial answer adds a Reread for the passage the Question is about (a
// Question about a Link adds one for each of its two Notes). A correct one
// clears the Claim's open Rereads, when it has any: the same Claim answered
// correctly in either kind of session clears them. The caller holds the
// lock of its session.
func (w *Workspace) answeredReread(ctx context.Context, src reread.Source, claimID, questionID, response, explanation string, verdict review.Verdict) error {
	db := w.cache.DB()
	if verdict == review.Correct {
		open, err := projection.HasOpenReread(ctx, db, claimID)
		if err != nil || !open {
			return err
		}
		by := reread.ClearedReview
		if src.Kind == reread.SourceChallenge {
			by = reread.ClearedChallenge
		}
		_, err = record(ctx, w, reread.ClearedKind, reread.Cleared{By: by, ClaimID: claimID})
		return err
	}
	base := reread.Added{
		Source: src, QuestionID: questionID, ClaimID: claimID, Verdict: verdict,
		Response: response, Explanation: explanation, Day: string(w.rv.today()),
	}
	if q, ok, err := projection.QuestionByID(ctx, db, questionID); err != nil {
		return err
	} else if ok {
		base.Prompt, base.Expected = q.Prompt, q.Answer
	}
	var targets []reread.Added
	if links.IsItemID(claimID) {
		l, err := linkOf(ctx, db, claimID)
		if err != nil || l == nil {
			return err
		}
		for _, p := range []string{l.Source, l.Target} {
			t := base
			t.NotePath = p
			targets = append(targets, t)
		}
	} else {
		row, ok, err := projection.ClaimByID(ctx, db, claimID)
		if err != nil || !ok {
			return err
		}
		t := base
		t.NotePath, t.Section, t.StartLine, t.EndLine = row.NotePath, row.Section, row.StartLine, row.EndLine
		targets = append(targets, t)
	}
	for _, t := range targets {
		if _, err := record(ctx, w, reread.AddedKind, t); err != nil {
			return err
		}
	}
	return nil
}

// Rereads returns the Reread list: the open Rereads merged by Note section
// and grouped by the local day each item first arrived, newest first.
func (w *Workspace) Rereads(ctx context.Context) ([]projection.RereadDay, error) {
	return projection.RereadList(ctx, w.cache.DB())
}

// RereadsOfNote returns the open Reread items of a Note, each with the
// Question prompts and answers behind it, for the reader.
func (w *Workspace) RereadsOfNote(ctx context.Context, notePath string) ([]projection.RereadItem, error) {
	items, err := projection.RereadsOfNote(ctx, w.cache.DB(), notePath)
	if err != nil {
		return nil, err
	}
	for i := range items {
		for j := range items[i].Rereads {
			if err := w.fillRereadAnswer(ctx, &items[i].Rereads[j]); err != nil {
				return nil, err
			}
		}
	}
	return items, nil
}

// fillRereadAnswer completes a Reread for display, so Rereads recorded
// before the expected answer and explanation were kept show them too. The
// expected answer is the Question's as shown in the App Language (the
// recorded one stays as the fallback when the Question is gone); a missing
// explanation is the one of the latest attempt at the Question, none when
// that attempt was a skip.
func (w *Workspace) fillRereadAnswer(ctx context.Context, r *reread.Record) error {
	if r.QuestionID == "" {
		return nil
	}
	if q, ok, err := w.questionByID(ctx, r.QuestionID); err != nil {
		return err
	} else if ok && q.Answer != "" {
		r.Expected = q.Answer
	}
	if r.Explanation != "" {
		return nil
	}
	var err error
	r.Explanation, err = projection.LastExplanation(ctx, w.cache.DB(), r.QuestionID)
	return err
}

// MarkReread clears every Reread merged into a list item: the user read the
// passage again. Marking an item that is not open returns ErrUnknownReread.
func (w *Workspace) MarkReread(ctx context.Context, itemID string) error {
	it, ok, err := projection.RereadItemByID(ctx, w.cache.DB(), itemID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("reread %s: %w", itemID, ErrUnknownReread)
	}
	_, err = record(ctx, w, reread.ClearedKind, reread.Cleared{By: reread.ClearedMarked, RereadIDs: it.IDs()})
	return err
}
