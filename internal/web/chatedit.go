package web

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"strings"

	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// "Pedir mudança na nota": the conversation proposes a change to its Note
// (T15). The proposal is a normal Note Edit, pending in the Change Review; the
// conversation shows it under the thread as a diff to approve or reject, and
// the component re-renders itself like every other chat call:
//
//	POST /chat/edit           ref, instruction: asks the model (in the background)
//	POST /chat/edit/retry     ref: asks again after a failure
//	POST /chat/edit/approve   ref, id: applies just this edit
//	POST /chat/edit/reject    ref, id, reason, mode ("ask" or "drop")

// ChatEditWorkspace is the part of a Workspace that proposes Note changes from
// a conversation. *workspace.Workspace satisfies it; without it the action is
// not offered.
type ChatEditWorkspace interface {
	ChatNoteEdit(ctx context.Context, ref string) (workspace.ChatEdit, error)
	AskNoteChange(ctx context.Context, ref, instruction string) error
	RetryNoteChange(ctx context.Context, ref string) error
	ApproveChatEdit(ctx context.Context, ref, id string) (workspace.Approval, error)
	RejectChatEdit(ctx context.Context, ref, id, reason string, askAgain bool) error
}

func (s *Server) registerChatEdit() {
	s.mux.HandleFunc("POST /chat/edit", s.handleChatEdit)
	s.mux.HandleFunc("POST /chat/edit/retry", s.handleChatEditRetry)
	s.mux.HandleFunc("POST /chat/edit/approve", s.handleChatEditApprove)
	s.mux.HandleFunc("POST /chat/edit/reject", s.handleChatEditReject)
}

func (s *Server) chatEditWorkspace() ChatEditWorkspace {
	ce, _ := s.currentWorkspace().(ChatEditWorkspace)
	return ce
}

// chatEditView is the "chatEdit" template: the change under the thread.
type chatEditView struct {
	Ref string
	// Running is true while the model prepares the change.
	Running bool
	// Failed is why the last try produced no change, "" when it did.
	Failed string
	// Pending is the proposal waiting for a decision.
	Pending *chatEditBox
}

// chatEditBox is a proposed change with its diff.
type chatEditBox struct {
	ID          string
	Reason      string
	Instruction string
	Removed     int
	Added       int
	Rows        []noteedit.Row
}

// chatEditState fills the parts of the component about the change to the
// Note: the button of the action row and the box under the thread.
func (s *Server) chatEditState(ctx context.Context, v *chatView, sub workspace.ChatSubject) {
	ce := s.chatEditWorkspace()
	if ce == nil || sub.NotePath == "" {
		return
	}
	st, err := ce.ChatNoteEdit(ctx, v.Ref)
	if err != nil {
		s.log.Warn("read the change proposed from a conversation", "ref", v.Ref, "err", err)
		return
	}
	ev := chatEditView{Ref: v.Ref, Running: st.Running}
	if st.Err != nil && !st.Running && st.Pending == nil {
		s.log.Warn("propose a note change", "ref", v.Ref, "err", st.Err)
		ev.Failed = s.chatEditFailure(st.Err)
	}
	if p := st.Pending; p != nil {
		removed, added := p.Patch.Stats()
		ev.Pending = &chatEditBox{
			ID: p.ID, Reason: p.Reason, Instruction: p.Comment, Removed: removed, Added: added, Rows: noteedit.SideBySide(p.Patch),
		}
	}
	if st.Running {
		v.Polling = true
	}
	if ev.Running || ev.Failed != "" || ev.Pending != nil {
		v.Inline = s.paneHTML("chatEdit", ev)
	}
	if v.CanSend && ev.Pending == nil && !ev.Running {
		v.Actions = append(v.Actions, chatAction{
			Label: s.t("chat.edit_ask"), Post: "/chat/edit", Field: "instruction",
			FieldLabel: s.t("chat.edit_instruction"), Placeholder: s.t("chat.edit_instruction_ph"), Submit: s.t("chat.edit_ask_submit"),
		})
	}
}

// chatEditFailure says why no change was proposed.
func (s *Server) chatEditFailure(err error) string {
	switch {
	case errors.Is(err, noteedit.ErrNoChatEdit):
		return s.t("chat.edit_nothing")
	case errors.Is(err, noteedit.ErrNoteTooLong):
		return s.t("chat.edit_too_long")
	}
	return s.t("chat.edit_error", "detail", s.describeLLMError(err))
}

