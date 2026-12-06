package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
)

// Errors of the Warning fixes.
var (
	// ErrNoFix: the Warning has no automatic fix (an unreadable file).
	ErrNoFix = errors.New("workspace: the warning has no automatic fix")
	// ErrAlreadyPending: the fix is already waiting in Change Review.
	ErrAlreadyPending = errors.New("workspace: the fix is already pending")
	// ErrKeepsID: the Note is the one that keeps a duplicated id.
	ErrKeepsID = errors.New("workspace: the note keeps the id")
	// ErrWarningGone: the Note changed and no longer has the Warning.
	ErrWarningGone = errors.New("workspace: the note no longer has the warning")
)

// FixKey names one Warning of one Note.
type FixKey struct {
	Path string
	Code library.WarningCode
}

// fixKinds is the Note Edit kind that fixes each fixable Warning.
var fixKinds = map[library.WarningCode]noteedit.Kind{
	library.WarnMissingID:          noteedit.KindAddID,
	library.WarnDuplicateID:        noteedit.KindFixDuplicateID,
	library.WarnMissingTitle:       noteedit.KindAddTitle,
	library.WarnMissingTopics:      noteedit.KindAddTopics,
	library.WarnUnknownType:        noteedit.KindFixType,
	library.WarnInvalidFrontmatter: noteedit.KindFixFrontmatter,
}

// Fixable reports whether code has a Note Edit that fixes it.
func Fixable(code library.WarningCode) bool {
	_, ok := fixKinds[code]
	return ok
}

// NeedsLLM reports whether fixing code asks a model.
func NeedsLLM(code library.WarningCode) bool {
	switch code {
	case library.WarnMissingTopics, library.WarnUnknownType, library.WarnInvalidFrontmatter:
		return true
	}
	return false
}

func (w *Workspace) text(ctx context.Context, key string, args ...any) string {
	return i18n.T(i18n.Lang(w.appLang(ctx)), key, args...)
}

// PendingWarningFixes returns the Warnings that already have a fix waiting
// in Change Review (or in an Edit Conflict).
func (w *Workspace) PendingWarningFixes(ctx context.Context) (map[FixKey]bool, error) {
	open, err := projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditPending, projection.EditConflict)
	if err != nil {
		return nil, err
	}
	out := map[FixKey]bool{}
	for _, e := range open {
		for code, kind := range fixKinds {
			if e.Kind == kind {
				out[FixKey{Path: e.Path, Code: code}] = true
			}
		}
	}
	return out, nil
}

// fixContext is what the fixes of one call share.
type fixContext struct {
	lib   *library.Library
	snap  library.Snapshot
	taken map[string]bool
	// topics are the Library's existing Topics.
	topics []string
	// rejected is set when the fix replaces one the user rejected.
	rejected *noteedit.Rejection
}

func (w *Workspace) fixContext(ctx context.Context) (*fixContext, error) {
	snap, _ := w.Applied()
	fc := &fixContext{lib: library.New(snap), snap: snap, taken: map[string]bool{}}
	for _, n := range snap.Notes {
		if n.ID != "" {
			fc.taken[n.ID] = true
		}
	}
	for _, t := range fc.lib.Topics() {
		fc.topics = append(fc.topics, t.Name)
	}
	open, err := projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditPending, projection.EditConflict)
	if err != nil {
		return nil, err
	}
	for _, e := range open {
		if e.Kind == noteedit.KindAddID || e.Kind == noteedit.KindFixDuplicateID {
			if id := library.ParseNote(e.Path, []byte(e.Patch.To), library.FileMeta{}).ID; id != "" {
				fc.taken[id] = true
			}
		}
	}
	return fc, nil
}

