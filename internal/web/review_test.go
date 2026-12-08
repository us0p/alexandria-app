package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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
	"github.com/us0p/alexandria-app/internal/noteedit"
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
	case noteedit.CorrectionPrompt:
		data = []byte(`{"changed": true, "lines": ["A recursão tem a propriedade corrigida."], "reason": "A propriedade estava errada."}`)
	case noteedit.ChatEditPrompt:
		data = []byte(`{"changed":true,"changes":[{"from":3,"to":3,"lines":["A recursão tem a propriedade revisada na conversa."]}],"reason":"Atualiza a propriedade."}`)
	case noteedit.ChatEditPrompt + noteedit.RejectionPrompt:
		data = []byte(`{"changed":true,"changes":[{"from":3,"to":3,"lines":["A recursão tem outra propriedade, com fonte."]}],"reason":"Segunda proposta."}`)
	}
	return llm.Response{Text: string(data), Usage: llm.Usage{Total: 10}}, nil
}

// reviewServer opens a real Library on disk with a fake LLM and waits for
// its Claims.
func reviewServer(t *testing.T, lines int) (*Server, *workspace.Workspace) {
	t.Helper()
	return reviewServerWith(t, lines, llm.ProviderFunc(reviewLLM))
}

// reviewServerWith is reviewServer with another fake LLM.
func reviewServerWith(t *testing.T, lines int, p llm.Provider) (*Server, *workspace.Workspace) {
	t.Helper()
	return reviewServerLines(t, lines, p, func(i int) string { return fmt.Sprintf("A recursão tem a propriedade %d.", i+1) })
}

// reviewServerLines is reviewServerWith with the text of each Claim's line.
func reviewServerLines(t *testing.T, lines int, p llm.Provider, line func(i int) string) (*Server, *workspace.Workspace) {
	t.Helper()
	root := t.TempDir()
	var sb strings.Builder
	sb.WriteString("---\ntags: [recursao]\n---\n# Recursão\n\n")
	for i := range lines {
		sb.WriteString(line(i) + "\n")
	}
	if err := os.WriteFile(filepath.Join(root, "recursion.md"), []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := workspace.Config{
		ConfigDir: t.TempDir(), CacheDir: t.TempDir(),
		// A fixed seed, so no test depends on a random Challenge draw.
		Challenges: workspace.ChallengeConfig{Seed: func() uint64 { return 1 }},
		Extraction: workspace.ExtractionConfig{NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: p}, nil }},
		Review: workspace.ReviewConfig{
			NewGenerator: func(context.Context) (questions.Generator, error) { return questions.Generator{LLM: p}, nil },
			NewCorrector: func(context.Context) (review.Corrector, error) { return review.Corrector{LLM: p}, nil },
			Location:     time.UTC,
		},
		NoteEdits: workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return p, nil }},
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
	deadline := time.Now().Add(30 * time.Second)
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

