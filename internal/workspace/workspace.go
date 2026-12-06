// Package workspace is a Library opened on this machine: its event log, its
// SQLite cache and the local Scan snapshot, kept consistent with each other.
//
// Opening a Library takes the device's lock on its log (eventlog.Open),
// opens the cache and catches it up. Applying a Scan appends a scan.applied
// event carrying only Note identity facts, then projects it. The parsed
// snapshot of the last Scan (Note bodies included) is a per-machine
// accelerator file next to the cache: when it is missing or out of date,
// the Notes it lacks are read again from the folder, so everything stays
// rebuildable from the events plus the Library folder.
package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/usage"
)

// ErrLibraryInUse is returned by Open when the Library is already open in
// another app window on this machine.
var ErrLibraryInUse = eventlog.ErrLibraryInUse

// Config locates this machine's directories.
type Config struct {
	// ConfigDir is the per-machine config base, normally os.UserConfigDir().
	ConfigDir string
	// CacheDir is the per-machine cache base, normally os.UserCacheDir().
	CacheDir string
	// Clock stamps events; nil uses the system clock.
	Clock eventlog.Clock
	// Entropy feeds ids; nil uses crypto/rand.
	Entropy io.Reader
	// Extraction runs Claim extraction in the background; its zero value
	// leaves it off.
	Extraction ExtractionConfig
	// Review sets up Questions and the Daily Review; its zero value leaves
	// them off.
	Review ReviewConfig
	// NoteEdits sets up content corrections; its zero value leaves them
	// off.
	NoteEdits NoteEditConfig
	// Challenges sets up the Timed Challenge; its zero value draws with a
	// random seed.
	Challenges ChallengeConfig
	// Continuity sets up Claim matching and Contradictions (M7); its zero
	// value leaves them off.
	Continuity ContinuityConfig
	// Prices stamps each LLM call with the price of its model; nil records
	// calls without a price.
	Prices usage.PriceSource
	// AppLanguage returns this machine's App Language, used while the
	// Library has not recorded its own choice; nil means applang.Default.
	AppLanguage func() applang.Language
}

// Workspace is an open Library.
type Workspace struct {
	root     string
	log      *eventlog.Log
	cache    *cache.Cache
	snapPath string
	queue    *queue      // nil when extraction is off
	cont     *continuity // nil when continuity is off
	rv       *reviewer
	rw       *rewriter
	ch       *challenger
	clock    eventlog.Clock
	edits    NoteEditConfig
	prices   usage.PriceSource
	// defaultLang is Config.AppLanguage.
	defaultLang func() applang.Language
	// trMu serializes Translations (see ensureTranslated).
	trMu sync.Mutex
	// asks are the Doubt answers being written in the background.
	asks doubtAsks
	// chats are the conversation answers being written in the background.
	chats chatRuns

	// writeMu serializes appending events and projecting them.
	writeMu sync.Mutex

	mu       sync.Mutex
	applied  library.Snapshot
	hasState bool
}

const snapshotFile = "snapshot.json"

// Open opens the Library at root. It fails with ErrLibraryInUse when another
// app instance on this machine has it open.
func Open(ctx context.Context, root string, cfg Config) (*Workspace, error) {
	if cfg.ConfigDir == "" || cfg.CacheDir == "" {
		return nil, errors.New("workspace: ConfigDir and CacheDir are required")
	}
	log, err := eventlog.Open(eventlog.Config{Library: root, ConfigDir: cfg.ConfigDir, Clock: cfg.Clock, Entropy: cfg.Entropy})
	if err != nil {
		return nil, err
	}
	c, _, err := cache.Open(ctx, cache.Config{
		BaseDir:    cfg.CacheDir,
		Library:    root,
		LibraryID:  log.LibraryID(),
		Source:     log,
		Projectors: ProjectorsIn(cfg.Review.Location),
	})
	if err != nil {
		_ = log.Close()
		return nil, fmt.Errorf("open cache: %w", err)
	}
	w := &Workspace{
		root: root, log: log, cache: c, snapPath: filepath.Join(filepath.Dir(c.Path()), snapshotFile),
		clock: cfg.Clock, edits: cfg.NoteEdits, prices: cfg.Prices, rv: newReviewer(cfg), rw: newRewriter(cfg.Review.Log), ch: newChallenger(cfg.Challenges), defaultLang: cfg.AppLanguage,
	}
	if err := w.loadApplied(ctx); err != nil {
		_ = w.Close()
		return nil, err
	}
	// Another device may have applied Scans this one has not retired
	// Claims for.
	w.writeMu.Lock()
	err = w.retireClaims(ctx)
	w.writeMu.Unlock()
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	if err := w.syncLinksLocked(ctx); err != nil {
		_ = w.Close()
		return nil, err
	}
	if cfg.Continuity.NewEmbedder != nil {
		if w.cont, err = newContinuity(w, cfg.Continuity, cfg.CacheDir); err != nil {
			_ = w.Close()
			return nil, err
		}
		w.cont.start()
	}
	// Reports left unrewritten by a failure or a closed app are retried.
	w.kickRewrites()
	if cfg.Extraction.NewExtractor != nil {
		w.queue = newQueue(w, cfg.Extraction)
		w.queue.start()
	}
	return w, nil
}

// Projectors are the cache tables of a workspace.
func Projectors() []cache.Projector {
	return []cache.Projector{projection.Notes{}, projection.Claims{}, projection.Review{}, projection.NoteEdits{}, projection.Challenges{}, projection.Coins{}, projection.Links{}, projection.Usage{}, projection.Rereads{}, projection.Doubts{}, projection.Chats{}, projection.Translations{}, projection.Economy{}}
}

