package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/progress"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/translation"
)

// ReviewConfig sets up Questions and the Daily Review. Its zero value
// leaves them off: the dashboard shows what is due, but no block starts.
type ReviewConfig struct {
	// NewGenerator builds a Question Generator from the current settings.
	NewGenerator func(ctx context.Context) (questions.Generator, error)
	// NewCorrector builds a Corrector from the current settings.
	NewCorrector func(ctx context.Context) (review.Corrector, error)
	// NewClaimsPerDay returns the daily intake of new Claims; nil or a
	// value below 1 means DefaultNewClaimsPerDay.
	NewClaimsPerDay func() int
	// Location decides the day boundary (local midnight); nil is
	// time.Local.
	Location *time.Location
	// NewLinksPerDay returns the daily intake of new Link items (M8); nil
	// or a value below 1 means DefaultNewLinksPerDay.
	NewLinksPerDay func() int
	// Freezer protects missed days in the Streak; nil uses the Streak
	// Freezes the log says were consumed (projection.Economy).
	Freezer progress.Freezer
	// Log reports the failures of the background rewrite of reported
	// Questions; nil discards them.
	Log *slog.Logger
	// NewTranslator builds a Translator from the current settings. Nil
	// leaves Translations off: items show in the language they were
	// written in.
	NewTranslator func(ctx context.Context) (translation.Translator, error)
}

// DefaultNewClaimsPerDay is the intake when the settings give none.
const DefaultNewClaimsPerDay = 10

// reviewer is the Daily Review side of a Workspace.
type reviewer struct {
	cfg   ReviewConfig
	clock eventlog.Clock
	// mu serializes the review operations, so two clicks cannot start two
	// blocks or answer one Question twice.
	mu sync.Mutex
}

func newReviewer(cfg Config) *reviewer {
	r := &reviewer{cfg: cfg.Review, clock: cfg.Clock}
	if r.clock == nil {
		r.clock = eventlog.SystemClock{}
	}
	if r.cfg.Location == nil {
		r.cfg.Location = time.Local
	}
	return r
}

func (r *reviewer) now() time.Time { return r.clock.Now() }

func (r *reviewer) today() review.Day { return review.DayOf(r.now(), r.cfg.Location) }

func (r *reviewer) newPerDay() int {
	if r.cfg.NewClaimsPerDay == nil {
		return DefaultNewClaimsPerDay
	}
	if n := r.cfg.NewClaimsPerDay(); n > 0 {
		return n
	}
	return DefaultNewClaimsPerDay
}

// ErrReviewOff is returned when no LLM is set up for Questions and
// Corrections.
var ErrReviewOff = &llm.Error{Kind: llm.KindNotConfigured, Message: "a Daily Review está desligada", Code: llm.CodeReviewOff}

// ErrNothingDue is returned by StartBlock when nothing is due today.
var ErrNothingDue = errors.New("workspace: nothing due today")

// ErrUnknownBlock is returned for a block, position or answer that does not
// exist.
var ErrUnknownBlock = errors.New("workspace: no such block or answer")

// ReviewToday is the "Hoje" dashboard's view of the Daily Review.
type ReviewToday struct {
	// Enabled is true when Questions and Corrections are set up.
	Enabled bool
	Day     review.Day
	// Due counts the Questions still to answer today, and Blocks the
	// blocks they make (the open block counts as one).
	Due    int
	Blocks int
	New    int
	// Rechecks counts the Claims a Recheck brought in.
	Rechecks int
	// Open is the block in progress, if any.
	Open *projection.Block
	// Queue counts the Claims waiting to enter review after today.
	Queue       int
	BlocksToday int
	// XPToday and XPTotal count the XP of Daily Review blocks and of
	// Challenges.
	XPToday int
	XPTotal int
	// Coins is the Coin balance.
	Coins  int
	Streak progress.Streak
	// Freezes counts the Streak Freezes held.
	Freezes  int
	InReview int
	Mature   int
	// NewLinks counts the Link items entering review today (their own
	// intake, NewLinksPerDay), LinksInReview the Link items in review and
	// LinksMature the Mature ones among them (M8).
	NewLinks      int
	LinksInReview int
	LinksMature   int
}

