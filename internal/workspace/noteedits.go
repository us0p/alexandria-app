package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
)

// NoteEditConfig sets up the Note Edits that need an LLM.
type NoteEditConfig struct {
	// NewProvider builds the LLM for content corrections from the current
	// settings. Nil turns corrections off.
	NewProvider func(ctx context.Context) (llm.Provider, error)
}

// Errors of the Note Edit operations.
var (
	ErrUnknownEdit     = errors.New("workspace: no such note edit")
	ErrAlreadyReverted = errors.New("workspace: the note edit was already reverted")
	ErrUnknownClaim    = errors.New("workspace: no such claim")
	ErrClaimRetired    = errors.New("workspace: the claim is retired")
	ErrNotConflict     = errors.New("workspace: the note edit is not an edit conflict")
)

// ErrCorrectionOff explains that no LLM is set up for corrections.
var ErrCorrectionOff = &llm.Error{Kind: llm.KindNotConfigured, Message: "as correções de conteúdo estão desligadas", Code: llm.CodeCorrectionOff}

func (w *Workspace) now() eventlog.Clock {
	if w.clock == nil {
		return eventlog.SystemClock{}
	}
	return w.clock
}

// record appends drafts and projects them. The caller holds writeMu.
func (w *Workspace) record(ctx context.Context, drafts ...eventlog.Draft) error {
	if len(drafts) == 0 {
		return nil
	}
	for _, d := range drafts {
		if _, err := w.log.Append(d); err != nil {
			return fmt.Errorf("record note edit: %w", err)
		}
	}
	if _, err := w.cache.CatchUp(ctx); err != nil {
		return fmt.Errorf("project note edits: %w", err)
	}
	return nil
}

func draft[T any](k eventlog.Kind[T], payload T, out *[]eventlog.Draft) error {
	d, err := k.Draft(payload)
	if err != nil {
		return err
	}
	*out = append(*out, d)
	return nil
}

// propose records new Note Edits, dismissing the open ones they replace.
// The caller holds writeMu.
func (w *Workspace) propose(ctx context.Context, edits []noteedit.Edit, replaced []string) error {
	var drafts []eventlog.Draft
	for _, id := range replaced {
		if err := draft(noteedit.DismissedKind, noteedit.Dismissed{EditID: id, Reason: noteedit.DismissSuperseded}, &drafts); err != nil {
			return err
		}
	}
	for _, e := range edits {
		if err := draft(noteedit.ProposedKind, e, &drafts); err != nil {
			return err
		}
	}
	return w.record(ctx, drafts...)
}

// ProposeMissingIDs proposes adding an id to every Note of the last applied
// Scan that has none (the "Gerar ids que faltam" action). A Note that
// already has a pending id proposal for its current text is skipped; one
// whose text changed since gets a new proposal in place of the old. Notes
// whose frontmatter is not valid YAML are left alone. It returns how many
// edits it proposed.
func (w *Workspace) ProposeMissingIDs(ctx context.Context) (int, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	snap, _ := w.Applied()
	open, err := projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditPending, projection.EditConflict)
	if err != nil {
		return 0, err
	}
	taken := map[string]bool{}
	for _, n := range snap.Notes {
		if n.ID != "" {
			taken[n.ID] = true
		}
	}
	pendingID := map[string]projection.EditRow{}
	for _, e := range open {
		if e.Kind == noteedit.KindAddID {
			pendingID[e.Path] = e
		}
	}
	now := w.now().Now()
	var edits []noteedit.Edit
	var replaced []string
	for _, n := range snap.Notes {
		if n.ID != "" {
			continue
		}
		src, err := w.readNote(n.Path)
		if err != nil {
			continue // gone or unreadable: the next Scan will say
		}
		prev, hasPrev := pendingID[n.Path]
		if hasPrev && prev.Patch.From == noteedit.Hash(src) {
			continue
		}
		parsed := library.ParseNote(n.Path, src, library.FileMeta{})
		id := noteedit.NewID(n.Path, parsed.Created, now, taken)
		e, err := noteedit.ProposeAddID(n.Path, src, id, now)
		if err != nil {
			continue
		}
		taken[id] = true
		edits = append(edits, e)
		if hasPrev {
			replaced = append(replaced, prev.ID)
		}
	}
	return len(edits), w.propose(ctx, edits, replaced)
}