// ProjectorsIn are the Projectors with the day boundary of loc (nil is
// time.Local) for the economy, which decides what a local day earned.
func ProjectorsIn(loc *time.Location) []cache.Projector {
	if loc == nil {
		loc = time.Local
	}
	ps := Projectors()
	for i, p := range ps {
		if _, ok := p.(projection.Economy); ok {
			ps[i] = projection.Economy{Location: loc}
		}
		if _, ok := p.(projection.Usage); ok {
			ps[i] = projection.Usage{Location: loc}
		}
	}
	return ps
}

// Root returns the Library folder.
func (w *Workspace) Root() string { return w.root }

// Close stops extraction, releases the Library lock and closes the cache.
func (w *Workspace) Close() error {
	w.asks.stop()
	w.chats.stop()
	w.rw.stop()
	if w.queue != nil {
		w.queue.stop()
	}
	var errCont error
	if w.cont != nil {
		errCont = w.cont.stop()
	}
	return errors.Join(errCont, w.cache.Close(), w.log.Close())
}

// Applied returns the snapshot of the last applied Scan, and whether a Scan
// was ever applied. Notes whose body this machine does not have yet (another
// device applied them, or the snapshot file was lost) hold identity facts
// only, with Size -1, so the next Scan reads them again.
func (w *Workspace) Applied() (library.Snapshot, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.applied, w.hasState
}

// loadApplied rebuilds the applied snapshot from the notes table, taking each
// Note's parsed version from the snapshot file when its hash still matches.
func (w *Workspace) loadApplied(ctx context.Context) error {
	facts, err := projection.CurrentNotes(ctx, w.cache.DB())
	if err != nil {
		return err
	}
	local := w.readSnapshotFile()
	parsed := make(map[string]library.Note, len(local.Notes))
	for _, n := range local.Notes {
		parsed[n.Path] = n
	}
	snap := library.Snapshot{Attachments: local.Attachments}
	for _, f := range facts {
		if n, ok := parsed[f.Path]; ok && n.Hash == f.Hash {
			snap.Notes = append(snap.Notes, n)
			continue
		}
		snap.Notes = append(snap.Notes, f.IdentityOnly())
	}
	w.mu.Lock()
	w.applied, w.hasState = snap, len(facts) > 0
	w.mu.Unlock()
	return nil
}

// readSnapshotFile returns the local snapshot, or an empty one when it is
// missing or damaged: it is only an accelerator.
func (w *Workspace) readSnapshotFile() library.Snapshot {
	data, err := os.ReadFile(w.snapPath)
	if err != nil {
		return library.Snapshot{}
	}
	var s library.Snapshot
	if json.Unmarshal(data, &s) != nil {
		return library.Snapshot{}
	}
	return s
}

func (w *Workspace) writeSnapshotFile(s library.Snapshot) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := w.snapPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	if err := os.Rename(tmp, w.snapPath); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	return nil
}

// Observe takes in a Scan that is not (or not yet) applied: Notes whose
// content is unchanged are refreshed from it, filling in the bodies this
// machine lacked and the latest file times. It returns the applied snapshot.
func (w *Workspace) Observe(res library.ScanResult) (library.Snapshot, error) {
	scanned := make(map[string]library.Note, len(res.Snapshot.Notes))
	for _, n := range res.Snapshot.Notes {
		scanned[n.Path] = n
	}
	w.mu.Lock()
	snap := library.Snapshot{Attachments: res.Snapshot.Attachments, Unreadable: res.Snapshot.Unreadable}
	for _, n := range w.applied.Notes {
		if s, ok := scanned[n.Path]; ok && s.Hash == n.Hash {
			n = s
		}
		snap.Notes = append(snap.Notes, n)
	}
	w.applied = snap
	w.mu.Unlock()
	err := w.writeSnapshotFile(snap)
	if lerr := w.syncLinksLocked(context.Background()); lerr != nil {
		err = errors.Join(err, lerr)
	}
	w.WakeExtraction()
	return snap, err
}

// ApplyScan records the Scan as a scan.applied event, projects it and makes
// its snapshot the applied one. It then retires the Claims of changed and
// removed Notes, proposes Note Edits for the Links its renames broke, and
// wakes extraction for the new versions.
func (w *Workspace) ApplyScan(ctx context.Context, res library.ScanResult) error {
	ev := library.NewScanApplied(res)
	w.mu.Lock()
	ev.ClosedGaps = library.ClosedGaps(w.applied, res.Diff)
	w.mu.Unlock()
	draft, err := library.ScanAppliedKind.Draft(ev)
	if err != nil {
		return err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	if _, err := w.log.Append(draft); err != nil {
		return fmt.Errorf("record scan: %w", err)
	}
	if _, err := w.cache.CatchUp(ctx); err != nil {
		return fmt.Errorf("project scan: %w", err)
	}
	w.mu.Lock()
	before := w.applied
	w.applied, w.hasState = res.Snapshot, true
	w.mu.Unlock()
	if err := w.writeSnapshotFile(res.Snapshot); err != nil {
		return err
	}
	if err := w.retireClaims(ctx); err != nil {
		return err
	}
	if err := w.proposeLinkUpdates(ctx, before, res); err != nil {
		return err
	}
	if err := w.syncLinks(ctx); err != nil {
		return err
	}
	w.WakeExtraction()
	w.wakeContinuity()
	return nil
}

// IsInUse reports whether err means the Library is open elsewhere.
func IsInUse(err error) bool { return errors.Is(err, ErrLibraryInUse) }
