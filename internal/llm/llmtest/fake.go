// Package llmtest provides a fake llm.Provider for tests. It never touches
// the network.
package llmtest

import (
	"context"
	"sync"

	"github.com/us0p/alexandria-app/internal/llm"
)

// Fake is a scripted llm.Provider. Each call takes the next entry of Replies;
// when they run out it calls Func, and with no Func it answers "{}".
type Fake struct {
	mu      sync.Mutex
	Replies []Reply
	Func    func(req llm.Request) (llm.Response, error)
	// Search is what SupportsWebSearch reports.
	Search bool
	calls  []llm.Request
}

// Reply is one scripted answer.
type Reply struct {
	Resp llm.Response
	Err  error
}

// Generate implements llm.Provider.
func (f *Fake) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if err := ctx.Err(); err != nil {
		return llm.Response{}, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, req)
	var next *Reply
	if len(f.Replies) > 0 {
		r := f.Replies[0]
		f.Replies = f.Replies[1:]
		next = &r
	}
	fn := f.Func
	f.mu.Unlock()
	switch {
	case next != nil:
		return next.Resp, next.Err
	case fn != nil:
		return fn(req)
	default:
		return llm.Response{Text: "{}"}, nil
	}
}

// SupportsWebSearch implements llm.WebSearcher with the Search field.
func (f *Fake) SupportsWebSearch() bool { return f.Search }

// Calls returns the requests received so far.
func (f *Fake) Calls() []llm.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]llm.Request(nil), f.calls...)
}
