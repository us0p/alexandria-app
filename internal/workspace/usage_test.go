package workspace_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/usage"
	"github.com/us0p/alexandria-app/internal/workspace"
)

type fixedPrice struct{}

func (fixedPrice) PriceFor(_ context.Context, _, model string, at time.Time) (usage.Price, bool) {
	return usage.Price{USDPerInputToken: 0.000001, USDPerOutputToken: 0.000002, Source: "test", FetchedAt: at}, model == "fake-model"
}

func TestLLMCallsAppendUsageEvents(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	extract := &llmtest.Fake{Func: func(req llm.Request) (llm.Response, error) {
		r, err := quoting(req)
		r.Provider, r.Model, r.Usage = "fake", "fake-model", llm.Usage{Input: 100, Output: 20, Total: 120}
		return r, err
	}}
	cfg := extracting(m, extract, "notes/recursion.md")
	cfg.Clock = &clock{t: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}
	cfg.Prices = fixedPrice{}
	fix := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{
		Text:     `{"changed": true, "lines": ["A function that calls itself until a base case."], "reason": "x"}`,
		Provider: "fake", Model: "other-model", Usage: llm.Usage{Input: 10, Output: 5},
	}}}}
	cfg.NoteEdits = workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return fix, nil }}
	w := applied(t, root, cfg)
	waitFor(t, "extraction", func() bool { return len(noteClaims(t, w, "notes/recursion.md")) > 0 })
	var target claims.Claim
	for _, c := range noteClaims(t, w, "notes/recursion.md") {
		if strings.Contains(c.Text, "calls itself") {
			target = c
		}
	}
	if _, err := w.FlagClaim(t.Context(), target.ID, "falta o caso base"); err != nil {
		t.Fatal(err)
	}

	calls := len(extract.Calls())
	day, err := w.UsageDay(t.Context(), "2026-11-28")
	if err != nil {
		t.Fatal(err)
	}
	if day.Calls != calls+1 || day.Tokens != 120*calls+15 {
		t.Errorf("day = %+v, want %d calls and %d tokens", day.UsageTotals, calls+1, 120*calls+15)
	}
	purposes := map[string]int{}
	for _, g := range day.ByPurpose {
		purposes[g.Key] = g.Calls
	}
	if purposes[llm.PurposeNoteCorrection] != 1 || purposes[llm.PurposeClaimExtraction] == 0 {
		t.Errorf("by purpose = %v", purposes)
	}
	if day.Unpriced != 1 || day.CostUSD <= 0 {
		t.Errorf("only other-model is unpriced: unpriced = %d, cost = %v", day.Unpriced, day.CostUSD)
	}
	month, err := w.UsageMonth(t.Context(), "2026-11")
	if err != nil || month.Calls != day.Calls {
		t.Errorf("month = %+v, err = %v", month.UsageTotals, err)
	}
}
