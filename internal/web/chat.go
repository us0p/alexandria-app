package web

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// The conversation with the model is one component, "chat", used wherever a
// thread can be read and continued: the "Conversa" tab of the side panel on a
// Correction and the Doubts list. It is addressed by a Ref (chat.AnswerRef or
// chat.DoubtRef), which the workspace turns into the thread and the context:
//
//	GET  /chat?ref=      the component (also what it polls while the model works)
//	POST /chat/send      ref, text: records the message, starts the answer
//	POST /chat/retry     ref: asks again after a failure
//	POST /chat/doubt     ref: saves the conversation as a Doubt
//
// Every handler answers with the component's HTML, which replaces itself
// (hx-target="closest [data-chat]", outerHTML).
//
// Hook for what the conversation can do besides talking (T15, "Pedir mudança
// na nota"): add a chatAction in chatActions (a button that posts the Ref to
// its own handler) and set chatView.Inline to the HTML the handler wants
// shown under the thread, such as a proposed Note Edit with Approve and
// Reject. The handler reads what the model was told with
// ChatWorkspace.ChatSubject(ref): the thread, the Context and the NotePath.

// ChatWorkspace is the conversations of an open Library.
// *workspace.Workspace satisfies it.
type ChatWorkspace interface {
	ChatSubject(ctx context.Context, ref string) (workspace.ChatSubject, error)
	ChatThread(ctx context.Context, thread string) ([]chat.Message, error)
	ChatMessageCount(ctx context.Context, ref string) (int, error)
	ChatRun(thread string) workspace.ChatRun
	ChatAI(ctx context.Context) workspace.DoubtAI
	SendChat(ctx context.Context, ref, text string) error
	RetryChat(ctx context.Context, ref string) error
	SaveChatAsDoubt(ctx context.Context, ref string) (id string, existing bool, err error)
}

func (s *Server) registerChat() {
	s.mux.HandleFunc("GET /chat", s.handleChat)
	s.mux.HandleFunc("POST /chat/send", s.handleChatSend)
	s.mux.HandleFunc("POST /chat/retry", s.handleChatRetry)
	s.mux.HandleFunc("POST /chat/doubt", s.handleChatDoubt)
}

func (s *Server) chatWorkspace() ChatWorkspace {
	cw, _ := s.currentWorkspace().(ChatWorkspace)
	return cw
}

// chatView is the data of the "chat" template.
type chatView struct {
	Ref string
	// DomID is the id of the component's element.
	DomID    string
	Messages []chatMessage
	// Running is true while the model answers: the component polls.
	Running bool
	// Failed is why the last message got no answer, "" when it did (or is
	// being answered). It offers "Tentar de novo".
	Failed string
	Notice *notice
	// Draft is what the user typed, kept when the message was not sent.
	Draft string
	// CanSend is true when a model is set up.
	CanSend bool
	// NoSearch says the model cannot search the web: the component warns of
	// it before the first message.
	NoSearch bool
	// CanSaveDoubt offers "Salvar conversa como dúvida"; DoubtSaved says one
	// exists for this thread and DoubtHref is where to see it.
	CanSaveDoubt bool
	DoubtSaved   bool
	DoubtHref    string
	// Polling is true while the model works on anything of the component, an
	// answer or a change to the Note: it polls itself until it is done.
	Polling bool
	// Actions are the extra buttons of the action row (see the hook above).
	Actions []chatAction
	// Inline is HTML shown under the thread (see the hook above).
	Inline template.HTML
}

// chatMessage is one message of the thread.
type chatMessage struct {
	User    bool
	Text    string
	Time    string
	Sources []chat.Source
	// NoSearch is true on an answer written without web search.
	NoSearch bool
}

// chatAction is a button of the action row. It posts the Ref to Post and the
// component is replaced by what Post returns.
type chatAction struct {
	Label string
	Post  string
	// Field, when set, makes the button open a small form with an optional
	// text field of that name (FieldLabel, Placeholder) and Submit as the
	// button that posts.
	Field, FieldLabel, Placeholder, Submit string
}

