package workspace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/projection"
)

// Errors of the Doubts.
var (
	// ErrUnknownDoubt is returned for a Doubt that does not exist (anymore).
	ErrUnknownDoubt = errors.New("workspace: no such doubt")
	// ErrEmptyDoubt is returned for a Doubt with no text.
	ErrEmptyDoubt = errors.New("workspace: the doubt has no text")
	// ErrAlreadyAnswering is returned when the model is already answering
	// the Doubt.
	ErrAlreadyAnswering = errors.New("workspace: the doubt is already being answered")
)

// maxDoubtExcerpt is how much of a linked Note the model is given, in
// characters.
const maxDoubtExcerpt = 8000

// DoubtDraft is a new Doubt.
type DoubtDraft struct {
	Text string
	// NotePath links the Doubt to a Note ("" for none). Its Topics are
	// inherited from the Note.
	NotePath string
	// QuestionID and Snapshot link it to a Question and keep what the
	// Question, the user's answer and the Correction said.
	QuestionID string
	Snapshot   *doubt.Snapshot
	// Thread links it to the conversation it was saved from (package chat).
	Thread string
}

// noteTopics returns the Topics of the Note at path, or ErrUnknownNote.
func (w *Workspace) noteTopics(path string) ([]string, error) {
	snap, _ := w.Applied()
	for _, n := range snap.Notes {
		if n.Path == path {
			return append([]string(nil), n.Topics...), nil
		}
	}
	return nil, fmt.Errorf("%s: %w", path, ErrUnknownNote)
}

// CreateDoubt writes a Doubt down and returns its id. The Doubt takes the
// Topics of the Note it links to. It is not part of the knowledge base: no
// Claim or Question comes from it.
func (w *Workspace) CreateDoubt(ctx context.Context, d DoubtDraft) (string, error) {
	text := doubt.Clean(d.Text)
	if text == "" {
		return "", ErrEmptyDoubt
	}
	c := doubt.Created{Text: text, QuestionID: d.QuestionID, Snapshot: d.Snapshot, Thread: d.Thread}
	if d.Snapshot != nil && d.Snapshot.Empty() {
		c.Snapshot = nil
	}
	if d.NotePath != "" {
		topics, err := w.noteTopics(d.NotePath)
		if err != nil {
			return "", err
		}
		c.NotePath, c.Topics = d.NotePath, topics
	}
	e, err := record(ctx, w, doubt.CreatedKind, c)
	return e.ID, err
}

// EditDoubt replaces the text and the Note link of a Doubt ("" unlinks).
func (w *Workspace) EditDoubt(ctx context.Context, id, text, notePath string) error {
	text = doubt.Clean(text)
	if text == "" {
		return ErrEmptyDoubt
	}
	if _, err := w.Doubt(ctx, id); err != nil {
		return err
	}
	ed := doubt.Edited{DoubtID: id, Text: text}
	if notePath != "" {
		topics, err := w.noteTopics(notePath)
		if err != nil {
			return err
		}
		ed.NotePath, ed.Topics = notePath, topics
	}
	_, err := record(ctx, w, doubt.EditedKind, ed)
	return err
}

// ResolveDoubt marks a Doubt resolved.
func (w *Workspace) ResolveDoubt(ctx context.Context, id string) error {
	if _, err := w.Doubt(ctx, id); err != nil {
		return err
	}
	_, err := record(ctx, w, doubt.ResolvedKind, doubt.StateChanged{DoubtID: id})
	return err
}

// ReopenDoubt reopens a resolved Doubt.
func (w *Workspace) ReopenDoubt(ctx context.Context, id string) error {
	if _, err := w.Doubt(ctx, id); err != nil {
		return err
	}
	_, err := record(ctx, w, doubt.ReopenedKind, doubt.StateChanged{DoubtID: id})
	return err
}

// DeleteDoubt deletes a Doubt for good.
func (w *Workspace) DeleteDoubt(ctx context.Context, id string) error {
	if _, err := w.Doubt(ctx, id); err != nil {
		return err
	}
	_, err := record(ctx, w, doubt.DeletedKind, doubt.Deleted{DoubtID: id})
	return err
}

// Doubt returns one Doubt, or ErrUnknownDoubt.
func (w *Workspace) Doubt(ctx context.Context, id string) (doubt.Doubt, error) {
	d, ok, err := projection.DoubtByID(ctx, w.cache.DB(), id)
	if err != nil {
		return d, err
	}
	if !ok {
		return d, fmt.Errorf("doubt %s: %w", id, ErrUnknownDoubt)
	}
	return d, nil
}

// Doubts returns the Doubts in a state, newest first.
func (w *Workspace) Doubts(ctx context.Context, st doubt.State) ([]doubt.Doubt, error) {
	return projection.DoubtsIn(ctx, w.cache.DB(), st)
}

// DoubtCounts returns how many Doubts are open and how many are resolved.
func (w *Workspace) DoubtCounts(ctx context.Context) (open, resolved int, err error) {
	return projection.DoubtCounts(ctx, w.cache.DB())
}

// DoubtDraftFromAnswer starts a Doubt from the Correction of an answer: it
// links the Question and the Note it is about, and keeps the Question, the
// user's answer and the Correction. The caller adds the text.
func (w *Workspace) DoubtDraftFromAnswer(ctx context.Context, answerID string) (DoubtDraft, error) {
	c, err := w.Correction(ctx, answerID)
	if err != nil {
		return DoubtDraft{}, err
	}
	d := DoubtDraft{
		QuestionID: c.Answer.QuestionID,
		Snapshot: &doubt.Snapshot{
			Prompt: c.Question.Prompt, Answer: c.Answer.Answer, Correction: c.Answer.Explanation,
		},
		NotePath: c.Claim.NotePath,
	}
	if c.Link != nil && d.NotePath == "" {
		d.NotePath = c.Link.Source
	}
	if d.NotePath != "" {
		if _, err := w.noteTopics(d.NotePath); err != nil {
			d.NotePath = "" // the Note is gone: the Question link stays
		}
	}
	return d, nil
}

