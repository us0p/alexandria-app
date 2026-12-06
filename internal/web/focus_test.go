package web

import (
	"bytes"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/focus"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func TestTodayOffersTheFocusAndTheSession(t *testing.T) {
	srv, _ := reviewServer(t, 3)
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Sem foco", `href="/focus/edit"`, `href="/focus/session"`, "Sessão de foco…")
	for _, absent := range []string{"No foco", "Fora do foco", "/focus/clear"} {
		if strings.Contains(body, absent) {
			t.Errorf("Hoje without a Focus shows %q", absent)
		}
	}
}

func TestFocusPickerSavesClearsAndRemoves(t *testing.T) {
	srv, ws := reviewServer(t, 3)

	body := do(t, srv, http.MethodGet, "/focus/edit").Body.String()
	mustContain(t, body, "Escolher o foco", `action="/focus/save"`, `name="topic" value="recursao"`, `name="note" value="recursion.md"`,
		"Recursão", `data-focus-filter="topic"`, `data-focus-filter="note"`, "Buscar")

	body = post(t, srv, "/focus/save", url.Values{"topic": {"recursao"}, "note": {"recursion.md"}}).Body.String()
	mustContain(t, body, "Foco salvo.", "recursao", "Recursão", `action="/focus/remove"`, "No foco", "Fora do foco", `action="/focus/clear"`)
	if f, _ := ws.Focus(t.Context()); !f.Equal(focus.Focus{Topics: []string{"recursao"}, Notes: []string{"recursion.md"}}) {
		t.Errorf("saved Focus = %+v", f)
	}
	// The picker is prefilled with the saved Focus.
	mustContain(t, do(t, srv, http.MethodGet, "/focus/edit").Body.String(), `value="recursao" checked`, `value="recursion.md" checked`)

	body = post(t, srv, "/focus/remove", url.Values{"kind": {"topic"}, "name": {"recursao"}}).Body.String()
	mustContain(t, body, "Foco salvo.", "Recursão")
	if f, _ := ws.Focus(t.Context()); !f.Equal(focus.Focus{Notes: []string{"recursion.md"}}) {
		t.Errorf("Focus after removing the Topic = %+v", f)
	}

	body = post(t, srv, "/focus/clear", nil).Body.String()
	mustContain(t, body, "Foco limpo.", "Sem foco")
	if f, _ := ws.Focus(t.Context()); !f.Empty() {
		t.Errorf("Focus after clearing = %+v", f)
	}

	// Saving nothing clears too.
	post(t, srv, "/focus/save", url.Values{"topic": {"recursao"}})
	mustContain(t, post(t, srv, "/focus/save", nil).Body.String(), "Foco limpo.")
}

// The counts line is built from the Focus counts; a Library with nothing due
// cannot show it, so the card is rendered with them.
func TestFocusCountsLine(t *testing.T) {
	srv, _ := reviewServer(t, 1)
	render := func(c *focusCard) string {
		t.Helper()
		var buf bytes.Buffer
		if err := srv.views[srv.language()].ExecuteTemplate(&buf, "focusCounts", c); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	mustContain(t, render(&focusCard{Set: true, In: 12, Out: 18, Total: 30}), "12 de 30 perguntas para hoje estão no foco. As outras 18 continuam esperando.")
	mustContain(t, render(&focusCard{Set: true, In: 4, Total: 4}), "Todas as 4 perguntas para hoje estão no foco.")
	for _, c := range []*focusCard{{}, {Set: true}} {
		if got := strings.TrimSpace(render(c)); got != "" {
			t.Errorf("counts line without a Focus or nothing due = %q", got)
		}
	}
}

func TestFocusSessionSetupAndPreview(t *testing.T) {
	srv, _ := reviewServer(t, 3)
	post(t, srv, "/focus/save", url.Values{"topic": {"recursao"}})

	body := do(t, srv, http.MethodGet, "/focus/session").Body.String()
	mustContain(t, body, "Sessão de foco", `action="/focus/session/start"`, `name="topic" value="recursao" checked`,
		`name="size" value="10"`, `name="size" value="20" checked`, `name="size" value="30"`,
		"3 perguntas: 0 devidas, 0 já vistas, 3 novas", "As novas não contam no limite diário", "1 XP por pergunta", "conta para a Sequência",
		`hx-get="/focus/session/preview"`, "Cancelar")

	body = do(t, srv, http.MethodGet, "/focus/session/preview?topic=recursao&size=10").Body.String()
	mustContain(t, body, "3 perguntas: 0 devidas, 0 já vistas, 3 novas")
	mustContain(t, do(t, srv, http.MethodGet, "/focus/session/preview?topic=nenhum&size=20").Body.String(), "Não há nada para estudar com essa seleção.")
	mustContain(t, do(t, srv, http.MethodGet, "/focus/session/preview?size=15").Body.String(), "Uma sessão de foco tem 10, 20 ou 30 perguntas.")
	// No selection is the whole Library.
	mustContain(t, do(t, srv, http.MethodGet, "/focus/session/preview?size=30").Body.String(), "3 perguntas")
}

func TestFocusSessionFlowInFocusMode(t *testing.T) {
	srv, ws := reviewServer(t, 3)

	rec := post(t, srv, "/focus/session/start", url.Values{"topic": {"recursao"}, "size": {"10"}})
	body := rec.Body.String()
	b, ok, err := ws.OpenFocusSession(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got, want := rec.Header().Get("HX-Push-Url"), "/review/blocks/"+b.ID; got != want {
		t.Errorf("push url = %q, want %q", got, want)
	}
	mustContain(t, body, "o-app--focus", `c-focus__title">Sessão de foco<`, `aria-label="Sessão de foco"`, "1 / 3", `name="answer"`, "Pergunta 1")
	if strings.Contains(body, `c-focus__title">Revisão diária`) {
		t.Error("a Focus Session is titled as the Daily Review")
	}

	// Hoje offers to continue it, and starting again resumes it.
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "Continuar sessão de foco", `action="/focus/session/start"`)
	body = post(t, srv, "/focus/session/start", url.Values{"size": {"99"}}).Body.String()
	mustContain(t, body, "1 / 3", `value="`+b.ID+`"`)
	mustContain(t, do(t, srv, http.MethodGet, "/review/blocks/"+b.ID).Body.String(), "1 / 3", `name="answer"`, "Sessão de foco")

	answer := func(pos int) string {
		t.Helper()
		return post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {strconv.Itoa(pos)}, "answer": {"certo"}}).Body.String()
	}
	body = answer(0)
	mustContain(t, body, "c-correction--correct", `c-focus__title">Sessão de foco<`, `href="/review/blocks/`+b.ID+`">Próxima`)
	answer(1)
	body = answer(2)
	mustContain(t, body, "Concluir bloco", `href="/review/blocks/`+b.ID+`/done"`)

	body = do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String()
	mustContain(t, body, "Sessão de foco concluída", "+3 XP", "Avaliar as perguntas desta sessão?", `href="/review/blocks/`+b.ID+`/summary"`, `/review/blocks/`+b.ID+`/feedback`)

	body = do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/feedback").Body.String()
	mustContain(t, body, "Avaliar as perguntas", `href="/review/blocks/`+b.ID+`/summary"`, `c-focus__title">Sessão de foco<`)

	body = post(t, srv, "/review/blocks/"+b.ID+"/feedback", nil).Body.String()
	mustContain(t, body, "Nenhuma pergunta avaliada", "Sessão de foco concluída", "+3 XP", "Voltar para Hoje")
	mustContain(t, do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/summary").Body.String(), "Sessão de foco concluída", "+3 XP")

	// Finished, it is no longer offered to continue; a new one can start.
	body = do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Sessão de foco…")
	if strings.Contains(body, "Continuar sessão de foco") {
		t.Error("a finished Focus Session is offered to continue")
	}
	if _, open, _ := ws.OpenFocusSession(t.Context()); open {
		t.Error("the session is still open")
	}
}