// chatDomID is the id of the component of a Ref: it is unique on a page that
// lists several (the Doubts).
func chatDomID(ref string) string {
	var sb strings.Builder
	sb.WriteString("chat-")
	for _, r := range ref {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			sb.WriteRune(r)
		default:
			sb.WriteByte('-')
		}
	}
	return sb.String()
}

// PollHref is where the component reads itself from while the model works.
func (v chatView) PollHref() string { return "/chat?" + url.Values{"ref": {v.Ref}}.Encode() }

// chatClock formats the time of a message in the local zone.
func chatClock(ns int64) string { return time.Unix(0, ns).Local().Format("15:04") }

// chatViewFor builds the component of a Ref: the thread, the state of the
// model's answer and what the user can do. A Ref that resolves to nothing
// returns an error the caller shows.
func (s *Server) chatViewFor(ctx context.Context, cw ChatWorkspace, ref string) (chatView, error) {
	v := chatView{Ref: ref, DomID: chatDomID(ref)}
	sub, err := cw.ChatSubject(ctx, ref)
	if err != nil {
		return v, err
	}
	msgs, err := cw.ChatThread(ctx, sub.Thread)
	if err != nil {
		return v, err
	}
	ai := cw.ChatAI(ctx)
	v.CanSend, v.NoSearch = ai.Available, ai.Available && !ai.CanSearch
	for _, m := range msgs {
		v.Messages = append(v.Messages, chatMessage{
			User: m.Role == chat.User, Text: m.Text, Time: chatClock(m.AtNS), Sources: m.Sources,
			NoSearch: m.Role == chat.Assistant && !m.Searched,
		})
	}
	run := cw.ChatRun(sub.Thread)
	v.Running = run.Running
	v.Polling = run.Running
	if !run.Running && len(msgs) > 0 && msgs[len(msgs)-1].Role == chat.User {
		if run.Err != nil {
			s.log.Warn("chat answer", "ref", ref, "err", run.Err)
			v.Failed = s.t("chat.error", "detail", s.describeLLMError(run.Err))
		} else {
			v.Failed = s.t("chat.unanswered")
		}
	}
	if kind, _, _ := chat.ParseRef(ref); kind == "answer" && s.doubtWorkspace() != nil {
		v.CanSaveDoubt = len(msgs) > 0
	}
	if sub.DoubtID != "" {
		v.DoubtSaved, v.DoubtHref = true, "/doubts"
	}
	s.chatEditState(ctx, &v, sub)
	return v, nil
}

// chatNotice says why a conversation call failed.
func (s *Server) chatNotice(err error) *notice {
	switch {
	case errors.Is(err, workspace.ErrEmptyMessage):
		return s.fail("chat.empty_message")
	case errors.Is(err, workspace.ErrChatBusy):
		return s.fail("chat.busy")
	case errors.Is(err, workspace.ErrEmptyChat):
		return s.fail("chat.save_empty")
	case errors.Is(err, workspace.ErrUnknownBlock), errors.Is(err, workspace.ErrUnknownDoubt), errors.Is(err, workspace.ErrBadChatRef):
		return s.fail("chat.gone")
	case errors.Is(err, workspace.ErrCorrectionOff):
		return s.fail("chat.unavailable")
	case errors.Is(err, workspace.ErrChatNoNote):
		return s.fail("chat.edit_no_note")
	}
	s.log.Error("chat", "err", err)
	return s.fail("chat.write_error")
}

// renderChat answers with the component of ref, with a notice and the
// message the user typed (kept when it was not sent).
func (s *Server) renderChat(w http.ResponseWriter, r *http.Request, ref string, n *notice, draft string) {
	s.renderChatAfter(w, r, ref, n, draft, "")
}

