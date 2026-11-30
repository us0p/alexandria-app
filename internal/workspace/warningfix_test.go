package workspace_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// warnLibrary has one Note per fixable Warning, and three Notes sharing an id.
func warnLibrary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeNote(t, root, "ok.md", "---\nid: ok\ntags: [algorithms]\n---\n# Ok\n")
	writeNote(t, root, "noid.md", "---\ntags: [algorithms]\n---\n# No id\n")
	writeNote(t, root, "notitle.md", "---\nid: nt\ntags: [algorithms]\n---\n## Maps\n\ntext\n")
	writeNote(t, root, "notopics.md", "---\nid: ntp\n---\n# Maps\n\nAbout hash maps.\n")
	writeNote(t, root, "badtype.md", "---\nid: bt\ntype: conceito\ntags: [algorithms]\n---\n# Bad type\n")
	writeNote(t, root, "badfm.md", "---\nid: bf\ntitle: Go: maps\ntags: [algorithms]\n---\n# Bad\n")
	writeNote(t, root, "dup/a.md", "---\nid: same\ncreated: 2026-03-01\ntags: [algorithms]\n---\n# A\n")
	writeNote(t, root, "dup/b.md", "---\nid: same\ncreated: 2026-01-01\ntags: [algorithms]\n---\n# B\n")
	writeNote(t, root, "dup/c.md", "---\nid: same\ntags: [algorithms]\n---\n# C\n")
	return root
}

func fixWorkspace(t *testing.T, root string, fake *llmtest.Fake) *workspace.Workspace {
	t.Helper()
	cfg := editsConfig(newMachine(t))
	if fake != nil {
		cfg.NoteEdits = workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return fake, nil }}
	}
	return applied(t, root, cfg)
}

func TestSuggestWarningFixWithoutLLM(t *testing.T) {
	tests := []struct {
		path string
		code library.WarningCode
		kind noteedit.Kind
		want string // text of the file after the edit
	}{
		{"noid.md", library.WarnMissingID, noteedit.KindAddID, "---\nid: 2026"},
		{"notitle.md", library.WarnMissingTitle, noteedit.KindAddTitle, "---\nid: nt\ntags: [algorithms]\n---\n# Maps\n\n## Maps\n"},
		{"dup/a.md", library.WarnDuplicateID, noteedit.KindFixDuplicateID, "id: 2026"},
		{"dup/c.md", library.WarnDuplicateID, noteedit.KindFixDuplicateID, "id: 2026"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			root := warnLibrary(t)
			w := fixWorkspace(t, root, nil)
			e, err := w.SuggestWarningFix(t.Context(), tt.path, tt.code)
			if err != nil {
				t.Fatal(err)
			}
			if e.Kind != tt.kind || strings.TrimSpace(e.Reason) == "" || strings.Contains(e.Reason, "{") {
				t.Errorf("edit = %+v", e)
			}
			// Nothing is written before approval.
			before := read(t, root, tt.path)
			after, _ := e.Patch.Apply([]byte(before))
			if !strings.Contains(string(after), tt.want) {
				t.Errorf("after = %q, want it to contain %q", after, tt.want)
			}
			approveAll(t, w)
			if got := read(t, root, tt.path); got != string(after) {
				t.Errorf("file = %q, want %q", got, after)
			}
		})
	}
}

