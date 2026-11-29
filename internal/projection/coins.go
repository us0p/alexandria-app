package projection

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/progress"
)

// Coins projects the coins.earned events into a ledger. The balance is its
// sum plus the Coins the Challenge runs earned, which projection.Challenges
// derives from challenge.finished, plus the Coins of Daily Missions and
// Achievements and minus the Streak Freezes bought, which
// projection.Economy derives. A coins.earned from a Challenge, recorded by older versions, is
// ignored, so those Coins are not counted twice.
type Coins struct{}

// Name implements cache.Projector.
func (Coins) Name() string { return "coins" }

// Version implements cache.Projector.
func (Coins) Version() int { return 2 }

// Migrate implements cache.Projector.
func (Coins) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE coins_ledger (
		event_id TEXT PRIMARY KEY,
		amount   INTEGER NOT NULL,
		source   TEXT NOT NULL,
		ref      TEXT NOT NULL,
		day      TEXT NOT NULL,
		at_ns    INTEGER NOT NULL
	)`)
	return err
}

// Apply implements cache.Projector.
func (Coins) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	c, ok, err := progress.CoinsEarnedKind.Decode(e)
	if err != nil || !ok || c.Source == progress.CoinSourceChallenge {
		return err
	}
	if c.Amount <= 0 {
		return fmt.Errorf("%w: %d Coins earned", eventlog.ErrMalformedPayload, c.Amount)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO coins_ledger (event_id, amount, source, ref, day, at_ns) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (event_id) DO NOTHING`, e.ID, c.Amount, c.Source, c.Ref, c.Day, e.At.UnixNano())
	return err
}

// CoinBalance returns the Coins the user holds: the ledger, the Coins
// derived from the Challenge runs and from the economy (Daily Missions and
// Achievements), less the valid Streak Freeze purchases.
func CoinBalance(ctx context.Context, q Querier) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT (SELECT COALESCE(SUM(amount), 0) FROM coins_ledger)
		+ (SELECT COALESCE(SUM(coins), 0) FROM challenge_runs)
		+ (SELECT COALESCE(SUM(amount), 0) FROM economy_credits)
		- (SELECT COUNT(*) FROM economy_freezes WHERE valid = 1) * ?`, economy.FreezePrice).Scan(&n); err != nil {
		return 0, fmt.Errorf("read coins: %w", err)
	}
	return n, nil
}