// plan builds today's Daily Review, limited to the saved Focus when there is
// one. The queue it returns is the one the plan draws new Claims from.
func (w *Workspace) plan(ctx context.Context, today review.Day) ([]review.Item, []review.InReview, []string, error) {
	f, err := projection.CurrentFocus(ctx, w.cache.DB())
	if err != nil {
		return nil, nil, nil, err
	}
	keep, err := w.focusKeep(ctx, f)
	if err != nil {
		return nil, nil, nil, err
	}
	return w.planWith(ctx, today, keep)
}

// planWith builds the Daily Review of a day over the items keep accepts
// (nil accepts every item).
func (w *Workspace) planWith(ctx context.Context, today review.Day, keep func(string) bool) ([]review.Item, []review.InReview, []string, error) {
	db := w.cache.DB()
	cards, err := projection.ReviewCards(ctx, db)
	if err != nil {
		return nil, nil, nil, err
	}
	rechecks, err := projection.OpenRechecks(ctx, db)
	if err != nil {
		return nil, nil, nil, err
	}
	queue, err := projection.ReviewQueue(ctx, db)
	if err != nil {
		return nil, nil, nil, err
	}
	introduced, err := projection.IntroducedOn(ctx, db, today)
	if err != nil {
		return nil, nil, nil, err
	}
	ids := make([]string, 0, len(rechecks))
	for _, r := range rechecks {
		ids = append(ids, r.ClaimID)
	}
	lp, err := w.linkPlan(ctx, today)
	if err != nil {
		return nil, nil, nil, err
	}
	plan := review.Plan(review.PlanInput{
		End:                  today.End(w.rv.cfg.Location),
		InReview:             append(slices.Clone(cards), lp.cards...),
		Rechecks:             append(ids, lp.rechecks...),
		Queue:                queue,
		IntroducedToday:      introduced,
		NewPerDay:            w.rv.newPerDay(),
		LinkQueue:            lp.queue,
		LinksIntroducedToday: lp.introduced,
		NewLinksPerDay:       w.rv.newLinksPerDay(),
		Keep:                 keep,
	})
	if keep != nil {
		queue = slices.DeleteFunc(slices.Clone(queue), func(id string) bool { return !keep(id) })
	}
	return plan, cards, queue, nil
}

// ReviewToday summarizes today's Daily Review, XP and Streak.
func (w *Workspace) ReviewToday(ctx context.Context) (ReviewToday, error) {
	today := w.rv.today()
	plan, cards, queue, err := w.plan(ctx, today)
	if err != nil {
		return ReviewToday{}, err
	}
	db := w.cache.DB()
	t := ReviewToday{
		Enabled:  w.rv.cfg.NewGenerator != nil && w.rv.cfg.NewCorrector != nil,
		Day:      today,
		Due:      len(plan),
		InReview: len(cards),
	}
	for _, c := range cards {
		if review.Mature(c.Card) {
			t.Mature++
		}
	}
	for _, it := range plan {
		switch {
		case it.Kind == review.KindNew && links.IsItemID(it.ClaimID):
			t.NewLinks++
		case it.Kind == review.KindNew:
			t.New++
		case it.Kind == review.KindRecheck:
			t.Rechecks++
		}
	}
	if err := w.linkTotals(ctx, &t); err != nil {
		return t, err
	}
	t.Queue = len(queue) - t.New
	open, ok, err := projection.OpenBlock(ctx, db, today)
	if err != nil {
		return t, err
	}
	inOpen := 0
	if ok && open.Next() >= 0 {
		t.Open = &open
		planned := map[string]bool{}
		for _, it := range plan {
			planned[it.ClaimID] = true
		}
		for i, it := range open.Items {
			if open.Answers[i] == nil && !open.IsSkipped(i) && planned[it.ClaimID] {
				inOpen++
			}
		}
		t.Blocks = 1
	}
	t.Blocks += review.Blocks(len(plan) - inOpen)
	totals, err := projection.TotalsOn(ctx, db, today)
	if err != nil {
		return t, err
	}
	t.BlocksToday, t.XPToday = totals.BlocksCompleted, totals.XP
	if t.XPTotal, err = projection.TotalXP(ctx, db); err != nil {
		return t, err
	}
	challengeXP, err := projection.ChallengeXPOn(ctx, db, string(today))
	if err != nil {
		return t, err
	}
	challengeTotal, err := projection.ChallengeXPTotal(ctx, db)
	if err != nil {
		return t, err
	}
	t.XPToday, t.XPTotal = t.XPToday+challengeXP, t.XPTotal+challengeTotal
	if t.Coins, err = projection.CoinBalance(ctx, db); err != nil {
		return t, err
	}
	t.Streak, t.Freezes, err = w.streak(ctx, today, len(plan) > 0)
	return t, err
}

