package workspace

import (
	"context"
	"fmt"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/usage"
)

// recordingLLM wraps p so each successful call appends an llm.usage event.
// It takes no write lock (the log and the cache have their own), so it is
// safe to call from code that holds writeMu.
func (w *Workspace) recordingLLM(p llm.Provider) llm.Provider {
	return usage.Recording(p, usage.Recorder{
		Prices: w.prices,
		Now:    func() time.Time { return w.now().Now() },
		Append: func(ctx context.Context, d eventlog.Draft) error {
			if _, err := w.log.Append(d); err != nil {
				return fmt.Errorf("record usage: %w", err)
			}
			if _, err := w.cache.CatchUp(ctx); err != nil {
				return fmt.Errorf("project usage: %w", err)
			}
			return nil
		},
	})
}

// UsageDay returns the LLM usage of a local day ("2006-01-02") summed over
// every device of the Library: tokens, by purpose, by model, and the priced
// amount in USD with the count of calls that had no price.
func (w *Workspace) UsageDay(ctx context.Context, day string) (projection.UsageSummary, error) {
	return projection.UsageDay(ctx, w.cache.DB(), day)
}

// UsageMonth is UsageDay for a local month ("2006-01").
func (w *Workspace) UsageMonth(ctx context.Context, month string) (projection.UsageSummary, error) {
	return projection.UsageMonth(ctx, w.cache.DB(), month)
}

// UsageDays returns the totals of each day of a month that had calls, oldest
// first.
func (w *Workspace) UsageDays(ctx context.Context, month string) ([]projection.UsageSummary, error) {
	return projection.UsageDays(ctx, w.cache.DB(), month)
}
