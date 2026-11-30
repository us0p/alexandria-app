package launch

import (
	"context"
	"time"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/pricing"
	"github.com/us0p/alexandria-app/internal/settings"
	"github.com/us0p/alexandria-app/internal/usage"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// Price sources named on a usage event.
const (
	sourceOpenRouter = "openrouter"
	sourceLocal      = "local"
)

// priceLookup is the part of the price feeds the recorder needs.
type priceLookup interface {
	PriceAt(ref pricing.ModelRef, t time.Time) (pricing.ModelPrice, pricing.PriceStatus)
	Status() pricing.Availability
}

// priceSource prices each LLM call with the price feeds (ADR 0008). It
// implements usage.PriceSource. Lookups are in memory: they never delay a
// call.
type priceSource struct {
	feeds priceLookup
	// settings reads the current provider setup: the base URL says whether
	// the model is local, which the call itself does not tell.
	settings func() (settings.Settings, error)
}

// PriceFor implements usage.PriceSource.
//
//   - a local model costs nothing: a zero price from source "local";
//   - a model the catalog does not know has no price (ok false);
//   - otherwise the price in force at the call. It is an Estimate when the
//     feed has not answered since the start of that day: the price may have
//     changed without the app knowing.
func (p priceSource) PriceFor(_ context.Context, provider, model string, at time.Time) (usage.Price, bool) {
	ref := pricing.ModelRef{Provider: provider, Model: model}
	if st, err := p.settings(); err == nil {
		if ref.Provider == "" {
			ref.Provider = string(st.Provider)
		}
		if ref.Model == "" {
			ref.Model = st.Model
			if ref.Model == "" && st.Provider == settings.ProviderGemini {
				ref.Model = llm.DefaultGeminiModel
			}
		}
		if ref.Provider == string(settings.ProviderOpenAI) {
			ref.BaseURL = st.BaseURL
		}
	}
	price, status := p.feeds.PriceAt(ref, at)
	switch status {
	case pricing.PriceLocal:
		return usage.Price{Source: sourceLocal, FetchedAt: at}, true
	case pricing.PriceOK:
		// ObservedAt is when the price last changed, not when the feed last
		// answered, so the estimate flag reads the feed's own status.
		fetched := p.feeds.Status().Prices.LastSuccess
		if fetched.IsZero() {
			fetched = price.ObservedAt
		}
		local := at.In(time.Local)
		dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
		return usage.Price{
			USDPerInputToken:  price.InputPerToken,
			USDPerOutputToken: price.OutputPerToken,
			Source:            sourceOpenRouter,
			FetchedAt:         fetched,
			Estimate:          fetched.Before(dayStart),
		}, true
	default:
		return usage.Price{}, false
	}
}

// wirePrices makes every LLM call of the Library carry its price. Without
// feeds (nil) calls are recorded unpriced.
func wirePrices(cfg *workspace.Config, store *settings.Store, feeds priceLookup) {
	if feeds == nil {
		return
	}
	cfg.Prices = priceSource{feeds: feeds, settings: store.Load}
}
