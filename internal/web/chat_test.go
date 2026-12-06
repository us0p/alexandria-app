package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// chatLLM plays the Daily Review and answers the conversation. Each answer
// takes the next entry of replies; fail makes the next call fail.
type chatLLM struct {
	mu      sync.Mutex
	search  bool
	answer  string
	sources []llm.Source
	fail    error
	release chan struct{}
	users   []string
}

func (p *chatLLM) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if req.System != chat.Prompt {
		return reviewLLM(ctx, req)
	}
	if p.release != nil {
		<-p.release
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.users = append(p.users, req.User)
	if p.fail != nil {
		err := p.fail
		p.fail = nil
		return llm.Response{}, err
	}
	return llm.Response{Text: p.answer, Model: "fake", Sources: p.sources, Usage: llm.Usage{Total: 5}}, nil
}

func (p *chatLLM) SupportsWebSearch() bool { return p.search }

func (p *chatLLM) setFail(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fail = err
}

// chatScreen answers the first Question of a Library with one Claim and
// returns the Correction's body and the answer's id.
func chatScreen(t *testing.T, srv *Server, ws *workspace.Workspace) (body, ref string) {
	t.Helper()
	post(t, srv, "/review/start", nil)
	b, _, err := ws.OpenBlock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	body = post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"não lembro"}}).Body.String()
	bl, _ := ws.Block(t.Context(), b.ID)
	return body, chat.AnswerRef(bl.Answers[0].ID)
}