// SuggestWarningFix proposes the Note Edit that fixes the Warning code of
// the Note at path. The edit waits in Change Review: nothing is written
// until the user approves it. A fix already pending is not proposed again
// (ErrAlreadyPending).
func (w *Workspace) SuggestWarningFix(ctx context.Context, path string, code library.WarningCode) (noteedit.Edit, error) {
	if !Fixable(code) {
		return noteedit.Edit{}, ErrNoFix
	}
	pending, err := w.PendingWarningFixes(ctx)
	if err != nil {
		return noteedit.Edit{}, err
	}
	if pending[FixKey{path, code}] {
		return noteedit.Edit{}, ErrAlreadyPending
	}
	fc, err := w.fixContext(ctx)
	if err != nil {
		return noteedit.Edit{}, err
	}
	e, err := w.buildFix(ctx, fc, path, code)
	if err != nil {
		return noteedit.Edit{}, err
	}
	n, err := w.proposeFixes(ctx, []noteedit.Edit{e})
	if err != nil {
		return noteedit.Edit{}, err
	}
	if n == 0 {
		return noteedit.Edit{}, ErrAlreadyPending
	}
	return e, nil
}

// FixBatch is what SuggestWarningFixes did.
type FixBatch struct {
	// Proposed edits now wait in Change Review.
	Proposed int
	// AlreadyPending Warnings had a fix waiting and were left alone.
	AlreadyPending int
	// Skipped Warnings have no fix to propose: a Note that keeps its
	// duplicated id, a repair the model could not do, a Note that changed.
	Skipped int
}

// SuggestWarningFixes proposes a fix for every Note with the Warning code
// ("all of this kind"). A failure that is not about one Note (the LLM is off
// or unreachable) stops the run: the edits proposed so far are kept, and the
// error comes back with the counts.
func (w *Workspace) SuggestWarningFixes(ctx context.Context, code library.WarningCode) (FixBatch, error) {
	var b FixBatch
	if !Fixable(code) {
		return b, ErrNoFix
	}
	pending, err := w.PendingWarningFixes(ctx)
	if err != nil {
		return b, err
	}
	fc, err := w.fixContext(ctx)
	if err != nil {
		return b, err
	}
	var edits []noteedit.Edit
	var stop error
	for _, nw := range fc.lib.Warnings() {
		if nw.Code != code {
			continue
		}
		if pending[FixKey{nw.Path, code}] {
			b.AlreadyPending++
			continue
		}
		e, err := w.buildFix(ctx, fc, nw.Path, code)
		if err != nil {
			if isNoteLevel(err) {
				b.Skipped++
				continue
			}
			stop = err
			break
		}
		edits = append(edits, e)
	}
	n, err := w.proposeFixes(ctx, edits)
	b.Proposed = n
	b.AlreadyPending += len(edits) - n
	if err != nil {
		return b, err
	}
	return b, stop
}

