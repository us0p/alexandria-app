package llm_test

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
)

// noSleep records the backoff delays instead of waiting.
type noSleep struct{ delays []time.Duration }

func (n *noSleep) sleep(_ context.Context, d time.Duration) error {
	n.delays = append(n.delays, d)
	return nil
}

func ok(text string, total int) llmtest.Reply {
	return llmtest.Reply{Resp: llm.Response{Text: text, Usage: llm.Usage{Input: total / 2, Output: total - total/2, Total: total}}}
}

func fail(kind llm.Kind, status int) llmtest.Reply {
	return llmtest.Reply{Err: &llm.Error{Kind: kind, Status: status}}
}

func TestClientRetriesRateLimitsAndServerErrorsWithBackoff(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{fail(llm.KindQuota, 429), fail(llm.KindServer, 503), ok("{}", 10)}}
	s := &noSleep{}
	c := llm.NewClient(fake, llm.Options{Sleep: s.sleep, BaseDelay: time.Second})

	resp, err := c.Generate(t.Context(), llm.Request{User: "x"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Text != "{}" || len(fake.Calls()) != 3 {
		t.Errorf("resp %q after %d calls, want {} after 3", resp.Text, len(fake.Calls()))
	}
	if len(s.delays) != 2 || s.delays[0] != time.Second || s.delays[1] != 2*time.Second {
		t.Errorf("delays = %v, want [1s 2s]", s.delays)
	}
}

func TestClientGivesUpAfterAttempts(t *testing.T) {
	fake := &llmtest.Fake{Func: func(llm.Request) (llm.Response, error) {
		return llm.Response{}, &llm.Error{Kind: llm.KindQuota, Status: 429}
	}}
	s := &noSleep{}
	c := llm.NewClient(fake, llm.Options{Sleep: s.sleep, Attempts: 3})

	_, err := c.Generate(t.Context(), llm.Request{})
	if llm.KindOf(err) != llm.KindQuota {
		t.Fatalf("err = %v, want quota", err)
	}
	if len(fake.Calls()) != 3 {
		t.Errorf("calls = %d, want 3", len(fake.Calls()))
	}
}

func TestClientDoesNotRetryAuthOrBadRequest(t *testing.T) {
	for _, kind := range []llm.Kind{llm.KindAuth, llm.KindBadRequest, llm.KindInvalidResponse} {
		fake := &llmtest.Fake{Replies: []llmtest.Reply{fail(kind, 400), ok("{}", 1)}}
		c := llm.NewClient(fake, llm.Options{Sleep: (&noSleep{}).sleep})
		_, err := c.Generate(t.Context(), llm.Request{})
		if llm.KindOf(err) != kind || len(fake.Calls()) != 1 {
			t.Errorf("%s: err %v after %d calls, want one call", kind, err, len(fake.Calls()))
		}
	}
}

func TestClientTimesOutEachAttempt(t *testing.T) {
	slow := llm.ProviderFunc(func(ctx context.Context, _ llm.Request) (llm.Response, error) {
		<-ctx.Done()
		return llm.Response{}, ctx.Err()
	})
	c := llm.NewClient(slow, llm.Options{Timeout: time.Millisecond, Attempts: 1})

	_, err := c.Generate(t.Context(), llm.Request{})
	if llm.KindOf(err) != llm.KindTimeout {
		t.Fatalf("err = %v, want timeout", err)
	}
}

func TestClientReturnsCallerCancellationAsIs(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := llm.NewClient(&llmtest.Fake{}, llm.Options{})

	if _, err := c.Generate(ctx, llm.Request{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestClientClassifiesNetworkErrors(t *testing.T) {
	down := llm.ProviderFunc(func(context.Context, llm.Request) (llm.Response, error) {
		return llm.Response{}, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	})
	c := llm.NewClient(down, llm.Options{Attempts: 1})

	_, err := c.Generate(t.Context(), llm.Request{})
	if llm.KindOf(err) != llm.KindNetwork {
		t.Fatalf("err = %v, want network", err)
	}
}

func TestClientChargesTheBudgetAndStopsWhenSpent(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local)
	budget := &llm.Budget{Ledger: &llm.MemoryLedger{}, Limit: 100, Now: func() time.Time { return now }}
	fake := &llmtest.Fake{Func: func(llm.Request) (llm.Response, error) {
		return llm.Response{Text: "{}", Usage: llm.Usage{Input: 40, Output: 20, Total: 60}}, nil
	}}
	var seen []llm.Usage
	c := llm.NewClient(fake, llm.Options{Budget: budget, OnUsage: func(u llm.Usage) { seen = append(seen, u) }})

	for range 2 {
		if _, err := c.Generate(t.Context(), llm.Request{}); err != nil {
			t.Fatalf("Generate: %v", err)
		}
	}
	_, err := c.Generate(t.Context(), llm.Request{})
	if llm.KindOf(err) != llm.KindBudget {
		t.Fatalf("third call err = %v, want budget", err)
	}
	if len(fake.Calls()) != 2 || len(seen) != 2 {
		t.Errorf("calls %d, usage reports %d, want 2 and 2", len(fake.Calls()), len(seen))
	}
	if spent, limit, _ := budget.Status(); spent != 120 || limit != 100 {
		t.Errorf("status = %d/%d, want 120/100", spent, limit)
	}

	now = now.Add(24 * time.Hour)
	if _, err := c.Generate(t.Context(), llm.Request{}); err != nil {
		t.Errorf("next day: %v, want the budget renewed", err)
	}
}

func TestBudgetDefaultsAndUsageWithoutTotal(t *testing.T) {
	b := llm.Budget{Ledger: &llm.MemoryLedger{}}
	if _, limit, _ := b.Status(); limit != llm.DefaultDailyBudget {
		t.Errorf("limit = %d, want default %d", limit, llm.DefaultDailyBudget)
	}
	if err := b.Record(llm.Usage{Input: 3, Output: 4}); err != nil {
		t.Fatal(err)
	}
	if spent, _, _ := b.Status(); spent != 7 {
		t.Errorf("spent = %d, want 7", spent)
	}
}

func TestFileLedgerPersistsAndPrunesOldDays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	l := &llm.FileLedger{Path: path}
	for d := 1; d <= 40; d++ {
		day := time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		if err := l.Add(day, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Add("2026-11-09", 5); err != nil {
		t.Fatal(err)
	}

	again := &llm.FileLedger{Path: path}
	if got, _ := again.Spent("2026-11-09"); got != 45 {
		t.Errorf("Spent(2026-11-09) = %d, want 40+5", got)
	}
	if got, _ := again.Spent("2026-10-01"); got != 0 {
		t.Errorf("oldest day kept: %d", got)
	}
}

func TestKindOf(t *testing.T) {
	cases := []struct {
		err  error
		want llm.Kind
	}{
		{nil, ""},
		{&llm.Error{Kind: llm.KindAuth}, llm.KindAuth},
		{context.DeadlineExceeded, llm.KindTimeout},
		{errors.New("boom"), llm.KindNetwork},
	}
	for _, c := range cases {
		if got := llm.KindOf(c.err); got != c.want {
			t.Errorf("KindOf(%v) = %q, want %q", c.err, got, c.want)
		}
	}
	if s := (&llm.Error{Kind: llm.KindQuota, Status: 429, Message: "slow down"}).Error(); s != "llm: quota (HTTP 429): slow down" {
		t.Errorf("Error() = %q", s)
	}
}
