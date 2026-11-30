package launch

import (
	"context"
	"os"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/settings"
	"github.com/us0p/alexandria-app/internal/translation"
)

// Seams for tests: the environment and the provider factory. Tests replace
// newProvider with a fake so they never call the network.
var (
	getenv      = os.Getenv
	newProvider = settings.NewProvider
	executable  = os.Executable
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
	c, model, err := b.client(ctx)
	return claims.Extractor{LLM: c, Model: model}, err
}

// client builds the retrying, budgeted LLM Client from the current settings
// and returns it with the model it uses.
func (b *settingsBackend) client(ctx context.Context) (llm.Provider, string, error) {
	st, err := b.store.Load()
	if err != nil {
		return nil, "", &llm.Error{Kind: llm.KindNotConfigured, Message: "não foi possível ler as configurações", Code: llm.CodeSettingsUnreadable, Err: err}
	}
	p, model, err := newProvider(ctx, st, getenv)
	if err != nil {
		return nil, "", err
	}
	budget := &llm.Budget{Ledger: b.ledger, Limit: st.DailyTokenBudget}
	return llm.NewClient(p, llm.Options{Budget: budget}), model, nil
}

// generator builds a Question Generator from the current settings.
func (b *settingsBackend) generator(ctx context.Context) (questions.Generator, error) {
	c, model, err := b.client(ctx)
	return questions.Generator{LLM: c, Model: model}, err
}

// corrector builds a Corrector of open answers from the current settings.
func (b *settingsBackend) corrector(ctx context.Context) (review.Corrector, error) {
	c, model, err := b.client(ctx)
	return review.Corrector{LLM: c, Model: model}, err
}

// translator builds a Translator of Claims and Questions from the current
// settings, behind the same retrying, budgeted Client as extraction.
func (b *settingsBackend) translator(ctx context.Context) (translation.Translator, error) {
	c, model, err := b.client(ctx)
	return translation.Translator{LLM: c, Model: model}, err
}

// appLanguage is this machine's App Language, the default of a Library that
// never chose one.
func (b *settingsBackend) appLanguage() applang.Language {
	st, err := b.store.Load()
	if err != nil {
		return applang.Default
	}
	return st.AppLanguage
}

// newClaimsPerDay is the daily intake of new Claims from the settings.
func (b *settingsBackend) newClaimsPerDay() int {
	st, err := b.store.Load()
	if err != nil {
		return settings.DefaultNewClaimsPerDay
	}
	return st.NewClaimsPerDay
}

// correctionLLM builds the LLM for content corrections from the current
// settings, behind the same retrying, budgeted Client as extraction.
func (b *settingsBackend) correctionLLM(ctx context.Context) (llm.Provider, error) {
	c, _, err := b.client(ctx)
	return c, err
}

// judge builds the Contradiction judge from the current settings, behind
// the same retrying, budgeted Client as extraction.
func (b *settingsBackend) judge(ctx context.Context) (claims.Judge, error) {
	c, model, err := b.client(ctx)
	return claims.Judge{LLM: c, Model: model}, err
}

// inferrer builds the inferrer of Link relations (M8) from the current
// settings, behind the same retrying, budgeted Client as extraction.
func (b *settingsBackend) inferrer(ctx context.Context) (links.Inferrer, error) {
	c, model, err := b.client(ctx)
	return links.Inferrer{LLM: c, Model: model}, err
}

// newLinksPerDay is the daily intake of new Link items from the settings.
func (b *settingsBackend) newLinksPerDay() int {
	st, err := b.store.Load()
	if err != nil {
		return settings.DefaultNewLinksPerDay
	}
	return st.NewLinksPerDay
}
