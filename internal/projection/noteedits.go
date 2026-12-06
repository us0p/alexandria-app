package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
)

// EditState is where a Note Edit is.
type EditState string

// The Note Edit states.
const (
	// EditPending waits for the next Change Review (proposed, or postponed).
	EditPending EditState = "pending"
	// EditConflict was approved but met a change of the user's: an Edit
	// Conflict waiting to be resolved.
	EditConflict EditState = "conflict"
	// EditApplied was written into the Library: it is in Note History.
	EditApplied EditState = "applied"
	// EditDismissed will not be written.
	EditDismissed EditState = "dismissed"
)

// NoteEdits projects the noteedit events into two tables: note_edits (every
// proposed Note Edit and its state) and note_history (the edits written into
// the Library, with the patch actually written). Renamed Notes take their
// pending edits and history along.
type NoteEdits struct{}

// Name implements cache.Projector.
func (NoteEdits) Name() string { return "note_edits" }

// Version implements cache.Projector.
func (NoteEdits) Version() int { return 3 }

// Migrate implements cache.Projector.
func (NoteEdits) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE note_edits (
		id             TEXT PRIMARY KEY,
		path           TEXT NOT NULL,
		kind           TEXT NOT NULL,
		reason         TEXT NOT NULL,
		patch          TEXT NOT NULL,
		claim_id       TEXT NOT NULL,
		comment        TEXT NOT NULL,
		revert_of      TEXT NOT NULL,
		source         TEXT NOT NULL,
		chat           TEXT NOT NULL DEFAULT '',
		state          TEXT NOT NULL,
		proposed_at_ns INTEGER NOT NULL,
		seq            INTEGER NOT NULL
	);
	CREATE INDEX note_edits_by_state ON note_edits (state, path);
	CREATE TABLE note_history (
		edit_id       TEXT PRIMARY KEY,
		path          TEXT NOT NULL,
		kind          TEXT NOT NULL,
		reason        TEXT NOT NULL,
		patch         TEXT NOT NULL,
		before_hash   TEXT NOT NULL,
		after_hash    TEXT NOT NULL,
		revert_of     TEXT NOT NULL,
		resolved      INTEGER NOT NULL,
		applied_at_ns INTEGER NOT NULL,
		seq           INTEGER NOT NULL,
		reverted_by   TEXT
	);
	CREATE INDEX note_history_by_path ON note_history (path, seq);`)
	return err
}

// Apply implements cache.Projector.
func (NoteEdits) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	if p, ok, err := noteedit.ProposedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		patch, err := json.Marshal(p.Patch)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO note_edits
			(id, path, kind, reason, patch, claim_id, comment, revert_of, source, chat, state, proposed_at_ns, seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM note_edits))
			ON CONFLICT (id) DO NOTHING`,
			p.ID, p.Path, string(p.Kind), p.Reason, string(patch), p.ClaimID, p.Comment, p.RevertOf, string(p.Source), p.Chat, string(EditPending), e.At.UnixNano())
		return err
	}
	if c, ok, err := noteedit.ConflictedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE note_edits SET state = ? WHERE id = ? AND state IN (?, ?)`,
			string(EditConflict), c.EditID, string(EditPending), string(EditConflict))
		return err
	}
	if d, ok, err := noteedit.DismissedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE note_edits SET state = ? WHERE id = ? AND state IN (?, ?)`,
			string(EditDismissed), d.EditID, string(EditPending), string(EditConflict))
		return err
	}
	if a, ok, err := noteedit.AppliedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyApplied(ctx, tx, e, a)
	}
	scan, ok, err := library.ScanAppliedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	for _, r := range scan.Renamed {
		if _, err := tx.ExecContext(ctx, `UPDATE note_edits SET path = ? WHERE path = ? AND state IN (?, ?)`,
			r.To, r.From, string(EditPending), string(EditConflict)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE note_history SET path = ? WHERE path = ?`, r.To, r.From); err != nil {
			return err
		}
	}
	return nil
}

// applyApplied records an edit written into the Library. The first record
// of an edit wins; a revert marks the entry it undoes.
func applyApplied(ctx context.Context, tx *sql.Tx, e eventlog.Event, a noteedit.Applied) error {
	patch, err := json.Marshal(a.Patch)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO note_history
		(edit_id, path, kind, reason, patch, before_hash, after_hash, revert_of, resolved, applied_at_ns, seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM note_history))
		ON CONFLICT (edit_id) DO NOTHING`,
		a.EditID, a.Path, string(a.Kind), a.Reason, string(patch), a.Patch.From, a.Patch.To, a.RevertOf, a.Resolved, e.At.UnixNano())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE note_edits SET state = ? WHERE id = ?`, string(EditApplied), a.EditID); err != nil {
		return err
	}
	if a.RevertOf != "" {
		_, err = tx.ExecContext(ctx, `UPDATE note_history SET reverted_by = ? WHERE edit_id = ? AND reverted_by IS NULL`, a.EditID, a.RevertOf)
	}
	return err
}

// EditRow is a Note Edit with its state.
type EditRow struct {
	noteedit.Edit
	State      EditState
	ProposedAt time.Time
}

const editColumns = `id, path, kind, reason, patch, claim_id, comment, revert_of, source, chat, state, proposed_at_ns`

func scanEdit(row interface{ Scan(...any) error }) (EditRow, error) {
	var (
		r     EditRow
		kind  string
		src   string
		patch string
		state string
		ns    int64
	)
	if err := row.Scan(&r.ID, &r.Path, &kind, &r.Reason, &patch, &r.ClaimID, &r.Comment, &r.RevertOf, &src, &r.Chat, &state, &ns); err != nil {
		return r, err
	}
	r.Kind, r.Source, r.State, r.ProposedAt = noteedit.Kind(kind), noteedit.Source(src), EditState(state), time.Unix(0, ns).UTC()
	if err := json.Unmarshal([]byte(patch), &r.Patch); err != nil {
		return r, fmt.Errorf("patch of edit %s: %w", r.ID, err)
	}
	return r, nil
}

// NoteEditsIn returns the Note Edits in the given states, oldest first.
func NoteEditsIn(ctx context.Context, q Querier, states ...EditState) ([]EditRow, error) {
	if len(states) == 0 {
		return nil, nil
	}
	args := make([]any, len(states))
	for i, s := range states {
		args[i] = string(s)
	}
	rows, err := q.QueryContext(ctx, `SELECT `+editColumns+` FROM note_edits
		WHERE state IN (?`+strings.Repeat(", ?", len(states)-1)+`) ORDER BY seq`, args...)
	if err != nil {
		return nil, fmt.Errorf("read note edits: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []EditRow
	for rows.Next() {
		r, err := scanEdit(rows)
		if err != nil {
			return nil, fmt.Errorf("read note edits: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NoteEdit returns one Note Edit by id.
func NoteEdit(ctx context.Context, q Querier, id string) (EditRow, bool, error) {
	r, err := scanEdit(q.QueryRowContext(ctx, `SELECT `+editColumns+` FROM note_edits WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, fmt.Errorf("read note edit: %w", err)
	}
	return r, true, nil
}

