// Package llm is the app's door to a large language model. Everything that
// needs generation (Claim extraction now, Questions and Corrections later)
// talks to a Provider, never to a vendor SDK, so domain code and tests stay
// free of the network.
//
// Two Providers ship: Gemini (the official google.golang.org/genai SDK) and
// any OpenAI-compatible Chat Completions endpoint, which also covers a local
// Ollama. Client wraps a Provider with what every call needs: a per-call
// timeout, retry with backoff on rate limits and server errors, and the daily
// token Budget.
package llm

import (
	"context"
)

// Provider generates one structured response.
type Provider interface {
	Generate(ctx context.Context, req Request) (Response, error)
}

// ProviderFunc adapts a function to Provider.
type ProviderFunc func(ctx context.Context, req Request) (Response, error)

// Generate implements Provider.
func (f ProviderFunc) Generate(ctx context.Context, req Request) (Response, error) {
	return f(ctx, req)
}

// Request is one generation call.
type Request struct {
	// System is the system prompt: the instructions.
	System string
	// User is the user content: the data the instructions apply to.
	User string
	// Schema is a JSON Schema the response must follow. When set, the
	// provider asks for JSON output constrained to it.
	Schema map[string]any
	// SchemaName names the schema, for providers that require one.
	SchemaName string
	// Temperature is the sampling temperature.
	Temperature float64
	// MaxTokens caps the output tokens; 0 leaves the provider default.
	MaxTokens int
	// WebSearch asks the provider to ground the answer in a web search. It
	// is a request, not a promise: a provider without search ignores it and
	// answers from the prompt alone (see WebSearcher). Search and a Schema
	// do not mix on every provider, so a call sets only one of them.
	WebSearch bool
	// Purpose says why the call is made (one of the Purpose constants); it
	// is recorded with the usage and never sent to the provider.
	Purpose string
}

// Response is the model's answer.
type Response struct {
	// Text is the output: JSON when the Request had a Schema.
	Text string
	// Usage is the tokens the call consumed.
	Usage Usage
	// Model is the model that answered.
	Model string
	// Provider names the provider that answered ("gemini", "openai").
	Provider string
	// Sources are the web pages the answer was grounded in, when the call
	// searched the web and the provider returned them. Duplicates (same
	// URL) are removed.
	Sources []Source
}

// Source is a web page a search-grounded answer cites.
type Source struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url"`
}

// WebSearcher is implemented by a Provider that can ground a call in a web
// search (ADR 0011). SupportsWebSearch says whether the configured model can
// do it right now, so the interface can tell the user before they ask. A
// Provider that does not implement it has no search.
//
// To use search a feature checks CanSearch, sets Request.WebSearch and reads
// Response.Sources; when CanSearch is false it still makes the call, without
// search, and says so to the user.
type WebSearcher interface {
	SupportsWebSearch() bool
}

// CanSearch reports whether p can ground a call in a web search. Wrappers of
// a Provider (Client, usage recording) pass the capability of what they wrap.
func CanSearch(p Provider) bool {
	s, ok := p.(WebSearcher)
	return ok && s.SupportsWebSearch()
}

// Wrap returns a Provider that calls gen and reports the web search
// capability of inner, for decorators (recording usage, for one) that must
// not hide what the provider they wrap can do.
func Wrap(inner Provider, gen ProviderFunc) Provider { return wrapped{ProviderFunc: gen, inner: inner} }

type wrapped struct {
	ProviderFunc
	inner Provider
}

// SupportsWebSearch implements WebSearcher.
func (w wrapped) SupportsWebSearch() bool { return CanSearch(w.inner) }

// dedupSources drops sources without a URL and repeated URLs, keeping order.
func dedupSources(in []Source) []Source {
	seen := map[string]bool{}
	var out []Source
	for _, s := range in {
		if s.URL == "" || seen[s.URL] {
			continue
		}
		seen[s.URL] = true
		out = append(out, s)
	}
	return out
}

// Usage counts the tokens of one call.
type Usage struct {
	Input  int `json:"input"`
	Output int `json:"output"`
	// Total is every billed token, including a model's hidden reasoning,
	// so it may exceed Input+Output.
	Total int `json:"total"`
}

// Add returns the sum of u and o.
func (u Usage) Add(o Usage) Usage {
	return Usage{Input: u.Input + o.Input, Output: u.Output + o.Output, Total: u.Total + o.Total}
}

// Model is a model a provider offers.
type Model struct {
	// ID is what a Request is sent to, for example "gemini-3.5-flash-lite".
	ID string
	// Name is the human-readable name, or the ID.
	Name string
}

// ModelLister lists the models a provider offers for generation.
type ModelLister interface {
	Models(ctx context.Context) ([]Model, error)
}
