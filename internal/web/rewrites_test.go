package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// rewriteLLM is reviewLLM that also rewrites Questions.
func rewriteLLM(ctx context.Context, req llm.Request) (llm.Response, error) {
	if req.System == questions.RewritePrompt {
		return llm.Response{Text: `{"prompt":"Pergunta reescrita sobre recursão","answer":"Resposta nova","options":[],"correct_index":0}`, Usage: llm.Usage{Total: 10}}, nil
	}
	return reviewLLM(ctx, req)
}

func waitRewrite(t *testing.T, ws *workspace.Workspace, cond func(workspace.RewriteProgress) bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		p, err := ws.RewriteProgress(t.Context(), 0)
		if err != nil {
			t.Fatal(err)
		}
		if cond(p) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the rewrite: %+v", p)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRewriteStatusEndpoint(t *testing.T) {
	srv, ws := reviewServerWith(t, 1, llm.ProviderFunc(rewriteLLM))
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())

	get := func(path string) (rewriteStatus, *http.Response) {
		t.Helper()
		rec := do(t, srv, http.MethodGet, path)
		var st rewriteStatus
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
			t.Fatalf("%s: %v: %s", path, err, rec.Body.String())
		}
		return st, rec.Result()
	}
	st, res := get("/rewrites/status")
	_ = res.Body.Close()
	if res.Header.Get("Content-Type") != "application/json" || st != (rewriteStatus{}) {
		t.Errorf("idle status = %+v (%s)", st, res.Header.Get("Content-Type"))
	}

	rec := post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"0"}, "reason": {"ambiguous"}})
	if got := rec.Header().Get("HX-Trigger"); got != `{"alexRewriteQueued":{"since":0}}` {
		t.Errorf("HX-Trigger = %q", got)
	}
	waitRewrite(t, ws, func(p workspace.RewriteProgress) bool { return p.Done == 1 && !p.Running })
	st, res = get("/rewrites/status?since=0")
	_ = res.Body.Close()
	if st.Done != 1 || st.Failed != 0 || st.Running || st.Pending != 0 || st.Seq != 1 {
		t.Errorf("status = %+v", st)
	}
	if st, res = get("/rewrites/status?since=1"); st.Done != 0 || st.Seq != 1 {
		t.Errorf("status after the cursor = %+v", st)
	}
	_ = res.Body.Close()
	// A junk cursor reads from the start.
	if st, res = get("/rewrites/status?since=x"); st.Done != 1 {
		t.Errorf("status with a bad cursor = %+v", st)
	}
	_ = res.Body.Close()
}

func TestRewriteIsAnnouncedOnlyWhenOneWasQueued(t *testing.T) {
	srv, ws := reviewServerWith(t, 3, llm.ProviderFunc(rewriteLLM))
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())

	// A Dispute without a rewrite queues none.
	body := post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"não lembro"}})
	_ = body
	c, _ := ws.Block(t.Context(), b.ID)
	rec := post(t, srv, "/review/dispute", url.Values{"answer": {c.Answers[0].ID}, "reason": {"a nota aceita"}})
	if got := rec.Header().Get("HX-Trigger"); got != "" {
		t.Errorf("a Dispute without a rewrite announced one: %q", got)
	}

	// With the rewrite box ticked it does.
	post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"1"}, "answer": {"não lembro"}})
	c, _ = ws.Block(t.Context(), b.ID)
	rec = post(t, srv, "/review/dispute", url.Values{"answer": {c.Answers[1].ID}, "reason": {"a nota aceita"}, "rewrite": {"1"}})
	if got := rec.Header().Get("HX-Trigger"); !strings.Contains(got, "alexRewriteQueued") {
		t.Errorf("HX-Trigger = %q", got)
	}
	waitRewrite(t, ws, func(p workspace.RewriteProgress) bool { return p.Done == 1 && !p.Running })
}

func TestRewrittenChipShowsOnlyTheFirstTime(t *testing.T) {
	srv, ws := reviewServerWith(t, 1, llm.ProviderFunc(rewriteLLM))
	first := post(t, srv, "/review/start", nil).Body.String()
	mustNotContain(t, first, "c-rewrite", "Versão anterior")
	b, _, _ := ws.OpenBlock(t.Context())
	old := b.Questions[0].Prompt

	post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"0"}, "reason": {"ambiguous"}, "comment": {"duas leituras"}})
	waitRewrite(t, ws, func(p workspace.RewriteProgress) bool { return p.Done == 1 && !p.Running })

	body := post(t, srv, "/review/start", nil).Body.String()
	mustContain(t, body, `class="c-rewrite"`, "Reescrita", "Versão anterior", old, "Motivo · Pergunta ruim em ", "Ambígua: duas leituras",
		"Pergunta reescrita sobre recursão")
	mustNotContain(t, body, "Pergunta sobre: A recursão tem a propriedade 1.</h1>")

	// Once answered, the chip is gone.
	nb, _, _ := ws.OpenBlock(t.Context())
	got := post(t, srv, "/review/answer", url.Values{"block": {nb.ID}, "position": {"0"}, "answer": {"certo"}}).Body.String()
	mustNotContain(t, got, "c-rewrite", "Versão anterior")
}

func TestRewriteChipTextFollowsTheAppLanguage(t *testing.T) {
	srv := newTestServer(t)
	v := srv.rewriteViewOf(rewriteOriginFixture())
	if v.Previous != "Antes?" || len(v.Reasons) != 2 {
		t.Fatalf("view = %+v", v)
	}
	if v.Reasons[0].Text != "Ambígua: duas leituras" || !strings.HasPrefix(v.Reasons[0].Source, "Pergunta ruim em ") {
		t.Errorf("report reason = %+v", v.Reasons[0])
	}
	if v.Reasons[1].Text != "a nota aceita" || !strings.HasPrefix(v.Reasons[1].Source, "Contestação em ") {
		t.Errorf("dispute reason = %+v", v.Reasons[1])
	}
}

func TestRewriteScriptsAreServed(t *testing.T) {
	srv := newTestServer(t)
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), `src="/static/js/rewrites.js"`,
		`data-rewriting="Reescrevendo pergunta…"`, `data-rewritten="Pergunta reescrita. A nova versão entra na próxima vez."`,
		`data-rewrite-failed="Não consegui reescrever a pergunta; vou tentar de novo."`)
	mustContain(t, do(t, srv, http.MethodGet, "/static/js/rewrites.js").Body.String(), "alexRewriteQueued", "/rewrites/status", "fetch(")
	// Polling must not raise the generic loading toast.
	mustContain(t, do(t, srv, http.MethodGet, "/static/js/toast.js").Body.String(), `"off"`, "every")
}
