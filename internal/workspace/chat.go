package workspace

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

// Errors of the conversations.
var (
	// ErrBadChatRef is returned for a Ref that names nothing the
	// conversation can be about.
	ErrBadChatRef = errors.New("workspace: not a conversation")
	// ErrEmptyMessage is returned for a message with no text.
	ErrEmptyMessage = errors.New("workspace: the message has no text")
	// ErrEmptyChat is returned when there is no conversation to keep.
	ErrEmptyChat = errors.New("workspace: the conversation has no messages")
	// ErrChatBusy is returned when the model is already answering the thread.
	ErrChatBusy = errors.New("workspace: the model is already answering")
)

// ChatSubject is what a conversation is about: the thread that keeps it and
// the context the model is given. Resolve one with ChatSubject.
//
// It is also the hook for what the conversation can do beyond talking: a
// proposal of a change to the Note (T15) reads the context and the thread
// from here, and acts on NotePath.
type ChatSubject struct {
	// Ref is what the subject was resolved from.
	Ref string
	// Thread keeps the messages.
	Thread string
	// Context is what the model knows about the Question or the Doubt.
	Context chat.Context
	// NotePath is the Note the conversation is about, "" when none (or when
	// it is gone from the Library).
	NotePath string
	// QuestionID is the Question of the conversation, "" for a Doubt that
	// has none.
	QuestionID string
	// DoubtID is the Doubt the conversation was opened from, or the one
	// saved from its thread, "" when none.
	DoubtID string
}

// ChatSubject resolves a Ref ("answer:<id>" or "doubt:<id>") to the thread
// and the context of its conversation. A Question's thread is the same
// whenever the Question comes up again; a Doubt saved from a conversation
// goes on with that thread.
func (w *Workspace) ChatSubject(ctx context.Context, ref string) (ChatSubject, error) {
	kind, id, ok := chat.ParseRef(ref)
	if !ok {
		return ChatSubject{}, fmt.Errorf("%q: %w", ref, ErrBadChatRef)
	}
	if kind == "doubt" {
		return w.doubtChatSubject(ctx, ref, id)
	}
	c, err := w.Correction(ctx, id)
	if err != nil {
		return ChatSubject{}, err
	}
	s := ChatSubject{Ref: ref, Thread: chat.ThreadOfQuestion(c.Answer.QuestionID), QuestionID: c.Answer.QuestionID}
	cx := chat.Context{
		Question: c.Question.Prompt, Expected: c.Question.Answer, Answer: c.Answer.Answer, Correction: c.Answer.Explanation,
		Claim: c.Claim.Text, Passage: c.Claim.Quote,
	}
	s.NotePath = c.Claim.NotePath
	if c.Link != nil {
		// A Question about a Link has no single passage: it is about the
		// relation, the lines around the Link and both Notes' Claims.
		cx.Claim = c.Link.Subject().Statement()
		if cx.Passage, err = w.linkCorrectionSource(ctx, *c.Link); err != nil {
			return ChatSubject{}, err
		}
		s.NotePath = ""
	}
	if s.NotePath != "" {
		if _, err := w.noteTopics(s.NotePath); err != nil {
			s.NotePath = "" // the Note is gone from the Library
		}
	}
	if s.NotePath != "" {
		cx.NoteTitle = w.noteTitle(s.NotePath)
		if cx.Passage == "" {
			cx.Passage = w.noteBody(s.NotePath)
		}
	}
	s.Context = cx
	if d, ok, err := projection.DoubtByThread(ctx, w.cache.DB(), s.Thread); err == nil && ok {
		s.DoubtID = d.ID
	}
	return s, nil
}

