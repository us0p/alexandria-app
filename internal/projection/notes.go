// Package projection holds the cache's projectors (see internal/cache): they
// turn the event log into SQLite tables, and the queries here read them back.
// Every table can be dropped and rebuilt from the log at any time.
package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
)

// Querier is what the read queries need: *sql.DB or *sql.Tx.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Notes projects scan.applied events into the notes table: the current
// version of every Note, as of the last applied Scan.
type Notes struct{}

// Name implements cache.Projector.
func (Notes) Name() string { return "notes" }

// Version implements cache.Projector.
func (Notes) Version() int { return 1 }

// Migrate implements cache.Projector.
func (Notes) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE notes (
		path        TEXT PRIMARY KEY,
		note_id     TEXT NOT NULL,
		hash        TEXT NOT NULL,
		size        INTEGER NOT NULL,
		mod_time_ns INTEGER NOT NULL,
		title       TEXT NOT NULL,
		topics      TEXT NOT NULL
	)`)
	return err
}

// Apply implements cache.Projector.
func (Notes) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	ev, ok, err := library.ScanAppliedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	for _, p := range ev.Removed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM notes WHERE path = ?`, p); err != nil {
			return err
		}
	}
	for _, r := range ev.Renamed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM notes WHERE path = ?`, r.From); err != nil {
			return err
		}
	}
	for _, n := range ev.Notes {
		topics, err := json.Marshal(n.Topics)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO notes (path, note_id, hash, size, mod_time_ns, title, topics)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (path) DO UPDATE SET note_id = excluded.note_id, hash = excluded.hash, size = excluded.size,
				mod_time_ns = excluded.mod_time_ns, title = excluded.title, topics = excluded.topics`,
			n.Path, n.ID, n.Hash, n.Size, n.ModTime.UnixNano(), n.Title, string(topics))
		if err != nil {
			return err
		}
	}
	return nil
}

// CurrentNotes returns the facts of every Note as of the last applied Scan,
// sorted by path.
func CurrentNotes(ctx context.Context, q Querier) ([]library.NoteFacts, error) {
	rows, err := q.QueryContext(ctx, `SELECT path, note_id, hash, size, mod_time_ns, title, topics FROM notes ORDER BY path`)
	if err != nil {
		return nil, fmt.Errorf("read notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []library.NoteFacts
	for rows.Next() {
		var (
			f      library.NoteFacts
			ns     int64
			topics string
		)
		if err := rows.Scan(&f.Path, &f.ID, &f.Hash, &f.Size, &ns, &f.Title, &topics); err != nil {
			return nil, fmt.Errorf("read notes: %w", err)
		}
		f.ModTime = time.Unix(0, ns).UTC()
		if err := json.Unmarshal([]byte(topics), &f.Topics); err != nil {
			return nil, fmt.Errorf("read notes: topics of %s: %w", f.Path, err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
