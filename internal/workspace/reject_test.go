package workspace_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func reply(text string) llmtest.Reply { return llmtest.Reply{Resp: llm.Response{Text: text}} }

func TestRejectEditWarningFixes(t *testing.T) {
	const (
		firstTopics  = `{"topics":["golang"],"reason":"Fala de Go."}`
		secondTopics = `{"topics":["algorithms"],"reason":"Trata de estruturas de dados."}`
		firstType    = `{"action":"set","type":"practice","reason":"r"}`
		secondType   = `{"action":"set","type":"concept","reason":"Explica uma ideia."}`
		firstFM      = `{"repairable":true,"frontmatter":"id: bf\ntitle: \"Go: maps\"\ntags: [algorithms]","reason":"r"}`
		secondFM     = `{"repairable":true,"frontmatter":"id: bf\ntitle: 'Go: maps'\ntags: [algorithms]","reason":"Aspas simples."}`
	)
	tests := []struct {
		name      string
		path      string
		code      library.WarningCode
		replies   []llmtest.Reply
		reason    string
		ask       bool
		wantCalls int
		wantAsked bool
		wantText  string // text of the new pending edit's result; "" when none
		wantErr   error
	}{
		{
			name: "topics, reason: asks again", path: "notopics.md", code: library.WarnMissingTopics,
			replies: []llmtest.Reply{reply(firstTopics), reply(secondTopics)}, reason: "golang é específico demais", ask: true,
			wantCalls: 2, wantAsked: true, wantText: "tags: [algorithms]",
		},
		{
			name: "type, reason: asks again", path: "badtype.md", code: library.WarnUnknownType,
			replies: []llmtest.Reply{reply(firstType), reply(secondType)}, reason: "é um conceito", ask: true,
			wantCalls: 2, wantAsked: true, wantText: "type: concept",
		},
		{
			name: "frontmatter, reason: asks again", path: "badfm.md", code: library.WarnInvalidFrontmatter,
			replies: []llmtest.Reply{reply(firstFM), reply(secondFM)}, reason: "use aspas simples", ask: true,
			wantCalls: 2, wantAsked: true, wantText: "title: 'Go: maps'",
		},
		{
			name: "topics, no reason: only dropped", path: "notopics.md", code: library.WarnMissingTopics,
			replies: []llmtest.Reply{reply(firstTopics)}, reason: "  ", ask: true, wantCalls: 1,
		},
		{
			name: "topics, reason but only discard", path: "notopics.md", code: library.WarnMissingTopics,
			replies: []llmtest.Reply{reply(firstTopics)}, reason: "não quero", ask: false, wantCalls: 1,
		},
		{
			name: "no LLM edit: only dropped", path: "noid.md", code: library.WarnMissingID,
			reason: "outro id", ask: true,
		},
		{
			name: "title fix (no LLM): only dropped", path: "notitle.md", code: library.WarnMissingTitle,
			reason: "outro título", ask: true,
		},
		{
			name: "the model fails: rejection stays", path: "notopics.md", code: library.WarnMissingTopics,
			replies: []llmtest.Reply{reply(firstTopics), {Err: &llm.Error{Kind: llm.KindAuth, Message: "chave inválida"}}},
			reason:  "outro", ask: true, wantCalls: 2, wantAsked: true, wantErr: &llm.Error{Kind: llm.KindAuth},
		},
		{
			name: "the model finds no other fix: rejection stays", path: "badfm.md", code: library.WarnInvalidFrontmatter,
			replies: []llmtest.Reply{reply(firstFM), reply(`{"repairable":false,"frontmatter":"","reason":"x"}`)},
			reason:  "outro", ask: true, wantCalls: 2, wantAsked: true, wantErr: noteedit.ErrCannotRepair,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := warnLibrary(t)
			fake := &llmtest.Fake{Replies: tt.replies}
			w := fixWorkspace(t, root, fake)
			old, err := w.SuggestWarningFix(t.Context(), tt.path, tt.code)
			if err != nil {
				t.Fatal(err)
			}

			got, err := w.RejectEdit(t.Context(), old.ID, tt.reason, tt.ask)
			switch {
			case tt.wantErr == nil && err != nil:
				t.Fatalf("RejectEdit: %v", err)
			case tt.wantErr != nil && llm.KindOf(tt.wantErr) != "" && llm.KindOf(err) != llm.KindOf(tt.wantErr):
				t.Fatalf("err = %v, want kind %v", err, llm.KindOf(tt.wantErr))
			case tt.wantErr != nil && llm.KindOf(tt.wantErr) == "" && !errors.Is(err, tt.wantErr):
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got.Asked != tt.wantAsked {
				t.Errorf("Asked = %v, want %v", got.Asked, tt.wantAsked)
			}
			calls := fake.Calls()
			if len(calls) != tt.wantCalls {
				t.Fatalf("model calls = %d, want %d", len(calls), tt.wantCalls)
			}
			if tt.wantAsked {
				c := calls[len(calls)-1]
				if c.Purpose != llm.PurposeEditRegeneration || !strings.Contains(c.User, "<rejection_reason>"+strings.TrimSpace(tt.reason)+"</rejection_reason>") ||
					!strings.HasPrefix(c.User, "<app_language>Brazilian Portuguese</app_language>\n") {
					t.Errorf("regeneration call = %+v", c)
				}
			}

			// The old edit is gone either way; the new one takes its place.
			rows, err := w.PendingEdits(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantText == "" {
				if len(rows) != 0 {
					t.Fatalf("pending = %+v, want none: a dropped fix is not proposed again", rows)
				}
				return
			}
			if len(rows) != 1 || rows[0].ID == old.ID || rows[0].ID != got.Replacement.ID || rows[0].Kind != old.Kind || rows[0].Path != tt.path {
				t.Fatalf("pending = %+v, want the replacement of %s", rows, old.ID)
			}
			if out, _ := rows[0].Patch.Apply(mustRead(t, root, tt.path)); !strings.Contains(string(out), tt.wantText) {
				t.Errorf("replacement gives %q, want %q in it", out, tt.wantText)
			}
		})
	}
}

func mustRead(t *testing.T, root, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRejectEditRefusesWhatIsNotPending(t *testing.T) {
	root := warnLibrary(t)
	w := fixWorkspace(t, root, nil)
	applyID, err := w.SuggestWarningFix(t.Context(), "noid.md", library.WarnMissingID)
	if err != nil {
		t.Fatal(err)
	}
	conflictID, err := w.SuggestWarningFix(t.Context(), "dup/a.md", library.WarnDuplicateID)
	if err != nil {
		t.Fatal(err)
	}
	// The user changes dup/a.md under the edit: approving makes it an Edit
	// Conflict.
	full := filepath.Join(root, "dup", "a.md")
	if err := os.WriteFile(full, []byte("---\nid: mine\ncreated: 2026-03-01\ntags: [algorithms]\n---\n# A\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ApproveEdits(t.Context(), []string{applyID.ID, conflictID.ID}); err != nil {
		t.Fatal(err)
	}
	if _, conflicts, _ := w.EditCounts(t.Context()); conflicts != 1 {
		t.Fatalf("conflicts = %d, want 1", conflicts)
	}

	tests := []struct {
		name string
		id   string
		want error
	}{
		{"applied", applyID.ID, workspace.ErrNotRejectable},
		{"conflicting", conflictID.ID, workspace.ErrNotRejectable},
		{"unknown", "nope", workspace.ErrUnknownEdit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := w.RejectEdit(t.Context(), tt.id, "motivo", true); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
	if _, conflicts, _ := w.EditCounts(t.Context()); conflicts != 1 {
		t.Errorf("the refused rejection changed the conflict: %d", conflicts)
	}

	// Rejecting twice: the second finds nothing pending.
	w2 := fixWorkspace(t, warnLibrary(t), nil)
	e, _ := w2.SuggestWarningFix(t.Context(), "noid.md", library.WarnMissingID)
	if _, err := w2.RejectEdit(t.Context(), e.ID, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := w2.RejectEdit(t.Context(), e.ID, "", false); !errors.Is(err, workspace.ErrNotRejectable) {
		t.Errorf("second rejection: err = %v", err)
	}
	if n, _, _ := w2.EditCounts(t.Context()); n != 0 {
		t.Errorf("pending = %d", n)
	}
}

func TestRejectCorrectionAsksAgain(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	cfg := extracting(m, &llmtest.Fake{Func: quoting}, "notes/recursion.md")
	cfg.Clock = &clock{t: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}
	fix := &llmtest.Fake{Replies: []llmtest.Reply{
		reply(`{"changed": true, "lines": ["A function that calls itself (in Go, too)."], "reason": "Primeira."}`),
		reply(`{"changed": true, "lines": ["A function that calls itself until a base case."], "reason": "Segunda."}`),
	}}
	cfg.NoteEdits = workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return fix, nil }}
	w := applied(t, root, cfg)
	waitFor(t, "extraction", func() bool { return len(noteClaims(t, w, "notes/recursion.md")) > 0 })
	var target claims.Claim
	for _, c := range noteClaims(t, w, "notes/recursion.md") {
		if strings.Contains(c.Text, "calls itself") {
			target = c
		}
	}
	first, err := w.FlagClaim(t.Context(), target.ID, "falta o caso base")
	if err != nil {
		t.Fatal(err)
	}

	got, err := w.RejectEdit(t.Context(), first.ID, "não cite Go", true)
	if err != nil || !got.Asked {
		t.Fatalf("RejectEdit = %+v, %v", got, err)
	}
	calls := fix.Calls()
	if len(calls) != 2 || calls[1].Purpose != llm.PurposeEditRegeneration ||
		!strings.Contains(calls[1].User, "<comment>falta o caso base</comment>") ||
		!strings.Contains(calls[1].User, "+A function that calls itself (in Go, too).") ||
		!strings.Contains(calls[1].User, "<rejection_reason>não cite Go</rejection_reason>") {
		t.Fatalf("calls = %+v", calls)
	}
	rows, _ := w.PendingEdits(t.Context())
	if len(rows) != 1 || rows[0].ID != got.Replacement.ID || rows[0].Kind != noteedit.KindCorrection ||
		rows[0].ClaimID != target.ID || rows[0].Comment != "falta o caso base" || rows[0].Reason != "Segunda." {
		t.Fatalf("pending = %+v", rows)
	}
	approveAll(t, w)
	if got := read(t, root, "notes/recursion.md"); !strings.Contains(got, "calls itself until a base case.") || strings.Contains(got, "in Go") {
		t.Errorf("recursion.md = %q", got)
	}

	// An unknown edit is refused.
	w2 := fixWorkspace(t, warnLibrary(t), nil)
	if _, err := w2.RejectEdit(t.Context(), "nope", "x", true); !errors.Is(err, workspace.ErrUnknownEdit) {
		t.Errorf("unknown: %v", err)
	}
}

func TestRejectedEditIsDismissedAndCanBeSuggestedAgain(t *testing.T) {
	root := warnLibrary(t)
	w := fixWorkspace(t, root, nil)
	e, _ := w.SuggestWarningFix(t.Context(), "noid.md", library.WarnMissingID)
	if _, err := w.RejectEdit(t.Context(), e.ID, " não gosto ", false); err != nil {
		t.Fatal(err)
	}
	row, ok, err := projection.NoteEdit(t.Context(), workspace.ProjectionDB(w), e.ID)
	if err != nil || !ok || row.State != projection.EditDismissed {
		t.Fatalf("row = %+v, %v, %v", row, ok, err)
	}
	// A rejected fix can be suggested again from Avisos.
	if _, err := w.SuggestWarningFix(t.Context(), "noid.md", library.WarnMissingID); err != nil {
		t.Errorf("suggest again: %v", err)
	}
}
