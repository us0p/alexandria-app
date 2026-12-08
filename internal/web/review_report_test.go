package web

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func TestQuestionOrigin(t *testing.T) {
	srv := newTestServer(t)
	block := func(section string, link *projection.LinkItem) workspace.ReviewBlock {
		return workspace.ReviewBlock{
			Claims:  []claims.Claim{{Section: section}},
			Origins: []projection.NoteOrigin{{Title: "Recursão", Topic: "estruturas"}},
			Links:   []*projection.LinkItem{link},
		}
	}
	tests := []struct {
		name string
		b    workspace.ReviewBlock
		want string
	}{
		{"note, section and topic", block("Caso base", nil), "De Recursão › Caso base · estruturas"},
		{"no section heading", block("", nil), "De Recursão · estruturas"},
		{"blank section heading", block("  ", nil), "De Recursão · estruturas"},
		{"no topic", workspace.ReviewBlock{
			Claims: []claims.Claim{{Section: "Caso base"}}, Origins: []projection.NoteOrigin{{Title: "Recursão"}},
		}, "De Recursão › Caso base"},
		{
			"link names both notes", block("", &projection.LinkItem{SourceTitle: "Pilha", TargetTitle: "Recursão", Topics: []string{"estruturas"}}),
			"De Pilha e Recursão · estruturas",
		},
		{"unknown note", workspace.ReviewBlock{Claims: []claims.Claim{{}}, Origins: []projection.NoteOrigin{{}}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := srv.originOf(tt.b, 0); got != tt.want {
				t.Errorf("origin = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestQuestionScreenShowsOriginAndReportForm(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	body := post(t, srv, "/review/start", nil).Body.String()
	b, _, _ := ws.OpenBlock(t.Context())
	mustContain(t, body, `class="c-question__origin">De Recursão`, "Recursão", "Pergunta ruim…", `action="/review/report"`,
		`name="block" value="`+b.ID+`"`, `name="position" value="0"`, "O que há de errado com a pergunta?",
		`name="reason" value="ambiguous">Ambígua`, `name="reason" value="gives_answer_away">Entrega a resposta`,
		`name="reason" value="irrelevant">Irrelevante`, `name="reason" value="missing_context">Faltou contexto`,
		"Comentário (opcional)", `name="comment"`,
		`name="reason" value="wrong_answer">A resposta esperada está errada`,
		"Você pula a pergunta sem afetar o agendamento. A pergunta é reescrita logo em seguida, em segundo plano, com base no que você marcar, e a nova versão entra na próxima vez que esta Afirmação aparecer.")
	// The origin orients without giving the passage away: it is not a link.
	mustNotContain(t, body, `<a class="c-question__origin"`, `href="/notes`)
}

func TestReportMovesToTheNextQuestion(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())

	body := post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"0"}, "reason": {"ambiguous"}, "comment": {"duas leituras"}}).Body.String()
	mustContain(t, body, "Pergunta pulada", "2 / 3", `name="position" value="1"`)
	mustNotContain(t, body, "Bloco concluído")

	got, _ := ws.Block(t.Context(), b.ID)
	if !got.IsSkipped(0) || got.Answered() != 0 {
		t.Errorf("skipped = %v, answered = %d", got.Skipped, got.Answered())
	}
	// Reporting again moves on without error.
	mustContain(t, post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"0"}, "reason": {"ambiguous"}}).Body.String(), "2 / 3")
}

func TestEachReasonPostsToTheWorkspace(t *testing.T) {
	for _, reason := range []string{"ambiguous", "gives_answer_away", "irrelevant", "missing_context", "wrong_answer"} {
		t.Run(reason, func(t *testing.T) {
			srv, ws := reviewServer(t, 3)
			post(t, srv, "/review/start", nil)
			b, _, _ := ws.OpenBlock(t.Context())
			body := post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"0"}, "reason": {reason}}).Body.String()
			mustContain(t, body, "Pergunta pulada")
			if got, _ := ws.Block(t.Context(), b.ID); !got.IsSkipped(0) {
				t.Error("the Question was not skipped")
			}
		})
	}
}

