package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/us0p/alexandria-app/internal/focus"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

// ErrNothingToStudy is returned when a Focus Session has nothing to draw:
// the selection holds no due, seen or new item.
var ErrNothingToStudy = errors.New("workspace: nothing to draw for a focus session")

// ErrInvalidSessionSize is returned for a Focus Session size other than
// review.SessionSizes.
var ErrInvalidSessionSize = errors.New("workspace: a focus session has 10, 20 or 30 questions")

// Focus returns the Focus saved in the Library; the same on every device.
// An empty Focus filters nothing.
func (w *Workspace) Focus(ctx context.Context) (focus.Focus, error) {
	return projection.CurrentFocus(ctx, w.cache.DB())
}

// SetFocus saves the Focus (the last one recorded wins on every device).
// An empty Focus clears it. Setting the Focus already saved changes
// nothing. The due items outside the Focus stay due and untouched.
func (w *Workspace) SetFocus(ctx context.Context, f focus.Focus) error {
	f = f.Normalize()
	cur, err := w.Focus(ctx)
	if err != nil {
		return err
	}
	if cur.Equal(f) {
		return nil
	}
	_, err = record(ctx, w, focus.SetKind, focus.Set{Focus: f})
	return err
}

// FocusCounts says what the Focus does to the Daily Review.
type FocusCounts struct {
	// Focus is the saved Focus.
	Focus focus.Focus
	// Due counts the due and Recheck items inside the Focus: what the
	// Daily Review asks today. New counts the new items it brings in.
	Due, New int
	// Outside counts what the Daily Review would ask outside the Focus
	// (due, Recheck and new items): it waits until the Focus is cleared or
	// the items come into it.
	Outside int
}

// In is everything the Daily Review asks inside the Focus today: due items,
// Rechecks and new items. It matches "Para hoje" on the Daily Review card.
func (c FocusCounts) In() int { return c.Due + c.New }

// FocusCounts returns the items of today's plan inside and outside the saved Focus.
func (w *Workspace) FocusCounts(ctx context.Context) (FocusCounts, error) {
	f, err := w.Focus(ctx)
	if err != nil {
		return FocusCounts{}, err
	}
	keep, err := w.focusKeep(ctx, f)
	if err != nil {
		return FocusCounts{}, err
	}
	today := w.rv.today()
	all, _, _, err := w.planWith(ctx, today, nil)
	if err != nil {
		return FocusCounts{}, err
	}
	in, _, _, err := w.planWith(ctx, today, keep)
	if err != nil {
		return FocusCounts{}, err
	}
	out := FocusCounts{Focus: f}
	for _, it := range in {
		if it.Kind == review.KindNew {
			out.New++
		} else {
			out.Due++
		}
	}
	for _, it := range all {
		if keep != nil && !keep(it.ClaimID) {
			out.Outside++
		}
	}
	return out, nil
}

// focusKeep returns the predicate of the items inside f: a Claim whose Note
// is a focused Note or in a focused Topic, a Link item with either Note so.
// An empty Focus gives nil: every item is inside.
func (w *Workspace) focusKeep(ctx context.Context, f focus.Focus) (func(string) bool, error) {
	if f.Empty() {
		return nil, nil
	}
	db := w.cache.DB()
	notes, err := projection.CurrentNotes(ctx, db)
	if err != nil {
		return nil, err
	}
	topics := make(map[string][]string, len(notes))
	for _, n := range notes {
		topics[n.Path] = n.Topics
	}
	paths, err := projection.ItemNotes(ctx, db)
	if err != nil {
		return nil, err
	}
	topicsOf := func(p string) []string { return topics[p] }
	return func(id string) bool { return f.CoversItem(paths[id], topicsOf) }, nil
}

