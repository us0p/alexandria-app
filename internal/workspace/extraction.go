package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/projection"
)

// ExtractionConfig sets up Claim extraction in the background.
type ExtractionConfig struct {
	// NewExtractor builds an Extractor from the current settings for each
	// Note, so a change of provider or key applies at once. Nil disables
	// extraction.
	NewExtractor func(ctx context.Context) (claims.Extractor, error)
	// Only, when set, limits extraction to these Note paths: a development
	// aid to keep a test run cheap.
	Only []string
	// Recheck is how long a queue paused by the Budget, a rate limit or the
	// network waits before trying again. Defaults to a minute.
	Recheck time.Duration
	// Log reports failures; nil discards them.
	Log *slog.Logger
	// NewInferrer builds the inferrer of Link relations (M8) from the
	// current settings. When the queue has no Note to extract, it infers
	// the relation of one untyped Link item, under the same Budget and
	// pauses. Nil leaves relations uninferred.
	NewInferrer func(ctx context.Context) (links.Inferrer, error)
}

// Status is where a Note version is in extraction.
type Status string

// The extraction statuses.
const (
	StatusPending Status = "pending"
	StatusRunning Status = "running"
	StatusDone    Status = "done"
	StatusFailed  Status = "failed"
)

// NoteExtraction is the extraction state of one Note version.
type NoteExtraction struct {
	Status Status
	// Err says why it failed (StatusFailed) or why the queue is paused
	// (StatusPending).
	Err error
	// Claims, Dropped, Drops (Dropped by reason) and Usage describe a
	// finished extraction.
	Claims  int
	Dropped int
	Drops   map[string]int
	Usage   llm.Usage
	// Excluded is true when the Note is outside the development filter.
	Excluded bool
	// Ignored is true when the Note lies in an Ignored Folder: it is not
	// extracted.
	Ignored bool
}

// Progress summarizes extraction over the Library.
type Progress struct {
	Enabled bool
	Total   int
	Done    int
	Failed  int
	// Running is the path being extracted, or "".
	Running string
	// Paused is why the queue is not working, or nil.
	Paused error
	// Filtered is true when a development filter limits extraction.
	Filtered bool
}

// Remaining is how many Note versions still wait for extraction.
func (p Progress) Remaining() int { return max(p.Total-p.Done-p.Failed, 0) }

type versionKey struct{ path, hash string }