// proposeLinkUpdates proposes rewriting the Links a Scan's renames broke,
// in every Note that has one. before is the snapshot the Scan was compared
// with. The caller holds writeMu.
func (w *Workspace) proposeLinkUpdates(ctx context.Context, before library.Snapshot, res library.ScanResult) error {
	if len(res.Diff.Renamed) == 0 {
		return nil
	}
	r := noteedit.NewRenames(before, res.Snapshot, res.Diff.Renamed)
	now := w.now().Now()
	var edits []noteedit.Edit
	for _, n := range res.Snapshot.Notes {
		if len(n.Links) == 0 {
			continue
		}
		src, err := w.readNote(n.Path)
		if err != nil || noteedit.Hash(src) != n.Hash {
			continue
		}
		e, ok, err := noteedit.ProposeLinkUpdates(n.Path, src, r, now)
		if err != nil || !ok {
			continue
		}
		edits = append(edits, e)
	}
	return w.propose(ctx, edits, nil)
}

// FlagClaim proposes a correction for the Claim with that id, which the
// user flagged as wrong ("A nota está errada aqui") with an optional
// comment.
func (w *Workspace) FlagClaim(ctx context.Context, claimID, comment string) (noteedit.Edit, error) {
	row, ok, err := projection.ClaimByID(ctx, w.cache.DB(), claimID)
	if err != nil {
		return noteedit.Edit{}, err
	}
	if !ok {
		return noteedit.Edit{}, ErrUnknownClaim
	}
	if row.Inactive {
		return noteedit.Edit{}, ErrClaimRetired
	}
	return w.ProposeCorrection(ctx, row.Claim, comment)
}

// ReportNoteError proposes a correction for the Claim behind an answer in
// the Daily Review: on the Correction screen the user said the Note itself
// is wrong ("A nota está errada"), with an optional comment. The correction
// waits in the Change Review like any other Note Edit. The answer and its
// Correction stay as they are: overturning the Correction is a Dispute. The
// Correction is returned even when the proposal fails, so the screen can be
// shown again.
func (w *Workspace) ReportNoteError(ctx context.Context, answerID, comment string) (Correction, noteedit.Edit, error) {
	c, err := w.Correction(ctx, answerID)
	if err != nil {
		return c, noteedit.Edit{}, err
	}
	if c.Claim.ID == "" {
		// An answer about a Link (M8) rests on no single passage to
		// correct.
		return c, noteedit.Edit{}, ErrNoClaimToCorrect
	}
	e, err := w.FlagClaim(ctx, c.Claim.ID, comment)
	return c, e, err
}

// ProposeCorrection asks the LLM for the minimal change that corrects the
// passage of c and records it as a pending Note Edit for the next Change
// Review. It is the entry point for both triggers: a Claim flagged on the
// Claims screen and a Note reported wrong from a Correction in the Daily
// Review (ReportNoteError). A pending correction of
// the same Claim is replaced.
func (w *Workspace) ProposeCorrection(ctx context.Context, c claims.Claim, comment string) (noteedit.Edit, error) {
	return w.proposeCorrection(ctx, c, comment, "", "", nil)
}

// proposeCorrection is ProposeCorrection for what triggered it: source
// (noteedit.SourceContradiction, or "" for the user) and a prefix on the
// edit's reason that says it to the user.
func (w *Workspace) proposeCorrection(ctx context.Context, c claims.Claim, comment, reasonPrefix string, source noteedit.Source, rejected *noteedit.Rejection) (noteedit.Edit, error) {
	if w.edits.NewProvider == nil {
		return noteedit.Edit{}, ErrCorrectionOff
	}
	p, err := w.edits.NewProvider(ctx)
	if err != nil {
		return noteedit.Edit{}, err
	}
	src, err := w.readNote(c.NotePath)
	if err != nil {
		return noteedit.Edit{}, err
	}
	e, _, err := noteedit.Corrector{LLM: w.recordingLLM(p), Language: w.appLang(ctx)}.ProposeCorrectionAgain(ctx, c, src, comment, rejected, w.now().Now())
	if err != nil {
		return noteedit.Edit{}, err
	}
	e.Reason, e.Source = reasonPrefix+e.Reason, source
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	open, err := projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditPending)
	if err != nil {
		return noteedit.Edit{}, err
	}
	var replaced []string
	for _, o := range open {
		if o.Kind != noteedit.KindCorrection || o.ClaimID != c.ID {
			continue
		}
		if o.ID == e.ID {
			// The very same edit is already pending: replacing it with
			// itself would dismiss it.
			return e, nil
		}
		replaced = append(replaced, o.ID)
	}
	return e, w.propose(ctx, []noteedit.Edit{e}, replaced)
}

