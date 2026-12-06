package llm

import (
	"context"
	"time"
)

// Default Client settings.
const (
	DefaultTimeout   = 60 * time.Second
	DefaultAttempts  = 4
	DefaultBaseDelay = 2 * time.Second
)

// Options configure a Client. Zero values take the defaults.
type Options struct {
	// Timeout bounds each attempt.
	Timeout time.Duration
	// Attempts is how many times a rate-limited or failing call is sent.
	Attempts int
	// BaseDelay is the wait before the first retry; it doubles each time.
	BaseDelay time.Duration
	// Sleep waits between attempts. Tests replace it so they never wait.
	Sleep func(ctx context.Context, d time.Duration) error
	// Budget, when set, is checked before each call and charged after it.
	Budget *Budget
	// OnUsage, when set, is told the usage of every successful call.
	OnUsage func(Usage)
}

// Client is a Provider with a per-call timeout, retries with exponential
// backoff on HTTP 429 and 5xx, and the daily Budget.
type Client struct {
	p    Provider
	opts Options
}

// NewClient wraps p.
func NewClient(p Provider, opts Options) *Client {
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.Attempts <= 0 {
		opts.Attempts = DefaultAttempts
	}
	if opts.BaseDelay <= 0 {
		opts.BaseDelay = DefaultBaseDelay
	}
	if opts.Sleep == nil {
		opts.Sleep = sleep
	}
	return &Client{p: p, opts: opts}
}

// SupportsWebSearch implements WebSearcher: the Client can search when the
// Provider it wraps can.
func (c *Client) SupportsWebSearch() bool { return CanSearch(c.p) }

// Generate implements Provider.
func (c *Client) Generate(ctx context.Context, req Request) (Response, error) {
	if c.opts.Budget != nil {
		if err := c.opts.Budget.Check(); err != nil {
			return Response{}, err
		}
	}
	var (
		resp Response
		err  error
	)
	delay := c.opts.BaseDelay
	for attempt := 1; ; attempt++ {
		resp, err = c.attempt(ctx, req)
		if err == nil || attempt >= c.opts.Attempts || !retryable(err) {
			break
		}
		if serr := c.opts.Sleep(ctx, delay); serr != nil {
			return Response{}, serr
		}
		delay *= 2
	}
	if err != nil {
		return Response{}, err
	}
	if c.opts.Budget != nil {
		if err := c.opts.Budget.Record(resp.Usage); err != nil {
			return resp, err
		}
	}
	if c.opts.OnUsage != nil {
		c.opts.OnUsage(resp.Usage)
	}
	return resp, nil
}

func (c *Client) attempt(ctx context.Context, req Request) (Response, error) {
	actx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
	defer cancel()
	resp, err := c.p.Generate(actx, req)
	if err == nil {
		return resp, nil
	}
	if ctx.Err() != nil {
		// The caller gave up; that is not the provider's failure.
		return Response{}, ctx.Err()
	}
	return Response{}, classify(err)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