// renderChatAfter renders the component followed by extra HTML, such as
// out-of-band swaps of other parts of the page.
func (s *Server) renderChatAfter(w http.ResponseWriter, r *http.Request, ref string, n *notice, draft string, extra template.HTML) {
	cw := s.chatWorkspace()
	if cw == nil {
		s.render(w, http.StatusOK, "chatGone", chatView{DomID: chatDomID(ref), Notice: s.info("chat.unavailable_screen")})
		return
	}
	v, err := s.chatViewFor(r.Context(), cw, ref)
	if err != nil {
		s.render(w, http.StatusOK, "chatGone", chatView{DomID: chatDomID(ref), Notice: s.chatNotice(err)})
		return
	}
	if n != nil {
		v.Notice = n
	}
	v.Draft = draft
	if extra == "" {
		s.render(w, http.StatusOK, "chat", v)
		return
	}
	s.render(w, http.StatusOK, "chatWith", struct {
		View  chatView
		Extra template.HTML
	}{v, extra})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	s.renderChat(w, r, r.URL.Query().Get("ref"), nil, "")
}

func (s *Server) handleChatSend(w http.ResponseWriter, r *http.Request) {
	ref, text := r.PostFormValue("ref"), r.PostFormValue("text")
	cw := s.chatWorkspace()
	if cw == nil {
		s.renderChat(w, r, ref, nil, text)
		return
	}
	if err := cw.SendChat(r.Context(), ref, text); err != nil {
		// Nothing was recorded: what was typed stays in the box.
		s.renderChat(w, r, ref, s.chatNotice(err), text)
		return
	}
	s.renderChat(w, r, ref, nil, "")
}

func (s *Server) handleChatRetry(w http.ResponseWriter, r *http.Request) {
	ref := r.PostFormValue("ref")
	var n *notice
	if cw := s.chatWorkspace(); cw != nil {
		if err := cw.RetryChat(r.Context(), ref); err != nil && !errors.Is(err, workspace.ErrChatBusy) {
			n = s.chatNotice(err)
		}
	}
	s.renderChat(w, r, ref, n, "")
}

func (s *Server) handleChatDoubt(w http.ResponseWriter, r *http.Request) {
	ref := r.PostFormValue("ref")
	cw := s.chatWorkspace()
	if cw == nil {
		s.renderChat(w, r, ref, nil, "")
		return
	}
	_, existing, err := cw.SaveChatAsDoubt(r.Context(), ref)
	switch {
	case err != nil && errors.Is(err, workspace.ErrEmptyChat):
		s.renderChat(w, r, ref, s.fail("chat.save_empty"), "")
	case err != nil && (errors.Is(err, workspace.ErrUnknownBlock) || errors.Is(err, workspace.ErrBadChatRef)):
		s.renderChat(w, r, ref, s.chatNotice(err), "")
	case err != nil:
		s.log.Error("save conversation as doubt", "ref", ref, "err", err)
		s.renderChat(w, r, ref, s.fail("chat.save_error"), "")
	case existing:
		s.renderChat(w, r, ref, s.info("chat.doubt_exists"), "")
	default:
		s.renderChat(w, r, ref, s.info("chat.doubt_saved"), "")
	}
}

// chatTab is the "Conversa" tab of the side panel for a Ref.
func (s *Server) chatTab(ctx context.Context, ref string) (panelTab, bool) {
	cw := s.chatWorkspace()
	if cw == nil {
		return panelTab{}, false
	}
	v, err := s.chatViewFor(ctx, cw, ref)
	if err != nil {
		s.log.Warn("open conversation", "ref", ref, "err", err)
		return panelTab{}, false
	}
	return panelTab{Key: "chat", Label: s.t("panel.tab_chat"), Body: s.paneHTML("chat", v)}, true
}

// chatPanelHref opens the side panel of a Correction on the conversation; the
// Note's editor comes along when the Question has a Note (path).
func chatPanelHref(ref, path string, openChat bool) string {
	q := url.Values{"chat": {ref}}
	if path != "" {
		q.Set("path", path)
	}
	if openChat {
		q.Set("tab", "chat")
	}
	return "/review/panel?" + q.Encode()
}