// PendingEdits returns the Note Edits of the next Change Review, oldest
// first: every proposed or postponed edit except reverts, which never need
// one.
func (w *Workspace) PendingEdits(ctx context.Context) ([]projection.EditRow, error) {
	rows, err := projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditPending)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(r projection.EditRow) bool { return r.Kind == noteedit.KindRevert }), nil
}

// EditCounts counts the pending Change Review items and Edit Conflicts.
func (w *Workspace) EditCounts(ctx context.Context) (pending, conflicts int, err error) {
	return projection.EditCounts(ctx, w.cache.DB())
}

// Approval is what approving a Change Review did.
type Approval struct {
	// Applied counts the edits written; Conflicts the ones that became
	// Edit Conflicts; Missing the ones whose file is gone (they stay
	// pending).
	Applied, Conflicts, Missing int
	// Written maps each file written to its new content hash.
	Written map[string]string
}

// ApproveEdits approves the pending Note Edits with these ids, as one
// Change Review. Each file's edits are applied in order and the file is
// written once, atomically. An edit whose file the user changed since it
// was proposed becomes an Edit Conflict instead. Pending edits not in ids
// are postponed: they stay for the next Change Review.
func (w *Workspace) ApproveEdits(ctx context.Context, ids []string) (Approval, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	pending, err := projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditPending)
	if err != nil {
		return Approval{}, err
	}
	var paths []string
	byPath := map[string][]noteedit.Edit{}
	for _, e := range pending {
		if e.Kind == noteedit.KindRevert || !slices.Contains(ids, e.ID) {
			continue
		}
		if _, seen := byPath[e.Path]; !seen {
			paths = append(paths, e.Path)
		}
		byPath[e.Path] = append(byPath[e.Path], e.Edit)
	}

	a := Approval{Written: map[string]string{}}
	var drafts []eventlog.Draft
	var errs []error
	for _, p := range paths {
		edits := byPath[p]
		current, err := w.readNote(p)
		if isMissing(err) {
			a.Missing += len(edits)
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		o := noteedit.ApplyEdits(current, edits)
		if o.Changed() {
			if err := w.writeNote(p, o.Text, noteedit.Hash(current)); err != nil {
				errs = append(errs, err)
				continue
			}
			a.Written[p] = noteedit.Hash(o.Text)
		}
		for _, x := range o.Applied {
			if err := draft(noteedit.AppliedKind, x, &drafts); err != nil {
				return a, err
			}
		}
		for _, c := range o.Conflicts {
			if err := draft(noteedit.ConflictedKind, noteedit.Conflicted{EditID: c.ID, Path: p, FileHash: noteedit.Hash(current)}, &drafts); err != nil {
				return a, err
			}
		}
		a.Applied += len(o.Applied)
		a.Conflicts += len(o.Conflicts)
	}
	if err := w.record(ctx, drafts...); err != nil {
		errs = append(errs, err)
	}
	return a, errors.Join(errs...)
}

// EditConflicts returns the Edit Conflicts waiting to be resolved.
func (w *Workspace) EditConflicts(ctx context.Context) ([]projection.EditRow, error) {
	return projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditConflict)
}

// ConflictState is an Edit Conflict merged against the file as it is now.
type ConflictState struct {
	Edit projection.EditRow
	// Merge is the three-way merge of the edit into the current file.
	Merge noteedit.Merge
	// FileHash is the hash of the file the merge was computed on; resolving
	// checks the file still has it.
	FileHash string
	// Missing is true when the file is gone.
	Missing bool
}

// EditConflict merges the Edit Conflict with that id into its file as it
// is now.
func (w *Workspace) EditConflict(ctx context.Context, id string) (ConflictState, error) {
	row, ok, err := projection.NoteEdit(ctx, w.cache.DB(), id)
	if err != nil {
		return ConflictState{}, err
	}
	if !ok {
		return ConflictState{}, ErrUnknownEdit
	}
	if row.State != projection.EditConflict {
		return ConflictState{Edit: row}, ErrNotConflict
	}
	current, err := w.readNote(row.Path)
	if isMissing(err) {
		return ConflictState{Edit: row, Missing: true}, nil
	}
	if err != nil {
		return ConflictState{Edit: row}, err
	}
	return ConflictState{Edit: row, Merge: row.Merge(current), FileHash: noteedit.Hash(current)}, nil
}

