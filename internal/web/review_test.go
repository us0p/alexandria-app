package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

var (
	reviewClaimTag  = regexp.MustCompile(`<claim n="(\d+)" kind="(\w+)" tier="(\w+)">\n<statement>(.*?)</statement>`)
	reviewAnswerTag = regexp.MustCompile(`(?s)<answer>\n(.*)\n</answer>`)
	lineNumber      = regexp.MustCompile(`(?m)^(\d+)\| (.*)$`)
)

// reviewLLM plays extraction, generation and correction without a network.
func reviewLLM(_ context.Context, req llm.Request) (llm.Response, error) {
	var data []byte
	switch req.System {
	case claims.SystemPrompt:
		var items []map[string]any
		for _, m := range lineNumber.FindAllStringSubmatch(req.User, -1) {
			if strings.HasPrefix(m[2], "#") {
				continue
			}
			n, _ := strconv.Atoi(m[1])
			items = append(items, map[string]any{"statement": m[2], "start_line": n, "end_line": n})
		}
		data, _ = json.Marshal(map[string]any{"claims": items})
	case questions.SystemPrompt:
		var items []map[string]any
		for _, m := range reviewClaimTag.FindAllStringSubmatch(req.User, -1) {
			n, _ := strconv.Atoi(m[1])
			items = append(items, map[string]any{"claim": n, "prompt": "Pergunta sobre: " + m[4], "answer": m[4], "options": []string{}, "correct_index": 0})
		}
		data, _ = json.Marshal(map[string]any{"questions": items})
	case review.CorrectionPrompt:
		v := review.Wrong
		if m := reviewAnswerTag.FindStringSubmatch(req.User); m != nil {
			switch {
			case strings.HasPrefix(m[1], "certo"):
				v = review.Correct
			case strings.HasPrefix(m[1], "meio"):
				v = review.Partial
			}
		}
		data = []byte(fmt.Sprintf(`{"verdict":%q,"explanation":"Faltou o caso base."}`, v))
	}
	return llm.Response{Text: string(data), Usage: llm.Usage{Total: 10}}, nil
}

// reviewServer opens a real Library on disk with a fake LLM and waits for
// its Claims.
func reviewServer(t *testing.T, lines int) (*Server, *workspace.Workspace) {
	t.Helper()
	root := t.TempDir()
	var sb strings.Builder
	sb.WriteString("---\ntags: [recursao]\n---\n# Recursão\n\n")
	for i := range lines {
		fmt.Fprintf(&sb, "A recursão tem a propriedade %d.\n", i+1)
	}
	if err := os.WriteFile(filepath.Join(root, "recursion.md"), []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	p := llm.ProviderFunc(reviewLLM)
	cfg := workspace.Config{
		ConfigDir: t.TempDir(), CacheDir: t.TempDir(),
		Extraction: workspace.ExtractionConfig{NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: p}, nil }},
		Review: workspace.ReviewConfig{
			NewGenerator: func(context.Context) (questions.Generator, error) { return questions.Generator{LLM: p}, nil },
			NewCorrector: func(context.Context) (review.Corrector, error) { return review.Corrector{LLM: p}, nil },
			Location:     time.UTC,
		},
	}
	var ws *workspace.Workspace
	srv := newServerWith(t, Options{Workspaces: func(ctx context.Context, root string) (Workspace, error) {
		w, err := workspace.Open(ctx, root, cfg)
		ws = w
		return w, err
	}})
	t.Cleanup(func() { _ = srv.Close() })
	if err := srv.OpenLibrary(root); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		p, err := ws.ExtractionProgress(t.Context())
		if err == nil && p.Total > 0 && p.Done == p.Total && p.Running == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("extraction did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return srv, ws
}