// EditCounts counts the Note Edits waiting for a Change Review and the Edit
// Conflicts waiting to be resolved.
func EditCounts(ctx context.Context, q Querier) (pending, conflicts int, err error) {
	err = q.QueryRowContext(ctx, `SELECT
		COUNT(CASE WHEN state = ? AND kind <> ? THEN 1 END),
		COUNT(CASE WHEN state = ? THEN 1 END)
		FROM note_edits`, string(EditPending), string(noteedit.KindRevert), string(EditConflict)).Scan(&pending, &conflicts)
	if err != nil {
		return 0, 0, fmt.Errorf("count note edits: %w", err)
	}
	return pending, conflicts, nil
}

// HistoryEntry is one Note Edit the app wrote into the Library.
type HistoryEntry struct {
	noteedit.Applied
	At time.Time
	// RevertedBy is the id of the revert that undid it, or "".
	RevertedBy string
}

// HistoryFile is a file with Note History.
type HistoryFile struct {
	Path    string
	Entries int
	Last    time.Time
}

// HistoryFiles lists the files the app edited, the most recent first.
func HistoryFiles(ctx context.Context, q Querier) ([]HistoryFile, error) {
	rows, err := q.QueryContext(ctx, `SELECT path, COUNT(*), MAX(applied_at_ns) FROM note_history
		GROUP BY path ORDER BY MAX(applied_at_ns) DESC, path`)
	if err != nil {
		return nil, fmt.Errorf("read note history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []HistoryFile
	for rows.Next() {
		var (
			f  HistoryFile
			ns int64
		)
		if err := rows.Scan(&f.Path, &f.Entries, &ns); err != nil {
			return nil, fmt.Errorf("read note history: %w", err)
		}
		f.Last = time.Unix(0, ns).UTC()
		out = append(out, f)
	}
	return out, rows.Err()
}

const historyColumns = `edit_id, path, kind, reason, patch, revert_of, resolved, applied_at_ns, COALESCE(reverted_by, '')`

func scanHistory(row interface{ Scan(...any) error }) (HistoryEntry, error) {
	var (
		h     HistoryEntry
		kind  string
		patch string
		ns    int64
	)
	if err := row.Scan(&h.EditID, &h.Path, &kind, &h.Reason, &patch, &h.RevertOf, &h.Resolved, &ns, &h.RevertedBy); err != nil {
		return h, err
	}
	h.Kind, h.At = noteedit.Kind(kind), time.Unix(0, ns).UTC()
	if err := json.Unmarshal([]byte(patch), &h.Patch); err != nil {
		return h, fmt.Errorf("patch of history entry %s: %w", h.EditID, err)
	}
	return h, nil
}

// History returns the Note History of one file, the most recent first.
func History(ctx context.Context, q Querier, path string) ([]HistoryEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+historyColumns+` FROM note_history WHERE path = ? ORDER BY seq DESC`, path)
	if err != nil {
		return nil, fmt.Errorf("read note history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []HistoryEntry
	for rows.Next() {
		h, err := scanHistory(rows)
		if err != nil {
			return nil, fmt.Errorf("read note history: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// HistoryOf returns the Note History entry of one applied edit.
func HistoryOf(ctx context.Context, q Querier, editID string) (HistoryEntry, bool, error) {
	h, err := scanHistory(q.QueryRowContext(ctx, `SELECT `+historyColumns+` FROM note_history WHERE edit_id = ?`, editID))
	if errors.Is(err, sql.ErrNoRows) {
		return h, false, nil
	}
	if err != nil {
		return h, false, fmt.Errorf("read note history: %w", err)
	}
	return h, true, nil
}

// ClaimRow is a Claim and whether it still takes part in sessions.
type ClaimRow struct {
	claims.Claim
	// Inactive is true for a Retired or superseded Claim.
	Inactive bool
}

// ClaimByID returns a Claim by id, retired or not.
func ClaimByID(ctx context.Context, q Querier, id string) (claimRow ClaimRow, ok bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT id, note_path, note_id, note_hash, text, quote, start_line, end_line, section, prompt_version, model,
		retired_at_ns IS NOT NULL OR superseded_by IS NOT NULL FROM claims WHERE id = ?`, id).
		Scan(&claimRow.ID, &claimRow.NotePath, &claimRow.NoteID, &claimRow.NoteHash, &claimRow.Text, &claimRow.Quote,
			&claimRow.StartLine, &claimRow.EndLine, &claimRow.Section, &claimRow.PromptVersion, &claimRow.Model, &claimRow.Inactive)
	if errors.Is(err, sql.ErrNoRows) {
		return claimRow, false, nil
	}
	if err != nil {
		return claimRow, false, fmt.Errorf("read claim: %w", err)
	}
	return claimRow, true, nil
}
