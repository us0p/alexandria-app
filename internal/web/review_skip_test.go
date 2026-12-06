package web

import (
	"context"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/us0p/alexandria-app/internal/llm"
)

// countingProvider counts the calls that reach the fake model.
type countingProvider struct {
	llm.Provider
	calls atomic.Int32
}

func (c *countingProvider) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	c.calls.Add(1)
	return c.Provider.Generate(ctx, req)
}

func TestQuestionScreenOffersSkip(t *testing.T) {
	srv, _ := reviewServer(t, 3)
	body := post(t, srv, "/review/start", nil).Body.String()
	mustContain(t, body, `action="/review/skip"`, `data-shortcut="skip"`, `aria-keyshortcuts="S"`,
		`<kbd class="c-kbd" aria-hidden="true">S</kbd>`, "Pular", "Pular conta como errada e coloca o trecho em Para reler.",
		"Pular a pergunta (conta como errada)")
}

func TestSkipShowsTheCorrectionWithoutAskingTheModel(t *testing.T) {
	cp := &countingProvider{Provider: llm.ProviderFunc(reviewLLM)}
	srv, ws := reviewServerWith(t, 3, cp)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	before := cp.calls.Load()

	body := post(t, srv, "/review/skip", url.Values{"block": {b.ID}, "position": {"0"}}).Body.String()
	if got := cp.calls.Load(); got != before {
		t.Errorf("a skip made %d model calls", got-before)
	}
	mustContain(t, body, "Pulada", "Resposta esperada", `data-shortcut="next"`, "c-correction__quote", `data-shortcut="open-note"`)
	mustNotContain(t, body, "Sua resposta", `data-shortcut="dispute"`)

	// The next Question comes next; skipping the same one again is harmless.
	mustContain(t, do(t, srv, http.MethodGet, "/review").Body.String(), "2 / 3")
	post(t, srv, "/review/skip", url.Values{"block": {b.ID}, "position": {"0"}})
}

func TestSkipErrors(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	mustContain(t, post(t, srv, "/review/skip", url.Values{"block": {b.ID}, "position": {"x"}}).Body.String(), "pergunta")
	mustContain(t, post(t, srv, "/review/skip", url.Values{"block": {b.ID}, "position": {"9"}}).Body.String(), "bloco")
}

func TestABlockOfOnlySkipsEarnsNothing(t *testing.T) {
	srv, ws := reviewServer(t, 2)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	post(t, srv, "/review/skip", url.Values{"block": {b.ID}, "position": {"0"}})
	last := post(t, srv, "/review/skip", url.Values{"block": {b.ID}, "position": {"1"}}).Body.String()
	mustContain(t, last, "Pulada", "/review/blocks/"+b.ID+"/done")
	body := do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String()
	mustContain(t, body, "Nenhuma pergunta respondida")
	mustNotContain(t, body, "+0 XP", "Bloco concluído")
}

func TestABlockWithSkipsAndAnAnswerEarnsXP(t *testing.T) {
	srv, ws := reviewServer(t, 2)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	post(t, srv, "/review/skip", url.Values{"block": {b.ID}, "position": {"0"}})
	post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"1"}, "answer": {"certo"}})
	body := do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String()
	mustContain(t, body, "+20 XP", "Bloco concluído")
}