func post(t *testing.T, h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTodayShowsTheDailyReview(t *testing.T) {
	srv, _ := reviewServer(t, 12)
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Daily Review", "Streak", "0 dias", "Para hoje", `c-chip c-chip--xp">+0 XP`,
		"Começar a Daily Review · 1 bloco", `action="/review/start"`, "10 Claims novas", "2 na fila", "Complete um bloco hoje")
}

func TestDailyReviewFlowInFocusMode(t *testing.T) {
	srv, ws := reviewServer(t, 3)

	rec := post(t, srv, "/review/start", nil)
	body := rec.Body.String()
	if rec.Header().Get("HX-Push-Url") != "/review" {
		t.Errorf("push url = %q", rec.Header().Get("HX-Push-Url"))
	}
	mustContain(t, body, "o-app--focus", "1 / 3", "Pergunta sobre: A recursão tem a propriedade 1.", `name="answer"`, "Claim nova", "Pergunta de definição", "Sair")
	if strings.Contains(body, "c-topbar") {
		t.Error("focus mode shows the top bar")
	}
	b, ok, err := ws.OpenBlock(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}

	answer := func(pos int, text string) string {
		t.Helper()
		return post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {strconv.Itoa(pos)}, "answer": {text}}).Body.String()
	}
	body = answer(0, "certo, é isso")
	mustContain(t, body, "c-correction--correct", `c-chip c-chip--correct"><span aria-hidden="true">✓</span> Correto`, "certo, é isso",
		"Faltou o caso base.", "recursion.md · linhas 3", `href="/notes?lines=3-3&amp;path=recursion.md"`, `href="/review">Próxima`)
	if strings.Contains(body, "Contestar") {
		t.Error("a correct answer offers a Dispute")
	}
	mustContain(t, answer(1, "meio certo"), "c-correction--partial", "◐</span> Parcial", "Contestar correção")
	body = answer(2, "não lembro")
	mustContain(t, body, "c-correction--wrong", "✕</span> Errado", "Concluir bloco", "/review/blocks/"+b.ID+"/done")

	c, _ := ws.Block(t.Context(), b.ID)
	body = post(t, srv, "/review/dispute", url.Values{"answer": {c.Answers[2].ID}}).Body.String()
	mustContain(t, body, "Contestada", "c-correction--correct", "Correção contestada")

	body = do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String()
	mustContain(t, body, "+20 XP", "Bloco concluído", "Avaliar as perguntas deste bloco?", "/review/blocks/"+b.ID+"/feedback", `href="/review">Pular`, "Streak de 1 dia")

	body = do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/feedback").Body.String()
	q0 := c.Questions[0].ID
	mustContain(t, body, "Avaliar as perguntas", "Correção", "Clareza", "Relevância", `name="correctness-`+q0+`" value="1"`, "conta como boa")

	body = post(t, srv, "/review/blocks/"+b.ID+"/feedback", url.Values{"correctness-" + q0: {"1"}, "clarity-" + q0: {"3"}}).Body.String()
	mustContain(t, body, "1 pergunta avaliada", "Daily Review")
	if card, _ := ws.ClaimCard(t.Context(), c.Items[0].ClaimID); card.Reps != 0 {
		t.Errorf("low Correctness did not void the answer: %+v", card)
	}

	// The voided Claim is due again; the summary offers the next block.
	body = do(t, srv, http.MethodGet, "/review").Body.String()
	mustContain(t, body, "Começar o próximo bloco · 1 bloco", "+20 XP")
	body = do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "1 dia", "+20 XP")
}

func TestReviewErrorsAndEdges(t *testing.T) {
	srv, ws := reviewServer(t, 1)
	body := do(t, srv, http.MethodGet, "/review").Body.String()
	mustContain(t, body, "Começar o próximo bloco")
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	mustContain(t, do(t, srv, http.MethodGet, "/review").Body.String(), "1 / 1", `name="answer"`)
	mustContain(t, post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"x"}}).Body.String(), "Pergunta inválida")
	mustContain(t, post(t, srv, "/review/answer", url.Values{"block": {"nope"}, "position": {"0"}}).Body.String(), "não faz parte de um bloco aberto")
	mustContain(t, do(t, srv, http.MethodGet, "/review/blocks/nope/done").Body.String(), "Bloco não encontrado")
	// The block is not done yet: its end page falls back to the Question.
	mustContain(t, do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String(), `name="answer"`)
	post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"certo"}})
	mustContain(t, post(t, srv, "/review/blocks/"+b.ID+"/feedback", nil).Body.String(), "Nenhuma pergunta avaliada")
	mustContain(t, post(t, srv, "/review/start", nil).Body.String(), "Tudo revisado por hoje")
}

func TestReviewWithoutALibrary(t *testing.T) {
	srv := newTestServer(t)
	mustContain(t, do(t, srv, http.MethodGet, "/review").Body.String(), "Abra uma Library")
	mustContain(t, post(t, srv, "/review/start", nil).Body.String(), "Abra uma Library")
	if strings.Contains(do(t, srv, http.MethodGet, "/").Body.String(), "c-daily") {
		t.Error("the dashboard shows a Daily Review without a Library")
	}
}

func TestReaderShowsTheClaimsLines(t *testing.T) {
	n := library.Note{Body: "um\ndois\ntrês\n"}
	if e := excerpt(n, "2-3"); e == nil || e.Text != "dois\ntrês" || e.Lines != "2–3" {
		t.Errorf("excerpt = %+v", e)
	}
	if e := excerpt(n, "2"); e == nil || e.Lines != "2" {
		t.Errorf("single line = %+v", e)
	}
	for _, bad := range []string{"", "0-1", "3-2", "1-99", "a-b"} {
		if excerpt(n, bad) != nil {
			t.Errorf("excerpt(%q) should be nil", bad)
		}
	}
	srv, _ := reviewServer(t, 2)
	body := do(t, srv, http.MethodGet, "/notes?path=recursion.md&lines=4-4").Body.String()
	mustContain(t, body, "c-excerpt", "Linhas 4 da nota", "A recursão tem a propriedade 2.")
}
