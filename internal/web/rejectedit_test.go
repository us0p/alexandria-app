package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func rejectURL(id, mode string) string {
	return "/edits/reject?" + url.Values{"id": {id}, "mode": {mode}}.Encode()
}

// rejectServer opens editLibrary with a fake model that writes Topics, and
// proposes an id for every Note without one and a Topics fix for loose.md.
func rejectServer(t *testing.T, fake *llmtest.Fake) (srv *Server, idEdit, topicsEdit string) {
	t.Helper()
	cfg := workspace.Config{NoteEdits: workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return fake, nil }}}
	srv = editServer(t, editLibrary(t), cfg)
	ed := srv.editor()
	if _, err := ed.ProposeMissingIDs(t.Context()); err != nil {
		t.Fatal(err)
	}
	topics, err := ed.SuggestWarningFix(t.Context(), "loose.md", library.WarnMissingTopics)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := ed.PendingEdits(t.Context())
	for _, r := range rows {
		if r.Path == "loose.md" && r.Kind == "add-id" {
			idEdit = r.ID
		}
	}
	if idEdit == "" {
		t.Fatalf("no id edit for loose.md in %+v", rows)
	}
	return srv, idEdit, topics.ID
}

func TestChangeReviewOffersRejectOnEveryEdit(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"topics":["golang"],"reason":"Fala de Go."}`}}}}
	srv, idEdit, topicsEdit := rejectServer(t, fake)
	body := do(t, srv, http.MethodGet, "/edits").Body.String()
	mustContain(t, body, "Recusar…", "Por que recusar? (opcional)", "Só descartar",
		`hx-post="/edits/reject?id=`+idEdit+`&amp;mode=drop"`,
		`hx-post="/edits/reject?id=`+topicsEdit+`&amp;mode=ask"`,
		`name="reason_`+topicsEdit+`"`,
		"Com motivo, a IA propõe uma nova mudança", "Esta mudança não é escrita pela IA")
	// Only the edits written by the model offer "Recusar e pedir outra".
	if n := strings.Count(body, "Recusar e pedir outra"); n != 1 {
		t.Errorf("ask-again buttons = %d, want 1 (the Topics edit)", n)
	}
	if strings.Contains(body, `id=`+idEdit+`&amp;mode=ask`) {
		t.Error("an id edit must not offer asking the model again")
	}
}

func TestRejectEditHandler(t *testing.T) {
	topicReply := llmtest.Reply{Resp: llm.Response{Text: `{"topics":["golang"],"reason":"Fala de Go."}`}}
	again := llmtest.Reply{Resp: llm.Response{Text: `{"topics":["algorithms"],"reason":"Trata de estruturas de dados."}`}}
	badgeRe := regexp.MustCompile(`title="Mudanças esperando revisão">(\d+)`)
	tests := []struct {
		name       string
		replies    []llmtest.Reply // after the first Topics proposal
		target     string          // "id" or "topics"
		mode       string
		reason     string
		wantNotice []string
		wantBody   []string
		notBody    []string
		wantBadge  string
		wantCalls  int
	}{
		{
			name: "ask with a reason: replaced", replies: []llmtest.Reply{again}, target: "topics", mode: "ask", reason: "Go não",
			wantNotice: []string{"A IA propôs outra no lugar dela"}, wantBody: []string{"Trata de estruturas de dados.", "tags: [algorithms]"},
			notBody: []string{"Fala de Go."}, wantBadge: "3", wantCalls: 2,
		},
		{
			name: "ask without a reason: nothing happens", target: "topics", mode: "ask", reason: "  ",
			wantNotice: []string{"Escreva o motivo para pedir outra mudança"}, wantBody: []string{"Fala de Go."}, wantBadge: "3", wantCalls: 1,
		},
		{
			name: "discard a model edit", target: "topics", mode: "drop", reason: "não quero",
			wantNotice: []string{"Mudança recusada e descartada."}, notBody: []string{"Fala de Go."}, wantBadge: "2", wantCalls: 1,
		},
		{
			name: "discard an id edit", target: "id", mode: "drop",
			wantNotice: []string{"Mudança recusada e descartada."}, wantBadge: "2", wantCalls: 1,
		},
		{
			name: "ask on an edit the model did not write: only dropped", target: "id", mode: "ask", reason: "outro id",
			wantNotice: []string{"Mudança recusada e descartada."}, wantBadge: "2", wantCalls: 1,
		},
		{
			name: "the model fails: rejection stays with a notice", replies: []llmtest.Reply{{Err: &llm.Error{Kind: llm.KindAuth, Message: "x"}}},
			target: "topics", mode: "ask", reason: "Go não",
			wantNotice: []string{"Mudança recusada, mas não foi possível pedir outra à IA"}, notBody: []string{"Fala de Go."}, wantBadge: "2", wantCalls: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &llmtest.Fake{Replies: []llmtest.Reply{topicReply}}
			srv, idEdit, topicsEdit := rejectServer(t, fake)
			fake.Replies = tt.replies
			id := idEdit
			if tt.target == "topics" {
				id = topicsEdit
			}
			body := post(t, srv, rejectURL(id, tt.mode), url.Values{"reason_" + id: {tt.reason}}).Body.String()
			mustContain(t, body, tt.wantNotice...)
			mustContain(t, body, tt.wantBody...)
			mustNotContain(t, body, tt.notBody...)
			if m := badgeRe.FindStringSubmatch(body); m == nil || m[1] != tt.wantBadge {
				t.Errorf("badge = %v, want %s", m, tt.wantBadge)
			}
			if n := len(fake.Calls()); n != tt.wantCalls {
				t.Errorf("model calls = %d, want %d", n, tt.wantCalls)
			}
		})
	}
}

func TestRejectEditHandlerRefusesWhatIsGone(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"topics":["golang"],"reason":"Fala de Go."}`}}}}
	srv, idEdit, _ := rejectServer(t, fake)
	// Approve loose.md's id edit: it is applied now.
	post(t, srv, "/edits/approve", url.Values{"file": {"loose.md"}, "edit": {idEdit}})
	body := post(t, srv, rejectURL(idEdit, "drop"), nil).Body.String()
	mustContain(t, body, "já não espera revisão")
	body = post(t, srv, rejectURL("nope", "ask"), url.Values{"reason_nope": {"x"}}).Body.String()
	mustContain(t, body, "já não espera revisão")
}

func TestRejectEditWithoutEditor(t *testing.T) {
	srv := newServerWith(t, Options{})
	if rec := post(t, srv, rejectURL("x", "drop"), nil); rec.Code != http.StatusOK && rec.Code != http.StatusNotFound {
		t.Errorf("status = %d", rec.Code)
	}
}