func (w *Workspace) doubtChatSubject(ctx context.Context, ref, id string) (ChatSubject, error) {
	d, err := w.Doubt(ctx, id)
	if err != nil {
		return ChatSubject{}, err
	}
	s := ChatSubject{Ref: ref, Thread: d.Thread, QuestionID: d.QuestionID, DoubtID: d.ID}
	if s.Thread == "" {
		s.Thread = chat.ThreadOfDoubt(d.ID)
	}
	cx := chat.Context{
		DoubtText: d.Text, Question: d.Snapshot.Prompt, Answer: d.Snapshot.Answer, Correction: d.Snapshot.Correction,
	}
	if d.NotePath != "" {
		if _, err := w.noteTopics(d.NotePath); err == nil {
			s.NotePath = d.NotePath
			cx.NoteTitle, cx.Passage = w.noteTitle(d.NotePath), w.noteBody(d.NotePath)
		}
	}
	s.Context = cx
	return s, nil
}

// noteTitle is the title of a Note, its path when it cannot be read.
func (w *Workspace) noteTitle(path string) string {
	src, err := w.readNote(path)
	if err != nil {
		return path
	}
	return library.ParseNote(path, src, library.FileMeta{}).DisplayTitle()
}

// noteBody is the start of a Note's body, for a conversation with no
// passage of its own.
func (w *Workspace) noteBody(path string) string {
	src, err := w.readNote(path)
	if err != nil {
		return ""
	}
	return chat.Cap(library.ParseNote(path, src, library.FileMeta{}).Body, chat.MaxPassage)
}

// ChatThread returns the messages of a thread, oldest first.
func (w *Workspace) ChatThread(ctx context.Context, thread string) ([]chat.Message, error) {
	return projection.ChatMessages(ctx, w.cache.DB(), thread)
}

// ChatMessageCount returns how many messages the conversation of a Ref has.
func (w *Workspace) ChatMessageCount(ctx context.Context, ref string) (int, error) {
	s, err := w.ChatSubject(ctx, ref)
	if err != nil {
		return 0, err
	}
	return projection.ChatCount(ctx, w.cache.DB(), s.Thread)
}

// ChatRun is where the model's answer to a thread is.
type ChatRun struct {
	// Running is true while the model works on it.
	Running bool
	// Err is why the last try failed, kept until the next try starts.
	Err error
}

// chatRuns tracks the answers being written in the background.
type chatRuns struct {
	mu      sync.Mutex
	running map[string]bool
	failed  map[string]error
	// edits and editFailed track the proposals of a change to a Note from
	// a conversation (chatedit.go), by Note path.
	edits      map[string]bool
	editFailed map[string]chatEditFailure
	wg         sync.WaitGroup
	cancel     context.CancelFunc
	ctx        context.Context
	closed     bool
}

func (c *chatRuns) context() (context.Context, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, false
	}
	if c.ctx == nil {
		c.ctx, c.cancel = context.WithCancel(context.Background())
	}
	return c.ctx, true
}

func (c *chatRuns) stop() {
	c.mu.Lock()
	c.closed = true
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.wg.Wait()
}

// ChatRun returns where the answer to a thread is. The failure of the last
// try stays until the user sends or retries.
func (w *Workspace) ChatRun(thread string) ChatRun {
	c := &w.chats
	c.mu.Lock()
	defer c.mu.Unlock()
	return ChatRun{Running: c.running[thread], Err: c.failed[thread]}
}

// ChatAI says what talking to the model will do: whether a model is set up
// and whether it can search the web (ADR 0011), without calling the network.
func (w *Workspace) ChatAI(ctx context.Context) DoubtAI { return w.DoubtAI(ctx) }

// SendChat writes the user's message into the thread of ref and asks the
// model to answer it, in the background: it returns once the message is
// recorded and the call is under way. The answer is recorded in the thread
// when it arrives (read ChatRun to know when); if the model fails, the
// message stays in the thread and RetryChat asks again.
//
// The model gets the Question, the expected answer, the user's answer, the
// Correction, the Claim and the Note's passage (see ChatSubject), answers in
// the App Language, and searches the web when the provider can.
func (w *Workspace) SendChat(ctx context.Context, ref, text string) error {
	text = chat.Clean(text)
	if text == "" {
		return ErrEmptyMessage
	}
	s, err := w.ChatSubject(ctx, ref)
	if err != nil {
		return err
	}
	if w.edits.NewProvider == nil {
		return ErrCorrectionOff
	}
	return w.startChat(ctx, s, text)
}

