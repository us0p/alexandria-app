package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// doubtLLM plays the Daily Review and answers Doubts; search says whether it
// has web search.
type doubtLLM struct {
	search  bool
	answer  string
	sources []llm.Source
	release chan struct{}
}

func (p *doubtLLM) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if req.System != doubt.AnswerPrompt {
		return reviewLLM(ctx, req)
	}
	if p.release != nil {
		<-p.release
	}
	return llm.Response{Text: p.answer, Model: "fake", Sources: p.sources, Usage: llm.Usage{Total: 5}}, nil
}

func (p *doubtLLM) SupportsWebSearch() bool { return p.search }

var doubtID = regexp.MustCompile(`id="doubt-([^"]+)"`)

func firstDoubtID(t *testing.T, body string) string {
	t.Helper()
	m := doubtID.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no doubt in the page:\n%s", body)
	}
	return m[1]
}

func TestDoubtsScreenListsTabsAndCounts(t *testing.T) {
	srv, ws := reviewServer(t, 1)
	// Empty state.
	body := do(t, srv, http.MethodGet, "/doubts").Body.String()
	mustContain(t, body, "Dúvidas", "Abertas", "Resolvidas", "Nenhuma dúvida aberta.", `href="/doubts"`, "Nova dúvida", `aria-current="page"`)
	mustNotContain(t, body, "Hoje</a> <span")

	a, _ := ws.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Primeira <b>dúvida</b>", NotePath: "recursion.md"})
	b, _ := ws.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Segunda"})
	if err := ws.ResolveDoubt(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	body = do(t, srv, http.MethodGet, "/doubts").Body.String()
	mustContain(t, body, "Primeira &lt;b&gt;dúvida&lt;/b&gt;", "Ligada a: Recursão", "recursion.md", "Pedir para a IA responder", "Editar", "Resolvida", "Apagar", `id="doubt-`+a+`"`)
	mustNotContain(t, body, "Segunda", "<b>dúvida</b>")
	// The side navigation counts the open ones (a chip), on every Notes screen.
	mustContain(t, do(t, srv, http.MethodGet, "/notes").Body.String(), `href="/doubts"`, `c-chip--info c-chip--small">1</span>`)

	body = do(t, srv, http.MethodGet, "/doubts?tab=resolved").Body.String()
	mustContain(t, body, "Segunda", "Sem ligação", "Reabrir")
	mustNotContain(t, body, "Primeira")

	// Hoje has a line with the count that links to the list.
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), `href="/doubts"`, "1 dúvida aberta")
}

func TestDoubtFormValidationAndCreation(t *testing.T) {
	srv, ws := reviewServer(t, 1)

	// The reader offers "Anotar dúvida" and the form arrives linked to the Note.
	mustContain(t, do(t, srv, http.MethodGet, "/notes?path=recursion.md").Body.String(), "Anotar dúvida", `href="/doubts?new=1&amp;note=recursion.md"`)
	form := do(t, srv, http.MethodGet, "/doubts?new=1&note=recursion.md").Body.String()
	mustContain(t, form, `action="/doubts"`, `name="text"`, `name="note"`, `value="recursion.md"`, `name="ai"`, "Pedir para a IA pesquisar e responder",
		`<option value="recursion.md">Recursão</option>`, "Escreva a sua dúvida…")
	// No search on this model: the form says so.
	mustContain(t, form, "Este modelo não tem acesso à busca na web; a resposta usa só a nota.")

	// Empty text keeps the form with what was typed.
	body := post(t, srv, "/doubts", url.Values{"text": {"  "}, "note": {"recursion.md"}}).Body.String()
	mustContain(t, body, "Escreva a dúvida antes de salvar.", `value="recursion.md"`)
	body = post(t, srv, "/doubts", url.Values{"text": {"Por quê?"}, "note": {"nada.md"}}).Body.String()
	mustContain(t, body, "Essa nota não está na Biblioteca.", "Por quê?")

	body = post(t, srv, "/doubts", url.Values{"text": {"Por que a base?"}, "note": {"recursion.md"}}).Body.String()
	mustContain(t, body, "Dúvida salva.", "Por que a base?", "Ligada a: Recursão")
	ds, _ := ws.Doubts(t.Context(), doubt.Open)
	if len(ds) != 1 || ds[0].NotePath != "recursion.md" || len(ds[0].Topics) != 1 || ds[0].Topics[0] != "recursao" || ds[0].Answer != nil {
		t.Fatalf("doubts = %+v", ds)
	}
	// Nothing came out of it for the knowledge base.
	if cs, _ := ws.NoteClaims(t.Context(), "recursion.md"); len(cs) != 1 {
		t.Errorf("claims = %d, want only the extracted one", len(cs))
	}
}

