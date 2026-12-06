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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// challengeLLM is reviewLLM with multiple-choice Questions that have
// options.
func challengeLLM(ctx context.Context, req llm.Request) (llm.Response, error) {
	if req.System != questions.SystemPrompt || !strings.Contains(req.User, `kind="multiple_choice"`) {
		return reviewLLM(ctx, req)
	}
	var items []map[string]any
	for _, m := range reviewClaimTag.FindAllStringSubmatch(req.User, -1) {
		n, _ := strconv.Atoi(m[1])
		it := map[string]any{"claim": n, "prompt": "Pergunta sobre: " + m[4], "answer": m[4], "options": []string{}, "correct_index": 0}
		if m[2] == "multiple_choice" {
			it["prompt"], it["options"], it["correct_index"] = "Qual destas é verdadeira?", []string{"errada A", m[4], "errada B", "errada C"}, 1
		}
		items = append(items, it)
	}
	data, _ := json.Marshal(map[string]any{"questions": items})
	return llm.Response{Text: string(data), Usage: llm.Usage{Total: 10}}, nil
}

var seenWords = []string{"pilha", "fila", "árvore", "grafo", "lista", "vetor", "heap", "tabela", "conjunto", "anel", "fatorial", "pivô"}

// seenServer is a Library of n Claims in Topic "recursao", all answered
// once in the Daily Review.
func seenServer(t *testing.T, n int) (*Server, *workspace.Workspace) {
	t.Helper()
	srv, ws := reviewServerLines(t, n, llm.ProviderFunc(challengeLLM), func(i int) string {
		// Other words in each Claim, so a cloze has words to offer.
		return fmt.Sprintf("A recursão tem a propriedade %s.", seenWords[i%len(seenWords)])
	})
	for answered := 0; answered < n; {
		b, err := ws.StartBlock(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for i := range b.Items {
			if _, err := ws.Answer(t.Context(), b.ID, i, "certo"); err != nil {
				t.Fatal(err)
			}
			answered++
		}
	}
	return srv, ws
}

// answerForm is the form a right (or wrong) answer to q posts.
func answerForm(q questions.Stored, pos int, right bool) url.Values {
	f := url.Values{"position": {strconv.Itoa(pos)}}
	switch q.Format {
	case questions.FormatMultipleChoice:
		c := q.Correct
		if !right {
			c = (c + 1) % len(q.Options)
		}
		f.Set("choice", strconv.Itoa(c))
	case questions.FormatTrueFalse:
		f.Set("truth", strconv.FormatBool(*q.Truth == right))
	case questions.FormatCloze:
		if len(q.Options) > 0 {
			c := q.Correct
			if !right {
				c = (c + 1) % len(q.Options)
			}
			f.Set("choice", strconv.Itoa(c))
			break
		}
		fallthrough
	default:
		f.Set("text", q.Answer)
		if !right {
			f.Set("text", "outra coisa")
		}
	}
	return f
}

func TestChallengesScreenShowsLevelStates(t *testing.T) {
	srv, ws := reviewServerWith(t, 10, llm.ProviderFunc(challengeLLM))
	body := do(t, srv, http.MethodGet, "/challenges").Body.String()
	mustContain(t, body, `href="/challenges" aria-current="page">Desafios`, "recursao", "0 de 10 Afirmações vistas",
		"faltam 10 perguntas vistas", "Trancado", "Conclua o nível anterior.", "10 perguntas · 30 XP · 100% do tempo")
	mustNotContain(t, body, "/challenges/prepare")
	mustContain(t, post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}}).Body.String(),
		"O nível 1 de recursao está bloqueado: faltam 10 perguntas vistas.")

	b, _ := ws.StartBlock(t.Context())
	for i := range b.Items {
		if _, err := ws.Answer(t.Context(), b.ID, i, "certo"); err != nil {
			t.Fatal(err)
		}
	}
	body = do(t, srv, http.MethodGet, "/challenges").Body.String()
	mustContain(t, body, "10 de 10 Afirmações vistas", "Desbloqueado", `href="/challenges/prepare?level=1&amp;topic=recursao">Jogar`)
	mustContain(t, post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"2"}}).Body.String(),
		"Conclua o nível 1 de recursao para desbloquear o nível 2.")
	mustContain(t, post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"9"}}).Body.String(), "Desafio inválido.")
	mustContain(t, do(t, srv, http.MethodGet, "/challenges/prepare?topic=recursao").Body.String(), "Desafio inválido.")
	mustContain(t, do(t, srv, http.MethodGet, "/challenges/runs/nope").Body.String(), "Desafio não encontrado.")
}