// dayFacts answers the Streak's questions from the cache: the days with a
// completed exercise, and whether today has anything due.
type dayFacts struct {
	dueToday  bool
	today     review.Day
	completed map[review.Day]bool
}

func (f *dayFacts) Completed(d review.Day) bool { return f.completed[d] }

// AnythingDue is asked about today only; a past day is judged by what was
// done on it.
func (f *dayFacts) AnythingDue(d review.Day) bool { return d == f.today && f.dueToday }

// streak returns the Streak and the Streak Freezes held.
func (w *Workspace) streak(ctx context.Context, today review.Day, dueToday bool) (progress.Streak, int, error) {
	completed, first, err := projection.CompletedDays(ctx, w.cache.DB())
	if err != nil {
		return progress.Streak{}, 0, err
	}
	facts := &dayFacts{today: today, dueToday: dueToday, completed: completed}
	freezer, held := w.rv.cfg.Freezer, 0
	if freezer == nil {
		set, n, err := w.freezes(ctx, today, facts)
		if err != nil {
			return progress.Streak{}, 0, err
		}
		freezer, held = set, n
	}
	s := progress.ComputeStreak(today, first, facts, freezer)
	return s, held, nil
}

// ReviewBlock is a block with the Questions and Claims of its items.
type ReviewBlock struct {
	projection.Block
	Questions []questions.Stored // aligned with Items
	Claims    []claims.Claim     // aligned with Items
	// Links is aligned with Items: the Link item of an item about a Link
	// (M8), nil for a Claim.
	Links []*projection.LinkItem
	// NoteTitles is aligned with Items: the title of the Note of a Claim
	// item, "" for a Link item.
	NoteTitles []string
	// Origins is aligned with Items: the Note title and Topic of the item's
	// Claim, so the Question screen can say where the Question comes from.
	// The zero value for a Link item (its Notes are in Links).
	Origins []projection.NoteOrigin
	// Rewrites is aligned with Items: for a rewritten Question not answered
	// yet, its previous version and the reasons it was rewritten; nil
	// otherwise. The Question screen shows the "Reescrita" chip from it.
	Rewrites []*projection.RewriteOrigin
	// TranslationErr is why some Questions or Claims of a block being
	// prepared are shown in the language they were written in instead of
	// the App Language (no Budget left, no LLM); nil when none is.
	TranslationErr error
}

// Block returns a block of the Daily Review.
func (w *Workspace) Block(ctx context.Context, id string) (ReviewBlock, error) {
	db := w.cache.DB()
	b, ok, err := projection.BlockByID(ctx, db, id)
	if err != nil {
		return ReviewBlock{}, err
	}
	if !ok {
		return ReviewBlock{}, fmt.Errorf("block %s: %w", id, ErrUnknownBlock)
	}
	rb := ReviewBlock{Block: b, Questions: make([]questions.Stored, len(b.Items)), Claims: make([]claims.Claim, len(b.Items)), Links: make([]*projection.LinkItem, len(b.Items)), NoteTitles: make([]string, len(b.Items)), Origins: make([]projection.NoteOrigin, len(b.Items)), Rewrites: make([]*projection.RewriteOrigin, len(b.Items))}
	for i, it := range b.Items {
		if rb.Questions[i], _, err = w.questionByID(ctx, it.QuestionID); err != nil {
			return rb, err
		}
		if q := rb.Questions[i]; q.Replaces != "" && q.Uses == 0 && b.Answers[i] == nil {
			o, ok, err := projection.RewriteOriginOf(ctx, db, q.ID)
			if err != nil {
				return rb, err
			}
			if ok {
				if _, err := projection.LocalizeQuestion(ctx, db, &o.Previous, w.appLang(ctx)); err != nil {
					return rb, err
				}
				rb.Rewrites[i] = &o
			}
		}
		if links.IsItemID(it.ClaimID) {
			if rb.Links[i], err = linkOf(ctx, db, it.ClaimID); err != nil {
				return rb, err
			}
			continue
		}
		row, _, err := projection.ClaimByID(ctx, db, it.ClaimID)
		if err != nil {
			return rb, err
		}
		rb.Claims[i] = row.Claim
		if rb.Origins[i], err = projection.NoteOriginOf(ctx, db, row.NotePath); err != nil {
			return rb, err
		}
		rb.NoteTitles[i] = rb.Origins[i].Title
		if _, err := projection.LocalizeClaim(ctx, db, &rb.Claims[i], w.appLang(ctx)); err != nil {
			return rb, err
		}
	}
	return rb, nil
}