func TestTodayShowsTheDailyReview(t *testing.T) {
	srv, _ := reviewServer(t, 12)
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Revisão diária", "Sequência", "0 dias", "Para hoje", `c-chip c-chip--xp">+0 XP`,
		"Começar a Revisão diária · 1 bloco", `action="/review/start"`, "10 Afirmações novas", "2 na fila", "Faça um exercício hoje")
}

func TestDailyReviewFlowInFocusMode(t *testing.T) {
	srv, ws := reviewServer(t, 3)

	rec := post(t, srv, "/review/start", nil)
	body := rec.Body.String()
	if rec.Header().Get("HX-Push-Url") != "/review" {
		t.Errorf("push url = %q", rec.Header().Get("HX-Push-Url"))
	}
	mustContain(t, body, "o-app--focus", "1 / 3", "Pergunta sobre: A recursão tem a propriedade 1.", `name="answer"`, "Afirmação nova", "Pergunta de definição", "Sair")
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
	mustContain(t, body, "c-correction--correct", `c-chip c-chip--correct"><span aria-hidden="true">✓</span> Correta`, "certo, é isso",
		"Faltou o caso base.", "recursion.md · linhas 3", `href="/notes?lines=3-3&amp;path=recursion.md"`, `href="/review">Próxima`)
	if strings.Contains(body, "Contestar") {
		t.Error("a correct answer offers a Dispute")
	}
	mustContain(t, answer(1, "meio certo"), "c-correction--partial", "◐</span> Parcial", "Contestar correção")
	body = answer(2, "não lembro")
	mustContain(t, body, "c-correction--wrong", "✕</span> Errada", "Concluir bloco", "/review/blocks/"+b.ID+"/done")

	c, _ := ws.Block(t.Context(), b.ID)
	// A Dispute without a reason is refused and the form comes back open
	// with the error; with one, the form has the optional rewrite box.
	mustContain(t, post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"2"}, "answer": {"x"}}).Body.String(),
		`data-shortcut="dispute"`, `name="reason"`, "Por que a correção está errada?", `name="rewrite"`, "Reescrever a pergunta também")
	for _, reason := range []string{"", "   "} {
		body = post(t, srv, "/review/dispute", url.Values{"answer": {c.Answers[2].ID}, "reason": {reason}}).Body.String()
		mustContain(t, body, "Escreva o motivo para contestar.", `aria-invalid="true"`, " open")
		mustNotContain(t, body, "Correção contestada")
	}
	if a, _ := ws.Correction(t.Context(), c.Answers[2].ID); a.Answer.Disputed {
		t.Error("a Dispute without a reason disputed the Correction")
	}
	body = post(t, srv, "/review/dispute", url.Values{"answer": {c.Answers[2].ID}, "reason": {"a nota aceita isso"}}).Body.String()
	mustContain(t, body, "Contestada", "c-correction--correct", "Correção contestada")

	body = do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String()
	mustContain(t, body, "+20 XP", "Bloco concluído", "Avaliar as perguntas deste bloco?", "/review/blocks/"+b.ID+"/feedback", `href="/review">Pular`, "Sequência de 1 dia")

	body = do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/feedback").Body.String()
	q0 := c.Questions[0].ID
	mustContain(t, body, "Avaliar as perguntas", "Exatidão", "Clareza", "Relevância", `name="correctness-`+q0+`" value="1"`, "conta como bom")

	body = post(t, srv, "/review/blocks/"+b.ID+"/feedback", url.Values{"correctness-" + q0: {"1"}, "clarity-" + q0: {"3"}}).Body.String()
	mustContain(t, body, "1 pergunta avaliada", "Revisão diária")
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
	mustContain(t, do(t, srv, http.MethodGet, "/review").Body.String(), "Abra uma Biblioteca")
	mustContain(t, post(t, srv, "/review/start", nil).Body.String(), "Abra uma Biblioteca")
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

func TestNoteErrorFromACorrectionLandsInChangeReview(t *testing.T) {
	srv, ws := reviewServer(t, 2)
	post(t, srv, "/review/start", nil)
	b, ok, err := ws.OpenBlock(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	body := post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"não lembro"}}).Body.String()
	mustContain(t, body, "o-app--focus", "Contestar correção", "A nota está errada", `action="/review/note-error"`, "Propor correção da nota")
	// Focus mode keeps the top bar, and with it the Revisão count, away.
	mustNotContain(t, body, "c-topbar", `id="edit-badge"`)

	c, err := ws.Block(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	answerID := c.Answers[0].ID
	body = post(t, srv, "/review/note-error", url.Values{"answer": {answerID}, "comment": {"a propriedade é outra"}}).Body.String()
	mustContain(t, body, "o-app--focus", "c-correction--wrong", "Correção proposta", "Correção da nota proposta", "Contestar correção")
	mustNotContain(t, body, "A nota está errada</summary>", "c-topbar", `id="edit-badge"`)
	if a, _ := ws.Correction(t.Context(), answerID); a.Answer.Disputed {
		t.Error("reporting the Note disputed the Correction")
	}

	// The proposal waits in the Change Review, counted in the top bar of
	// every other screen.
	body = do(t, srv, http.MethodGet, "/edits").Body.String()
	mustContain(t, body, "Mudanças pendentes", "recursion.md", "Correção", "A propriedade estava errada.",
		"Seu comentário: a propriedade é outra", "A recursão tem a propriedade corrigida.",
		`id="edit-badge"`, `title="Mudanças esperando revisão">1`)
	body = do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "c-topbar", "Revisão diária", `class="c-topbar__dot"`)
	mustNotContain(t, body, `href="/edits"`)

	// The note itself is untouched until the user approves.
	if got := do(t, srv, http.MethodGet, "/notes?path=recursion.md").Body.String(); strings.Contains(got, "corrigida") {
		t.Error("the Note changed before approval")
	}

	body = post(t, srv, "/review/note-error", url.Values{"answer": {"nope"}}).Body.String()
	mustContain(t, body, "Esta resposta não foi encontrada.")
}