func TestChallengesWithoutALibrary(t *testing.T) {
	srv := newTestServer(t)
	for _, rec := range []*httptest.ResponseRecorder{
		do(t, srv, http.MethodGet, "/challenges"),
		do(t, srv, http.MethodGet, "/challenges/prepare?topic=x&level=1"),
		post(t, srv, "/challenges/start", url.Values{"topic": {"x"}, "level": {"1"}}),
		do(t, srv, http.MethodGet, "/challenges/runs/x"),
		post(t, srv, "/challenges/runs/x/answer", nil),
		post(t, srv, "/challenges/runs/x/leave", nil),
	} {
		mustContain(t, rec.Body.String(), "Abra uma Biblioteca para jogar os Desafios.")
	}
}

func TestChallengeRunInFocusMode(t *testing.T) {
	srv, ws := seenServer(t, 10)

	body := do(t, srv, http.MethodGet, "/challenges/prepare?topic=recursao&level=1").Body.String()
	mustContain(t, body, "o-app--focus", "Preparando o desafio…", `hx-post="/challenges/start"`, `hx-trigger="load, submit"`,
		`name="topic" value="recursao"`, `name="level" value="1"`, "O tempo só começa quando todas estiverem prontas.")
	mustNotContain(t, body, "c-topbar", "data-countdown")

	rec := post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	open, ok, err := ws.OpenChallenge(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := rec.Header().Get("HX-Push-Url"); got != "/challenges/runs/"+open.ID {
		t.Errorf("push url = %q", got)
	}
	body = rec.Body.String()
	mustContain(t, body, "o-app--focus", "Desafio · recursao · nível 1", "Tempo", `role="timer" data-countdown`,
		`data-expire-href="/challenges/runs/`+open.ID+`"`, `<span class="c-hud__value">1/10</span>`, "Combo",
		`action="/challenges/runs/`+open.ID+`/leave"`, `action="/challenges/runs/`+open.ID+`/answer"`)
	mustNotContain(t, body, "c-topbar")

	// Each format has its own controls.
	formats := map[questions.Format]bool{}
	for pos, q := range open.Questions {
		formats[q.Format] = true
		body = do(t, srv, http.MethodGet, "/challenges/runs/"+open.ID).Body.String()
		switch q.Format {
		case questions.FormatMultipleChoice:
			mustContain(t, body, `name="choice" value="0"`, "Qual destas é verdadeira?", `c-option__key" aria-hidden="true">4`)
		case questions.FormatTrueFalse:
			mustContain(t, body, "Verdadeiro ou falso?", `name="truth" value="true"`, `name="truth" value="false"`)
		case questions.FormatCloze:
			mustContain(t, body, "Complete a lacuna.", `name="choice" value="3"`, `c-option__key" aria-hidden="true">4`, questions.Blank)
			mustNotContain(t, body, `name="text"`)
		}
		// The 3rd answer is wrong; the next screen says so.
		body = post(t, srv, "/challenges/runs/"+open.ID+"/answer", answerForm(q, pos, pos != 2)).Body.String()
		if pos == 2 {
			mustContain(t, body, "✕</span> Errada", "Resposta: ", `c-hud__value c-hud__combo">0`)
		}
		if pos == 3 {
			mustContain(t, body, "✓</span> Correta", `c-hud__value c-hud__combo">1`, `<span class="c-hud__value">5/10</span>`)
		}
	}
	if len(formats) != 3 {
		t.Errorf("formats = %v", formats)
	}
	// A run in time with a mistake earns XP and a record, and completes
	// nothing: no celebration, no Coins, no unlock.
	mustContain(t, body, "Dentro do tempo, mas com erros", "O nível só é concluído sem nenhum erro.", "+51 XP", "Novo recorde!",
		"novo recorde, mas o nível só conta como concluído sem erros", "Combo final", "1,70×", "Perguntas erradas",
		"1 Reconferir na próxima Revisão diária", "Sua resposta", "Esperada",
		`c-button c-button--primary" href="/challenges/prepare?level=1&amp;topic=recursao">Jogar de novo`)
	mustNotContain(t, body, "c-celebration", "Nível concluído!", "Moedas", "desbloqueado", "Jogar o nível 2")
	body = do(t, srv, http.MethodGet, "/challenges").Body.String()
	mustContain(t, body, "Melhor: 9/10", "Recorde <strong>1,70×</strong>", "Jogar")
	mustNotContain(t, body, "Concluído", "Jogar de novo")

	// A flawless run completes the level.
	post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	open, _, err = ws.OpenChallenge(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for pos, q := range open.Questions {
		body = post(t, srv, "/challenges/runs/"+open.ID+"/answer", answerForm(q, pos, true)).Body.String()
	}
	mustContain(t, body, "c-celebration c-celebration--level", "Nível concluído!", "+60 XP", "+50 Moedas", "Novo recorde!",
		"Nível 2 desbloqueado", "primeira conclusão do nível", "2,00×",
		// Level 2 is unlocked but needs 15 seen Claims: no link to play it.
		"Nível 2 bloqueado</span> faltam 5 perguntas vistas",
		`c-button c-button--primary" href="/challenges/prepare?level=1&amp;topic=recursao">Jogar de novo`)
	mustNotContain(t, body, "c-celebration--impecavel", "data-countdown", "Jogar o nível 2", "Perguntas erradas")

	// The dashboard shows the Coins (50 for the level, 25 for the "first
	// level" Achievement and 50 for the flawless one) and counts the
	// Challenge XP today.
	body = do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, `c-chip c-chip--coins"><span aria-hidden="true">●</span> 125`, "+131 XP")
	body = do(t, srv, http.MethodGet, "/challenges").Body.String()
	mustContain(t, body, "Concluído", "Melhor: 10/10", "Recorde <strong>2,00×</strong>", "Jogar de novo")
}

func TestLeavingAChallengeEndsItAsATimeout(t *testing.T) {
	srv, ws := seenServer(t, 10)
	post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	open, _, _ := ws.OpenChallenge(t.Context())
	mustContain(t, do(t, srv, http.MethodGet, "/challenges").Body.String(), "Desafio em andamento: recursao, nível 1.", "/challenges/runs/"+open.ID)
	post(t, srv, "/challenges/runs/"+open.ID+"/answer", answerForm(open.Questions[0], 0, true))

	rec := post(t, srv, "/challenges/runs/"+open.ID+"/leave", nil)
	if rec.Header().Get("HX-Push-Url") != "/challenges" {
		t.Errorf("push url = %q", rec.Header().Get("HX-Push-Url"))
	}
	mustContain(t, rec.Body.String(), "Desafio abandonado: conta como tempo esgotado e rendeu 3 XP.")
	mustNotContain(t, rec.Body.String(), "Desafio em andamento")
	body := do(t, srv, http.MethodGet, "/challenges/runs/"+open.ID).Body.String()
	mustContain(t, body, "Desafio abandonado", "Sair no meio conta como tempo esgotado.", "XP parcial: 1 de 10 respondidas", "Respondidas")
	mustNotContain(t, body, "c-celebration")
	// Leaving again changes nothing.
	mustContain(t, post(t, srv, "/challenges/runs/"+open.ID+"/leave", nil).Body.String(), "rendeu 3 XP.")
}

func TestLeavingACompletedLevelEarnsNoPartialXP(t *testing.T) {
	srv, ws := seenServer(t, 10)
	post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	first, _, _ := ws.OpenChallenge(t.Context())
	for pos, q := range first.Questions {
		post(t, srv, "/challenges/runs/"+first.ID+"/answer", answerForm(q, pos, true))
	}

	post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	open, ok, _ := ws.OpenChallenge(t.Context())
	if !ok || open.ID == first.ID {
		t.Fatalf("no second run: %+v", open)
	}
	post(t, srv, "/challenges/runs/"+open.ID+"/answer", answerForm(open.Questions[0], 0, true))
	rec := post(t, srv, "/challenges/runs/"+open.ID+"/leave", nil)
	mustContain(t, rec.Body.String(), "Desafio abandonado: conta como tempo esgotado e não rendeu XP, porque o nível já foi concluído.")
	mustNotContain(t, rec.Body.String(), "rendeu 3 XP")
	body := do(t, srv, http.MethodGet, "/challenges/runs/"+open.ID).Body.String()
	mustContain(t, body, "Desafio abandonado", "+0 XP", "sem XP: o nível já foi concluído, e só um novo recorde rende XP")
	mustNotContain(t, body, "XP parcial")
}

func TestOutcomeScreens(t *testing.T) {
	srv := newTestServer(t)
	run := func(level challenge.Level, correct bool, completed bool) workspace.ChallengeRun {
		ch := challenge.Challenge{Kind: challenge.KindTimed, Topic: "go", Level: level}
		truth := true
		q := questions.Stored{Question: questions.Question{ID: "q1", Format: questions.FormatTrueFalse, Prompt: "Go tem GC.", Answer: "Go tem GC.", Truth: &truth}}
		o := challenge.Outcome{Challenge: ch, Completed: completed, Questions: 1, Answered: 1, Multiplier: 1, Flawless: correct && completed}
		if correct {
			o.Correct, o.Combo, o.Multiplier = 1, 1, 2
		}
		return workspace.ChallengeRun{
			ChallengeRun: projection.ChallengeRun{
				ID: "r", Challenge: ch, Status: challenge.StatusCompleted,
				Items:   []challenge.Item{{ClaimID: "c1", QuestionID: "q1"}},
				Answers: []projection.ChallengeAnswer{{QuestionID: "q1", Response: "Falso", Correct: correct, At: time.Second}},
				Outcome: &o, Reward: &challenge.Reward{XP: 180},
			},
			Questions: []questions.Stored{q},
		}
	}
	// levels is where the Topic stands after the run: level 1 done, level
	// 2 unlocked, with missing seen Claims at each level.
	levels := func(missing2, missing3 int) [3]workspace.ChallengeLevel {
		var ls [3]workspace.ChallengeLevel
		for i, spec := range challenge.Levels {
			ls[i] = workspace.ChallengeLevel{LevelSpec: spec, Unlocked: i < 2}
		}
		ls[1].Missing, ls[1].Blocked = missing2, challenge.Draw{Missing: missing2}.BlockedReason()
		ls[2].Missing, ls[2].Blocked = missing3, challenge.Draw{Missing: missing3}.BlockedReason()
		return ls
	}
	render := func(r workspace.ChallengeRun) string {
		rec := httptest.NewRecorder()
		srv.render(rec, http.StatusOK, "app", appView{Open: true, Focus: true, Challenge: srv.challengeScreen(r)})
		return rec.Body.String()
	}
	body := render(run(challenge.Level3, true, true))
	mustContain(t, body, "c-celebration c-celebration--impecavel", "Impecável!", "Nível 3 sem nenhum erro.", "2,00×")
	mustNotContain(t, body, "c-celebration--level", "Perguntas erradas")

	body = render(run(challenge.Level3, false, true))
	mustContain(t, body, "c-celebration--level", "Nível concluído!", "sem XP: o recorde não foi superado", "Go tem GC.", "Falso", "Esperada</span> Verdadeiro")
	mustNotContain(t, body, "impecavel")

	// Under the flawless rule a run in time with mistakes completes nothing.
	mistaken := run(challenge.Level2, false, true)
	mistaken.Outcome.FlawlessRule = true
	mistaken.Reward = &challenge.Reward{XP: 40, NewRecord: true}
	body = render(mistaken)
	mustContain(t, body, "Dentro do tempo, mas com erros", "O nível só é concluído sem nenhum erro.", "+40 XP",
		"novo recorde, mas o nível só conta como concluído sem erros")
	mustNotContain(t, body, "c-celebration", "Nível concluído!", "Moedas", "Todas as perguntas respondidas a tempo.")
	mistaken.Reward = &challenge.Reward{}
	mustContain(t, render(mistaken), "sem XP: o recorde não foi superado, e o nível só conta como concluído sem erros")

	body = render(run(challenge.Level1, true, false))
	mustContain(t, body, "Tempo esgotado", "O tempo acabou antes da última pergunta.", "XP parcial")
	mustNotContain(t, body, "c-celebration")

	withheld := run(challenge.Level1, true, false)
	withheld.Reward = &challenge.Reward{PartialXPWithheld: true}
	body = render(withheld)
	mustContain(t, body, "Tempo esgotado", "+0 XP", "sem XP: o nível já foi concluído, e só um novo recorde rende XP")
	mustNotContain(t, body, "XP parcial")

	// A first completion of level 1 offers level 2 only when it can be
	// played now, and otherwise says why.
	first := run(challenge.Level1, true, true)
	first.Reward.Unlocked = challenge.Level2
	first.Levels = levels(0, 10)
	body = render(first)
	mustContain(t, body, `c-button c-button--primary" href="/challenges/prepare?level=2&amp;topic=go">Jogar o nível 2`,
		`c-button c-button--ghost" href="/challenges/prepare?level=1&amp;topic=go">Jogar de novo`)
	mustNotContain(t, body, "Nível 2 bloqueado", "Nível 1 bloqueado")

	first.Levels = levels(5, 10)
	body = render(first)
	mustContain(t, body, "Nível 2 bloqueado</span> faltam 5 perguntas vistas",
		`c-button c-button--primary" href="/challenges/prepare?level=1&amp;topic=go">Jogar de novo`)
	mustNotContain(t, body, "Jogar o nível 2", "level=2")

	// A level the Topic can no longer fill offers no replay either.
	replay := run(challenge.Level3, false, true)
	replay.Levels = levels(0, 1)
	replay.Levels[2].Unlocked = true
	body = render(replay)
	mustContain(t, body, "Nível 3 bloqueado</span> falta 1 pergunta vista", "Voltar aos Desafios")
	mustNotContain(t, body, "Jogar de novo", "Jogar o nível")

	// A run whose Topic has left the Notes has no levels to play.
	body = render(run(challenge.Level1, true, true))
	mustContain(t, body, "Nível 1 bloqueado</span> o Tópico não tem mais Afirmações")
	mustNotContain(t, body, "Jogar de novo")
}

func TestOutcomeActionFor(t *testing.T) {
	var ls [3]workspace.ChallengeLevel
	for i, spec := range challenge.Levels {
		ls[i] = workspace.ChallengeLevel{LevelSpec: spec, Unlocked: i == 0}
	}
	if a := newTestServer(t).actionFor(ls, 0); a != nil {
		t.Errorf("no level = %+v", a)
	}
	if a := newTestServer(t).actionFor(ls, challenge.Level1); !a.Playable || a.Blocked != "" {
		t.Errorf("level 1 = %+v", a)
	}
	if a := newTestServer(t).actionFor(ls, challenge.Level2); a.Playable || a.Blocked != "conclua o nível 1" {
		t.Errorf("locked level 2 = %+v", a)
	}
}

func TestCountdownAndMultiplierFormats(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0:00", -time.Second: "0:00", time.Millisecond: "0:01", time.Second: "0:01",
		122 * time.Second: "2:02", 122*time.Second + time.Millisecond: "2:03",
	} {
		if got := countdown(d); got != want {
			t.Errorf("countdown(%v) = %q, want %q", d, got, want)
		}
	}
	for m, want := range map[float64]string{1: "1,00×", 2: "2,00×", 1 + 5.0/15: "1,33×", 1.7: "1,70×"} {
		if got := multiplier(m); got != want {
			t.Errorf("multiplier(%v) = %q, want %q", m, got, want)
		}
	}
}

