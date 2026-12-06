package workspace

import (
	"context"
	"errors"
	"slices"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
)

// A conversation can propose a change to its Note ("Pedir mudança na nota",
// T15). The proposal is a Note Edit of kind noteedit.KindChat, recorded as
// pending like any other, so it waits in Change Review unless the user
// approves or rejects it in the conversation. A Note has at most one pending
// proposal from a conversation: asking again while one waits shows that one.
//
// The model works in the background, like the answers of the chat; the state
// is read with ChatNoteEdit.

// Errors of a change proposed from a conversation.
var (
	// ErrChatEditPending is returned when the Note already has a pending
	// proposal from a conversation; ChatNoteEdit returns it.
	ErrChatEditPending = errors.New("workspace: a change to the note is already proposed")
	// ErrChatNoNote is returned when the conversation has no Note to change.
	ErrChatNoNote = errors.New("workspace: the conversation has no note to change")
	// ErrChatEditBusy is returned when the model is already working on a
	// change to the Note.
	ErrChatEditBusy = errors.New("workspace: the model is already working on a change to the note")
)

// chatEditFailure is why the last try failed, and what to ask again with.
type chatEditFailure struct {
	err         error
	instruction string
	rejected    *noteedit.Rejection
}

// ChatEdit is the state of the change a conversation proposes to its Note.
type ChatEdit struct {
	// Running is true while the model works on it.
	Running bool
	// Err is why the last try failed, kept until the next try starts.
	Err error
	// Instruction is what the user asked for in the try that failed.
	Instruction string
	// Pending is the proposal waiting for a decision, nil when none.
	Pending *projection.EditRow
}

// ChatNoteEdit returns where the change to the Note of ref is: being
// proposed, failed, or waiting for a decision.
func (w *Workspace) ChatNoteEdit(ctx context.Context, ref string) (ChatEdit, error) {
	s, err := w.ChatSubject(ctx, ref)
	if err != nil {
		return ChatEdit{}, err
	}
	if s.NotePath == "" {
		return ChatEdit{}, nil
	}
	out := ChatEdit{}
	c := &w.chats
	c.mu.Lock()
	out.Running = c.edits[s.NotePath]
	if f, ok := c.editFailed[s.NotePath]; ok {
		out.Err, out.Instruction = f.err, f.instruction
	}
	c.mu.Unlock()
	row, ok, err := w.pendingChatEdit(ctx, s.NotePath)
	if err != nil {
		return ChatEdit{}, err
	}
	if ok {
		out.Pending = &row
	}
	return out, nil
}

// pendingChatEdit returns the pending proposal from a conversation for a Note.
func (w *Workspace) pendingChatEdit(ctx context.Context, path string) (projection.EditRow, bool, error) {
	rows, err := projection.NoteEditsIn(ctx, w.cache.DB(), projection.EditPending)
	if err != nil {
		return projection.EditRow{}, false, err
	}
	for _, r := range slices.Backward(rows) {
		if r.Kind == noteedit.KindChat && r.Path == path {
			return r, true, nil
		}
	}
	return projection.EditRow{}, false, nil
}

// AskNoteChange asks the model, in the background, to propose a change to the
// Note of the conversation of ref, from the thread, the context (and so the
// Question's Claim and passage) and the web sources the answers cited.
// instruction is what the user wants, optional. It returns ErrChatEditPending
// when the Note already has a proposal waiting.
func (w *Workspace) AskNoteChange(ctx context.Context, ref, instruction string) error {
	s, err := w.ChatSubject(ctx, ref)
	if err != nil {
		return err
	}
	if s.NotePath == "" {
		return ErrChatNoNote
	}
	if _, ok, err := w.pendingChatEdit(ctx, s.NotePath); err != nil || ok {
		if err != nil {
			return err
		}
		return ErrChatEditPending
	}
	return w.startChatEdit(ctx, s, chat.Clean(instruction), nil)
}

// RetryNoteChange asks again after a failure, with the same instruction.
func (w *Workspace) RetryNoteChange(ctx context.Context, ref string) error {
	s, err := w.ChatSubject(ctx, ref)
	if err != nil {
		return err
	}
	if s.NotePath == "" {
		return ErrChatNoNote
	}
	c := &w.chats
	c.mu.Lock()
	f, ok := c.editFailed[s.NotePath]
	c.mu.Unlock()
	if !ok {
		return nil
	}
	if _, ok, err := w.pendingChatEdit(ctx, s.NotePath); err != nil || ok {
		if err != nil {
			return err
		}
		return ErrChatEditPending
	}
	return w.startChatEdit(ctx, s, f.instruction, f.rejected)
}

// ApproveChatEdit applies the proposal id of the conversation's Note, and only
// it, the way a Change Review does: when the file changed since it was
// proposed the edit becomes an Edit Conflict instead.
func (w *Workspace) ApproveChatEdit(ctx context.Context, ref, id string) (Approval, error) {
	if _, err := w.ownChatEdit(ctx, ref, id); err != nil {
		return Approval{}, err
	}
	return w.ApproveEdits(ctx, []string{id})
}

