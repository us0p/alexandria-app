package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// editLLM answers the conversation like chatLLM and the proposals of a change
// to the Note like reviewLLM; hold stops a proposal until it is closed, and
// fail makes the next one fail.
type editLLM struct {
	*chatLLM
	mu    sync.Mutex
	hold  chan struct{}
	fail  error
	calls int
}

func (p *editLLM) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if !strings.HasPrefix(req.System, noteedit.ChatEditPrompt) {
		return p.chatLLM.Generate(ctx, req)
	}
	p.mu.Lock()
	p.calls++
	hold, fail := p.hold, p.fail
	p.fail = nil
	p.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if fail != nil {
		return llm.Response{}, fail
	}
	return reviewLLM(ctx, req)
}

func (p *editLLM) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func waitEditIdle(t *testing.T, ws *workspace.Workspace, ref string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		st, err := ws.ChatNoteEdit(t.Context(), ref)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the model did not propose the change")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func chatBody(t *testing.T, srv *Server, ref string) string {
	t.Helper()
	return do(t, srv, http.MethodGet, "/chat?"+url.Values{"ref": {ref}}.Encode()).Body.String()
}

func noteText(t *testing.T, ws *workspace.Workspace) workspace.NoteFile {
	t.Helper()
	f, err := ws.ReadNoteFile(t.Context(), "recursion.md")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func askChange(t *testing.T, srv *Server, ws *workspace.Workspace, ref, instruction string) string {
	t.Helper()
	post(t, srv, "/chat/edit", url.Values{"ref": {ref}, "instruction": {instruction}})
	waitEditIdle(t, ws, ref)
	return chatBody(t, srv, ref)
}

func TestTheChatOffersToAskForAChangeToTheNote(t *testing.T) {
	srv, ws := reviewServerWith(t, 1, &editLLM{chatLLM: &chatLLM{answer: "ok"}})
	_, ref := chatScreen(t, srv, ws)
	body := chatBody(t, srv, ref)
	mustContain(t, body, "data-chat-actions", `<details class="c-chat__ask">`, "Pedir mudança na nota", `hx-post="/chat/edit"`,
		`name="instruction"`, "O que mudar (opcional)", "Pedir a mudança", `name="ref" value="`+ref+`"`)
	mustNotContain(t, body, "data-chat-inline", "Mudança proposta na nota")
}

func TestAskingShowsTheProposedChangeInlineWithItsDiff(t *testing.T) {
	p := &editLLM{chatLLM: &chatLLM{answer: "ok"}, hold: make(chan struct{})}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)
	post(t, srv, "/chat/send", url.Values{"ref": {ref}, "text": {"A propriedade está certa?"}})
	waitChatIdle(t, ws, ref)

	// While the model works: an indicator, the component polls, and the
	// button is gone.
	body := post(t, srv, "/chat/edit", url.Values{"ref": {ref}, "instruction": {"  atualize  "}}).Body.String()
	mustContain(t, body, "A IA está preparando a mudança na nota…", `hx-trigger="every 2s"`, "data-chat-inline")
	mustNotContain(t, body, "Pedir mudança na nota", "Aprovar")
	close(p.hold)
	waitEditIdle(t, ws, ref)

	body = chatBody(t, srv, ref)
	mustContain(t, body, "data-chat-inline", "data-chat-edit", "Mudança proposta na nota", "Atualiza a propriedade.", "Seu pedido: atualize",
		`class="c-diff"`, "A recursão tem a propriedade 1.", "A recursão tem a propriedade revisada na conversa.", "−1", "+1",
		`hx-post="/chat/edit/approve"`, ">Aprovar<", "Recusar…", `name="mode" value="ask"`, "Recusar e pedir outra", `name="mode" value="drop"`,
		"Se você não decidir, a mudança espera em Mudanças pendentes.")
	mustNotContain(t, body, `hx-trigger="every 2s"`, "Pedir mudança na nota", "A IA está preparando")

	// The model read the conversation, and the proposal is in Change Review.
	if p.callCount() != 1 {
		t.Errorf("calls = %d", p.callCount())
	}
	mustContain(t, do(t, srv, http.MethodGet, "/edits").Body.String(), "Mudança da conversa", "A recursão tem a propriedade revisada na conversa.")
	mustNotContain(t, noteText(t, ws).Text, "revisada na conversa")
}