// ResolveConflict writes the Edit Conflict with that id as resolved, one
// Resolution per conflicting hunk, in order, and returns the file's new
// content hash. fileHash is the FileHash the resolutions were chosen
// against; when the file changed since, nothing is written and the error
// wraps ErrFileChanged. When the result is the file as it is (the user kept
// their version everywhere), the edit is dismissed instead and the hash is
// "".
func (w *Workspace) ResolveConflict(ctx context.Context, id, fileHash string, res []noteedit.Resolution) (string, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	st, err := w.EditConflict(ctx, id)
	if err != nil {
		return "", err
	}
	if st.Missing || st.FileHash != fileHash {
		return "", fmt.Errorf("%s: %w", st.Edit.Path, ErrFileChanged)
	}
	text, err := st.Merge.Resolve(res)
	if err != nil {
		return "", err
	}
	current, err := w.readNote(st.Edit.Path)
	if err != nil {
		return "", err
	}
	var drafts []eventlog.Draft
	if text == string(current) {
		if err := draft(noteedit.DismissedKind, noteedit.Dismissed{EditID: id, Reason: noteedit.DismissByUser}, &drafts); err != nil {
			return "", err
		}
		return "", w.record(ctx, drafts...)
	}
	if err := w.writeNote(st.Edit.Path, []byte(text), fileHash); err != nil {
		return "", err
	}
	if err := draft(noteedit.AppliedKind, st.Edit.Resolved(current, []byte(text)), &drafts); err != nil {
		return "", err
	}
	return noteedit.Hash([]byte(text)), w.record(ctx, drafts...)
}

// DismissConflict gives up on an Edit Conflict: the file is left as it is.
func (w *Workspace) DismissConflict(ctx context.Context, id string) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	row, ok, err := projection.NoteEdit(ctx, w.cache.DB(), id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrUnknownEdit
	}
	if row.State != projection.EditConflict {
		return ErrNotConflict
	}
	var drafts []eventlog.Draft
	if err := draft(noteedit.DismissedKind, noteedit.Dismissed{EditID: id, Reason: noteedit.DismissByUser}, &drafts); err != nil {
		return err
	}
	return w.record(ctx, drafts...)
}

// HistoryFiles lists the files with Note History, the most recent first.
func (w *Workspace) HistoryFiles(ctx context.Context) ([]projection.HistoryFile, error) {
	return projection.HistoryFiles(ctx, w.cache.DB())
}

// History returns the Note History of one file, the most recent first.
func (w *Workspace) History(ctx context.Context, path string) ([]projection.HistoryEntry, error) {
	return projection.History(ctx, w.cache.DB(), path)
}

// Reversal is what reverting a Note Edit did.
type Reversal struct {
	// RevertID is the id of the revert edit.
	RevertID string
	// Conflict is true when the user changed the same lines since: the
	// revert is an Edit Conflict waiting in the conflict editor.
	Conflict bool
	// Hash is the file's new content hash when it was written.
	Hash string
}

// RevertEdit undoes the applied Note Edit with that id: the user's own
// action, so it needs no Change Review. It three-way merges the edit's
// reverse into the file as it is now (base = the text after the edit, the
// user's version = the current file, the app's = the text before the
// edit). A clean merge is written straight away; when the user changed the
// same lines since, the revert becomes an Edit Conflict.
func (w *Workspace) RevertEdit(ctx context.Context, editID string) (Reversal, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	entry, ok, err := projection.HistoryOf(ctx, w.cache.DB(), editID)
	if err != nil {
		return Reversal{}, err
	}
	if !ok {
		return Reversal{}, ErrUnknownEdit
	}
	if entry.RevertedBy != "" {
		return Reversal{}, ErrAlreadyReverted
	}
	open, err := projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditPending, projection.EditConflict)
	if err != nil {
		return Reversal{}, err
	}
	for _, o := range open {
		if o.RevertOf == editID {
			return Reversal{RevertID: o.ID, Conflict: true}, nil
		}
	}
	current, err := w.readNote(entry.Path)
	if err != nil {
		return Reversal{}, err
	}
	rev := noteedit.Revert(entry.Applied, w.now().Now())
	o := noteedit.ApplyRevert(current, rev)
	var drafts []eventlog.Draft
	if err := draft(noteedit.ProposedKind, rev, &drafts); err != nil {
		return Reversal{}, err
	}
	r := Reversal{RevertID: rev.ID}
	if len(o.Conflicts) > 0 {
		r.Conflict = true
		if err := draft(noteedit.ConflictedKind, noteedit.Conflicted{EditID: rev.ID, Path: rev.Path, FileHash: noteedit.Hash(current)}, &drafts); err != nil {
			return r, err
		}
		return r, w.record(ctx, drafts...)
	}
	if err := w.writeNote(entry.Path, o.Text, noteedit.Hash(current)); err != nil {
		return r, err
	}
	r.Hash = noteedit.Hash(o.Text)
	if err := draft(noteedit.AppliedKind, o.Applied[0], &drafts); err != nil {
		return r, err
	}
	return r, w.record(ctx, drafts...)
}

