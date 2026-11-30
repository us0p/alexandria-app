package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/questions"
)

func TestFeedbackPageShowsOneCardPerQuestionWithItsContext(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	if _, err := ws.Answer(t.Context(), b.ID, 0, "certo, é isso"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Answer(t.Context(), b.ID, 1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.ReportQuestion(t.Context(), b.ID, 2, questions.ReasonAmbiguous, ""); err != nil {
		t.Fatal(err)
	}
	b, _ = ws.Block(t.Context(), b.ID)
	body := do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/feedback").Body.String()

	if got := strings.Count(body, `<article class="c-rate`); got != 3 {
		t.Errorf("%d cards, want one per Question (3)", got)
	}
	// Buttons at the top and at the bottom.
	if got := strings.Count(body, "Enviar avaliação"); got != 2 {
		t.Errorf("%d submit buttons, want 2", got)
	}
	// The four parts of the first card, in order.
	_, first, _ := strings.Cut(body, `<article class="c-rate`)
	first, _, _ = strings.Cut(first, "</article>")
	last := -1
	for _, part := range []string{b.Questions[0].Prompt, "certo, é isso", "Correção", "Correta", "Resposta esperada: " + b.Questions[0].Answer, "Nota", `<blockquote class="c-correction__quote">` + b.Claims[0].Quote, "recursion.md"} {
		i := strings.Index(first, part)
		if i < 0 || i < last {
			t.Fatalf("part %q missing or out of order in the card:\n%s", part, first)
		}
		last = i
	}
	mustContain(t, first, `data-criterion="correctness"`, `data-criterion="clarity"`, `data-criterion="relevance"`, `role="radiogroup"`,
		`name="correctness-`+b.Questions[0].ID+`" value="5"`, "A pergunta e a resposta esperada batem com a nota?", "Sem ambiguidade e sem entregar a resposta?", "Vale a pena lembrar disso?")
	// A blank answer.
	mustContain(t, body, "(em branco)")
	// The reported position is listed without inputs.
	mustContain(t, body, "Marcada como ruim", "c-rate--reported")
	if strings.Contains(body, "-"+b.Questions[2].ID+`"`) {
		t.Error("a reported Question has score inputs")
	}

	// Submitting is unchanged: a score on the first card is recorded.
	body = post(t, srv, "/review/blocks/"+b.ID+"/feedback", url.Values{"clarity-" + b.Questions[0].ID: {"2"}}).Body.String()
	mustContain(t, body, "1 pergunta avaliada")
}

func TestFeedbackCardOfALinkQuestionNamesBothNotes(t *testing.T) {
	srv, ws := linkServer(t, 3)
	b, err := ws.StartBlock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range b.Items {
		if _, err := ws.Answer(t.Context(), b.ID, i, "não sei"); err != nil {
			t.Fatal(err)
		}
	}
	body := do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/feedback").Body.String()
	mustContain(t, body, "Recursão", "depende de", "Stack", `href="/notes?path=recursion.md"`, `href="/notes?path=n01.md"`)
	before, after, _ := strings.Cut(body, "depende de")
	card := before[strings.LastIndex(before, "<article"):]
	tail, _, _ := strings.Cut(after, "</article>")
	card += tail
	if strings.Contains(card, "c-rate__source") || strings.Contains(card, "<blockquote") {
		t.Errorf("a Link Question card shows a passage:\n%s", card)
	}
}