func TestAskingAgainWhileOneIsPendingShowsIt(t *testing.T) {
	p := &editLLM{chatLLM: &chatLLM{answer: "ok"}}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)
	askChange(t, srv, ws, ref, "")

	body := post(t, srv, "/chat/edit", url.Values{"ref": {ref}, "instruction": {"outra"}}).Body.String()
	mustContain(t, body, "Já há uma mudança proposta para esta nota", "Mudança proposta na nota", "Aprovar")
	if p.callCount() != 1 {
		t.Errorf("the model was called again: %d", p.callCount())
	}
}

func TestApprovingAppliesTheChangeAndTheEditorShowsIt(t *testing.T) {
	p := &editLLM{chatLLM: &chatLLM{answer: "ok"}}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)
	askChange(t, srv, ws, ref, "")
	st, _ := ws.ChatNoteEdit(t.Context(), ref)

	body := post(t, srv, "/chat/edit/approve", url.Values{"ref": {ref}, "id": {st.Pending.ID}}).Body.String()
	mustContain(t, body, "Mudança aplicada na nota.", "Pedir mudança na nota")
	mustNotContain(t, body, "data-chat-edit", "Aprovar")
	// The open "Nota" tab is refreshed out of band with the applied text and
	// the new version, so saving from it works.
	mustContain(t, body, `id="note-pane"`, `hx-swap-oob="outerHTML"`)
	f := noteText(t, ws)
	if m := noteTextArea.FindStringSubmatch(body); m == nil || !strings.Contains(m[1], "A recursão tem a propriedade revisada na conversa.") {
		t.Errorf("the Nota pane in the response = %v", m)
	}
	mustContain(t, body, `name="version" value="`+f.Version+`"`)
	if got := noteText(t, ws).Text; !strings.Contains(got, "A recursão tem a propriedade revisada na conversa.") || strings.Contains(got, "propriedade 1") {
		t.Errorf("note = %q", got)
	}
	// Reopened, the editor tab has the new content, and Change Review is empty.
	panel := do(t, srv, http.MethodGet, "/review/panel?"+url.Values{"chat": {ref}, "path": {"recursion.md"}}.Encode()).Body.String()
	mustContain(t, panel, "A recursão tem a propriedade revisada na conversa.")
	mustNotContain(t, do(t, srv, http.MethodGet, "/edits").Body.String(), "revisada na conversa")

	// Approving what is no longer pending is not an error.
	again := post(t, srv, "/chat/edit/approve", url.Values{"ref": {ref}, "id": {st.Pending.ID}}).Body.String()
	mustContain(t, again, "Esta mudança não espera mais uma decisão.")
}

func TestApprovingWhenTheNoteChangedShowsTheConflictWithALink(t *testing.T) {
	p := &editLLM{chatLLM: &chatLLM{answer: "ok"}}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)
	askChange(t, srv, ws, ref, "")
	st, _ := ws.ChatNoteEdit(t.Context(), ref)

	f := noteText(t, ws)
	mine := strings.Replace(f.Text, "propriedade 1", "propriedade que eu mudei", 1)
	if _, err := ws.SaveNoteFile(t.Context(), "recursion.md", mine, f.Version); err != nil {
		t.Fatal(err)
	}
	body := post(t, srv, "/chat/edit/approve", url.Values{"ref": {ref}, "id": {st.Pending.ID}}).Body.String()
	mustContain(t, body, "virou um conflito e nada foi escrito", `href="/edits/conflicts?id=`+st.Pending.ID+`"`, "Ver em Conflitos")
	mustNotContain(t, body, "data-chat-edit", "Mudança aplicada")
	if noteText(t, ws).Text != mine {
		t.Error("a conflicting edit must not touch the file")
	}
}

func TestRejectingWithAReasonAsksForAnotherAndItReplacesTheBox(t *testing.T) {
	p := &editLLM{chatLLM: &chatLLM{answer: "ok"}}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)
	askChange(t, srv, ws, ref, "")
	st, _ := ws.ChatNoteEdit(t.Context(), ref)

	// "Recusar e pedir outra" needs a reason.
	body := post(t, srv, "/chat/edit/reject", url.Values{"ref": {ref}, "id": {st.Pending.ID}, "reason": {"  "}, "mode": {"ask"}}).Body.String()
	mustContain(t, body, "Escreva o motivo para pedir outra mudança", "Atualiza a propriedade.")

	body = post(t, srv, "/chat/edit/reject", url.Values{"ref": {ref}, "id": {st.Pending.ID}, "reason": {"cite a fonte"}, "mode": {"ask"}}).Body.String()
	mustContain(t, body, "Mudança recusada; a IA está propondo outra.")
	waitEditIdle(t, ws, ref)
	body = chatBody(t, srv, ref)
	mustContain(t, body, "Segunda proposta.", "outra propriedade, com fonte.", "Aprovar")
	mustNotContain(t, body, "Atualiza a propriedade.")
	rows, _ := ws.PendingEdits(t.Context())
	if len(rows) != 1 || rows[0].Reason != "Segunda proposta." {
		t.Errorf("pending = %+v", rows)
	}
}