// queue extracts Claims one Note at a time. Its work list is derived from
// the cache (Note versions with no extraction record), so it resumes after a
// restart; only the failures and the pause are in memory.
type queue struct {
	w    *Workspace
	cfg  ExtractionConfig
	only map[string]bool
	log  *slog.Logger

	mu      sync.Mutex
	running string
	failed  map[versionKey]error
	// failedLinks are the relation inferences that failed (M8).
	failedLinks map[relationKey]error
	paused      error
	// auto is true when the pause lifts by itself after Recheck (Budget,
	// rate limit, network); otherwise it waits for Wake (settings saved,
	// "Tentar de novo").
	auto bool

	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

func newQueue(w *Workspace, cfg ExtractionConfig) *queue {
	if cfg.Recheck <= 0 {
		cfg.Recheck = time.Minute
	}
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	q := &queue{w: w, cfg: cfg, log: log, failed: map[versionKey]error{}, failedLinks: map[relationKey]error{}, wake: make(chan struct{}, 1)}
	if len(cfg.Only) > 0 {
		q.only = map[string]bool{}
		for _, p := range cfg.Only {
			q.only[p] = true
		}
	}
	return q
}

func (q *queue) start() {
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel, q.done = cancel, make(chan struct{})
	go q.run(ctx)
}

func (q *queue) stop() {
	if q.cancel == nil {
		return
	}
	q.cancel()
	<-q.done
}

// Wake makes the queue look for work now, lifting any pause.
func (q *queue) Wake() {
	q.mu.Lock()
	q.paused = nil
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *queue) run(ctx context.Context) {
	defer close(q.done)
	for {
		worked := q.step(ctx)
		if ctx.Err() != nil {
			return
		}
		if worked {
			continue
		}
		q.mu.Lock()
		wait := q.paused == nil || q.auto
		q.mu.Unlock()
		if !q.sleep(ctx, wait) {
			return
		}
	}
}

// sleep waits for Wake or, when timed, for Recheck. It returns false when
// ctx is done.
func (q *queue) sleep(ctx context.Context, timed bool) bool {
	var tick <-chan time.Time
	if timed {
		t := time.NewTimer(q.cfg.Recheck)
		defer t.Stop()
		tick = t.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-q.wake:
	case <-tick:
		q.mu.Lock()
		if q.auto {
			q.paused = nil
		}
		q.mu.Unlock()
	}
	return true
}

// next returns the next Note version to extract, or false when none is
// ready.
func (q *queue) next(ctx context.Context) (library.Note, bool, error) {
	pending, err := projection.PendingExtractions(ctx, q.w.cache.DB())
	if err != nil {
		return library.Note{}, false, err
	}
	ignored, err := projection.IgnoredFolders(ctx, q.w.cache.DB())
	if err != nil {
		return library.Note{}, false, err
	}
	snap, _ := q.w.Applied()
	byPath := make(map[string]library.Note, len(snap.Notes))
	for _, n := range snap.Notes {
		byPath[n.Path] = n
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, f := range pending {
		if q.only != nil && !q.only[f.Path] {
			continue
		}
		// An Ignored Folder's Notes yield no Claims.
		if library.InIgnoredFolder(ignored, f.Path) {
			continue
		}
		if _, failed := q.failed[versionKey{f.Path, f.Hash}]; failed {
			continue
		}
		n, ok := byPath[f.Path]
		// A Note known only by its identity facts waits until its body is
		// read from the folder by the next Scan.
		if !ok || n.Hash != f.Hash || n.Size < 0 {
			continue
		}
		return n, true, nil
	}
	return library.Note{}, false, nil
}

// step extracts one Note version. It reports whether it did any work.
func (q *queue) step(ctx context.Context) bool {
	q.mu.Lock()
	paused := q.paused != nil
	q.mu.Unlock()
	if paused {
		return false
	}
	n, ok, err := q.next(ctx)
	if err != nil {
		q.log.Error("find notes to extract", "err", err)
		return false
	}
	if !ok {
		return q.inferStep(ctx)
	}
	x, err := q.cfg.NewExtractor(ctx)
	if err != nil {
		q.pause(err)
		return false
	}
	x.LLM = q.w.recordingLLM(x.LLM)
	x.Language = q.w.appLang(ctx)
	q.mu.Lock()
	q.running = n.Path
	q.mu.Unlock()
	err = q.w.processVersion(ctx, x, n)
	q.mu.Lock()
	q.running = ""
	q.mu.Unlock()
	switch {
	case err == nil:
		return true
	case ctx.Err() != nil:
		return false
	case pausesQueue(err):
		q.pause(err)
		return false
	default:
		q.log.Warn("extract claims", "note", n.Path, "err", err)
		q.mu.Lock()
		q.failed[versionKey{n.Path, n.Hash}] = err
		q.mu.Unlock()
		return true
	}
}

// pausesQueue reports whether err stops every Note, not just this one: a
// missing or bad key, the Budget, the quota, the network, a wrong model.
func pausesQueue(err error) bool {
	switch llm.KindOf(err) {
	case llm.KindNotConfigured, llm.KindAuth, llm.KindBudget, llm.KindQuota, llm.KindNetwork, llm.KindBadRequest:
		return true
	}
	return false
}

// autoResumes reports whether a pause for err lifts by itself.
func autoResumes(err error) bool {
	switch llm.KindOf(err) {
	case llm.KindBudget, llm.KindQuota, llm.KindNetwork:
		return true
	}
	return false
}

func (q *queue) pause(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.paused, q.auto = err, autoResumes(err)
}

// retry forgets the failure of the Note at path and wakes the queue.
func (q *queue) retry(path string) {
	q.mu.Lock()
	for k := range q.failed {
		if k.path == path {
			delete(q.failed, k)
		}
	}
	q.mu.Unlock()
	q.Wake()
}

// state is the in-memory part of a Note version's extraction state.
func (q *queue) state(path, hash string) NoteExtraction {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case q.running == path:
		return NoteExtraction{Status: StatusRunning}
	case q.failed[versionKey{path, hash}] != nil:
		return NoteExtraction{Status: StatusFailed, Err: q.failed[versionKey{path, hash}]}
	}
	return NoteExtraction{Status: StatusPending, Err: q.paused, Excluded: q.only != nil && !q.only[path]}
}

// processVersion runs a new Note version through Revalidation and
// extraction (M7), replacing the temporary rule that retired every Claim
// of a changed Note:
//
//  1. Claims of earlier versions whose quoted lines are still in the Note,
//     word for word, keep their identity and history and move to their
//     new lines (claims.Carry).
//  2. The LLM decides whether the new text still supports the others
//     (claims.Revalidator). Supported ones are kept the same way; the rest
//     retire with claims.ReasonFailedRevalidation, taking their Questions
//     with them (or, when a Claim matched to one lives in another Note,
//     the projection moves it there: see projection.Claims).
//  3. Extraction then looks only for what is new: the kept Claims go to
//     the model as "do not repeat", and a new statement that still matches
//     a kept Claim is dropped (claims.DropKnown).
//
// Everything is recorded in the version's claim.note_extracted, so every
// device agrees on the outcome.
func (w *Workspace) processVersion(ctx context.Context, x claims.Extractor, n library.Note) error {
	db := w.cache.DB()
	current, err := projection.NoteClaims(ctx, db, n.Path)
	if err != nil {
		return err
	}
	var old []claims.Claim
	for _, c := range current {
		if c.NoteHash != n.Hash {
			old = append(old, c)
		}
	}
	kept, rest := claims.Carry(n, old)
	rv, err := claims.Revalidator{LLM: x.LLM, Model: x.Model}.Revalidate(ctx, n, rest)
	if err != nil {
		return err
	}
	kept = append(kept, rv.Kept...)
	var retired []claims.Retired
	for _, c := range rv.Failed {
		retired = append(retired, claims.Retired{ClaimID: c.ID, Reason: claims.ReasonFailedRevalidation})
	}
	byID := map[string]claims.Claim{}
	for _, c := range old {
		byID[c.ID] = c
	}
	var known []string
	for _, k := range kept {
		known = append(known, byID[k.ClaimID].Text)
	}
	res, err := x.ExtractNew(ctx, n, known)
	if err != nil {
		return err
	}
	if len(known) > 0 && len(res.Claims) > 0 {
		w.dropKnown(ctx, &res, known)
	}
	ev := res.Event(n)
	ev.Kept, ev.Retired, ev.RevalidationUsage = kept, retired, rv.Usage
	if err := w.recordExtraction(ctx, res, ev); err != nil {
		return err
	}
	w.wakeContinuity()
	return nil
}

// recordExtraction appends the Claims of one Note version and its
// extraction record, then projects them.
func (w *Workspace) recordExtraction(ctx context.Context, res claims.Result, ev claims.NoteExtracted) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	for _, c := range res.Claims {
		d, err := claims.ExtractedKind.Draft(c)
		if err != nil {
			return err
		}
		if _, err := w.log.Append(d); err != nil {
			return fmt.Errorf("record claim: %w", err)
		}
	}
	d, err := claims.NoteExtractedKind.Draft(ev)
	if err != nil {
		return err
	}
	if _, err := w.log.Append(d); err != nil {
		return fmt.Errorf("record extraction: %w", err)
	}
	if _, err := w.cache.CatchUp(ctx); err != nil {
		return fmt.Errorf("project claims: %w", err)
	}
	// The folder may have been ignored while the model was working.
	return w.reconcileIgnored(ctx)
}

