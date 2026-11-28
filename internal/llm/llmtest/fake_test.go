package llmtest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
)

func TestFakeRepliesInOrderThenFallsBack(t *testing.T) {
	boom := errors.New("boom")
	f := &llmtest.Fake{
		Replies: []llmtest.Reply{{Resp: llm.Response{Text: "one"}}, {Err: boom}},
		Func:    func(r llm.Request) (llm.Response, error) { return llm.Response{Text: "fn:" + r.User}, nil },
	}
	if r, _ := f.Generate(t.Context(), llm.Request{User: "a"}); r.Text != "one" {
		t.Errorf("first = %q", r.Text)
	}
	if _, err := f.Generate(t.Context(), llm.Request{User: "b"}); !errors.Is(err, boom) {
		t.Errorf("second err = %v", err)
	}
	if r, _ := f.Generate(t.Context(), llm.Request{User: "c"}); r.Text != "fn:c" {
		t.Errorf("third = %q", r.Text)
	}
	if calls := f.Calls(); len(calls) != 3 || calls[2].User != "c" {
		t.Errorf("calls = %+v", calls)
	}
}

func TestFakeDefaultsAndCancellation(t *testing.T) {
	f := &llmtest.Fake{}
	if r, err := f.Generate(t.Context(), llm.Request{}); err != nil || r.Text != "{}" {
		t.Errorf("default = %q, %v", r.Text, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.Generate(ctx, llm.Request{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled err = %v", err)
	}
}