func TestThemeToggleKeepsTheChallengesScreen(t *testing.T) {
	srv, _ := reviewServerWith(t, 1, llm.ProviderFunc(challengeLLM))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/theme", http.NoBody)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Current-URL", "http://localhost/challenges")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	mustContain(t, rec.Body.String(), `data-theme="light"`, "c-challenges", "recursao")
}

// A Purge drops the Questions a finished run asked; the run keeps its
// history and still renders, its purged Questions named as such.
func TestChallengeRunRendersAfterItsClaimsArePurged(t *testing.T) {
	srv, ws := seenServer(t, 10)
	post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	open, _, _ := ws.OpenChallenge(t.Context())
	for pos, q := range open.Questions {
		post(t, srv, "/challenges/runs/"+open.ID+"/answer", answerForm(q, pos, true))
	}
	// A second run with a mistake leaves wrong answers to render.
	post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	open, _, _ = ws.OpenChallenge(t.Context())
	for pos, q := range open.Questions {
		post(t, srv, "/challenges/runs/"+open.ID+"/answer", answerForm(q, pos, pos != 2))
	}

	if err := os.Remove(filepath.Join(ws.Root(), "recursion.md")); err != nil {
		t.Fatal(err)
	}
	applied, _ := ws.Applied()
	res, err := library.Scan(os.DirFS(ws.Root()), applied)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.ApplyScan(t.Context(), res); err != nil {
		t.Fatal(err)
	}
	if n, err := ws.Purge(t.Context(), nil, []string{"recursao"}); err != nil || n != 10 {
		t.Fatalf("purged %d: %v", n, err)
	}

	r, err := ws.ChallengeRun(t.Context(), open.ID)
	if err != nil || len(r.Items) != 10 || len(r.Answers) != 10 || r.Reward == nil || r.Outcome.Clears() {
		t.Fatalf("run after the purge = %+v, %v", r.ChallengeRun, err)
	}
	if _, err := r.Run(); err != nil {
		t.Errorf("the run no longer replays: %v", err)
	}
	body := do(t, srv, http.MethodGet, "/challenges/runs/"+open.ID).Body.String()
	mustContain(t, body, "Dentro do tempo, mas com erros", "9 de 10", "Perguntas erradas", "Pergunta apagada junto com a Afirmação (Aposentadas).", "Esperada</span> —")
	mustContain(t, do(t, srv, http.MethodGet, "/challenges").Body.String(), "Desafios")
	mustContain(t, do(t, srv, http.MethodGet, "/retired").Body.String(), "Aposentadas")
	if td, err := ws.ReviewToday(t.Context()); err != nil || td.Rechecks != 0 {
		t.Errorf("Rechecks after the purge = %+v, %v", td.Rechecks, err)
	}
}