// isNoteLevel reports whether err only says this one Note has no fix.
func isNoteLevel(err error) bool {
	var le *llm.Error
	if errors.As(err, &le) {
		return le.Kind == llm.KindInvalidResponse
	}
	for _, target := range []error{
		ErrKeepsID, ErrWarningGone, ErrNoFix, noteedit.ErrNoFix, noteedit.ErrCannotRepair, noteedit.ErrUnsafe,
		noteedit.ErrWarningGone, noteedit.ErrInvalidFrontmatter, noteedit.ErrHasID, fs.ErrNotExist,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// proposeFixes records edits, skipping the ones whose Warning got a pending
// fix meanwhile. It returns how many it recorded.
func (w *Workspace) proposeFixes(ctx context.Context, edits []noteedit.Edit) (int, error) {
	if len(edits) == 0 {
		return 0, nil
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	pending, err := w.PendingWarningFixes(ctx)
	if err != nil {
		return 0, err
	}
	var fresh []noteedit.Edit
	for _, e := range edits {
		dup := false
		for code, kind := range fixKinds {
			if kind == e.Kind && pending[FixKey{e.Path, code}] {
				dup = true
			}
		}
		if !dup {
			fresh = append(fresh, e)
		}
	}
	return len(fresh), w.propose(ctx, fresh, nil)
}

// buildFix computes the fix of one Warning against the file as it is now.
func (w *Workspace) buildFix(ctx context.Context, fc *fixContext, path string, code library.WarningCode) (noteedit.Edit, error) {
	src, err := w.readNote(path)
	if err != nil {
		return noteedit.Edit{}, fmt.Errorf("%s: %w", path, err)
	}
	now := w.now().Now()
	cur := library.ParseNote(path, src, library.FileMeta{})
	switch code {
	case library.WarnMissingID:
		id := noteedit.NewID(path, cur.Created, now, fc.taken)
		e, err := noteedit.ProposeAddID(path, src, id, now)
		if errors.Is(err, noteedit.ErrHasID) {
			return e, ErrWarningGone
		}
		if err == nil {
			fc.taken[id] = true
			e.Reason = w.text(ctx, "fix.reason_missing_id", "id", id)
		}
		return e, err
	case library.WarnDuplicateID:
		return w.fixDuplicateID(ctx, fc, path, cur, src)
	case library.WarnMissingTitle:
		return noteedit.ProposeAddTitle(path, src, func(title string, fromHeading bool) string {
			if fromHeading {
				return w.text(ctx, "fix.reason_title_heading", "title", title)
			}
			return w.text(ctx, "fix.reason_title_file", "title", title)
		}, now)
	}

	if w.edits.NewProvider == nil {
		return noteedit.Edit{}, ErrCorrectionOff
	}
	p, err := w.edits.NewProvider(ctx)
	if err != nil {
		return noteedit.Edit{}, err
	}
	f := noteedit.WarningFixer{LLM: w.recordingLLM(p), Language: w.appLang(ctx), Rejected: fc.rejected}
	switch code {
	case library.WarnMissingTopics:
		e, _, err := f.ProposeTopics(ctx, path, src, fc.topics, func(topics []string) string {
			return w.text(ctx, "fix.reason_topics", "topics", strings.Join(topics, ", "))
		}, now)
		return e, err
	case library.WarnUnknownType:
		e, _, err := f.ProposeType(ctx, path, src, func(set library.NoteType) string {
			if set == library.NoteTypeNone {
				return w.text(ctx, "fix.reason_type_remove")
			}
			return w.text(ctx, "fix.reason_type_set", "type", string(set))
		}, now)
		return e, err
	default:
		e, _, err := f.ProposeFrontmatter(ctx, path, src, w.text(ctx, "fix.reason_frontmatter"), now)
		return e, err
	}
}

// fixDuplicateID gives the Note a fresh id unless it is the one that keeps
// the shared id (noteedit.DuplicateIDKeeper).
func (w *Workspace) fixDuplicateID(ctx context.Context, fc *fixContext, path string, cur library.Note, src []byte) (noteedit.Edit, error) {
	if cur.ID == "" {
		return noteedit.Edit{}, ErrWarningGone
	}
	var group []library.Note
	for _, n := range fc.snap.Notes {
		if n.ID == cur.ID {
			group = append(group, n)
		}
	}
	if !slices.ContainsFunc(group, func(n library.Note) bool { return n.Path == path }) || len(group) < 2 {
		return noteedit.Edit{}, ErrWarningGone
	}
	keeper, _ := noteedit.DuplicateIDKeeper(group)
	if keeper.Path == path {
		return noteedit.Edit{}, ErrKeepsID
	}
	now := w.now().Now()
	id := noteedit.NewID(path, cur.Created, now, fc.taken)
	reason := w.text(ctx, "fix.reason_duplicate_id", "id", id, "old", cur.ID, "keeper", keeper.Path)
	e, err := noteedit.ProposeFixDuplicateID(path, src, id, reason, now)
	if err == nil {
		fc.taken[id] = true
	}
	return e, err
}
