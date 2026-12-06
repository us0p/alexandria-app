package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// The note of the chat environment is "# a.md", a blank line and one fact, on
// lines 1 to 3 of its body.
const (
	changeFirst  = `{"changed":true,"changes":[{"from":3,"to":3,"lines":["O fato 1 foi revisado na conversa."]}],"reason":"Atualiza o fato."}`
	changeSecond = `{"changed":true,"changes":[{"from":3,"to":3,"lines":["O fato 1, agora sem a imprecisão."]},{"from":4,"to":3,"lines":["","Fonte: https://w"]}],"reason":"Segunda versão."}`
	changeNone   = `{"changed":false,"changes":[],"reason":""}`
)

// changeEnv is a conversation about a Question whose Note the fake model
// changes.
type changeEnv struct {
	*chatEnv
	change *llmtest.Fake
}

func newChangeEnv(t *testing.T, replies ...llmtest.Reply) *changeEnv {
	t.Helper()
	e := &changeEnv{chatEnv: newChatEnv(t, true, answerReply("O fato está impreciso.", llm.Source{Title: "Wiki", URL: "https://w"}))}
	e.change = &llmtest.Fake{Replies: replies}
	e.llm.change = e.change
	e.send("O fato 1 está certo?")
	return e
}

// ask proposes a change and waits for the model to finish.
func (e *changeEnv) ask(instruction string) workspace.ChatEdit {
	e.t.Helper()
	if err := e.w.AskNoteChange(e.t.Context(), e.ref, instruction); err != nil {
		e.t.Fatal(err)
	}
	return e.settleChange()
}

func (e *changeEnv) settleChange() workspace.ChatEdit {
	e.t.Helper()
	var st workspace.ChatEdit
	waitFor(e.t, "the proposal to settle", func() bool {
		var err error
		if st, err = e.w.ChatNoteEdit(e.t.Context(), e.ref); err != nil {
			e.t.Fatal(err)
		}
		return !st.Running
	})
	return st
}

func (e *changeEnv) noteText() string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.root, "a.md"))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func TestAskNoteChangeRecordsAPendingEditWithTheConversationInThePrompt(t *testing.T) {
	e := newChangeEnv(t, reply(changeFirst))
	before := e.noteText()
	st := e.ask("  corrija o fato  ")
	if st.Err != nil || st.Pending == nil {
		t.Fatalf("state = %+v", st)
	}
	p := st.Pending
	if p.Kind != noteedit.KindChat || p.Path != "a.md" || p.Reason != "Atualiza o fato." || p.Comment != "corrija o fato" || p.Chat != e.ref || p.State != projection.EditPending {
		t.Errorf("edit = %+v", p.Edit)
	}
	if e.noteText() != before {
		t.Error("proposing must not touch the file")
	}

	calls := e.change.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	req := calls[0]
	if req.Purpose != "note_change_from_chat" || req.System != noteedit.ChatEditPrompt {
		t.Errorf("request = %q %q", req.Purpose, req.System[:20])
	}
	for _, want := range []string{
		"<app_language>Brazilian Portuguese</app_language>", "Student: O fato 1 está certo?", "Tutor: O fato está impreciso.",
		"[sources: Wiki https://w]", "Claim: " + e.c.Claim.Text, "<instruction>corrija o fato</instruction>", "3| O fato 1 da nota a.md",
	} {
		if !strings.Contains(req.User, want) {
			t.Errorf("the model was not given %q:\n%s", want, req.User)
		}
	}
	if strings.Contains(req.User, "tags: [t]") {
		t.Error("the frontmatter is not sent")
	}

	// It waits in Change Review like any other edit.
	rows, err := e.w.PendingEdits(t.Context())
	if err != nil || len(rows) != 1 || rows[0].ID != p.ID {
		t.Fatalf("pending = %+v, %v", rows, err)
	}

	// The usage is recorded under its own purpose.
	day, err := e.w.UsageDay(t.Context(), "2026-11-02")
	if err != nil {
		t.Fatal(err)
	}
	purposes := map[string]int{}
	for _, g := range day.ByPurpose {
		purposes[g.Key] = g.Calls
	}
	if purposes[llm.PurposeChatNoteEdit] != 1 {
		t.Errorf("usage by purpose = %v", purposes)
	}
}

