// Package usage records the AI Cost facts of the app: one event per
// successful LLM call, with the tokens it used, why it was made and, when a
// PriceSource knows it, what a token cost at that moment. The events live in
// the Library's event log, so every device's calls sum into one total (see
// projection.Usage).
package usage

import (
	"context"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
)

// Price is what a token cost when a call was made, stamped on the event so
// later price changes never rewrite the past.
type Price struct {
	// USDPerInputToken is the price of one input token, in US dollars.
	USDPerInputToken float64 `json:"usd_per_input_token"`
	// USDPerOutputToken is the price of one output token, in US dollars.
	USDPerOutputToken float64 `json:"usd_per_output_token"`
	// Source says where the price came from, for example "openrouter".
	Source string `json:"source,omitempty"`
	// FetchedAt is when the price was read from its Source.
	FetchedAt time.Time `json:"fetched_at,omitzero"`
	// Estimate is true when the price is a guess (for example the price of
	// a similar model) rather than the model's public price.
	Estimate bool `json:"estimate,omitempty"`
}

// Cost returns the US dollars of a call. Output tokens are billed as
// everything the model produced beyond the input, hidden reasoning included
// (Usage.Total can exceed Input+Output).
func (p Price) Cost(in, out, total int) float64 {
	billedOut := max(out, total-in)
	return float64(in)*p.USDPerInputToken + float64(billedOut)*p.USDPerOutputToken
}

// Call is the payload of the llm.usage event: one successful LLM call.
// Fields are only ever added; the price fields stay empty until a
// PriceSource is wired in.
type Call struct {
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	TotalTokens  int    `json:"total_tokens"`
	// Purpose is one of the llm.Purpose constants, or a newer one.
	Purpose string `json:"purpose"`
	// At is when the call finished.
	At time.Time `json:"at"`
	// Price is nil when no price was known at call time.
	Price *Price `json:"price,omitempty"`
}

// CalledKind is the event of one successful LLM call.
var CalledKind = eventlog.NewKind[Call]("llm.usage", 1)

// PriceSource finds the Price of a model at a moment. A later stage plugs
// the public price catalog in here; a nil PriceSource, or ok false, records
// the call without a price.
type PriceSource interface {
	PriceFor(ctx context.Context, provider, model string, at time.Time) (price Price, ok bool)
}

// Recorder turns successful LLM calls into usage events.
type Recorder struct {
	// Append writes the draft to the event log and projects it.
	Append func(ctx context.Context, d eventlog.Draft) error
	// Prices stamps each call with its price; nil leaves calls unpriced.
	Prices PriceSource
	// Now gives the time of the call; nil uses the system clock.
	Now func() time.Time
}

// Record appends the usage event of one successful call.
func (r Recorder) Record(ctx context.Context, req llm.Request, resp llm.Response) error {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	c := Call{
		Provider:     resp.Provider,
		Model:        resp.Model,
		InputTokens:  resp.Usage.Input,
		OutputTokens: resp.Usage.Output,
		TotalTokens:  resp.Usage.Total,
		Purpose:      req.Purpose,
		At:           now().UTC(),
	}
	if c.TotalTokens == 0 {
		c.TotalTokens = c.InputTokens + c.OutputTokens
	}
	if c.Purpose == "" {
		c.Purpose = llm.PurposeUnknown
	}
	if r.Prices != nil {
		if p, ok := r.Prices.PriceFor(ctx, c.Provider, c.Model, c.At); ok {
			c.Price = &p
		}
	}
	d, err := CalledKind.Draft(c)
	if err != nil {
		return err
	}
	return r.Append(ctx, d)
}

// Recording wraps p so every successful call is recorded. A failure to
// record never fails the call: the tokens are already spent.
func Recording(p llm.Provider, r Recorder) llm.Provider {
	if p == nil {
		return nil
	}
	return llm.ProviderFunc(func(ctx context.Context, req llm.Request) (llm.Response, error) {
		resp, err := p.Generate(ctx, req)
		if err == nil {
			_ = r.Record(context.WithoutCancel(ctx), req, resp)
		}
		return resp, err
	})
}