// RejectChatEdit rejects the proposal id of the conversation's Note. With a
// reason and askAgain the model is asked, in the background, for another
// proposal that takes the reason into account; without, the proposal is
// dropped and the model not called.
func (w *Workspace) RejectChatEdit(ctx context.Context, ref, id, reason string, askAgain bool) error {
	s, err := w.ownChatEdit(ctx, ref, id)
	if err != nil {
		return err
	}
	old, err := w.recordRejection(ctx, id, reason)
	if err != nil {
		return err
	}
	if !askAgain || chat.Clean(reason) == "" {
		return nil
	}
	rej := noteedit.RejectionOf(old.Edit, reason)
	return w.startChatEdit(ctx, s, old.Comment, &rej)
}

// ownChatEdit checks that id is the pending proposal of the Note of ref.
func (w *Workspace) ownChatEdit(ctx context.Context, ref, id string) (ChatSubject, error) {
	s, err := w.ChatSubject(ctx, ref)
	if err != nil {
		return s, err
	}
	row, ok, err := w.pendingChatEdit(ctx, s.NotePath)
	if err != nil {
		return s, err
	}
	if !ok || row.ID != id {
		return s, ErrUnknownEdit
	}
	return s, nil
}

// startChatEdit reserves the Note and proposes the change in the background.
func (w *Workspace) startChatEdit(ctx context.Context, s ChatSubject, instruction string, rej *noteedit.Rejection) error {
	if w.edits.NewProvider == nil {
		return ErrCorrectionOff
	}
	p, err := w.edits.NewProvider(ctx)
	if err != nil {
		return err
	}
	c := &w.chats
	bg, ok := c.context()
	if !ok {
		return context.Canceled
	}
	c.mu.Lock()
	if c.edits[s.NotePath] {
		c.mu.Unlock()
		return ErrChatEditBusy
	}
	if c.edits == nil {
		c.edits, c.editFailed = map[string]bool{}, map[string]chatEditFailure{}
	}
	c.edits[s.NotePath] = true
	delete(c.editFailed, s.NotePath)
	c.wg.Add(1)
	c.mu.Unlock()

	lang := w.appLang(ctx)
	rec := w.recordingLLM(p)
	go func() {
		defer c.wg.Done()
		_, err := w.proposeChatEdit(bg, s, noteedit.ChatEditor{LLM: rec, Language: lang}, instruction, rej)
		c.mu.Lock()
		delete(c.edits, s.NotePath)
		if err != nil {
			c.editFailed[s.NotePath] = chatEditFailure{err: err, instruction: instruction, rejected: rej}
		}
		c.mu.Unlock()
	}()
	return nil
}

// proposeChatEdit asks the model for the change and records it as pending. It
// returns the edit, which is the zero Edit when another proposal got there
// first.
func (w *Workspace) proposeChatEdit(ctx context.Context, s ChatSubject, ed noteedit.ChatEditor, instruction string, rej *noteedit.Rejection) (noteedit.Edit, error) {
	src, err := w.readNote(s.NotePath)
	if err != nil {
		return noteedit.Edit{}, err
	}
	msgs, err := w.ChatThread(ctx, s.Thread)
	if err != nil {
		return noteedit.Edit{}, err
	}
	e, _, err := ed.Propose(ctx, noteedit.ChatEditRequest{
		Path: s.NotePath, Src: src, Context: s.Context.Render(), Conversation: chat.HistoryWithSources(msgs),
		Instruction: instruction, Chat: s.Ref, Rejected: rej, At: w.now().Now(),
	})
	if err != nil {
		return noteedit.Edit{}, err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	if _, ok, err := w.pendingChatEdit(ctx, s.NotePath); err != nil || ok {
		// Another proposal got there first: it stays, this one is dropped.
		return noteedit.Edit{}, err
	}
	return e, w.propose(ctx, []noteedit.Edit{e}, nil)
}

// regenerateChatEdit asks, from the Change Review, for another change after
// the user rejected one proposed from a conversation: the model reads the
// conversation again, the rejected diff and the reason, and the new proposal
// takes the old one's place.
func (w *Workspace) regenerateChatEdit(ctx context.Context, old projection.EditRow, rej *noteedit.Rejection) (noteedit.Edit, error) {
	if w.edits.NewProvider == nil {
		return noteedit.Edit{}, ErrCorrectionOff
	}
	s, err := w.ChatSubject(ctx, old.Chat)
	if err != nil {
		return noteedit.Edit{}, err
	}
	if s.NotePath != old.Path {
		return noteedit.Edit{}, ErrChatNoNote
	}
	p, err := w.edits.NewProvider(ctx)
	if err != nil {
		return noteedit.Edit{}, err
	}
	return w.proposeChatEdit(ctx, s, noteedit.ChatEditor{LLM: w.recordingLLM(p), Language: w.appLang(ctx)}, old.Comment, rej)
}
