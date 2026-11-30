package projection

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/usage"
)

// Usage projects the llm.usage events of every device into one row per call,
// so the AI Cost sums across the Library's devices. The day and month of a
// call are in Location (nil is time.Local), like the economy's days.
type Usage struct {
	Location *time.Location
}

// Name implements cache.Projector.
func (Usage) Name() string { return "usage" }

// Version implements cache.Projector.
func (Usage) Version() int { return 1 }

// Migrate implements cache.Projector.
func (Usage) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE usage_calls (
		event_id TEXT PRIMARY KEY,
		device   TEXT NOT NULL,
		day      TEXT NOT NULL,
		month    TEXT NOT NULL,
		provider TEXT NOT NULL,
		model    TEXT NOT NULL,
		purpose  TEXT NOT NULL,
		input    INTEGER NOT NULL,
		output   INTEGER NOT NULL,
		total    INTEGER NOT NULL,
		priced   INTEGER NOT NULL,
		cost_usd REAL NOT NULL,
		estimate INTEGER NOT NULL
	);
	CREATE INDEX usage_calls_day ON usage_calls (day);
	CREATE INDEX usage_calls_month ON usage_calls (month)`)
	return err
}

// Apply implements cache.Projector.
func (u Usage) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	c, ok, err := usage.CalledKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	if c.InputTokens < 0 || c.OutputTokens < 0 || c.TotalTokens < 0 {
		return fmt.Errorf("%w: negative tokens", eventlog.ErrMalformedPayload)
	}
	loc := u.Location
	if loc == nil {
		loc = time.Local
	}
	at := c.At
	if at.IsZero() {
		at = e.At
	}
	at = at.In(loc)
	total := c.TotalTokens
	if total == 0 {
		total = c.InputTokens + c.OutputTokens
	}
	var cost float64
	var priced, estimate int
	if c.Price != nil {
		priced = 1
		cost = c.Price.Cost(c.InputTokens, c.OutputTokens, total)
		if c.Price.Estimate {
			estimate = 1
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_calls
		(event_id, device, day, month, provider, model, purpose, input, output, total, priced, cost_usd, estimate)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (event_id) DO NOTHING`,
		e.ID, e.Device, at.Format(time.DateOnly), at.Format("2006-01"), c.Provider, c.Model, c.Purpose,
		c.InputTokens, c.OutputTokens, total, priced, cost, estimate)
	return err
}

// UsageTotals is a sum of LLM calls.
type UsageTotals struct {
	Calls        int
	InputTokens  int
	OutputTokens int
	// Tokens is every billed token, hidden reasoning included.
	Tokens int
	// CostUSD is the amount of the priced calls, in US dollars.
	CostUSD float64
	// Unpriced counts the calls that carry no price: CostUSD leaves them
	// out, so a nonzero Unpriced means the amount is a lower bound.
	Unpriced int
	// Estimated counts the priced calls whose price is an estimate.
	Estimated int
}

// UsageGroup is the UsageTotals of one purpose or model.
type UsageGroup struct {
	// Key is the purpose or the model.
	Key string
	UsageTotals
}

// UsageSummary is the usage of a day or a month, across all devices.
type UsageSummary struct {
	// Period is the day ("2026-11-30") or month ("2026-11").
	Period string
	UsageTotals
	// ByPurpose and ByModel are sorted by tokens, largest first.
	ByPurpose []UsageGroup
	ByModel   []UsageGroup
}

// UsageDay returns the usage of one local day ("2006-01-02").
func UsageDay(ctx context.Context, q Querier, day string) (UsageSummary, error) {
	return usageSummary(ctx, q, "day", day)
}

// UsageMonth returns the usage of one local month ("2006-01").
func UsageMonth(ctx context.Context, q Querier, month string) (UsageSummary, error) {
	return usageSummary(ctx, q, "month", month)
}

// UsageDays returns the usage of each day of a month that had calls, oldest
// first. Days carry totals only.
func UsageDays(ctx context.Context, q Querier, month string) ([]UsageSummary, error) {
	rows, err := q.QueryContext(ctx, `SELECT day, `+usageAggregates+` FROM usage_calls WHERE month = ? GROUP BY day ORDER BY day`, month)
	if err != nil {
		return nil, fmt.Errorf("read usage days: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []UsageSummary
	for rows.Next() {
		var s UsageSummary
		if err := rows.Scan(append([]any{&s.Period}, s.scanDest()...)...); err != nil {
			return nil, fmt.Errorf("read usage days: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

const usageAggregates = `COUNT(*), COALESCE(SUM(input), 0), COALESCE(SUM(output), 0), COALESCE(SUM(total), 0),
	COALESCE(SUM(cost_usd), 0), COALESCE(SUM(1 - priced), 0), COALESCE(SUM(estimate), 0)`

func (t *UsageTotals) scanDest() []any {
	return []any{&t.Calls, &t.InputTokens, &t.OutputTokens, &t.Tokens, &t.CostUSD, &t.Unpriced, &t.Estimated}
}

func usageSummary(ctx context.Context, q Querier, col, period string) (UsageSummary, error) {
	s := UsageSummary{Period: period}
	if err := q.QueryRowContext(ctx, `SELECT `+usageAggregates+` FROM usage_calls WHERE `+col+` = ?`, period).Scan(s.scanDest()...); err != nil {
		return s, fmt.Errorf("read usage: %w", err)
	}
	var err error
	if s.ByPurpose, err = usageGroups(ctx, q, col, "purpose", period); err != nil {
		return s, err
	}
	s.ByModel, err = usageGroups(ctx, q, col, "model", period)
	return s, err
}

func usageGroups(ctx context.Context, q Querier, col, by, period string) ([]UsageGroup, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+by+`, `+usageAggregates+` FROM usage_calls WHERE `+col+` = ? GROUP BY `+by, period)
	if err != nil {
		return nil, fmt.Errorf("read usage by %s: %w", by, err)
	}
	defer func() { _ = rows.Close() }()
	var out []UsageGroup
	for rows.Next() {
		var g UsageGroup
		if err := rows.Scan(append([]any{&g.Key}, g.scanDest()...)...); err != nil {
			return nil, fmt.Errorf("read usage by %s: %w", by, err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b UsageGroup) int {
		if a.Tokens != b.Tokens {
			return b.Tokens - a.Tokens
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out, nil
}