// sessionDraw draws a Focus Session over a selection (empty: the whole
// Library).
func (w *Workspace) sessionDraw(ctx context.Context, sel focus.Focus, size int) (review.SessionDraw, error) {
	if !review.ValidSessionSize(size) {
		return review.SessionDraw{}, fmt.Errorf("%w: %d", ErrInvalidSessionSize, size)
	}
	keep, err := w.focusKeep(ctx, sel.Normalize())
	if err != nil {
		return review.SessionDraw{}, err
	}
	db := w.cache.DB()
	cards, err := projection.ReviewCards(ctx, db)
	if err != nil {
		return review.SessionDraw{}, err
	}
	queue, err := projection.ReviewQueue(ctx, db)
	if err != nil {
		return review.SessionDraw{}, err
	}
	lp, err := w.linkPlan(ctx, w.rv.today())
	if err != nil {
		return review.SessionDraw{}, err
	}
	in := review.SessionInput{
		End:      w.rv.today().End(w.rv.cfg.Location),
		Now:      w.rv.now(),
		Size:     size,
		InReview: append(slices.Clone(cards), lp.cards...),
		Queue:    append(slices.Clone(queue), lp.queue...),
	}
	if keep != nil {
		in.InReview = slices.DeleteFunc(in.InReview, func(c review.InReview) bool { return !keep(c.ClaimID) })
		in.Queue = slices.DeleteFunc(in.Queue, func(id string) bool { return !keep(id) })
	}
	return review.DrawSession(in), nil
}

// PreviewFocusSession shows what a Focus Session of size 10, 20 or 30 over
// the selection would hold, without starting it: what the selection has
// (SessionDraw.DueAvailable, SeenAvailable and NewAvailable) and what the
// session would take of each. An empty selection is the whole Library; pass
// the saved Focus (Focus) to study it.
func (w *Workspace) PreviewFocusSession(ctx context.Context, selection focus.Focus, size int) (review.SessionDraw, error) {
	return w.sessionDraw(ctx, selection, size)
}

// OpenFocusSession returns the Focus Session in progress, if any.
func (w *Workspace) OpenFocusSession(ctx context.Context) (ReviewBlock, bool, error) {
	b, ok, err := projection.OpenFocusSession(ctx, w.cache.DB())
	if err != nil || !ok {
		return ReviewBlock{}, false, err
	}
	rb, err := w.Block(ctx, b.ID)
	return rb, err == nil, err
}

// StartFocusSession resumes the Focus Session in progress, or starts one of
// size 10, 20 or 30 over the selection (an empty one is the whole Library).
// It draws due items first, then the already-seen items with the weakest
// retention, then new ones outside the daily limit (see review.DrawSession).
// Questions come from each Claim's pool or are generated, and are translated
// to the App Language, like the Daily Review's. The session is a block of
// kind "focus": it is answered, skipped and reported with the same Answer,
// Skip and ReportQuestion calls as a Daily Review block, and Block returns
// it. It fails with ErrNothingToStudy when the selection holds nothing to
// draw.
func (w *Workspace) StartFocusSession(ctx context.Context, selection focus.Focus, size int) (ReviewBlock, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	if rb, ok, err := w.OpenFocusSession(ctx); err != nil || ok {
		if err != nil {
			return rb, err
		}
		return w.resumeBlock(ctx, rb)
	}
	draw, err := w.sessionDraw(ctx, selection, size)
	if err != nil {
		return ReviewBlock{}, err
	}
	if len(draw.Items) == 0 {
		return ReviewBlock{}, ErrNothingToStudy
	}
	return w.startBlock(ctx, review.BlockStarted{Day: string(w.rv.today()), Kind: review.BlockFocus, Size: size}, draw.Items)
}

// resumeBlock returns an open block, translated to the App Language when it
// was opened before the language changed.
func (w *Workspace) resumeBlock(ctx context.Context, rb ReviewBlock) (ReviewBlock, error) {
	terr := w.translateBest(ctx, itemClaims(rb.Block), itemQuestions(rb.Block))
	rb, err := w.Block(ctx, rb.ID)
	rb.TranslationErr = terr
	return rb, err
}
