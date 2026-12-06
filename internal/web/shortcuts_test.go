package web

import (
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/questions"
)

// sessionBar is what both session bars share: the highlighted button and the
// two dialogs it and Esc open.
var sessionBar = []string{
	`class="c-keyhint"`, `data-shortcut="help"`, `aria-keyshortcuts="?"`, `<kbd class="c-kbd" aria-hidden="true">?</kbd> Atalhos`,
	`data-shortcut-dialog="help"`, `role="dialog"`, `aria-modal="true"`,
	`data-shortcut-dialog="leave"`, `role="alertdialog"`, `data-shortcut-confirm`, `data-shortcut-cancel`,
	`data-shortcut="leave"`, `<kbd class="c-kbd" aria-hidden="true">Esc</kbd>`,
}

func TestDailyReviewDeclaresItsShortcuts(t *testing.T) {
	srv, ws := reviewServer(t, 3)

	body := post(t, srv, "/review/start", nil).Body.String()
	mustContain(t, body, sessionBar...)
	mustContain(t, body, `data-shortcut="tabs"`, `data-shortcut="submit"`, `aria-keyshortcuts="Control+Enter"`,
		`<kbd class="c-kbd" aria-hidden="true">Ctrl ↵</kbd>`, "Você pode retomar o bloco depois")
	// The overlay lists what this screen can do.
	mustContain(t, body, `<kbd class="c-kbd">Ctrl</kbd> <kbd class="c-kbd">↵</kbd></td><td>Responder`, "Ir para a aba")
	mustNotContain(t, body, `data-shortcut="next"`, `data-shortcut="dispute"`, "Próxima pergunta")

	b, _, err := ws.OpenBlock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	answer := func(pos int, text string) string {
		t.Helper()
		return post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {strconv.Itoa(pos)}, "answer": {text}}).Body.String()
	}

	body = answer(1, "meio certo")
	mustContain(t, body, sessionBar...)
	mustContain(t, body, `data-shortcut="next"`, `aria-keyshortcuts="Enter ArrowRight"`, `<kbd class="c-kbd" aria-hidden="true">↵</kbd>`,
		`data-shortcut="dispute"`, `<kbd class="c-kbd" aria-hidden="true">C</kbd>`,
		`data-open-tab data-shortcut="open-note"`, "Abrir nota", `<kbd class="c-kbd" aria-hidden="true">N</kbd>`,
		`data-shortcut="note-error"`, `<kbd class="c-kbd" aria-hidden="true">E</kbd>`,
		"Próxima pergunta", "Contestar a correção", "Abrir a nota numa aba")
	mustNotContain(t, body, `data-shortcut="submit"`)

	// A correct answer cannot be disputed, so the overlay does not list it.
	body = answer(0, "certo, é isso")
	mustNotContain(t, body, `data-shortcut="dispute"`, "Contestar a correção")

	// The rating page: every criterion is a radiogroup the digits can reach.
	body = do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/feedback").Body.String()
	mustContain(t, body, sessionBar...)
	mustContain(t, body, `data-shortcut-focus`, `role="radiogroup" data-shortcut="score" data-criterion="correctness"`,
		"Dar a nota ao critério em foco", "Passar para o próximo critério")
}

func TestChallengeDeclaresItsShortcuts(t *testing.T) {
	srv, ws := seenServer(t, 10)

	body := post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}}).Body.String()
	mustContain(t, body, sessionBar...)
	mustContain(t, body, "Sair conta como tempo esgotado: o Desafio termina agora")

	open, _, err := ws.OpenChallenge(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[questions.Format]bool{}
	for pos, q := range open.Questions {
		if seen[q.Format] {
			continue
		}
		seen[q.Format] = true
		body = do(t, srv, http.MethodGet, "/challenges/runs/"+open.ID).Body.String()
		mustContain(t, body, sessionBar...)
		switch q.Format {
		case questions.FormatMultipleChoice:
			mustContain(t, body, `data-shortcut="option-1"`, `data-shortcut="option-4"`, `aria-keyshortcuts="3"`,
				`<span class="c-kbd c-option__key" aria-hidden="true">2</span>`, "Escolher a alternativa")
		case questions.FormatTrueFalse:
			mustContain(t, body, `data-shortcut="true"`, `data-shortcut="false"`, `<kbd class="c-kbd" aria-hidden="true">V</kbd>`,
				`<kbd class="c-kbd" aria-hidden="true">F</kbd>`, "Verdadeiro ou falso</td>")
		case questions.FormatCloze:
			// A cloze offers four words, answered with the same keys.
			mustContain(t, body, `data-shortcut="option-1"`, `data-shortcut="option-4"`, "Escolher a alternativa")
			mustNotContain(t, body, `data-shortcut="submit"`, "Responder (completar a lacuna)")
		}
		post(t, srv, "/challenges/runs/"+open.ID+"/answer", answerForm(q, pos, true))
	}
	if len(seen) == 0 {
		t.Fatal("no question rendered")
	}
}

func TestOnlySessionsOfferTheShortcutsButton(t *testing.T) {
	srv, _ := reviewServer(t, 3)
	for _, path := range []string{"/", "/challenges", "/settings", "/review", "/progress"} {
		body := do(t, srv, http.MethodGet, path).Body.String()
		if path == "/review" && strings.Contains(body, "o-app--focus") {
			continue // a block is open: that is a session
		}
		mustNotContain(t, body, `c-keyhint`, `data-shortcut-dialog`, `data-shortcut="help"`)
	}
}

// Every action the templates declare is one the script handles, and the
// script is loaded on every page.
func TestShortcutScriptHandlesEveryDeclaredAction(t *testing.T) {
	js, err := fs.ReadFile(staticFS, "static/js/shortcuts.js")
	if err != nil {
		t.Fatal(err)
	}
	declared := regexp.MustCompile(`data-shortcut="([a-z0-9-]+)`)
	entries, _ := fs.ReadDir(templateFS, "templates")
	for _, e := range entries {
		raw, _ := fs.ReadFile(templateFS, "templates/"+e.Name())
		for _, m := range declared.FindAllStringSubmatch(string(raw), -1) {
			action := strings.TrimSuffix(m[1], "-")
			if action == "option" {
				action = "option-"
			}
			if !strings.Contains(string(js), action) {
				t.Errorf("%s declares data-shortcut=%q, which shortcuts.js does not handle", e.Name(), m[1])
			}
		}
	}
	mustContain(t, do(t, newTestServer(t), http.MethodGet, "/").Body.String(), `src="/static/js/shortcuts.js"`)
}

// The script finds the active tab from the DOM: the review tab host carries
// data-shortcut="tabs", and the pinned tab is the button with
// data-tab-key="pinned" and aria-selected. Plain keys and Ctrl+Enter stand
// down when another tab (a Note) is selected.
func TestShortcutsStandDownOnNoteTabs(t *testing.T) {
	js, err := fs.ReadFile(staticFS, "static/js/shortcuts.js")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, string(js), `find("tabs")`, `[role=tab][aria-selected=true]`, `"data-tab-key") === "pinned"`, "!pinnedActive()")
	srv, _ := reviewServer(t, 3)
	mustContain(t, post(t, srv, "/review/start", nil).Body.String(),
		`data-shortcut="tabs"`, `role="tab" aria-selected="true"`, `data-tab-key="pinned"`)
}