func waitChatIdle(t *testing.T, ws *workspace.Workspace, ref string) {
	t.Helper()
	sub, err := ws.ChatSubject(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for ws.ChatRun(sub.Thread).Running {
		if time.Now().After(deadline) {
			t.Fatal("the model did not answer")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCorrectionOffersToTalkAboutTheQuestion(t *testing.T) {
	srv, ws := reviewServerWith(t, 1, &chatLLM{answer: "ok"})
	body, ref := chatScreen(t, srv, ws)
	href := `hx-get="/review/panel?chat=` + url.QueryEscape(ref) + `&amp;path=recursion.md&amp;tab=chat"`
	mustContain(t, body, href, `hx-target="#side-panel"`, ">Conversar", "data-panel-open")
	// "Editar nota" opens the same panel with the Note first; it carries the
	// conversation's tab too.
	mustContain(t, body, `hx-get="/review/panel?chat=`+url.QueryEscape(ref)+`&amp;path=recursion.md"`, "Editar nota")
	mustNotContain(t, body, "c-chat", "data-side-panel")
}

func TestConversationTabIsFirstAndActiveWhenOpenedWithTalk(t *testing.T) {
	srv, ws := reviewServerWith(t, 1, &chatLLM{answer: "ok"})
	_, ref := chatScreen(t, srv, ws)

	body := do(t, srv, http.MethodGet, "/review/panel?"+url.Values{"chat": {ref}, "path": {"recursion.md"}, "tab": {"chat"}}.Encode()).Body.String()
	chatAt, noteAt := strings.Index(body, `id="panel-tab-chat"`), strings.Index(body, `id="panel-tab-note"`)
	if chatAt < 0 || noteAt < 0 || chatAt > noteAt {
		t.Fatalf("tabs out of order: chat at %d, note at %d", chatAt, noteAt)
	}
	mustContain(t, body, `id="panel-tab-chat" aria-controls="panel-pane-chat" aria-selected="true" data-panel-tab="chat"`, ">Conversa</button>",
		`id="panel-tab-note" aria-controls="panel-pane-note" aria-selected="false" data-panel-tab="note"`,
		`id="panel-pane-chat" aria-labelledby="panel-tab-chat">`, `id="panel-pane-note" aria-labelledby="panel-tab-note" hidden>`,
		`data-chat`, `name="ref" value="`+ref+`"`, `data-chat-input`, `hx-post="/chat/send"`, "Pergunte o que ficou em aberto")
	// The model has no web search: the warning is there before the first message.
	mustContain(t, body, "Este modelo não tem acesso à busca na web; a resposta usa só a nota e a Afirmação.")

	// Opened with "Editar nota": the Note shows first, the tab stays.
	body = do(t, srv, http.MethodGet, "/review/panel?"+url.Values{"chat": {ref}, "path": {"recursion.md"}}.Encode()).Body.String()
	mustContain(t, body, `id="panel-tab-chat" aria-controls="panel-pane-chat" aria-selected="false"`, `id="panel-tab-note" aria-controls="panel-pane-note" aria-selected="true"`,
		`id="panel-pane-chat" aria-labelledby="panel-tab-chat" hidden>`)

	// Without a Note path the conversation stands alone.
	body = do(t, srv, http.MethodGet, "/review/panel?"+url.Values{"chat": {ref}, "tab": {"chat"}}.Encode()).Body.String()
	mustContain(t, body, `data-panel-tab="chat"`, `aria-selected="true"`)
	mustNotContain(t, body, `data-panel-tab="note"`)

	// A Ref that is not a conversation falls back to the Note tab alone.
	body = do(t, srv, http.MethodGet, "/review/panel?chat=answer%3Anope&path=recursion.md&tab=chat").Body.String()
	mustContain(t, body, `data-panel-tab="note"`, `aria-selected="true"`)
	mustNotContain(t, body, `data-panel-tab="chat"`)
}

func TestWarningIsHiddenWhenTheModelCanSearch(t *testing.T) {
	srv, ws := reviewServerWith(t, 1, &chatLLM{search: true, answer: "ok"})
	_, ref := chatScreen(t, srv, ws)
	body := do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String()
	mustContain(t, body, `data-chat`, `hx-post="/chat/send"`)
	mustNotContain(t, body, "não tem acesso à busca na web")
}

func TestSendShowsTheMessageAtOnceThenTheAnswerWithSources(t *testing.T) {
	p := &chatLLM{search: true, answer: "Sim: o domínio publica por uma porta de saída.", sources: []llm.Source{{Title: "Wikipédia", URL: "https://pt.wikipedia.org/wiki/Recursao"}}, release: make(chan struct{})}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)

	body := post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"  Vale para filas <b>também</b>?  "}}).Body.String()
	mustContain(t, body, "Vale para filas &lt;b&gt;também&lt;/b&gt;?", "A IA está pensando…", `hx-trigger="every 2s"`, `hx-get="/chat?ref=`)
	mustContain(t, body, `data-chat-input autocomplete="off" disabled`)
	mustNotContain(t, body, "<b>também</b>", "Sim: o domínio")

	close(p.release)
	waitChatIdle(t, ws, ref)
	body = do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String()
	mustContain(t, body, "Sim: o domínio publica por uma porta de saída.", "Fontes", `href="https://pt.wikipedia.org/wiki/Recursao"`, "Wikipédia", `rel="noopener noreferrer"`,
		"Vale para filas &lt;b&gt;também&lt;/b&gt;?", "Salvar conversa como dúvida")
	mustNotContain(t, body, `hx-trigger="every 2s"`, "A IA está pensando", "Sem busca na web", "não tem acesso à busca na web")

	// What the model saw: the Question, the answer, the Correction, the Claim
	// and the passage, in the App Language.
	p.mu.Lock()
	user := p.users[0]
	p.mu.Unlock()
	mustContain(t, user, "<app_language>Brazilian Portuguese</app_language>", "Student's answer: não lembro", "Correction: Faltou o caso base.", "A recursão tem a propriedade 1.", "Student: Vale para filas")

	if n, _ := ws.ChatMessageCount(t.Context(), ref); n != 2 {
		t.Errorf("count = %d", n)
	}
}

func TestCorrectionButtonCountsTheMessages(t *testing.T) {
	srv, ws := reviewServerWith(t, 2, &chatLLM{answer: "ok"})
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	answer := func() string {
		return post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"não lembro"}}).Body.String()
	}
	mustNotContain(t, answer(), `>Conversar <span class="c-count">`)
	bl, _ := ws.Block(t.Context(), b.ID)
	ref := chat.AnswerRef(bl.Answers[0].ID)
	post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"oi"}})
	waitChatIdle(t, ws, ref)
	mustContain(t, answer(), `>Conversar <span class="c-count">2</span></button>`)
}