// retireClaims retires the active Claims whose Note was removed (the
// projection moves one to another Note instead when a Claim matched to it
// lives there). Changed Notes keep their Claims until their new version
// goes through Revalidation. The caller holds writeMu.
func (w *Workspace) retireClaims(ctx context.Context) error {
	if err := w.retireRemoved(ctx); err != nil {
		return err
	}
	return w.reconcileIgnored(ctx)
}

func (w *Workspace) retireRemoved(ctx context.Context) error {
	db := w.cache.DB()
	current, err := projection.CurrentNotes(ctx, db)
	if err != nil {
		return err
	}
	active, err := projection.ActiveClaims(ctx, db)
	if err != nil {
		return err
	}
	gone := claims.Removals(current, active)
	if len(gone) == 0 {
		return nil
	}
	var drafts []eventlog.Draft
	for _, c := range gone {
		if err := draft(claims.RetiredKind, claims.Retired{ClaimID: c.ID, Reason: claims.ReasonNoteRemoved}, &drafts); err != nil {
			return err
		}
	}
	for _, d := range drafts {
		if _, err := w.log.Append(d); err != nil {
			return fmt.Errorf("retire claim: %w", err)
		}
	}
	if _, err := w.cache.CatchUp(ctx); err != nil {
		return fmt.Errorf("project retired claims: %w", err)
	}
	return nil
}