func TestFocusSessionErrorsAreNotices(t *testing.T) {
	srv, _ := reviewServer(t, 3)

	body := post(t, srv, "/focus/session/start", url.Values{"topic": {"nenhum"}, "size": {"20"}}).Body.String()
	mustContain(t, body, "Não há nada para estudar com essa seleção: nenhuma pergunta", "Sessão de foco", `name="size" value="20" checked`)
	if strings.Contains(body, "o-app--focus") {
		t.Error("a session with nothing to study opened focus mode")
	}

	body = post(t, srv, "/focus/session/start", url.Values{"size": {"15"}}).Body.String()
	mustContain(t, body, "Uma sessão de foco tem 10, 20 ou 30 perguntas.", `action="/focus/session/start"`)
}

func TestFocusWithoutALibrary(t *testing.T) {
	srv := newTestServer(t)
	mustContain(t, do(t, srv, http.MethodGet, "/focus/edit").Body.String(), "Abra uma Biblioteca")
	mustContain(t, do(t, srv, http.MethodGet, "/focus/session").Body.String(), "Abra uma Biblioteca")
	mustContain(t, post(t, srv, "/focus/save", nil).Body.String(), "Abra uma Biblioteca")
	mustContain(t, post(t, srv, "/focus/session/start", nil).Body.String(), "Abra uma Biblioteca")
}

func TestFocusSetByTheDomainShowsOnHoje(t *testing.T) {
	srv, ws := reviewServer(t, 2)
	if err := ws.SetFocus(t.Context(), focus.Focus{Topics: []string{"recursao", "outro"}}); err != nil {
		t.Fatal(err)
	}
	var _ workspace.FocusCounts
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "recursao", "outro", "No foco", "Fora do foco")
}

func TestFocusSessionShortcutsDialogUsesTheSessionTitle(t *testing.T) {
	srv, _ := reviewServer(t, 3)
	body := post(t, srv, "/focus/session/start", url.Values{"topic": {"recursao"}, "size": {"10"}}).Body.String()
	mustContain(t, body, `data-shortcut-dialog="help"`, `c-shortcuts__group">Sessão de foco<`)
	mustNotContain(t, body, `c-shortcuts__group">Revisão diária<`)

	// The Daily Review keeps its own title.
	srv, _ = reviewServer(t, 3)
	body = post(t, srv, "/review/start", nil).Body.String()
	mustContain(t, body, `c-shortcuts__group">Revisão diária<`)
}

func TestBlockSummaryRoutesASessionToItsOwnSummary(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/focus/session/start", url.Values{"topic": {"recursao"}, "size": {"10"}})
	session, ok, err := ws.OpenFocusSession(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}

	v := srv.blockSummary(t.Context(), ws, session, nil)
	if !v.Session || v.Screen != "summary" || v.BlockID != session.ID {
		t.Errorf("session summary = %+v", v)
	}

	daily := session
	daily.Kind = review.BlockDaily
	if v := srv.blockSummary(t.Context(), ws, daily, nil); v.Session || v.BlockID != "" {
		t.Errorf("daily summary = %+v", v)
	}
}