func TestAnswersWithoutSearchSaySoUnderEachOne(t *testing.T) {
	p := &chatLLM{answer: "Só pela nota.", sources: []llm.Source{{URL: "https://ignorada"}}}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)
	post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"Por quê?"}})
	waitChatIdle(t, ws, ref)
	body := do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String()
	mustContain(t, body, "Só pela nota.", "Sem busca na web: esta resposta usa só a nota e a Afirmação.", "Este modelo não tem acesso à busca na web; a resposta usa só a nota e a Afirmação.")
	mustNotContain(t, body, "ignorada", "Fontes")
}

func TestAnErrorShowsInTheThreadWithRetryAndKeepsTheMessage(t *testing.T) {
	p := &chatLLM{answer: "Agora foi."}
	p.setFail(&llm.Error{Kind: llm.KindQuota, Message: "devagar"})
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)

	post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"Me explica melhor"}})
	waitChatIdle(t, ws, ref)
	body := do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String()
	mustContain(t, body, "Me explica melhor", "A IA não respondeu:", `hx-post="/chat/retry"`, "Tentar de novo", `role="alert"`)

	body = post(t, srv, "/chat/retry", url.Values{"ref": {ref}}).Body.String()
	mustContain(t, body, "Me explica melhor")
	waitChatIdle(t, ws, ref)
	body = do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String()
	mustContain(t, body, "Agora foi.", "Me explica melhor")
	mustNotContain(t, body, "A IA não respondeu", "Tentar de novo")

	// After a restart the failure itself is forgotten, the unanswered
	// message is not: the thread still offers the retry.
	p.setFail(errors.New("boom"))
	post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"E agora?"}})
	waitChatIdle(t, ws, ref)
	mustContain(t, do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String(), "E agora?", "Tentar de novo")
}

func TestAnEmptyMessageKeepsWhatWasTypedAndASecondOneIsRefused(t *testing.T) {
	p := &chatLLM{answer: "ok", release: make(chan struct{})}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)

	body := post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"   "}}).Body.String()
	mustContain(t, body, "Escreva uma mensagem antes de enviar.")
	mustNotContain(t, body, "c-chat__msg")

	post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"primeira"}})
	body = post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"segunda, ainda digitando"}}).Body.String()
	mustContain(t, body, "A IA ainda não terminou a resposta anterior.", ">segunda, ainda digitando</textarea>", "primeira")
	close(p.release)
	waitChatIdle(t, ws, ref)

	mustContain(t, post(t, srv, "/chat/send", url.Values{"ref": {"answer:nope"}, "text": {"oi"}}).Body.String(), "Esta conversa não existe mais.")
}