// ErrNotRejectable says the Note Edit is no longer waiting in Change Review: it
// was applied, is an Edit Conflict, or was dismissed already.
var ErrNotRejectable = errors.New("workspace: the note edit is not waiting in change review")

// Rejected is what rejecting a Note Edit did.
type Rejected struct {
	// Asked is true when the model was asked for another edit.
	Asked bool
	// Replacement is the new edit that now takes the place of the rejected
	// one, when Asked and the model proposed one.
	Replacement noteedit.Edit
}

// RejectEdit rejects the pending Note Edit with that id ("Recusar…" in
// Change Review): it records the rejection with the user's reason and drops
// the edit, whatever happens next. When askAgain is set, the reason is not
// empty and the edit was written by the model (noteedit.WrittenByModel), it
// then asks the model for another edit for the same target, shown the
// rejected diff and the reason; the new edit waits in Change Review in the
// old one's place. Any other edit is just dropped, and a dropped Warning fix
// is not proposed again.
//
// When asking again fails, the rejection stands and the error comes back
// with a Rejected whose Asked is true.
func (w *Workspace) RejectEdit(ctx context.Context, id, reason string, askAgain bool) (Rejected, error) {
	reason = strings.TrimSpace(reason)
	old, err := w.recordRejection(ctx, id, reason)
	if err != nil {
		return Rejected{}, err
	}
	if !askAgain || reason == "" || !noteedit.WrittenByModel(old.Kind) {
		return Rejected{}, nil
	}
	rej := noteedit.RejectionOf(old.Edit, reason)
	e, err := w.regenerate(ctx, old, &rej)
	return Rejected{Asked: true, Replacement: e}, err
}

// recordRejection drops the pending edit and records why.
func (w *Workspace) recordRejection(ctx context.Context, id, reason string) (projection.EditRow, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	row, ok, err := projection.NoteEdit(ctx, w.cache.DB(), id)
	if err != nil {
		return row, err
	}
	if !ok {
		return row, ErrUnknownEdit
	}
	if row.State != projection.EditPending || row.Kind == noteedit.KindRevert {
		return row, ErrNotRejectable
	}
	var drafts []eventlog.Draft
	if err := draft(noteedit.DismissedKind, noteedit.Dismissed{EditID: id, Reason: noteedit.DismissRejected, Comment: reason}, &drafts); err != nil {
		return row, err
	}
	return row, w.record(ctx, drafts...)
}

// regenerate asks the model for another edit for the target of old.
func (w *Workspace) regenerate(ctx context.Context, old projection.EditRow, rej *noteedit.Rejection) (noteedit.Edit, error) {
	if old.Kind == noteedit.KindChat {
		return w.regenerateChatEdit(ctx, old, rej)
	}
	if old.Kind == noteedit.KindCorrection {
		row, ok, err := projection.ClaimByID(ctx, w.cache.DB(), old.ClaimID)
		if err != nil {
			return noteedit.Edit{}, err
		}
		if !ok {
			return noteedit.Edit{}, ErrUnknownClaim
		}
		if row.Inactive {
			return noteedit.Edit{}, ErrClaimRetired
		}
		prefix := ""
		if old.Source == noteedit.SourceContradiction {
			prefix = contradictionPrefix
		}
		return w.proposeCorrection(ctx, row.Claim, old.Comment, prefix, old.Source, rej)
	}
	var code library.WarningCode
	for c, k := range fixKinds {
		if k == old.Kind {
			code = c
		}
	}
	fc, err := w.fixContext(ctx)
	if err != nil {
		return noteedit.Edit{}, err
	}
	fc.rejected = rej
	e, err := w.buildFix(ctx, fc, old.Path, code)
	if err != nil {
		return noteedit.Edit{}, err
	}
	if _, err := w.proposeFixes(ctx, []noteedit.Edit{e}); err != nil {
		return noteedit.Edit{}, err
	}
	return e, nil
}

// contradictionPrefix begins the reason of a correction that a Contradiction
// proposed.
const contradictionPrefix = "Contradição: "