// OpenBlock returns today's block in progress, if any.
func (w *Workspace) OpenBlock(ctx context.Context) (ReviewBlock, bool, error) {
	b, ok, err := projection.OpenBlock(ctx, w.cache.DB(), w.rv.today())
	if err != nil || !ok {
		return ReviewBlock{}, false, err
	}
	rb, err := w.Block(ctx, b.ID)
	return rb, err == nil, err
}

// StartBlock resumes today's block in progress or starts the next one: the
// next BlockSize Questions due, each taken from its Claim's pool or
// generated when the pool has none of the tier needed. It fails with
// ErrNothingDue when nothing is due.
func (w *Workspace) StartBlock(ctx context.Context) (ReviewBlock, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	if rb, ok, err := w.OpenBlock(ctx); err != nil || ok {
		if err != nil {
			return rb, err
		}
		// A block opened before the App Language changed is translated now.
		return w.resumeBlock(ctx, rb)
	}
	today := w.rv.today()
	plan, _, _, err := w.plan(ctx, today)
	if err != nil {
		return ReviewBlock{}, err
	}
	if len(plan) == 0 {
		return ReviewBlock{}, ErrNothingDue
	}
	return w.startBlock(ctx, review.BlockStarted{Day: string(today)}, review.NextBlock(plan))
}

// startBlock prepares and records a block of the items next: it takes each
// Question from its Claim's pool or generates it, translates them to the App
// Language and records the block. started holds the block's day, kind and
// size; its items are filled here. The caller holds w.rv.mu.
func (w *Workspace) startBlock(ctx context.Context, started review.BlockStarted, next []review.Item) (ReviewBlock, error) {
	db := w.cache.DB()
	rechecks, err := projection.OpenRechecks(ctx, db)
	if err != nil {
		return ReviewBlock{}, err
	}
	flagged := map[string]string{}
	for _, r := range rechecks {
		flagged[r.ClaimID] = r.QuestionID
	}
	reqs := make([]QuestionRequest, len(next))
	for i, it := range next {
		reqs[i] = QuestionRequest{ClaimID: it.ClaimID, Format: questions.FormatOpen, Prefer: flagged[it.ClaimID]}
	}
	qs, err := w.questionsFor(ctx, reqs)
	if err != nil {
		return ReviewBlock{}, err
	}
	for i, it := range next {
		if qs[i] == nil {
			// No usable Question came back for this Claim; it stays due
			// and is tried again in the next block.
			continue
		}
		started.Items = append(started.Items, review.BlockItem{ClaimID: it.ClaimID, QuestionID: qs[i].ID, Kind: it.Kind, Recheck: it.Recheck})
	}
	if len(started.Items) == 0 {
		return ReviewBlock{}, &llm.Error{Kind: llm.KindInvalidResponse, Message: "nenhuma pergunta utilizável foi gerada", Code: llm.CodeNoUsableQuestion}
	}
	// The block's Questions and their Claims are translated to the App
	// Language in one batched call, before the block is shown.
	terr := w.translateBest(ctx, itemClaims(projection.Block{Items: started.Items}), itemQuestions(projection.Block{Items: started.Items}))
	e, err := record(ctx, w, review.BlockStartedKind, started)
	if err != nil {
		return ReviewBlock{}, err
	}
	rb, err := w.Block(ctx, e.ID)
	rb.TranslationErr = terr
	return rb, err
}

