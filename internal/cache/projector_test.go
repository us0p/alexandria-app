package cache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// The projectors below exist only to prove the mechanism. Real projections
// arrive with later milestones.

type tick struct {
	Name string `json:"name"`
}

var tickKind = eventlog.NewKind[tick]("test.tick", 1)

// counterProjector counts test.tick events per name and remembers the last
// one seen, which makes its state depend on the order events are applied in.
type counterProjector struct{ version int }

func (counterProjector) Name() string { return "counter" }

func (p counterProjector) Version() int {
	if p.version == 0 {
		return 1
	}
	return p.version
}

func (counterProjector) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE counter_ticks (
		name        TEXT PRIMARY KEY,
		count       INTEGER NOT NULL,
		last_event  TEXT NOT NULL,
		last_device TEXT NOT NULL
	)`)
	return err
}

func (counterProjector) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	t, ok, err := tickKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO counter_ticks (name, count, last_event, last_device) VALUES (?, 1, ?, ?)
		ON CONFLICT (name) DO UPDATE SET count = count + 1, last_event = excluded.last_event, last_device = excluded.last_device`,
		t.Name, e.ID, e.Device)
	return err
}

// journalProjector writes a row for every tick, then refuses ticks named
// "skip-me" (ErrSkipEvent) or "explode" (a hard error) after writing, so tests
// can check that skipped events leave no partial writes.
type journalProjector struct{}

func (journalProjector) Name() string { return "journal" }
func (journalProjector) Version() int { return 1 }

func (journalProjector) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE journal_entries (event_id TEXT PRIMARY KEY, name TEXT NOT NULL)`)
	return err
}

func (journalProjector) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	t, ok, err := tickKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO journal_entries (event_id, name) VALUES (?, ?)`, e.ID, t.Name); err != nil {
		return err
	}
	switch t.Name {
	case "skip-me":
		return fmt.Errorf("%w: test refuses %s", ErrSkipEvent, e.ID)
	case "explode":
		return errors.New("projector bug")
	}
	return nil
}
