package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

// ErrInvalidReport is returned by ReportQuestion for an unknown reason.
var ErrInvalidReport = errors.New("workspace: unknown Question Report reason")

// ErrReported is returned by Answer for a Question the user reported: it is
// skipped, not answered.
var ErrReported = errors.New("workspace: the Question was reported and skipped")

// ReportQuestion records a Question Report on the Question at position pos
// of a block: the user flags it as flawed instead of answering it.
//
// The Question is skipped. No answer is recorded, so the Claim's FSRS
// schedule is untouched and the Claim stays due: the plan still lists it,
// and the next block asks it again with another Question (the reported one
// is excluded from the Claim's pool at once). The block advances to the next
// position, a skipped position counting as resolved; when the last position
// is resolved the block completes, earning XP only if at least one Question
// was really answered (a skip does not count). The Report counts as Question Feedback evidence (Clarity for
// ambiguous, gives_answer_away and missing_context; Relevance for
// irrelevant), and starts the rewrite of the Question in the background.
//
// Reporting a position already reported returns the block unchanged.
//
// A Question can also be reported after it was answered, from its
// Correction: the answer keeps its verdict, so the schedule, XP, combo and
// Rereads stay as they were, the block does not advance and only the
// Question is excluded and rewritten. Reporting a Question that is already
// reported, or was already replaced, changes nothing, so it is rewritten
// once.
func (w *Workspace) ReportQuestion(ctx context.Context, blockID string, pos int, reason questions.ReportReason, comment string) (ReviewBlock, error) {
	if !reason.Valid() {
		return ReviewBlock{}, fmt.Errorf("reason %q: %w", reason, ErrInvalidReport)
	}
	rb, err := w.reportQuestion(ctx, blockID, pos, reason, comment)
	if err != nil {
		return rb, err
	}
	w.kickRewrites()
	return rb, nil
}

func (w *Workspace) reportQuestion(ctx context.Context, blockID string, pos int, reason questions.ReportReason, comment string) (ReviewBlock, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	rb, err := w.Block(ctx, blockID)
	if err != nil {
		return rb, err
	}
	if pos < 0 || pos >= len(rb.Items) {
		return rb, fmt.Errorf("block %s position %d: %w", blockID, pos, ErrUnknownBlock)
	}
	item := rb.Items[pos]
	if rb.Answers[pos] != nil {
		if rb.Questions[pos].Excluded() {
			return rb, nil
		}
		if _, err := record(ctx, w, questions.ReportedKind, questions.Reported{
			BlockID: blockID, Position: pos, ClaimID: item.ClaimID, QuestionID: item.QuestionID, Reason: reason, Comment: comment,
		}); err != nil {
			return rb, err
		}
		return w.Block(ctx, blockID)
	}
	if rb.IsSkipped(pos) {
		return rb, nil
	}
	if _, err := record(ctx, w, questions.ReportedKind, questions.Reported{
		BlockID: blockID, Position: pos, ClaimID: item.ClaimID, QuestionID: item.QuestionID, Reason: reason, Comment: comment,
	}); err != nil {
		return rb, err
	}
	if rb.Resolved()+1 == len(rb.Items) {
		xp := 0
		if rb.Real() > 0 {
			xp = blockXP(rb.Block)
		}
		if _, err := record(ctx, w, review.BlockCompletedKind, review.BlockCompleted{BlockID: blockID, Day: string(w.rv.today()), XP: xp}); err != nil {
			return rb, err
		}
		if rb.Kind == review.BlockDaily && rb.Day == w.rv.today() && rb.Real() > 0 {
			if err := w.noteReviewCleared(ctx, rb.Day); err != nil {
				return rb, err
			}
		}
	}
	return w.Block(ctx, blockID)
}

// rewriter runs the rewrite of reported Questions in the background: one
// run at a time, started by a Report, by opening the Workspace (so the
// rewrites that failed, or were cut short by closing the app, are retried)
// and by RetryRewrites.
type rewriter struct {
	// runMu serializes runs, so two Reports on one Question can never be
	// rewritten twice.
	runMu sync.Mutex

	mu      sync.Mutex
	running bool
	again   bool
	closed  bool
	cancel  context.CancelFunc
	ctx     context.Context
	wg      sync.WaitGroup
	log     *slog.Logger

	// outcomes are the last finished or failed rewrites, numbered by seq,
	// for RewriteProgress. They live in memory: the pending ones are in
	// the projection, and a failure is retried on the next run anyway.
	seq      int
	outcomes []rewriteOutcome
	now      func() time.Time
}

// maxOutcomes bounds the outcomes kept for RewriteProgress.
const maxOutcomes = 50

type rewriteOutcome struct {
	seq int
	ok  bool
	at  time.Time
}

// note records that a rewrite finished (ok) or failed.
func (r *rewriter) note(ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	r.outcomes = append(r.outcomes, rewriteOutcome{seq: r.seq, ok: ok, at: r.now()})
	if len(r.outcomes) > maxOutcomes {
		r.outcomes = r.outcomes[len(r.outcomes)-maxOutcomes:]
	}
}

// RewriteProgress is what the page needs to follow the background rewrite
// of reported Questions.
type RewriteProgress struct {
	// Pending is how many reported Questions still wait for their rewrite.
	Pending int
	// Running is true while the rewrite job is working or about to.
	Running bool
	// Seq numbers the outcomes so far; pass it back as since to read only
	// the newer ones.
	Seq int
	// Done and Failed count the rewrites that finished or failed after
	// since; LastDone and LastFailed say when the latest of each happened
	// (zero when none, in that window).
	Done, Failed         int
	LastDone, LastFailed time.Time
}

