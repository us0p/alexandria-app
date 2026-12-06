package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/eventlog"
)

// Chats projects the message events of the conversations into the
// chat_messages table. A message is keyed by its event id, so a replayed or
// duplicated event changes nothing, and a thread reads in the order the
// messages were written (time, then device and sequence: the log's own order), which every device computes the same
// whatever order the events reached it in.
type Chats struct{}

// Name implements cache.Projector.
func (Chats) Name() string { return "chats" }

// Version implements cache.Projector.
func (Chats) Version() int { return 1 }

// Migrate implements cache.Projector.
func (Chats) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE chat_messages (
		id        TEXT PRIMARY KEY,
		thread    TEXT NOT NULL,
		role      TEXT NOT NULL,
		text      TEXT NOT NULL,
		searched  INTEGER NOT NULL DEFAULT 0,
		sources   TEXT NOT NULL DEFAULT '[]',
		model     TEXT NOT NULL DEFAULT '',
		at_ns     INTEGER NOT NULL,
		device    TEXT NOT NULL,
		seq       INTEGER NOT NULL
	);
	CREATE INDEX chat_messages_by_thread ON chat_messages (thread, at_ns, device, seq);`)
	return err
}

// Apply implements cache.Projector.
func (Chats) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	m, ok, err := chat.AppendedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	text := chat.Clean(m.Text)
	if m.Thread == "" || !m.Role.Valid() || text == "" {
		return fmt.Errorf("%w: chat message without thread, role or text", eventlog.ErrMalformedPayload)
	}
	sources := m.Sources
	if sources == nil {
		sources = []chat.Source{}
	}
	b, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO chat_messages (id, thread, role, text, searched, sources, model, at_ns, device, seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		e.ID, m.Thread, m.Role, text, m.Searched, string(b), m.Model, e.At.UnixNano(), e.Device, e.Seq)
	return err
}

// ChatMessages returns the messages of a thread, oldest first.
func ChatMessages(ctx context.Context, q Querier, thread string) ([]chat.Message, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, thread, role, text, searched, sources, model, at_ns
		FROM chat_messages WHERE thread = ? ORDER BY at_ns, device, seq`, thread)
	if err != nil {
		return nil, fmt.Errorf("read chat: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []chat.Message
	for rows.Next() {
		var (
			m       chat.Message
			sources string
		)
		if err := rows.Scan(&m.ID, &m.Thread, &m.Role, &m.Text, &m.Searched, &sources, &m.Model, &m.AtNS); err != nil {
			return nil, fmt.Errorf("read chat: %w", err)
		}
		if err := json.Unmarshal([]byte(sources), &m.Sources); err != nil {
			return nil, fmt.Errorf("read chat sources: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ChatCount returns how many messages a thread has.
func ChatCount(ctx context.Context, q Querier, thread string) (int, error) {
	rows, err := q.QueryContext(ctx, `SELECT COUNT(*) FROM chat_messages WHERE thread = ?`, thread)
	if err != nil {
		return 0, fmt.Errorf("count chat: %w", err)
	}
	defer func() { _ = rows.Close() }()
	n := 0
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			return 0, fmt.Errorf("count chat: %w", err)
		}
	}
	return n, rows.Err()
}