func waitDoubtAnswer(t *testing.T, ws *workspace.Workspace, id string) doubt.Doubt {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		d, err := ws.Doubt(t.Context(), id)
		if err == nil && d.Answer != nil && !ws.DoubtAsk(id).Running {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the answer")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAskingTheModelWithSearchShowsAnswerAndSources(t *testing.T) {
	p := &doubtLLM{search: true, answer: "O caso base evita a recursão infinita.", sources: []llm.Source{{Title: "Wikipédia", URL: "https://pt.wikipedia.org/wiki/Recursao"}}, release: make(chan struct{})}
	srv, ws := reviewServerWith(t, 1, p)

	// Created with the checkbox: it answers in the background, the page polls.
	body := post(t, srv, "/doubts", url.Values{"text": {"Por que a base?"}, "note": {"recursion.md"}, "ai": {"1"}}).Body.String()
	mustContain(t, body, "Dúvida salva. A IA está elaborando a resposta.", "A IA está elaborando a resposta…", `hx-trigger="every 2s"`)
	mustNotContain(t, body, "Este modelo não tem acesso à busca na web")
	id := firstDoubtID(t, body)
	// While it works the item offers no second ask.
	mustNotContain(t, body, `/doubts/`+id+`/ask`)

	close(p.release)
	waitDoubtAnswer(t, ws, id)
	body = do(t, srv, http.MethodGet, "/doubts/"+id).Body.String()
	mustContain(t, body, "Resposta da IA (com busca)", "O caso base evita a recursão infinita.", "Fontes", `href="https://pt.wikipedia.org/wiki/Recursao"`, "Wikipédia", `rel="noopener noreferrer"`, "Pedir de novo")
	mustNotContain(t, body, `hx-trigger="every 2s"`, "só a nota")

	// The usage is labeled in the AI cost card.
	day, err := ws.UsageMonth(t.Context(), time.Now().UTC().Format("2006-01"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range day.ByPurpose {
		found = found || g.Key == llm.PurposeDoubtAnswer
	}
	if !found {
		t.Errorf("no %s usage in %+v", llm.PurposeDoubtAnswer, day.ByPurpose)
	}
}

func TestAskingWithoutSearchSaysSoBeforeAndWithTheAnswer(t *testing.T) {
	p := &doubtLLM{answer: "Só pela nota."}
	srv, ws := reviewServerWith(t, 1, p)
	id, _ := ws.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Por quê?", NotePath: "recursion.md"})
	const warn = "Este modelo não tem acesso à busca na web; a resposta usa só a nota."

	mustContain(t, do(t, srv, http.MethodGet, "/doubts").Body.String(), warn, "Pedir para a IA responder")
	body := post(t, srv, "/doubts/"+id+"/ask", url.Values{"tab": {"open"}}).Body.String()
	mustContain(t, body, `id="doubt-`+id+`"`)
	mustNotContain(t, body, "<html")
	waitDoubtAnswer(t, ws, id)
	body = do(t, srv, http.MethodGet, "/doubts/"+id).Body.String()
	mustContain(t, body, "Resposta da IA (só a nota)", "Só pela nota.", warn)
	mustNotContain(t, body, "Fontes")
}

func TestAFailedAnswerIsShownOnce(t *testing.T) {
	// The default review fake returns no text for a Doubt: the answer fails.
	srv, ws := reviewServer(t, 1)
	id, _ := ws.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Por quê?"})
	post(t, srv, "/doubts/"+id+"/ask", url.Values{"tab": {"open"}})
	deadline := time.Now().Add(20 * time.Second)
	for ws.DoubtAsk(id).Running && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// DoubtAsk above consumed nothing when it was running; ask again to be sure of the state.
	post(t, srv, "/doubts/"+id+"/ask", url.Values{"tab": {"open"}})
	var body string
	for time.Now().Before(deadline) {
		body = do(t, srv, http.MethodGet, "/doubts/"+id).Body.String()
		if strings.Contains(body, "A IA não conseguiu responder") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mustContain(t, body, "A IA não conseguiu responder")
	mustNotContain(t, do(t, srv, http.MethodGet, "/doubts/"+id).Body.String(), "A IA não conseguiu responder")
}

func TestDoubtEditResolveReopenAndDeleteConfirmation(t *testing.T) {
	srv, ws := reviewServer(t, 1)
	id, _ := ws.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Original"})

	body := do(t, srv, http.MethodGet, "/doubts/"+id+"?mode=edit&tab=open").Body.String()
	mustContain(t, body, `hx-post="/doubts/`+id+`/edit"`, ">Original</textarea>", `<option value="recursion.md">Recursão</option>`, "Cancelar")

	body = post(t, srv, "/doubts/"+id+"/edit", url.Values{"text": {"Editada"}, "note": {"recursion.md"}, "tab": {"open"}}).Body.String()
	mustContain(t, body, "Editada", "Ligada a: Recursão")
	mustNotContain(t, body, "<html")
	body = post(t, srv, "/doubts/"+id+"/edit", url.Values{"text": {""}, "tab": {"open"}}).Body.String()
	mustContain(t, body, "Escreva a dúvida antes de salvar.")

	// Resolving moves it to the other tab, reopening brings it back.
	body = post(t, srv, "/doubts/"+id+"/resolve", url.Values{"tab": {"open"}}).Body.String()
	mustContain(t, body, "Nenhuma dúvida aberta.")
	mustContain(t, do(t, srv, http.MethodGet, "/doubts?tab=resolved").Body.String(), "Editada", "Reabrir")
	body = post(t, srv, "/doubts/"+id+"/reopen", url.Values{"tab": {"resolved"}}).Body.String()
	mustContain(t, body, "Nenhuma dúvida resolvida.")

	// Delete asks first, in the page.
	body = do(t, srv, http.MethodGet, "/doubts/"+id+"?mode=delete&tab=open").Body.String()
	mustContain(t, body, "Apagar esta dúvida para sempre?", `hx-post="/doubts/`+id+`/delete"`, "Cancelar")
	if d, err := ws.Doubt(t.Context(), id); err != nil || d.Text != "Editada" {
		t.Fatalf("the confirmation deleted it: %v", err)
	}
	body = post(t, srv, "/doubts/"+id+"/delete", url.Values{"tab": {"open"}}).Body.String()
	mustContain(t, body, "Nenhuma dúvida aberta.")
	if _, err := ws.Doubt(t.Context(), id); err == nil {
		t.Error("still there after deleting")
	}
	// A Doubt another device deleted shows the list with a notice.
	mustContain(t, post(t, srv, "/doubts/"+id+"/resolve", url.Values{"tab": {"open"}}).Body.String(), "Essa dúvida não existe mais.")
	mustContain(t, do(t, srv, http.MethodGet, "/doubts/"+id).Body.String(), "Essa dúvida não existe mais.")
}

func TestDoubtFromACorrectionKeepsTheQuestionAndTheNote(t *testing.T) {
	srv, ws := reviewServer(t, 2)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	body := post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"não lembro"}}).Body.String()
	mustContain(t, body, "Salvar como dúvida", `action="/review/doubt"`, `name="ai"`)
	bl, _ := ws.Block(t.Context(), b.ID)
	answerID := bl.Answers[0].ID

	body = post(t, srv, "/review/doubt", url.Values{"answer": {answerID}, "text": {"  "}}).Body.String()
	mustContain(t, body, "Escreva a dúvida antes de salvar.", "Salvar como dúvida")
	body = post(t, srv, "/review/doubt", url.Values{"answer": {answerID}, "text": {"Não entendi a correção"}}).Body.String()
	mustContain(t, body, "o-app--focus", "Dúvida salva.", "Ver em Notas › Dúvidas", "c-correction--wrong")
	mustNotContain(t, body, `action="/review/doubt"`)

	ds, _ := ws.Doubts(t.Context(), doubt.Open)
	if len(ds) != 1 || ds[0].QuestionID == "" || ds[0].NotePath != "recursion.md" || ds[0].Snapshot.Answer != "não lembro" ||
		ds[0].Snapshot.Prompt == "" || ds[0].Snapshot.Correction != "Faltou o caso base." {
		t.Fatalf("doubt = %+v", ds)
	}
	body = do(t, srv, http.MethodGet, "/doubts").Body.String()
	mustContain(t, body, "Não entendi a correção", "não lembro", "Faltou o caso base.", "Pergunta", "Sua resposta")

	body = post(t, srv, "/review/doubt", url.Values{"answer": {"nope"}, "text": {"x"}}).Body.String()
	mustContain(t, body, "Esta resposta não foi encontrada.")
}

func TestDoubtsWithoutAWorkspaceSaySo(t *testing.T) {
	srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open})
	htmx(t, srv, http.MethodPost, "/library/pick")
	htmx(t, srv, http.MethodPost, "/library/apply")
	mustContain(t, do(t, srv, http.MethodGet, "/doubts").Body.String(), "As dúvidas não estão disponíveis nesta Biblioteca.")
	// The list is closed when no Library is open.
	closed := newTestServer(t)
	mustContain(t, do(t, closed, http.MethodGet, "/doubts").Body.String(), "Biblioteca")
}

func TestDoubtCatalogHasBothLanguages(t *testing.T) {
	for _, lang := range i18n.Languages() {
		for _, key := range []string{"usage.purpose." + llm.PurposeDoubtAnswer, "term.doubts", "doubts.no_search", "doubts.ai_check", "doubts.note_button", "doubts.from_correction"} {
			if !i18n.Exists(lang, key) {
				t.Errorf("%s: missing %q", lang, key)
			}
		}
	}
	if got := i18n.T(i18n.PTBR, "doubts.no_search"); got != "Este modelo não tem acesso à busca na web; a resposta usa só a nota." {
		t.Errorf("no_search = %q", got)
	}
}