// itemClaims and itemQuestions list the Claim and Question ids of a block's
// items.
func itemClaims(b projection.Block) []string {
	ids := make([]string, len(b.Items))
	for i, it := range b.Items {
		ids[i] = it.ClaimID
	}
	return ids
}

func itemQuestions(b projection.Block) []string {
	ids := make([]string, len(b.Items))
	for i, it := range b.Items {
		ids[i] = it.QuestionID
	}
	return ids
}

// record appends one event and projects it.
func record[T any](ctx context.Context, w *Workspace, k eventlog.Kind[T], payload T) (eventlog.Event, error) {
	d, err := k.Draft(payload)
	if err != nil {
		return eventlog.Event{}, err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	e, err := w.log.Append(d)
	if err != nil {
		return e, fmt.Errorf("record %s: %w", k.Type(), err)
	}
	if _, err := w.cache.CatchUp(ctx); err != nil {
		return e, fmt.Errorf("project %s: %w", k.Type(), err)
	}
	return e, nil
}

// Correction is an answered Question with its Correction, for display.
type Correction struct {
	Answer   projection.AnswerRecord
	Question questions.Stored
	Claim    claims.Claim
	Block    projection.Block
	// Link is the Link item of an answer about a Link (M8), or nil.
	Link *projection.LinkItem
}

// Answer corrects the answer to the Question at position pos of a block
// and records it. Answering the last Question completes the block and earns
// its XP (unless every other position was skipped or reported, see Skip). Answering a Question already answered returns its Correction.
func (w *Workspace) Answer(ctx context.Context, blockID string, pos int, text string) (Correction, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	rb, err := w.Block(ctx, blockID)
	if err != nil {
		return Correction{}, err
	}
	if pos < 0 || pos >= len(rb.Items) {
		return Correction{}, fmt.Errorf("block %s position %d: %w", blockID, pos, ErrUnknownBlock)
	}
	if a := rb.Answers[pos]; a != nil {
		return w.Correction(ctx, a.ID)
	}
	if rb.IsSkipped(pos) {
		return Correction{}, ErrReported
	}
	if w.rv.cfg.NewCorrector == nil {
		return Correction{}, ErrReviewOff
	}
	corrector, err := w.rv.cfg.NewCorrector(ctx)
	if err != nil {
		return Correction{}, err
	}
	corrector.LLM = w.recordingLLM(corrector.LLM)
	item, q, c := rb.Items[pos], rb.Questions[pos], rb.Claims[pos]
	in := review.CorrectionInput{Claim: c.Text, Source: c.Quote, Question: q.Prompt, Expected: q.Answer, Answer: text, Language: w.appLang(ctx)}
	if in.Disputes, err = projection.DisputeReasons(ctx, w.cache.DB(), item.QuestionID); err != nil {
		return Correction{}, err
	}
	if l := rb.Links[pos]; l != nil {
		// A Question about a Link is corrected against the relation, the
		// lines around the Link and both Notes' Claims.
		in.Claim = l.Subject().Statement()
		if in.Source, err = w.linkCorrectionSource(ctx, *l); err != nil {
			return Correction{}, err
		}
	}
	corr, err := corrector.Correct(ctx, in)
	if err != nil {
		return Correction{}, err
	}
	e, err := record(ctx, w, review.AnsweredKind, review.Answered{
		BlockID: blockID, Position: pos, ClaimID: item.ClaimID, QuestionID: item.QuestionID, Kind: item.Kind,
		Answer: text, Verdict: corr.Verdict, Explanation: corr.Explanation,
		PromptVersion: corr.PromptVersion, Model: corr.Model, Usage: corr.Usage,
	})
	if err != nil {
		return Correction{}, err
	}
	if err := w.answeredReread(ctx, reread.Source{Kind: reread.SourceReview}, item.ClaimID, item.QuestionID, text, corr.Explanation, corr.Verdict); err != nil {
		return Correction{}, err
	}
	if err := w.completeIfResolved(ctx, rb, true); err != nil {
		return Correction{}, err
	}
	return w.Correction(ctx, e.ID)
}

// completeIfResolved closes the block when the position just resolved was
// its last one. realAnswer says the position was really answered (not
// skipped with "Pular"); the block earns its XP, and counts for the Streak
// and the Missions, only when at least one position was. rb is the block
// before the position was resolved. The caller holds w.rv.mu.
func (w *Workspace) completeIfResolved(ctx context.Context, rb ReviewBlock, realAnswer bool) error {
	if rb.Resolved()+1 != len(rb.Items) {
		return nil
	}
	counts := rb.Real() > 0 || realAnswer
	xp := 0
	if counts {
		xp = blockXP(rb.Block)
	}
	if _, err := record(ctx, w, review.BlockCompletedKind, review.BlockCompleted{BlockID: rb.ID, Day: string(w.rv.today()), XP: xp}); err != nil {
		return err
	}
	if counts && rb.Kind == review.BlockDaily && rb.Day == w.rv.today() {
		return w.noteReviewCleared(ctx, rb.Day)
	}
	return nil
}

// blockXP is the XP a block earns when it counts: XPPerBlock for a Daily
// Review block, and for a Focus Session half of it, scaled by how much of
// the size asked the session held.
func blockXP(b projection.Block) int {
	if b.Kind == review.BlockFocus {
		return review.SessionXP(progress.XPPerBlock, len(b.Items), b.Requested)
	}
	return progress.XPPerBlock
}

// Skip records a skip ("Pular") of the Question at position pos of a block:
// the user does not know it. It counts as a Wrong answer with an empty
// response, marked as a skip in the event, and schedules the Claim like any
// wrong answer. The model is never called: the Correction shows the expected
// answer and the source passage. The passage is added to the Rereads like
// the passage of a wrong answer. A skip earns no XP and resolves its
// position; a block of only skips and Reports closes but earns nothing and
// does not count for the Streak or the Missions. Skipping a Question already
// answered returns its Correction.
func (w *Workspace) Skip(ctx context.Context, blockID string, pos int) (Correction, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	rb, err := w.Block(ctx, blockID)
	if err != nil {
		return Correction{}, err
	}
	if pos < 0 || pos >= len(rb.Items) {
		return Correction{}, fmt.Errorf("block %s position %d: %w", blockID, pos, ErrUnknownBlock)
	}
	if a := rb.Answers[pos]; a != nil {
		return w.Correction(ctx, a.ID)
	}
	if rb.IsSkipped(pos) {
		return Correction{}, ErrReported
	}
	item := rb.Items[pos]
	e, err := record(ctx, w, review.AnsweredKind, review.Answered{
		BlockID: blockID, Position: pos, ClaimID: item.ClaimID, QuestionID: item.QuestionID, Kind: item.Kind,
		Skip: true, Verdict: review.Wrong,
	})
	if err != nil {
		return Correction{}, err
	}
	if err := w.answeredReread(ctx, reread.Source{Kind: reread.SourceReview}, item.ClaimID, item.QuestionID, "", "", review.Wrong); err != nil {
		return Correction{}, err
	}
	if err := w.completeIfResolved(ctx, rb, false); err != nil {
		return Correction{}, err
	}
	return w.Correction(ctx, e.ID)
}

// Correction returns an answer's Correction.
func (w *Workspace) Correction(ctx context.Context, answerID string) (Correction, error) {
	db := w.cache.DB()
	a, ok, err := projection.AnswerByID(ctx, db, answerID)
	if err != nil {
		return Correction{}, err
	}
	if !ok {
		return Correction{}, fmt.Errorf("answer %s: %w", answerID, ErrUnknownBlock)
	}
	out := Correction{Answer: a}
	if out.Question, _, err = w.questionByID(ctx, a.QuestionID); err != nil {
		return out, err
	}
	if links.IsItemID(a.ClaimID) {
		if out.Link, err = linkOf(ctx, db, a.ClaimID); err != nil {
			return out, err
		}
	} else {
		row, _, err := projection.ClaimByID(ctx, db, a.ClaimID)
		if err != nil {
			return out, err
		}
		out.Claim = row.Claim
		if _, err := projection.LocalizeClaim(ctx, db, &out.Claim, w.appLang(ctx)); err != nil {
			return out, err
		}
	}
	b, _, err := projection.BlockByID(ctx, db, a.BlockID)
	out.Block = b
	return out, err
}

// Dispute overturns a Correction: the answer counts as correct, the Claim's
// schedule is replayed with it, and the Question gets evidence against its
// Correctness. Disputing a correct answer, or one already disputed, changes
// nothing.
//
// The reason is required: a blank one fails with ErrDisputeReason and
// records nothing. It is kept with the Question and given to the model in
// every later Correction of it and of its rewrites. With rewrite the
// Question is also queued for the background rewrite, which takes the reason
// into account.
func (w *Workspace) Dispute(ctx context.Context, answerID, reason string, rewrite bool) (Correction, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		c, err := w.Correction(ctx, answerID)
		if err != nil {
			return c, err
		}
		return c, ErrDisputeReason
	}
	c, err := w.dispute(ctx, answerID, reason, rewrite)
	if err == nil && rewrite {
		w.kickRewrites()
	}
	return c, err
}

