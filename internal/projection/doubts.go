package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
)

// Doubts projects the Doubt events into the doubts table. Events apply in
// log order, so two devices that edited, resolved or deleted the same Doubt
// agree on the result: the last event wins, and an event for a Doubt that
// was deleted (or never seen) changes nothing.
//
// A renamed Note keeps its Doubts (scan.applied moves the link). A Note
// removed from the Library leaves the link in place: the Doubt is the
// user's own text and outlives the Note.
type Doubts struct{}

// Name implements cache.Projector.
func (Doubts) Name() string { return "doubts" }

// Version implements cache.Projector.
func (Doubts) Version() int { return 2 }

// Migrate implements cache.Projector.
func (Doubts) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE doubts (
		id               TEXT PRIMARY KEY,
		text             TEXT NOT NULL,
		state            TEXT NOT NULL,
		note_path        TEXT NOT NULL,
		topics           TEXT NOT NULL,
		question_id      TEXT NOT NULL,
		thread           TEXT NOT NULL DEFAULT '',
		snap_prompt      TEXT NOT NULL,
		snap_answer      TEXT NOT NULL,
		snap_correction  TEXT NOT NULL,
		at_ns            INTEGER NOT NULL,
		answer_text      TEXT,
		answer_searched  INTEGER NOT NULL DEFAULT 0,
		answer_sources   TEXT NOT NULL DEFAULT '[]',
		answer_model     TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX doubts_by_state ON doubts (state, at_ns);
	CREATE INDEX doubts_by_note ON doubts (note_path);`)
	return err
}

// Apply implements cache.Projector.
func (Doubts) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	if c, ok, err := doubt.CreatedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyDoubtCreated(ctx, tx, e, c)
	}
	if ed, ok, err := doubt.EditedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyDoubtEdited(ctx, tx, ed)
	}
	if s, ok, err := doubt.ResolvedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return setDoubtState(ctx, tx, s.DoubtID, doubt.Resolved)
	}
	if s, ok, err := doubt.ReopenedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return setDoubtState(ctx, tx, s.DoubtID, doubt.Open)
	}
	if d, ok, err := doubt.DeletedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM doubts WHERE id = ?`, d.DoubtID)
		return err
	}
	if a, ok, err := doubt.AnswerRecordedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		return applyDoubtAnswer(ctx, tx, a)
	}
	scan, ok, err := library.ScanAppliedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	for _, r := range scan.Renamed {
		if _, err := tx.ExecContext(ctx, `UPDATE doubts SET note_path = ? WHERE note_path = ?`, r.To, r.From); err != nil {
			return err
		}
	}
	return nil
}

func topicsJSON(topics []string) (string, error) {
	if topics == nil {
		topics = []string{}
	}
	b, err := json.Marshal(topics)
	return string(b), err
}