// RetryChat asks the model again to answer the last message of the thread,
// after a failure. It does nothing when the thread already ends with an
// answer.
func (w *Workspace) RetryChat(ctx context.Context, ref string) error {
	s, err := w.ChatSubject(ctx, ref)
	if err != nil {
		return err
	}
	if w.edits.NewProvider == nil {
		return ErrCorrectionOff
	}
	msgs, err := projection.ChatMessages(ctx, w.cache.DB(), s.Thread)
	if err != nil {
		return err
	}
	if len(msgs) == 0 || msgs[len(msgs)-1].Role != chat.User {
		return nil
	}
	return w.startChat(ctx, s, "")
}

// startChat reserves the thread, records the user's message when text is not
// empty, and answers it in the background.
func (w *Workspace) startChat(ctx context.Context, s ChatSubject, text string) error {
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
	if c.running[s.Thread] {
		c.mu.Unlock()
		return ErrChatBusy
	}
	if c.running == nil {
		c.running, c.failed = map[string]bool{}, map[string]error{}
	}
	c.running[s.Thread] = true
	delete(c.failed, s.Thread)
	c.wg.Add(1)
	c.mu.Unlock()

	release := func(err error) {
		c.mu.Lock()
		delete(c.running, s.Thread)
		if err != nil {
			c.failed[s.Thread] = err
		}
		c.mu.Unlock()
	}
	if text != "" {
		if _, err := record(ctx, w, chat.AppendedKind, chat.Appended{Thread: s.Thread, Role: chat.User, Text: text}); err != nil {
			release(nil)
			c.wg.Done()
			return err
		}
	}
	lang := w.appLang(ctx)
	go func() {
		defer c.wg.Done()
		release(w.replyChat(bg, s, chat.Replier{LLM: w.recordingLLM(p), Language: lang}))
	}()
	return nil
}

// replyChat asks the model to answer the thread and records its answer.
func (w *Workspace) replyChat(ctx context.Context, s ChatSubject, r chat.Replier) error {
	msgs, err := projection.ChatMessages(ctx, w.cache.DB(), s.Thread)
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		return ErrEmptyChat
	}
	reply, err := r.Reply(ctx, s.Context, msgs)
	if err != nil {
		return err
	}
	_, err = record(ctx, w, chat.AppendedKind, chat.Appended{
		Thread: s.Thread, Role: chat.Assistant, Text: reply.Text, Searched: reply.Searched, Sources: reply.Sources, Model: reply.Model,
	})
	return err
}

// SaveChatAsDoubt writes the conversation of a Correction down as a Doubt,
// linked to the Question and the Note, and returns its id. The Doubt keeps a
// reference to the conversation's thread rather than a copy of it: the thread
// is shown on the Doubt and goes on from there, and it stays one thread.
// Saving a thread that already has a Doubt returns that Doubt.
func (w *Workspace) SaveChatAsDoubt(ctx context.Context, ref string) (id string, existing bool, err error) {
	kind, answerID, ok := chat.ParseRef(ref)
	if !ok || kind != "answer" {
		return "", false, fmt.Errorf("%q: %w", ref, ErrBadChatRef)
	}
	s, err := w.ChatSubject(ctx, ref)
	if err != nil {
		return "", false, err
	}
	if s.DoubtID != "" {
		return s.DoubtID, true, nil
	}
	msgs, err := projection.ChatMessages(ctx, w.cache.DB(), s.Thread)
	if err != nil {
		return "", false, err
	}
	first := ""
	for _, m := range msgs {
		if m.Role == chat.User {
			first = m.Text
			break
		}
	}
	if first == "" {
		return "", false, ErrEmptyChat
	}
	draft, err := w.DoubtDraftFromAnswer(ctx, answerID)
	if err != nil {
		return "", false, err
	}
	draft.Text, draft.Thread = first, s.Thread
	id, err = w.CreateDoubt(ctx, draft)
	return id, false, err
}