// RewriteProgress reports the state of the background rewrite and the
// outcomes after the cursor since (0 for all that are still kept). A
// Workspace without the rewrite job reports nothing pending and not running.
func (w *Workspace) RewriteProgress(ctx context.Context, since int) (RewriteProgress, error) {
	var p RewriteProgress
	if w.rw == nil {
		return p, nil
	}
	pending, err := projection.PendingRewrites(ctx, w.cache.DB())
	if err != nil {
		return p, err
	}
	p.Pending = len(pending)
	r := w.rw
	r.mu.Lock()
	defer r.mu.Unlock()
	p.Running, p.Seq = r.running, r.seq
	for _, o := range r.outcomes {
		if o.seq <= since {
			continue
		}
		if o.ok {
			p.Done++
			p.LastDone = o.at
		} else {
			p.Failed++
			p.LastFailed = o.at
		}
	}
	return p, nil
}

func newRewriter(log *slog.Logger) *rewriter {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &rewriter{ctx: ctx, cancel: cancel, log: log, now: time.Now}
}

func (r *rewriter) kick(w *Workspace) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if r.running {
		r.again = true
		return
	}
	r.running = true
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		for {
			if _, err := w.RewriteReports(r.ctx); err != nil && r.ctx.Err() == nil {
				r.log.Warn("rewrite reported questions", "err", err)
			}
			r.mu.Lock()
			if !r.again || r.closed {
				r.running, r.again = false, false
				r.mu.Unlock()
				return
			}
			r.again = false
			r.mu.Unlock()
		}
	}()
}

func (r *rewriter) stop() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.cancel()
	r.wg.Wait()
}

func (w *Workspace) kickRewrites() {
	if w.rw != nil && w.rv.cfg.NewGenerator != nil {
		w.rw.kick(w)
	}
}

// RetryRewrites starts another run of the rewrite job in the background,
// for example after the settings changed or a failure was fixed.
func (w *Workspace) RetryRewrites() { w.kickRewrites() }

// RewriteReports rewrites every reported Question still waiting for it and
// returns how many it replaced or retired. For each one it asks the LLM for
// a new version from the same Claim, given the old Question and the reasons
// and comments of its Reports. Only when the new Question exists is the old
// one Retired (reason RemovedReplaced), in a single event that also adds the
// new one to the pool, linked to the old.
//
// A Question the LLM cannot rewrite (derived formats, Link items) is Retired
// at once with RemovedReported. When a rewrite fails, the old Question stays
// excluded from sessions but not Retired, and the next run tries again; the
// run goes on with the others and returns the failures joined. A failure
// that affects every call (no key, Budget, network) ends the run.
func (w *Workspace) RewriteReports(ctx context.Context) (done int, err error) {
	if w.rw == nil {
		return 0, nil
	}
	w.rw.runMu.Lock()
	defer w.rw.runMu.Unlock()
	pending, err := projection.PendingRewrites(ctx, w.cache.DB())
	if err != nil {
		return 0, err
	}
	// settled marks the Questions whose outcome was noted or that need no
	// rewrite; a run cut short by an error notes a failure for the rest.
	settled := map[string]bool{}
	defer func() {
		if err == nil || ctx.Err() != nil {
			return
		}
		for _, p := range pending {
			if !settled[p.Question.ID] {
				w.rw.note(false)
			}
		}
	}()
	var (
		errs   []error
		makeG  = w.rv.cfg.NewGenerator
		claims = func(id string) (projection.ClaimRow, bool, error) { return projection.ClaimByID(ctx, w.cache.DB(), id) }
	)
	for _, p := range pending {
		old := p.Question
		if links.IsItemID(old.ClaimID) || !questions.Rewritable(old.Question) {
			if _, err := record(ctx, w, questions.RetiredKind, questions.Retired{QuestionID: old.ID, Reason: questions.RemovedReported}); err != nil {
				return done, errors.Join(append(errs, err)...)
			}
			settled[old.ID] = true
			done++
			continue
		}
		row, ok, err := claims(old.ClaimID)
		if err != nil {
			return done, errors.Join(append(errs, err)...)
		}
		if !ok || row.Inactive {
			// The Claim is gone (or Retired): its Questions go with it.
			settled[old.ID] = true
			continue
		}
		if makeG == nil {
			return done, ErrReviewOff
		}
		g, err := makeG(ctx)
		if err != nil {
			return done, errors.Join(append(errs, err)...)
		}
		g.LLM = w.recordingLLM(g.LLM)
		g.Language = w.appLang(ctx)
		nq, err := g.Rewrite(ctx, row.Claim, old.Question, p.Reports)
		if err != nil {
			if ctx.Err() != nil || pausesQueue(err) {
				return done, errors.Join(append(errs, err)...)
			}
			errs = append(errs, fmt.Errorf("rewrite question %s: %w", old.ID, err))
			settled[old.ID] = true
			w.rw.note(false)
			continue
		}
		pool, err := projection.QuestionPool(ctx, w.cache.DB(), old.ClaimID)
		if err != nil {
			return done, errors.Join(append(errs, err)...)
		}
		if inPool(pool, nq.ID) {
			// The model wrote a Question the pool has (or had) already.
			errs = append(errs, fmt.Errorf("rewrite question %s: the new Question is already in the pool", old.ID))
			settled[old.ID] = true
			w.rw.note(false)
			continue
		}
		if _, err := record(ctx, w, questions.RewrittenKind, questions.Rewritten{OldID: old.ID, New: nq}); err != nil {
			return done, errors.Join(append(errs, err)...)
		}
		settled[old.ID] = true
		w.rw.note(true)
		done++
	}
	return done, errors.Join(errs...)
}