func TestReportErrorNotices(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	report := func(block string, pos string, reason string) string {
		return post(t, srv, "/review/report", url.Values{"block": {block}, "position": {pos}, "reason": {reason}}).Body.String()
	}

	// An unknown reason keeps the Question on screen.
	body := report(b.ID, "0", "boring")
	mustContain(t, body, "Escolha um dos motivos", "1 / 3", `name="position" value="0"`)
	if got, _ := ws.Block(t.Context(), b.ID); got.IsSkipped(0) {
		t.Error("an invalid reason skipped the Question")
	}
	mustContain(t, report(b.ID, "0", ""), "Escolha um dos motivos")
	mustContain(t, report("nope", "0", "ambiguous"), "não faz parte de um bloco aberto")
	mustContain(t, report(b.ID, "9", "ambiguous"), "não faz parte de um bloco aberto")
	mustContain(t, report(b.ID, "x", "ambiguous"), "Pergunta inválida")
}

func TestCorrectionOffersTheQuestionReport(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	body := post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"certo"}}).Body.String()
	mustContain(t, body, "Pergunta ruim…", `action="/review/report"`, `name="block" value="`+b.ID+`"`, `name="position" value="0"`,
		`name="answer" value="`, "O que há de errado com a pergunta?",
		`name="reason" value="ambiguous">Ambígua`, `name="reason" value="wrong_answer">A resposta esperada está errada`,
		"Sua resposta continua valendo como foi corrigida. A pergunta é reescrita logo em seguida, em segundo plano, e a nova versão entra na próxima vez que esta Afirmação aparecer.")
	c, _ := ws.Block(t.Context(), b.ID)
	answerID := c.Answers[0].ID

	// Reporting from the Correction shows it again, the verdict kept, with no form left.
	body = post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {answerID}, "reason": {"wrong_answer"}, "comment": {"errada"}}).Body.String()
	mustContain(t, body, "Pergunta reportada. Sua resposta continua valendo", "Correta", "Resposta esperada")
	mustNotContain(t, body, "O que há de errado com a pergunta?")
	got, _ := ws.Block(t.Context(), b.ID)
	if got.IsSkipped(0) || got.Answers[0] == nil || got.Answers[0].ID != answerID {
		t.Errorf("block after the Report: skipped %v, answers %v", got.IsSkipped(0), got.Answers)
	}

	// An unknown reason keeps the form and says so.
	body = post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"1"}, "answer": {answerID}, "reason": {"boring"}}).Body.String()
	mustContain(t, body, "Escolha um dos motivos")
}

func TestAllReportedBlockEarnsNothing(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())

	var last string
	for pos := range 3 {
		r := post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {strconv.Itoa(pos)}, "reason": {"irrelevant"}})
		last = r.Body.String()
		if pos < 2 {
			mustNotContain(t, last, "Nenhuma pergunta respondida")
		} else if r.Header().Get("HX-Push-Url") != "/review/blocks/"+b.ID+"/done" {
			t.Errorf("push url = %q", r.Header().Get("HX-Push-Url"))
		}
	}
	mustContain(t, last, "Nenhuma pergunta respondida neste bloco, então ele não conta.", `href="/review">Continuar o bloco`)
	mustNotContain(t, last, "+0 XP", "Bloco concluído", "Avaliar as perguntas deste bloco?")

	// The done page says the same when reopened.
	body := do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String()
	mustContain(t, body, "Nenhuma pergunta respondida")
	mustNotContain(t, body, "+0 XP", "Bloco concluído")
}

func TestPartiallyReportedBlockStillEarnsXP(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"0"}, "reason": {"ambiguous"}})
	post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"1"}, "answer": {"certo"}})
	body := post(t, srv, "/review/report", url.Values{"block": {b.ID}, "position": {"2"}, "reason": {"irrelevant"}}).Body.String()
	mustContain(t, body, "+20 XP", "Bloco concluído")
	mustNotContain(t, body, "Nenhuma pergunta respondida")
}