func TestSavingTheConversationAsADoubtShowsTheThreadOnTheDoubt(t *testing.T) {
	p := &chatLLM{answer: "Resposta do tutor."}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)

	// Nothing to save yet.
	body := do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String()
	mustNotContain(t, body, `action="/chat/doubt"`)
	mustContain(t, post(t, srv, "/chat/doubt", url.Values{"ref": {ref}}).Body.String(), "Escreva uma mensagem antes de salvar a conversa.")

	post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"Não entendi a correção"}})
	waitChatIdle(t, ws, ref)
	body = do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String()
	mustContain(t, body, `action="/chat/doubt"`, "Salvar conversa como dúvida")

	body = post(t, srv, "/chat/doubt", url.Values{"ref": {ref}}).Body.String()
	mustContain(t, body, "Conversa salva como dúvida.", "Ver em Dúvidas", `href="/doubts"`)
	mustNotContain(t, body, `action="/chat/doubt"`)
	// Again: the same Doubt, not another.
	mustContain(t, post(t, srv, "/chat/doubt", url.Values{"ref": {ref}}).Body.String(), "Esta conversa já é uma dúvida.")
	ds, _ := ws.Doubts(t.Context(), doubt.Open)
	if len(ds) != 1 || ds[0].Text != "Não entendi a correção" || ds[0].QuestionID == "" || ds[0].NotePath != "recursion.md" || ds[0].Thread == "" {
		t.Fatalf("doubts = %+v", ds)
	}

	// The Doubts list shows the thread, open, and goes on with it.
	body = do(t, srv, http.MethodGet, "/doubts").Body.String()
	mustContain(t, body, `id="chat-doubt-`+ds[0].ID+`"`, "Resposta do tutor.", "Não entendi a correção", `hx-post="/chat/send"`, `name="ref" value="doubt:`+ds[0].ID+`"`)
	post(t, srv, "/chat/send", url.Values{"ref": {chat.DoubtRef(ds[0].ID)}, "text": {"E pela tela de dúvidas?"}})
	waitChatIdle(t, ws, chat.DoubtRef(ds[0].ID))
	body = do(t, srv, http.MethodGet, "/doubts/"+ds[0].ID).Body.String()
	mustContain(t, body, "E pela tela de dúvidas?")
	// It is the same thread: the Correction's conversation has all four.
	if n, _ := ws.ChatMessageCount(t.Context(), ref); n != 4 {
		t.Errorf("messages in the thread = %d", n)
	}
	// A Doubt of its own offers to start a conversation.
	other, _ := ws.CreateDoubt(t.Context(), workspace.DoubtDraft{Text: "Outra dúvida"})
	body = do(t, srv, http.MethodGet, "/doubts/"+other).Body.String()
	mustContain(t, body, `hx-get="/chat?ref=doubt:`+other+`"`, "Conversar sobre esta dúvida")
}

func TestChatWithoutAModelCanOnlyBeRead(t *testing.T) {
	srv, ws := reviewServerWith(t, 1, &chatLLM{answer: "ok"})
	_, ref := chatScreen(t, srv, ws)
	post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"antes"}})
	waitChatIdle(t, ws, ref)
	// A server whose workspace has no chat at all says so.
	plain := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open})
	htmx(t, plain, http.MethodPost, "/library/pick")
	htmx(t, plain, http.MethodPost, "/library/apply")
	mustContain(t, do(t, plain, http.MethodGet, "/chat?ref=answer%3Ax").Body.String(), "Conversas não estão disponíveis nesta Biblioteca.")
}

func TestChatScriptsAndShortcutsLeaveTheBoxAlone(t *testing.T) {
	srv := newTestServer(t)
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "/static/js/chat.js")
	js := do(t, srv, http.MethodGet, "/static/js/chat.js").Body.String()
	mustContain(t, js, "data-chat-input", "requestSubmit", "shiftKey")
	// shortcuts.js stands down for plain keys in a textarea and in the side
	// panel, and for Ctrl+Enter inside the conversation.
	sc := do(t, srv, http.MethodGet, "/static/js/shortcuts.js").Body.String()
	mustContain(t, sc, `if (typing(t) || inOpenDetails(t)) return;`, `t.closest("[data-side-panel]")`, `t.closest("[data-chat]")`)
	if !regexp.MustCompile(`TEXTAREA`).MatchString(sc) {
		t.Error("shortcuts.js does not treat a textarea as typing")
	}
}

func TestChatCatalogHasBothLanguages(t *testing.T) {
	for _, lang := range i18n.Languages() {
		for _, key := range []string{
			"usage.purpose." + llm.PurposeQuestionChat, "review.chat", "panel.tab_chat", "chat.no_search", "chat.answer_no_search", "chat.save_doubt",
			"chat.retry", "chat.send", "chat.sources", "chat.thinking", "chat.error",
		} {
			if !i18n.Exists(lang, key) {
				t.Errorf("%s: missing %q", lang, key)
			}
		}
	}
	if got := i18n.T(i18n.PTBR, "chat.no_search"); got != "Este modelo não tem acesso à busca na web; a resposta usa só a nota e a Afirmação." {
		t.Errorf("no_search = %q", got)
	}
}