func TestDuplicateIDAcrossThreeNotesKeepsTheOldest(t *testing.T) {
	root := warnLibrary(t)
	w := fixWorkspace(t, root, nil)
	if _, err := w.SuggestWarningFix(t.Context(), "dup/b.md", library.WarnDuplicateID); !errors.Is(err, workspace.ErrKeepsID) {
		t.Fatalf("the oldest keeps the id: err = %v", err)
	}
	b, err := w.SuggestWarningFixes(t.Context(), library.WarnDuplicateID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Proposed != 2 || b.Skipped != 1 {
		t.Errorf("batch = %+v, want 2 proposed, 1 skipped (the keeper)", b)
	}
	approveAll(t, w)
	ids := map[string]bool{}
	for _, p := range []string{"dup/a.md", "dup/b.md", "dup/c.md"} {
		n := library.ParseNote(p, []byte(read(t, root, p)), library.FileMeta{})
		if ids[n.ID] {
			t.Errorf("id %q is still shared", n.ID)
		}
		ids[n.ID] = true
		if p == "dup/b.md" && n.ID != "same" {
			t.Errorf("the keeper's id = %q", n.ID)
		}
	}
	if len(ids) != 3 {
		t.Errorf("ids = %v", ids)
	}
}

func TestPendingFixIsNotProposedTwice(t *testing.T) {
	root := warnLibrary(t)
	w := fixWorkspace(t, root, nil)
	if _, err := w.SuggestWarningFix(t.Context(), "noid.md", library.WarnMissingID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SuggestWarningFix(t.Context(), "noid.md", library.WarnMissingID); !errors.Is(err, workspace.ErrAlreadyPending) {
		t.Errorf("second proposal: err = %v", err)
	}
	pending, err := w.PendingWarningFixes(t.Context())
	if err != nil || !pending[workspace.FixKey{Path: "noid.md", Code: library.WarnMissingID}] {
		t.Errorf("pending = %v, %v", pending, err)
	}
	// "Gerar ids que faltam" shares the same item.
	b, err := w.SuggestWarningFixes(t.Context(), library.WarnMissingID)
	if err != nil || b.Proposed != 0 || b.AlreadyPending != 1 {
		t.Errorf("batch = %+v, %v", b, err)
	}
	if n := len(pendingIDs(t, w)); n != 1 {
		t.Errorf("pending edits = %d, want 1", n)
	}
}

func TestSuggestWarningFixWithLLM(t *testing.T) {
	tests := []struct {
		path  string
		code  library.WarningCode
		reply string
		kind  noteedit.Kind
		want  string
	}{
		{"notopics.md", library.WarnMissingTopics, `{"topics":["algorithms"],"reason":"Trata de estruturas de dados."}`, noteedit.KindAddTopics, "tags: [algorithms]"},
		{"badtype.md", library.WarnUnknownType, `{"action":"set","type":"concept","reason":"r"}`, noteedit.KindFixType, "type: concept"},
		{"badfm.md", library.WarnInvalidFrontmatter, `{"repairable":true,"frontmatter":"id: bf\ntitle: \"Go: maps\"\ntags: [algorithms]","reason":"r"}`, noteedit.KindFixFrontmatter, `title: "Go: maps"`},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			root := warnLibrary(t)
			fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: tt.reply}}}}
			w := fixWorkspace(t, root, fake)
			e, err := w.SuggestWarningFix(t.Context(), tt.path, tt.code)
			if err != nil {
				t.Fatal(err)
			}
			calls := fake.Calls()
			if e.Kind != tt.kind || len(calls) != 1 || calls[0].Purpose != llm.PurposeWarningFix ||
				!strings.HasPrefix(calls[0].User, "<app_language>Brazilian Portuguese</app_language>\n") {
				t.Fatalf("edit = %+v, calls = %+v", e, calls)
			}
			approveAll(t, w)
			if got := read(t, root, tt.path); !strings.Contains(got, tt.want) {
				t.Errorf("file = %q", got)
			}
		})
	}
}

func TestSuggestWarningFixErrors(t *testing.T) {
	root := warnLibrary(t)
	w := fixWorkspace(t, root, nil)
	if _, err := w.SuggestWarningFix(t.Context(), "x.md", library.WarnUnreadable); !errors.Is(err, workspace.ErrNoFix) {
		t.Errorf("unreadable: err = %v", err)
	}
	if _, err := w.SuggestWarningFix(t.Context(), "notopics.md", library.WarnMissingTopics); llm.KindOf(err) != llm.KindNotConfigured {
		t.Errorf("no LLM: err = %v", err)
	}
	if _, err := w.SuggestWarningFix(t.Context(), "gone.md", library.WarnMissingID); err == nil {
		t.Error("a missing file must fail")
	}
	if _, err := w.SuggestWarningFix(t.Context(), "ok.md", library.WarnMissingID); !errors.Is(err, workspace.ErrWarningGone) {
		t.Errorf("warning gone: err = %v", err)
	}

	// An unrepairable frontmatter is a skipped Note, not a failed batch.
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"repairable":false,"frontmatter":"","reason":"x"}`}}}}
	w2 := fixWorkspace(t, warnLibrary(t), fake)
	if _, err := w2.SuggestWarningFix(t.Context(), "badfm.md", library.WarnInvalidFrontmatter); !errors.Is(err, noteedit.ErrCannotRepair) {
		t.Errorf("cannot repair: err = %v", err)
	}
	fake.Replies = []llmtest.Reply{{Resp: llm.Response{Text: `{"repairable":false,"frontmatter":"","reason":"x"}`}}}
	if b, err := w2.SuggestWarningFixes(t.Context(), library.WarnInvalidFrontmatter); err != nil || b.Skipped != 1 || b.Proposed != 0 {
		t.Errorf("batch = %+v, %v", b, err)
	}
	// A provider failure stops a batch and comes back.
	boom := &llm.Error{Kind: llm.KindAuth, Message: "chave inválida"}
	fake.Replies = []llmtest.Reply{{Err: boom}}
	if _, err := w2.SuggestWarningFixes(t.Context(), library.WarnInvalidFrontmatter); llm.KindOf(err) != llm.KindAuth {
		t.Errorf("provider error: err = %v", err)
	}
}