// The top bar links every tab, in order, marks the current one (every Notes
// screen marks Notas), has no Mudanças pendentes or Afirmações link, and is
// gone in focus mode. Conquistas are all of Progresso; Loja is its own tab.
func TestTopBarLinksEveryScreen(t *testing.T) {
	srv, ws := seenServer(t, 10)
	links := []string{`>Hoje</a>`, `href="/notes"`, `href="/challenges"`, `href="/progress"`, `href="/shop"`, `href="/settings"`}
	for path, current := range map[string]string{
		"/progress":        `href="/progress" aria-current="page">Progresso`,
		"/achievements":    `href="/progress" aria-current="page">Progresso`,
		"/shop":            `href="/shop" aria-current="page">Loja`,
		"/":                `href="/" aria-current="page">Hoje`,
		"/notes":           `href="/notes" aria-current="page">Notas`,
		"/gaps":            `href="/notes" aria-current="page">Notas`,
		"/warnings":        `href="/notes" aria-current="page">Notas`,
		"/challenges":      `href="/challenges" aria-current="page">Desafios`,
		"/edits":           `href="/notes" aria-current="page">Notas`,
		"/continuity":      `href="/notes" aria-current="page">Notas`,
		"/retired":         `href="/notes" aria-current="page">Notas`,
		"/history":         `href="/notes" aria-current="page">Notas`,
		"/settings":        `href="/settings" aria-current="page">Configurações`,
		"/edits/conflicts": `href="/notes" aria-current="page">Notas`,
	} {
		body := do(t, srv, http.MethodGet, path).Body.String()
		_, bar, _ := strings.Cut(body, `<header class="c-topbar"`)
		bar, _, _ = strings.Cut(bar, "</header>")
		mustContain(t, bar, links...)
		mustContain(t, bar, current)
		at := -1
		for _, l := range links {
			i := strings.Index(bar, l)
			if i < at {
				t.Errorf("%s: %s is out of order in the top bar", path, l)
			}
			at = i
		}
		mustNotContain(t, bar, `href="/achievements"`, `href="/edits"`, `href="/continuity"`, `href="/retired"`, ">Conquistas<", ">Afirmações<", "Mudanças pendentes", `href="/help`)
		if n := strings.Count(bar, `aria-current="page"`); n != 1 {
			t.Errorf("%s: %d current links in the top bar", path, n)
		}
	}

	post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	open, _, _ := ws.OpenChallenge(t.Context())
	body := do(t, srv, http.MethodGet, "/challenges/runs/"+open.ID).Body.String()
	mustContain(t, body, "o-app--focus")
	mustNotContain(t, body, "c-topbar", `href="/shop"`, `href="/challenges"`, `href="/progress"`)
	post(t, srv, "/challenges/runs/"+open.ID+"/leave", nil)

	body = post(t, srv, "/review/start", nil).Body.String()
	mustContain(t, body, "o-app--focus")
	mustNotContain(t, body, "c-topbar", `href="/shop"`, `href="/challenges"`, `href="/progress"`)
}