// ErrDisputeReason is returned by Dispute for a blank reason.
var ErrDisputeReason = errors.New("workspace: a Dispute needs a reason")

func (w *Workspace) dispute(ctx context.Context, answerID, reason string, rewrite bool) (Correction, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	c, err := w.Correction(ctx, answerID)
	if err != nil {
		return c, err
	}
	if c.Answer.Disputed || c.Answer.Skipped || c.Answer.Verdict == review.Correct {
		return c, nil
	}
	if _, err := record(ctx, w, review.DisputedKind, review.Disputed{AnswerID: answerID, Reason: reason, Rewrite: rewrite}); err != nil {
		return c, err
	}
	// A disputed answer counts as correct, so it clears the Claim's Rereads.
	if err := w.answeredReread(ctx, reread.Source{Kind: reread.SourceReview}, c.Answer.ClaimID, c.Answer.QuestionID, "", "", review.Correct); err != nil {
		return c, err
	}
	return w.Correction(ctx, answerID)
}

// RateQuestions records the Question Feedback given after a block. Ratings
// that score nothing are skipped: a Question without Feedback counts as
// good. A low Correctness removes the Question from its pool and voids its
// answer in this block.
func (w *Workspace) RateQuestions(ctx context.Context, blockID string, ratings []questions.Feedback) (int, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	b, ok, err := projection.BlockByID(ctx, w.cache.DB(), blockID)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("block %s: %w", blockID, ErrUnknownBlock)
	}
	answerOf := map[string]string{}
	for i, it := range b.Items {
		if a := b.Answers[i]; a != nil {
			answerOf[it.QuestionID] = a.ID
		}
	}
	n := 0
	for _, f := range ratings {
		answer, inBlock := answerOf[f.QuestionID]
		if !inBlock || f.Empty() || !questions.ValidScore(f.Correctness) || !questions.ValidScore(f.Clarity) || !questions.ValidScore(f.Relevance) {
			continue
		}
		f.AnswerID, f.BlockID = answer, blockID
		if _, err := record(ctx, w, questions.FeedbackKind, f); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// FlagRecheck places a Recheck on a Claim: it shows up in the next Daily
// Review without its schedule changing. A Challenge raises it (M5).
func (w *Workspace) FlagRecheck(ctx context.Context, claimID, questionID, source string) error {
	_, err := record(ctx, w, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: claimID, QuestionID: questionID, Source: source})
	return err
}