func applyDoubtCreated(ctx context.Context, tx *sql.Tx, e eventlog.Event, c doubt.Created) error {
	text := doubt.Clean(c.Text)
	if text == "" {
		return fmt.Errorf("%w: doubt without text", eventlog.ErrMalformedPayload)
	}
	topics, err := topicsJSON(c.Topics)
	if err != nil {
		return err
	}
	var snap doubt.Snapshot
	if c.Snapshot != nil {
		snap = *c.Snapshot
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO doubts
		(id, text, state, note_path, topics, question_id, thread, snap_prompt, snap_answer, snap_correction, at_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`,
		e.ID, text, doubt.Open, c.NotePath, topics, c.QuestionID, c.Thread, snap.Prompt, snap.Answer, snap.Correction, e.At.UnixNano())
	return err
}

func applyDoubtEdited(ctx context.Context, tx *sql.Tx, ed doubt.Edited) error {
	text := doubt.Clean(ed.Text)
	if text == "" {
		return fmt.Errorf("%w: doubt edited to no text", eventlog.ErrMalformedPayload)
	}
	topics, err := topicsJSON(ed.Topics)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE doubts SET text = ?, note_path = ?, topics = ? WHERE id = ?`, text, ed.NotePath, topics, ed.DoubtID)
	return err
}

func setDoubtState(ctx context.Context, tx *sql.Tx, id string, st doubt.State) error {
	_, err := tx.ExecContext(ctx, `UPDATE doubts SET state = ? WHERE id = ?`, st, id)
	return err
}

func applyDoubtAnswer(ctx context.Context, tx *sql.Tx, a doubt.AnswerRecorded) error {
	text := strings.TrimSpace(a.Text)
	if text == "" {
		return fmt.Errorf("%w: doubt answer without text", eventlog.ErrMalformedPayload)
	}
	sources := a.Sources
	if sources == nil {
		sources = []doubt.Source{}
	}
	b, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE doubts SET answer_text = ?, answer_searched = ?, answer_sources = ?, answer_model = ? WHERE id = ?`,
		text, a.Searched, string(b), a.Model, a.DoubtID)
	return err
}

const doubtColumns = `id, text, state, note_path, topics, question_id, thread, snap_prompt, snap_answer, snap_correction, at_ns,
	answer_text, answer_searched, answer_sources, answer_model`

func scanDoubts(rows *sql.Rows) ([]doubt.Doubt, error) {
	defer func() { _ = rows.Close() }()
	var out []doubt.Doubt
	for rows.Next() {
		var (
			d        doubt.Doubt
			topics   string
			answer   sql.NullString
			searched bool
			sources  string
			model    string
		)
		if err := rows.Scan(&d.ID, &d.Text, &d.State, &d.NotePath, &topics, &d.QuestionID, &d.Thread,
			&d.Snapshot.Prompt, &d.Snapshot.Answer, &d.Snapshot.Correction, &d.CreatedAtNS,
			&answer, &searched, &sources, &model); err != nil {
			return nil, fmt.Errorf("read doubts: %w", err)
		}
		if err := json.Unmarshal([]byte(topics), &d.Topics); err != nil {
			return nil, fmt.Errorf("read doubt topics: %w", err)
		}
		if answer.Valid {
			a := &doubt.Answer{Text: answer.String, Searched: searched, Model: model}
			if err := json.Unmarshal([]byte(sources), &a.Sources); err != nil {
				return nil, fmt.Errorf("read doubt sources: %w", err)
			}
			d.Answer = a
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DoubtsIn returns the Doubts in a state, newest first.
func DoubtsIn(ctx context.Context, q Querier, st doubt.State) ([]doubt.Doubt, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+doubtColumns+` FROM doubts WHERE state = ? ORDER BY at_ns DESC, id DESC`, st)
	if err != nil {
		return nil, fmt.Errorf("read doubts: %w", err)
	}
	return scanDoubts(rows)
}

// DoubtByID returns one Doubt.
func DoubtByID(ctx context.Context, q Querier, id string) (doubt.Doubt, bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+doubtColumns+` FROM doubts WHERE id = ?`, id)
	if err != nil {
		return doubt.Doubt{}, false, fmt.Errorf("read doubt: %w", err)
	}
	ds, err := scanDoubts(rows)
	if err != nil || len(ds) == 0 {
		return doubt.Doubt{}, false, err
	}
	return ds[0], true, nil
}

// DoubtByThread returns the Doubt saved from a conversation, or false when
// none was. The oldest wins when two devices saved the same thread.
func DoubtByThread(ctx context.Context, q Querier, thread string) (doubt.Doubt, bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+doubtColumns+` FROM doubts WHERE thread = ? AND thread <> '' ORDER BY at_ns, id LIMIT 1`, thread)
	if err != nil {
		return doubt.Doubt{}, false, fmt.Errorf("read doubt: %w", err)
	}
	ds, err := scanDoubts(rows)
	if err != nil || len(ds) == 0 {
		return doubt.Doubt{}, false, err
	}
	return ds[0], true, nil
}

// DoubtCounts returns how many Doubts are open and how many are resolved.
func DoubtCounts(ctx context.Context, q Querier) (open, resolved int, err error) {
	rows, err := q.QueryContext(ctx, `SELECT state, COUNT(*) FROM doubts GROUP BY state`)
	if err != nil {
		return 0, 0, fmt.Errorf("count doubts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			st doubt.State
			n  int
		)
		if err := rows.Scan(&st, &n); err != nil {
			return 0, 0, fmt.Errorf("count doubts: %w", err)
		}
		if st == doubt.Open {
			open = n
		} else {
			resolved = n
		}
	}
	return open, resolved, rows.Err()
}