func TestApproveChatEditAppliesOnlyIt(t *testing.T) {
	e := newChangeEnv(t, reply(changeFirst))
	st := e.ask("")
	a, err := e.w.ApproveChatEdit(t.Context(), e.ref, st.Pending.ID)
	if err != nil || a.Applied != 1 || a.Conflicts != 0 || a.Written["a.md"] == "" {
		t.Fatalf("approval = %+v, %v", a, err)
	}
	if got := e.noteText(); !strings.Contains(got, "O fato 1 foi revisado na conversa.\n") || !strings.HasPrefix(got, "---\ntags: [t]\n---\n# a.md\n") {
		t.Errorf("note = %q", got)
	}
	after, _ := e.w.ChatNoteEdit(t.Context(), e.ref)
	if after.Pending != nil || after.Running {
		t.Errorf("after approving = %+v", after)
	}
	hist, err := e.w.History(t.Context(), "a.md")
	if err != nil || len(hist) != 1 || hist[0].Kind != noteedit.KindChat {
		t.Errorf("history = %+v, %v", hist, err)
	}
	// A chat edit is not a correction: the achievement is not unlocked and the
	// edit is not tied to a Claim.
	if st.Pending.ClaimID != "" {
		t.Errorf("claim id = %q", st.Pending.ClaimID)
	}
}

func TestApproveChatEditWhenTheNoteChangedIsAnEditConflict(t *testing.T) {
	e := newChangeEnv(t, reply(changeFirst))
	st := e.ask("")
	mine := strings.Replace(e.noteText(), "O fato 1 da nota a.md", "O fato 1 que eu mudei em a.md", 1)
	writeNote(t, e.root, "a.md", mine)

	a, err := e.w.ApproveChatEdit(t.Context(), e.ref, st.Pending.ID)
	if err != nil || a.Applied != 0 || a.Conflicts != 1 {
		t.Fatalf("approval = %+v, %v", a, err)
	}
	if e.noteText() != mine {
		t.Error("a conflicting edit must not touch the file")
	}
	conflicts, err := e.w.EditConflicts(t.Context())
	if err != nil || len(conflicts) != 1 || conflicts[0].ID != st.Pending.ID {
		t.Fatalf("conflicts = %+v, %v", conflicts, err)
	}
	// It left the pending state: the conversation no longer shows it, and
	// asking again is allowed.
	after, _ := e.w.ChatNoteEdit(t.Context(), e.ref)
	if after.Pending != nil {
		t.Errorf("pending after a conflict = %+v", after.Pending)
	}
}

func TestRejectChatEditWithAReasonAsksAgainAndReplacesIt(t *testing.T) {
	e := newChangeEnv(t, reply(changeFirst), reply(changeSecond))
	first := e.ask("corrija o fato").Pending

	if err := e.w.RejectChatEdit(t.Context(), e.ref, first.ID, "  cite a fonte  ", true); err != nil {
		t.Fatal(err)
	}
	st := e.settleChange()
	if st.Err != nil || st.Pending == nil || st.Pending.ID == first.ID || st.Pending.Reason != "Segunda versão." {
		t.Fatalf("state = %+v", st)
	}
	if st.Pending.Comment != "corrija o fato" || st.Pending.Chat != e.ref {
		t.Errorf("the instruction and the conversation are kept: %+v", st.Pending.Edit)
	}
	calls := e.change.Calls()
	if len(calls) != 2 || calls[1].Purpose != llm.PurposeEditRegeneration || calls[1].System != noteedit.ChatEditPrompt+noteedit.RejectionPrompt ||
		!strings.Contains(calls[1].User, "<rejection_reason>cite a fonte</rejection_reason>") ||
		!strings.Contains(calls[1].User, "+O fato 1 foi revisado na conversa.") {
		t.Fatalf("regeneration call = %+v", calls)
	}
	rows, _ := e.w.PendingEdits(t.Context())
	if len(rows) != 1 || rows[0].ID != st.Pending.ID {
		t.Fatalf("pending = %+v", rows)
	}
	if _, err := e.w.ApproveChatEdit(t.Context(), e.ref, st.Pending.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.noteText(); !strings.Contains(got, "O fato 1, agora sem a imprecisão.\n\nFonte: https://w\n") {
		t.Errorf("note = %q", got)
	}
}

func TestRejectChatEditWithoutAReasonDropsIt(t *testing.T) {
	e := newChangeEnv(t, reply(changeFirst))
	e.ask("")
	for _, tc := range []struct {
		name, reason string
		ask          bool
	}{{"no reason", "  ", true}, {"only discard", "não quero", false}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newChangeEnv(t, reply(changeFirst))
			p := e.ask("").Pending
			if err := e.w.RejectChatEdit(t.Context(), e.ref, p.ID, tc.reason, tc.ask); err != nil {
				t.Fatal(err)
			}
			st := e.settleChange()
			if st.Pending != nil || st.Running || st.Err != nil || len(e.change.Calls()) != 1 {
				t.Errorf("state = %+v, calls = %d", st, len(e.change.Calls()))
			}
			if rows, _ := e.w.PendingEdits(t.Context()); len(rows) != 0 {
				t.Errorf("pending = %+v", rows)
			}
		})
	}
	// An edit that is not the pending proposal of the conversation is refused.
	if err := e.w.RejectChatEdit(t.Context(), e.ref, "nope", "x", true); !errors.Is(err, workspace.ErrUnknownEdit) {
		t.Errorf("unknown edit: %v", err)
	}
	if _, err := e.w.ApproveChatEdit(t.Context(), e.ref, "nope"); !errors.Is(err, workspace.ErrUnknownEdit) {
		t.Errorf("unknown edit: %v", err)
	}
}