// QuestionRequest asks for a Question about a Claim.
type QuestionRequest struct {
	ClaimID string
	Format  questions.Format
	// Prefer is a Question to use when it is still in the pool and of the
	// format asked, for example the one a Recheck is about.
	Prefer string
	// Topic, for a Link item, is the Topic whose other Notes are the wrong
	// options of a "which Note completes this sentence?" Question.
	Topic string
}

// Questions returns a Question for each request, from the Claim's pool or
// generated (and recorded) when the pool has no usable Question of the
// format and of the tier the Claim's Knowledge Level calls for. A nil entry
// means no usable Question could be made for that Claim.
func (w *Workspace) Questions(ctx context.Context, reqs []QuestionRequest) ([]*questions.Question, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	return w.questionsFor(ctx, reqs)
}

func (w *Workspace) questionsFor(ctx context.Context, reqs []QuestionRequest) ([]*questions.Question, error) {
	db := w.cache.DB()
	out := make([]*questions.Question, len(reqs))
	pools := make([][]questions.Stored, len(reqs))
	var (
		needs   []questions.Need
		needFor []int
		derived []questions.Question
	)
	for i, r := range reqs {
		if links.IsItemID(r.ClaimID) {
			q, fresh, err := w.linkQuestion(ctx, r)
			if err != nil {
				return nil, err
			}
			if fresh {
				derived = append(derived, *q)
			}
			out[i] = q
			continue
		}
		row, ok, err := projection.ClaimByID(ctx, db, r.ClaimID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		c := row.Claim
		if c.Language, err = w.claimLanguage(ctx, c.ID); err != nil {
			return nil, err
		}
		card, err := projection.CardOf(ctx, db, r.ClaimID)
		if err != nil {
			return nil, err
		}
		tier := questions.TierFor(review.LevelOf(card))
		pool, err := projection.QuestionPool(ctx, db, r.ClaimID)
		if err != nil {
			return nil, err
		}
		pools[i] = pool
		if q, ok := preferred(pool, r); ok {
			out[i] = &q
			continue
		}
		last, err := projection.LastQuestion(ctx, db, r.ClaimID)
		if err != nil {
			return nil, err
		}
		if q, ok := questions.Select(pool, questions.Want{Format: r.Format, Tier: tier, Last: last}); ok {
			out[i] = &q
			continue
		}
		need := questions.Need{Claim: c, Format: r.Format, Tier: tier, Avoid: avoid(pool, r.Format)}
		switch r.Format {
		case questions.FormatCloze:
			if q, ok := questions.Cloze(c, tier); ok && !inPool(pool, q.ID) {
				derived, out[i] = append(derived, q), &q
			}
			continue
		case questions.FormatTrueFalse:
			if q := questions.TrueStatement(c, tier); !inPool(pool, q.ID) {
				derived, out[i] = append(derived, q), &q
				continue
			}
			need.False = true
		}
		needs, needFor = append(needs, need), append(needFor, i)
	}
	for _, q := range derived {
		if _, err := record(ctx, w, questions.GeneratedKind, q); err != nil {
			return nil, err
		}
	}
	if len(needs) == 0 {
		return out, nil
	}
	if w.rv.cfg.NewGenerator == nil {
		return nil, ErrReviewOff
	}
	g, err := w.rv.cfg.NewGenerator(ctx)
	if err != nil {
		return nil, err
	}
	g.LLM = w.recordingLLM(g.LLM)
	g.Language = w.appLang(ctx)
	for start := 0; start < len(needs); start += questions.MaxBatch {
		end := min(start+questions.MaxBatch, len(needs))
		res, err := g.Generate(ctx, needs[start:end])
		if err != nil {
			return nil, err
		}
		for j, q := range res.Questions {
			if q == nil || removed(pools[needFor[start+j]], q.ID) {
				// A generated Question identical to one removed from the
				// pool stays removed.
				continue
			}
			if _, err := record(ctx, w, questions.GeneratedKind, *q); err != nil {
				return nil, err
			}
			out[needFor[start+j]] = q
		}
	}
	return out, nil
}

func preferred(pool []questions.Stored, r QuestionRequest) (questions.Question, bool) {
	if r.Prefer == "" {
		return questions.Question{}, false
	}
	for _, s := range pool {
		if s.ID == r.Prefer && !s.Excluded() && s.Format == r.Format {
			return s.Question, true
		}
	}
	return questions.Question{}, false
}

func inPool(pool []questions.Stored, id string) bool {
	for _, s := range pool {
		if s.ID == id {
			return true
		}
	}
	return false
}

// ClaimCard returns a Claim's FSRS card, replayed from its answers; a Claim
// that has not entered review has a new card.
func (w *Workspace) ClaimCard(ctx context.Context, claimID string) (review.Card, error) {
	return projection.CardOf(ctx, w.cache.DB(), claimID)
}

func removed(pool []questions.Stored, id string) bool {
	for _, s := range pool {
		if s.ID == id {
			return s.Excluded()
		}
	}
	return false
}

// avoid lists the prompts of a pool's Questions of format f, removed ones
// first, so a new Question differs from them.
func avoid(pool []questions.Stored, f questions.Format) []string {
	var removed, kept []string
	for _, s := range pool {
		switch {
		case s.Format != f:
		case s.Excluded():
			removed = append(removed, s.Prompt)
		default:
			kept = append(kept, s.Prompt)
		}
	}
	return append(removed, kept...)
}