// DoubtAI says what asking the model about a Doubt will do.
type DoubtAI struct {
	// Available is true when a model is set up to answer.
	Available bool
	// CanSearch is true when the model can search the web (ADR 0011); when
	// false the answer uses only the Note.
	CanSearch bool
}

// DoubtAI reports whether the model can answer Doubts and whether it can
// search the web, without calling the network.
func (w *Workspace) DoubtAI(ctx context.Context) DoubtAI {
	if w.edits.NewProvider == nil {
		return DoubtAI{}
	}
	p, err := w.edits.NewProvider(ctx)
	if err != nil || p == nil {
		return DoubtAI{}
	}
	return DoubtAI{Available: true, CanSearch: llm.CanSearch(p)}
}

// doubtAsks tracks the answers being written in the background.
type doubtAsks struct {
	mu      sync.Mutex
	running map[string]bool
	failed  map[string]error
	wg      sync.WaitGroup
	cancel  context.CancelFunc
	ctx     context.Context
	closed  bool
}

func (a *doubtAsks) context() (context.Context, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil, false
	}
	if a.ctx == nil {
		a.ctx, a.cancel = context.WithCancel(context.Background())
	}
	return a.ctx, true
}

func (a *doubtAsks) stop() {
	a.mu.Lock()
	a.closed = true
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.wg.Wait()
}

// DoubtAsk is where the answer to a Doubt is.
type DoubtAsk struct {
	// Running is true while the model works on it.
	Running bool
	// Err is why the last try failed; reading it clears it.
	Err error
}

// DoubtAsk returns where the answer to a Doubt is. A failure is reported
// once.
func (w *Workspace) DoubtAsk(id string) DoubtAsk {
	a := &w.asks
	a.mu.Lock()
	defer a.mu.Unlock()
	st := DoubtAsk{Running: a.running[id], Err: a.failed[id]}
	delete(a.failed, id)
	return st
}

// AskDoubt asks the model to answer a Doubt, in the background: it returns
// as soon as the call is under way, and the answer is recorded on the Doubt
// when it arrives (read DoubtAsk to know when). The model gets the Doubt and
// the linked Note excerpt or Question, and answers in the App Language. It
// searches the web when the provider can; DoubtAI says whether it will.
func (w *Workspace) AskDoubt(ctx context.Context, id string) error {
	d, err := w.Doubt(ctx, id)
	if err != nil {
		return err
	}
	if w.edits.NewProvider == nil {
		return ErrCorrectionOff
	}
	p, err := w.edits.NewProvider(ctx)
	if err != nil {
		return err
	}
	a := &w.asks
	bg, ok := a.context()
	if !ok {
		return context.Canceled
	}
	a.mu.Lock()
	if a.running[id] {
		a.mu.Unlock()
		return ErrAlreadyAnswering
	}
	if a.running == nil {
		a.running, a.failed = map[string]bool{}, map[string]error{}
	}
	a.running[id] = true
	delete(a.failed, id)
	a.wg.Add(1)
	a.mu.Unlock()
	lang := w.appLang(ctx)
	go func() {
		defer a.wg.Done()
		err := w.answerDoubt(bg, d, doubt.Answerer{LLM: w.recordingLLM(p), Language: lang})
		a.mu.Lock()
		delete(a.running, id)
		if err != nil {
			a.failed[id] = err
		}
		a.mu.Unlock()
	}()
	return nil
}

// AnswerDoubt asks the model and waits for the answer, which it records.
func (w *Workspace) AnswerDoubt(ctx context.Context, id string) error {
	d, err := w.Doubt(ctx, id)
	if err != nil {
		return err
	}
	if w.edits.NewProvider == nil {
		return ErrCorrectionOff
	}
	p, err := w.edits.NewProvider(ctx)
	if err != nil {
		return err
	}
	return w.answerDoubt(ctx, d, doubt.Answerer{LLM: w.recordingLLM(p), Language: w.appLang(ctx)})
}

func (w *Workspace) answerDoubt(ctx context.Context, d doubt.Doubt, a doubt.Answerer) error {
	in := doubt.Input{Text: d.Text, Question: d.Snapshot}
	if d.NotePath != "" {
		if src, err := w.readNote(d.NotePath); err == nil {
			n := library.ParseNote(d.NotePath, src, library.FileMeta{})
			in.NoteTitle, in.NoteExcerpt = n.DisplayTitle(), excerptOf(n.Body)
		}
	}
	ans, err := a.Answer(ctx, in)
	if err != nil {
		return err
	}
	// The Doubt may have been deleted while the model worked.
	if _, err := w.Doubt(ctx, d.ID); err != nil {
		return err
	}
	_, err = record(ctx, w, doubt.AnswerRecordedKind, doubt.AnswerRecorded{
		DoubtID: d.ID, Text: ans.Text, Searched: ans.Searched, Sources: ans.Sources, Model: ans.Model,
	})
	return err
}

// excerptOf is the start of a Note body, cut at a line end.
func excerptOf(body string) string {
	body = strings.TrimSpace(body)
	if utf8.RuneCountInString(body) <= maxDoubtExcerpt {
		return body
	}
	cut := string([]rune(body)[:maxDoubtExcerpt])
	if i := strings.LastIndexByte(cut, '\n'); i > maxDoubtExcerpt/2 {
		cut = cut[:i]
	}
	return cut
}