func TestRejectingWithoutAskingDropsTheChange(t *testing.T) {
	p := &editLLM{chatLLM: &chatLLM{answer: "ok"}}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)
	askChange(t, srv, ws, ref, "")
	st, _ := ws.ChatNoteEdit(t.Context(), ref)

	body := post(t, srv, "/chat/edit/reject", url.Values{"ref": {ref}, "id": {st.Pending.ID}, "reason": {"não quero"}, "mode": {"drop"}}).Body.String()
	mustContain(t, body, "Mudança recusada.", "Pedir mudança na nota")
	mustNotContain(t, body, "data-chat-edit", "Aprovar")
	if p.callCount() != 1 {
		t.Errorf("the model was asked again: %d", p.callCount())
	}
	if rows, _ := ws.PendingEdits(t.Context()); len(rows) != 0 {
		t.Errorf("pending = %+v", rows)
	}
	// Rejecting it again says it is gone.
	mustContain(t, post(t, srv, "/chat/edit/reject", url.Values{"ref": {ref}, "id": {st.Pending.ID}, "mode": {"drop"}}).Body.String(), "Esta mudança não espera mais uma decisão.")
}

func TestAFailedProposalShowsTheErrorWithRetry(t *testing.T) {
	p := &editLLM{chatLLM: &chatLLM{answer: "ok"}, fail: &llm.Error{Kind: llm.KindQuota, Message: "devagar"}}
	srv, ws := reviewServerWith(t, 1, p)
	_, ref := chatScreen(t, srv, ws)
	body := askChange(t, srv, ws, ref, "mude")
	mustContain(t, body, `role="alert"`, "A IA não propôs a mudança:", `hx-post="/chat/edit/retry"`, "Tentar de novo", "Pedir mudança na nota")
	mustNotContain(t, body, "data-chat-edit")

	post(t, srv, "/chat/edit/retry", url.Values{"ref": {ref}})
	waitEditIdle(t, ws, ref)
	body = chatBody(t, srv, ref)
	mustContain(t, body, "Mudança proposta na nota", "Seu pedido: mude")
	mustNotContain(t, body, "A IA não propôs a mudança", `hx-post="/chat/edit/retry"`)

	// A model that finds nothing to change says so, in plain words.
	p2 := &editLLM{chatLLM: &chatLLM{answer: "ok"}, fail: noteedit.ErrNoChatEdit}
	srv2, ws2 := reviewServerWith(t, 1, p2)
	_, ref2 := chatScreen(t, srv2, ws2)
	mustContain(t, askChange(t, srv2, ws2, ref2, ""), "A IA não viu o que mudar na nota a partir da conversa.")
}

func TestChatEditCatalogHasBothLanguages(t *testing.T) {
	for _, lang := range i18n.Languages() {
		for _, key := range []string{
			"usage.purpose." + llm.PurposeChatNoteEdit, "edits.kind_chat", "chat.edit_ask", "chat.edit_instruction", "chat.edit_instruction_ph", "chat.edit_ask_submit",
			"chat.edit_title", "chat.edit_your_request", "chat.edit_thinking", "chat.edit_error", "chat.edit_nothing", "chat.edit_too_long", "chat.edit_retry",
			"chat.edit_approve", "chat.edit_stays", "chat.edit_reject_hint", "chat.edit_pending", "chat.edit_applied", "chat.edit_conflict",
			"chat.edit_conflict_link", "chat.edit_gone", "chat.edit_rejected", "chat.edit_rejected_ask", "chat.edit_no_note", "chat.edit_write_error",
		} {
			if !i18n.Exists(lang, key) {
				t.Errorf("%s: missing %q", lang, key)
			}
		}
	}
	if i18n.T(i18n.PTBR, "chat.edit_ask") == i18n.T(i18n.EN, "chat.edit_ask") {
		t.Error("the two languages are the same")
	}
}