// NoteClaims returns the active Claims of the Note at path.
//
// The statements are shown in the App Language: a Claim written in another
// one shows its Translation when it has one, and its original text until
// then (TranslateNoteClaims makes the missing ones).
func (w *Workspace) NoteClaims(ctx context.Context, path string) ([]claims.Claim, error) {
	cs, err := projection.NoteClaims(ctx, w.cache.DB(), path)
	if err != nil {
		return nil, err
	}
	return w.shownClaims(ctx, cs)
}

// Extraction returns the extraction state of the current version of the
// Note at path.
func (w *Workspace) Extraction(ctx context.Context, path string) (NoteExtraction, error) {
	hash, ok := w.currentHash(path)
	if !ok {
		return NoteExtraction{}, fmt.Errorf("%s: %w", path, ErrUnknownNote)
	}
	ignored, err := projection.IgnoredFolders(ctx, w.cache.DB())
	if err != nil {
		return NoteExtraction{}, err
	}
	if library.InIgnoredFolder(ignored, path) {
		return NoteExtraction{Status: StatusPending, Ignored: true}, nil
	}
	x, done, err := projection.Extraction(ctx, w.cache.DB(), path, hash)
	if err != nil {
		return NoteExtraction{}, err
	}
	if done {
		return NoteExtraction{Status: StatusDone, Claims: x.Claims, Dropped: x.Dropped, Drops: x.Drops, Usage: x.Usage}, nil
	}
	if w.queue == nil {
		return NoteExtraction{Status: StatusPending, Err: ErrExtractionOff}, nil
	}
	return w.queue.state(path, hash), nil
}

// ErrUnknownNote is returned for a path that is not a Note of the Library.
var ErrUnknownNote = errors.New("workspace: no such note")

// ErrExtractionOff explains a pending state when no extraction queue runs.
var ErrExtractionOff = &llm.Error{Kind: llm.KindNotConfigured, Message: "a extração de Claims está desligada", Code: llm.CodeExtractionOff}

func (w *Workspace) currentHash(path string) (string, bool) {
	snap, _ := w.Applied()
	i, found := slices.BinarySearchFunc(snap.Notes, path, func(n library.Note, p string) int {
		switch {
		case n.Path < p:
			return -1
		case n.Path > p:
			return 1
		}
		return 0
	})
	if !found {
		return "", false
	}
	return snap.Notes[i].Hash, true
}

// ExtractionProgress summarizes extraction over the current Notes.
func (w *Workspace) ExtractionProgress(ctx context.Context) (Progress, error) {
	db := w.cache.DB()
	current, err := projection.CurrentNotes(ctx, db)
	if err != nil {
		return Progress{}, err
	}
	pending, err := projection.PendingExtractions(ctx, db)
	if err != nil {
		return Progress{}, err
	}
	ignored, err := projection.IgnoredFolders(ctx, db)
	if err != nil {
		return Progress{}, err
	}
	// Notes in an Ignored Folder are not part of the work.
	current = slices.DeleteFunc(slices.Clone(current), func(n library.NoteFacts) bool { return library.InIgnoredFolder(ignored, n.Path) })
	pending = slices.DeleteFunc(slices.Clone(pending), func(n library.NoteFacts) bool { return library.InIgnoredFolder(ignored, n.Path) })
	p := Progress{Enabled: w.queue != nil, Total: len(current), Done: len(current) - len(pending)}
	if w.queue == nil {
		return p, nil
	}
	q := w.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.only != nil {
		p.Filtered = true
		p.Total = p.Done
		for _, f := range pending {
			if q.only[f.Path] {
				p.Total++
			}
		}
	}
	for _, f := range pending {
		if q.failed[versionKey{f.Path, f.Hash}] != nil {
			p.Failed++
		}
	}
	p.Running, p.Paused = q.running, q.paused
	return p, nil
}

// RetryExtraction retries the Note at path after a failure, and resumes a
// paused queue.
func (w *Workspace) RetryExtraction(path string) {
	if w.queue != nil {
		w.queue.retry(path)
	}
}

// WakeExtraction resumes a paused queue, for example after the settings
// changed.
func (w *Workspace) WakeExtraction() {
	if w.queue != nil {
		w.queue.Wake()
	}
}