// chatEditNotice says why a call about the change failed.
func (s *Server) chatEditNotice(err error) *notice {
	switch {
	case errors.Is(err, workspace.ErrChatEditPending):
		return s.info("chat.edit_pending")
	case errors.Is(err, workspace.ErrChatEditBusy):
		return s.info("chat.busy")
	case errors.Is(err, workspace.ErrUnknownEdit), errors.Is(err, workspace.ErrNotRejectable):
		return s.info("chat.edit_gone")
	case errors.Is(err, workspace.ErrChatNoNote), errors.Is(err, workspace.ErrUnknownBlock), errors.Is(err, workspace.ErrUnknownDoubt), errors.Is(err, workspace.ErrBadChatRef), errors.Is(err, workspace.ErrCorrectionOff):
		return s.chatNotice(err)
	}
	s.log.Error("change to the note from a conversation", "err", err)
	return s.fail("chat.edit_write_error")
}

func (s *Server) handleChatEdit(w http.ResponseWriter, r *http.Request) {
	ref := r.PostFormValue("ref")
	var n *notice
	if ce := s.chatEditWorkspace(); ce != nil {
		if err := ce.AskNoteChange(r.Context(), ref, r.PostFormValue("instruction")); err != nil {
			n = s.chatEditNotice(err)
		}
	}
	s.renderChat(w, r, ref, n, "")
}

func (s *Server) handleChatEditRetry(w http.ResponseWriter, r *http.Request) {
	ref := r.PostFormValue("ref")
	var n *notice
	if ce := s.chatEditWorkspace(); ce != nil {
		if err := ce.RetryNoteChange(r.Context(), ref); err != nil && !errors.Is(err, workspace.ErrChatEditBusy) {
			n = s.chatEditNotice(err)
		}
	}
	s.renderChat(w, r, ref, n, "")
}

// handleChatEditApprove applies this one edit the way the Change Review does:
// an Edit Conflict is not an error, it says so and links to the conflict.
func (s *Server) handleChatEditApprove(w http.ResponseWriter, r *http.Request) {
	ref, id := r.PostFormValue("ref"), r.PostFormValue("id")
	ce := s.chatEditWorkspace()
	if ce == nil {
		s.renderChat(w, r, ref, nil, "")
		return
	}
	a, err := ce.ApproveChatEdit(r.Context(), ref, id)
	s.refreshAfterEdits(r.Context(), a.Written)
	var n *notice
	var extra template.HTML
	switch {
	case err != nil:
		n = s.chatEditNotice(err)
	case a.Conflicts > 0:
		n = s.fail("chat.edit_conflict")
		n.Href, n.HrefText = conflictHref(id), s.t("chat.edit_conflict_link")
	case a.Applied > 0:
		n = s.info("chat.edit_applied")
		extra = s.refreshedNotePane(r, ref)
	case a.Missing > 0:
		n = s.fail("edits.missing_file", "count", a.Missing)
	}
	s.renderChatAfter(w, r, ref, n, "", extra)
}

// refreshedNotePane is the open "Nota" tab of the side panel reloaded from
// disk, as an out-of-band swap: after an approval it would otherwise keep
// showing (and saving over) the old text. "" when the conversation has no
// Note.
func (s *Server) refreshedNotePane(r *http.Request, ref string) template.HTML {
	cw := s.chatWorkspace()
	if cw == nil {
		return ""
	}
	sub, err := cw.ChatSubject(r.Context(), ref)
	if err != nil || sub.NotePath == "" {
		return ""
	}
	p := s.notePaneFor(r.Context(), sub.NotePath)
	p.OOB = true
	return s.paneHTML("notePane", p)
}

// handleChatEditReject rejects the edit. Mode "ask" needs a reason and asks
// the model for another change, which replaces the box when it arrives; mode
// "drop" only discards it.
func (s *Server) handleChatEditReject(w http.ResponseWriter, r *http.Request) {
	ref, id := r.PostFormValue("ref"), r.PostFormValue("id")
	reason := strings.TrimSpace(r.PostFormValue("reason"))
	ask := r.PostFormValue("mode") == "ask"
	ce := s.chatEditWorkspace()
	if ce == nil {
		s.renderChat(w, r, ref, nil, "")
		return
	}
	if ask && reason == "" {
		s.renderChat(w, r, ref, s.info("edits.reject_needs_reason"), "")
		return
	}
	var n *notice
	if err := ce.RejectChatEdit(r.Context(), ref, id, reason, ask); err != nil {
		n = s.chatEditNotice(err)
	} else if ask {
		n = s.info("chat.edit_rejected_ask")
	} else {
		n = s.info("chat.edit_rejected")
	}
	s.renderChat(w, r, ref, n, "")
}