func TestAskNoteChangeAllowsOnePendingProposalPerNote(t *testing.T) {
	e := newChangeEnv(t, reply(changeFirst))
	first := e.ask("").Pending
	if err := e.w.AskNoteChange(t.Context(), e.ref, "outra"); !errors.Is(err, workspace.ErrChatEditPending) {
		t.Fatalf("second ask: %v", err)
	}
	if err := e.w.RetryNoteChange(t.Context(), e.ref); err != nil {
		t.Errorf("retry with nothing failed: %v", err)
	}
	if n := len(e.change.Calls()); n != 1 {
		t.Errorf("the model was called %d times", n)
	}
	st, _ := e.w.ChatNoteEdit(t.Context(), e.ref)
	if st.Pending == nil || st.Pending.ID != first.ID {
		t.Errorf("state = %+v", st)
	}
}

func TestAskNoteChangeFailuresCanBeRetried(t *testing.T) {
	e := newChangeEnv(t,
		llmtest.Reply{Err: errors.New("fora do ar")},
		reply(changeNone),
		reply(changeFirst),
	)
	st := e.ask("mude")
	if st.Err == nil || st.Pending != nil || st.Instruction != "mude" {
		t.Fatalf("after a failure = %+v", st)
	}
	if err := e.w.RetryNoteChange(t.Context(), e.ref); err != nil {
		t.Fatal(err)
	}
	st = e.settleChange()
	if !errors.Is(st.Err, noteedit.ErrNoChatEdit) || st.Pending != nil {
		t.Fatalf("model found nothing = %+v", st)
	}
	if err := e.w.RetryNoteChange(t.Context(), e.ref); err != nil {
		t.Fatal(err)
	}
	st = e.settleChange()
	if st.Err != nil || st.Pending == nil {
		t.Fatalf("after the retry = %+v", st)
	}
	if got := e.change.Calls()[2].User; !strings.Contains(got, "<instruction>mude</instruction>") {
		t.Errorf("the retry lost the instruction: %s", got)
	}
}

func TestAskNoteChangeNeedsANoteAndAModel(t *testing.T) {
	e := newChangeEnv(t)
	if err := e.w.AskNoteChange(t.Context(), "answer:missing", ""); err == nil {
		t.Error("an unknown conversation was accepted")
	}
	if err := e.w.AskNoteChange(t.Context(), chat.DoubtRef("missing"), ""); err == nil {
		t.Error("an unknown doubt was accepted")
	}
}

func TestRejectingAChatEditInChangeReviewAsksAgainFromTheConversation(t *testing.T) {
	e := newChangeEnv(t, reply(changeFirst), reply(changeSecond))
	first := e.ask("corrija").Pending
	got, err := e.w.RejectEdit(t.Context(), first.ID, "cite a fonte", true)
	if err != nil || !got.Asked || got.Replacement.Kind != noteedit.KindChat || got.Replacement.Chat != e.ref || got.Replacement.Comment != "corrija" {
		t.Fatalf("RejectEdit = %+v, %v", got, err)
	}
	rows, _ := e.w.PendingEdits(t.Context())
	if len(rows) != 1 || rows[0].ID != got.Replacement.ID {
		t.Errorf("pending = %+v", rows)
	}
	if calls := e.change.Calls(); len(calls) != 2 || !strings.Contains(calls[1].User, "Tutor: O fato está impreciso.") {
		t.Errorf("the conversation was not sent again: %+v", calls)
	}
}
