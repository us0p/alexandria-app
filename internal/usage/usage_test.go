package usage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/usage"
)

type prices map[string]usage.Price

func (p prices) PriceFor(_ context.Context, _, model string, _ time.Time) (usage.Price, bool) {
	pr, ok := p[model]
	return pr, ok
}

func TestRecordingFakeProvider(t *testing.T) {
	now := time.Date(2026, 11, 30, 23, 30, 0, 0, time.UTC)
	price := usage.Price{USDPerInputToken: 1e-6, USDPerOutputToken: 2e-6, Source: "openrouter", FetchedAt: now.Add(-time.Hour), Estimate: true}
	boom := errors.New("boom")
	tests := []struct {
		name   string
		reply  llmtest.Reply
		req    llm.Request
		prices usage.PriceSource
		want   *usage.Call // nil: no event
	}{
		{
			name:  "no price source leaves the price empty",
			reply: llmtest.Reply{Resp: llm.Response{Provider: "gemini", Model: "m1", Usage: llm.Usage{Input: 10, Output: 5, Total: 20}}},
			req:   llm.Request{Purpose: llm.PurposeClaimExtraction},
			want:  &usage.Call{Provider: "gemini", Model: "m1", InputTokens: 10, OutputTokens: 5, TotalTokens: 20, Purpose: "claim_extraction", At: now},
		},
		{
			name:   "price source stamps the price",
			reply:  llmtest.Reply{Resp: llm.Response{Provider: "openai", Model: "m2", Usage: llm.Usage{Input: 1, Output: 1, Total: 2}}},
			req:    llm.Request{Purpose: llm.PurposeContradiction},
			prices: prices{"m2": price},
			want:   &usage.Call{Provider: "openai", Model: "m2", InputTokens: 1, OutputTokens: 1, TotalTokens: 2, Purpose: "contradiction", At: now, Price: &price},
		},
		{
			name:   "unknown model stays unpriced",
			reply:  llmtest.Reply{Resp: llm.Response{Model: "m3", Usage: llm.Usage{Input: 1, Output: 1}}},
			req:    llm.Request{Purpose: "future_purpose"},
			prices: prices{"m2": price},
			want:   &usage.Call{Model: "m3", InputTokens: 1, OutputTokens: 1, TotalTokens: 2, Purpose: "future_purpose", At: now},
		},
		{
			name:  "missing purpose is unknown",
			reply: llmtest.Reply{Resp: llm.Response{Model: "m4"}},
			want:  &usage.Call{Model: "m4", Purpose: llm.PurposeUnknown, At: now},
		},
		{name: "failed call records nothing", reply: llmtest.Reply{Err: boom}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []eventlog.Draft
			rec := usage.Recorder{
				Prices: tt.prices,
				Now:    func() time.Time { return now },
				Append: func(_ context.Context, d eventlog.Draft) error { got = append(got, d); return nil },
			}
			fake := &llmtest.Fake{Replies: []llmtest.Reply{tt.reply}}
			_, err := usage.Recording(fake, rec).Generate(t.Context(), tt.req)
			if !errors.Is(err, tt.reply.Err) {
				t.Fatalf("err = %v", err)
			}
			if tt.want == nil {
				if len(got) != 0 {
					t.Fatalf("recorded %d events for a failed call", len(got))
				}
				return
			}
			if len(got) != 1 || got[0].Type != "llm.usage" || got[0].V != 1 {
				t.Fatalf("drafts = %+v", got)
			}
			c, ok, err := usage.CalledKind.Decode(eventlog.Event{Type: got[0].Type, V: got[0].V, Data: got[0].Data})
			if err != nil || !ok {
				t.Fatalf("decode: %v %v", ok, err)
			}
			if (c.Price == nil) != (tt.want.Price == nil) || (c.Price != nil && !c.Price.FetchedAt.Equal(tt.want.Price.FetchedAt)) {
				t.Fatalf("price = %+v, want %+v", c.Price, tt.want.Price)
			}
			c.Price, tt.want.Price = nil, nil
			if c != *tt.want {
				t.Errorf("call = %+v, want %+v", c, *tt.want)
			}
		})
	}
}

func TestRecordingSurvivesAppendFailure(t *testing.T) {
	rec := usage.Recorder{Append: func(context.Context, eventlog.Draft) error { return errors.New("disk full") }}
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: "ok"}}}}
	resp, err := usage.Recording(fake, rec).Generate(t.Context(), llm.Request{})
	if err != nil || resp.Text != "ok" {
		t.Errorf("resp = %+v, err = %v", resp, err)
	}
}

func TestPriceCost(t *testing.T) {
	p := usage.Price{USDPerInputToken: 1, USDPerOutputToken: 10}
	tests := []struct {
		name           string
		in, out, total int
		want           float64
	}{
		{"plain", 3, 2, 5, 23},
		{"hidden reasoning bills as output", 3, 2, 10, 73},
		{"zero total", 3, 2, 0, 23},
		{"nothing", 0, 0, 0, 0},
	}
	for _, tt := range tests {
		if got := p.Cost(tt.in, tt.out, tt.total); got != tt.want {
			t.Errorf("%s: cost = %v, want %v", tt.name, got, tt.want)
		}
	}
}
