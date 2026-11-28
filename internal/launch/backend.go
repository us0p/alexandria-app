package launch

import (
	"context"
	"os"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/settings"
)

// Seams for tests: the environment and the provider factory. Tests replace
// newProvider with a fake so they never call the network.
var (
	getenv      = os.Getenv
	newProvider = settings.NewProvider
)

// settingsBackend connects the settings file, the usage ledger and the LLM
// providers. It backs both the Configurações screen and Claim extraction.
type settingsBackend struct {
	store  *settings.Store
	ledger llm.Ledger
}

func (b *settingsBackend) Load() (settings.Settings, error) { return b.store.Load() }

func (b *settingsBackend) Save(st settings.Settings) error { return b.store.Save(st) }

func (b *settingsBackend) Getenv(k string) string { return getenv(k) }

func (b *settingsBackend) Provider(ctx context.Context, st settings.Settings) (llm.Provider, error) {
	p, _, err := newProvider(ctx, st, getenv)
	return p, err
}

func (b *settingsBackend) SpentToday() (int, error) {
	spent, _, err := llm.Budget{Ledger: b.ledger}.Status()
	return spent, err
}

// extractor builds a Claim Extractor from the current settings, behind the
// retrying, budgeted Client.
func (b *settingsBackend) extractor(ctx context.Context) (claims.Extractor, error) {
	st, err := b.store.Load()
	if err != nil {
		return claims.Extractor{}, &llm.Error{Kind: llm.KindNotConfigured, Message: "não foi possível ler as configurações", Err: err}
	}
	p, model, err := newProvider(ctx, st, getenv)
	if err != nil {
		return claims.Extractor{}, err
	}
	budget := &llm.Budget{Ledger: b.ledger, Limit: st.DailyTokenBudget}
	return claims.Extractor{LLM: llm.NewClient(p, llm.Options{Budget: budget}), Model: model}, nil
}

// correctionLLM builds the LLM for content corrections from the current
// settings, behind the same retrying, budgeted Client as extraction.
func (b *settingsBackend) correctionLLM(ctx context.Context) (llm.Provider, error) {
	st, err := b.store.Load()
	if err != nil {
		return nil, &llm.Error{Kind: llm.KindNotConfigured, Message: "não foi possível ler as configurações", Err: err}
	}
	p, _, err := newProvider(ctx, st, getenv)
	if err != nil {
		return nil, err
	}
	return llm.NewClient(p, llm.Options{Budget: &llm.Budget{Ledger: b.ledger, Limit: st.DailyTokenBudget}}), nil
}
