package noteedit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
)

func dated(path, created string) library.Note {
	return library.Note{Path: path, Created: created}
}

func TestDuplicateIDKeeper(t *testing.T) {
	tests := []struct {
		name  string
		group []library.Note
		want  string
	}{
		{"oldest created wins across 3 notes", []library.Note{dated("c.md", "2026-03-01"), dated("a.md", "2026-05-01"), dated("b.md", "2026-01-15")}, "b.md"},
		{"no dates: path order", []library.Note{dated("z.md", ""), dated("m.md", ""), dated("b/x.md", "")}, "b/x.md"},
		{"a dated note beats undated ones", []library.Note{dated("a.md", ""), dated("z.md", "2026-01-01")}, "z.md"},
		{"invalid date counts as undated", []library.Note{dated("a.md", "yesterday"), dated("z.md", "2026-01-01")}, "z.md"},
		{"same date: path order", []library.Note{dated("b.md", "2026-01-01"), dated("a.md", "2026-01-01")}, "a.md"},
	}
	for _, tt := range tests {
		got, ok := DuplicateIDKeeper(tt.group)
		if !ok || got.Path != tt.want {
			t.Errorf("%s: keeper = %q, want %q", tt.name, got.Path, tt.want)
		}
	}
	if _, ok := DuplicateIDKeeper(nil); ok {
		t.Error("empty group has no keeper")
	}
}

func TestProposeFixDuplicateID(t *testing.T) {
	tests := []struct {
		name, src, want string
		err             error
	}{
		{"replaces the id line", "---\nid: same\ntags: [x]\n---\n# A\n", "---\nid: new-1\ntags: [x]\n---\n# A\n", nil},
		{"keeps CRLF and BOM", "\xef\xbb\xbf---\r\ntags: [x]\r\nid: same\r\n---\r\n# A\r\n", "\xef\xbb\xbf---\r\ntags: [x]\r\nid: new-1\r\n---\r\n# A\r\n", nil},
		{"quoted old id", "---\nid: \"same\"\ntags: [x]\n---\n# A\n", "---\nid: new-1\ntags: [x]\n---\n# A\n", nil},
		{"no id: the warning is gone", "---\ntags: [x]\n---\n# A\n", "", ErrWarningGone},
		{"invalid frontmatter", "---\nid: a: b\ntags: [x\n---\n# A\n", "", ErrInvalidFrontmatter},
	}
	for _, tt := range tests {
		e, err := ProposeFixDuplicateID("a.md", []byte(tt.src), "new-1", "r", day)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
			continue
		}
		if tt.err != nil {
			continue
		}
		got, aerr := e.Patch.Apply([]byte(tt.src))
		if aerr != nil || string(got) != tt.want || e.Kind != KindFixDuplicateID || e.Reason != "r" {
			t.Errorf("%s: got %q (%v), kind %s", tt.name, got, aerr, e.Kind)
		}
	}
}

func TestTitleFor(t *testing.T) {
	tests := []struct {
		name, path, body, want string
		fromHeading            bool
	}{
		{"first heading of any level", "a.md", "intro\n\n## Maps in Go\n\n### Sub\n", "Maps in Go", true},
		{"closing hashes dropped", "a.md", "## Maps ##\n", "Maps", true},
		{"heading inside a fence is ignored", "go_maps.md", "```\n# not a heading\n```\ntext\n", "Go maps", false},
		{"no heading: file name humanized", "notes/linked-lists_intro.md", "just text\n", "Linked lists intro", false},
		{"empty name", ".md", "", "Nota", false},
		{"accented first letter", "ação_rápida.md", "x", "Ação rápida", false},
	}
	for _, tt := range tests {
		got, from := TitleFor(tt.path, tt.body)
		if got != tt.want || from != tt.fromHeading {
			t.Errorf("%s: TitleFor = %q, %v; want %q, %v", tt.name, got, from, tt.want, tt.fromHeading)
		}
	}
}

func TestProposeAddTitle(t *testing.T) {
	reason := func(title string, _ bool) string { return title }
	tests := []struct {
		name, path, src, want string
		err                   error
	}{
		{"first line is a lower heading: promoted in place", "a.md", "---\nid: x\n---\n## Maps\n\ntext\n", "---\nid: x\n---\n# Maps\n\ntext\n", nil},
		{"blank lines before the heading, level 3", "a.md", "---\nid: x\n---\n\n### Maps\n\ntext\n", "---\nid: x\n---\n\n# Maps\n\ntext\n", nil},
		{"promoted without frontmatter, CRLF", "a.md", "## Maps\r\ntext\r\n", "# Maps\r\ntext\r\n", nil},
		{"heading is not the first content line: inserted with its text", "a.md", "---\nid: x\n---\nintro\n\n## Maps\n", "---\nid: x\n---\n# Maps\n\nintro\n\n## Maps\n", nil},
		{"no heading at all: file name", "go_maps.md", "---\nid: x\n---\nintro\n", "---\nid: x\n---\n# Go maps\n\nintro\n", nil},
		{"no heading: file name", "go_maps.md", "---\nid: x\n---\ntext\n", "---\nid: x\n---\n# Go maps\n\ntext\n", nil},
		{"no frontmatter", "go_maps.md", "text\n", "# Go maps\n\ntext\n", nil},
		{"CRLF", "go_maps.md", "text\r\nmore\r\n", "# Go maps\r\n\r\ntext\r\nmore\r\n", nil},
		{"empty body after frontmatter", "go_maps.md", "---\nid: x\n---\n", "---\nid: x\n---\n# Go maps\n\n", nil},
		{"already has a title", "a.md", "# A\n", "", ErrWarningGone},
	}
	for _, tt := range tests {
		e, err := ProposeAddTitle(tt.path, []byte(tt.src), reason, day)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
			continue
		}
		if tt.err != nil {
			continue
		}
		got, _ := e.Patch.Apply([]byte(tt.src))
		if string(got) != tt.want || e.Kind != KindAddTitle {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func fixer(replies ...string) (WarningFixer, *llmtest.Fake) {
	f := &llmtest.Fake{}
	for _, r := range replies {
		f.Replies = append(f.Replies, llmtest.Reply{Resp: llm.Response{Text: r}})
	}
	return WarningFixer{LLM: f, Language: applang.EN}, f
}

func TestProposeTopics(t *testing.T) {
	existing := []string{"algorithms", "golang"}
	tests := []struct {
		name, src, reply, want string
		err                    error
	}{
		{"existing topic, case fixed", "---\nid: x\n---\n# A\n", `{"topics":["Algorithms"],"reason":"r"}`, "---\nid: x\ntags: [algorithms]\n---\n# A\n", nil},
		{"replaces an empty tags key", "---\ntags:\nid: x\n---\n# A\n", `{"topics":["golang","maps"],"reason":""}`, "---\ntags: [golang, maps]\nid: x\n---\n# A\n", nil},
		{"replaces a block list of nothing and keeps the rest", "---\ntags: []\nstatus: draft\n---\n# A\n", `{"topics":["#golang","golang","a","b","c"],"reason":"r"}`, "---\ntags: [golang, a, b]\nstatus: draft\n---\n# A\n", nil},
		{"no frontmatter: one is created", "# A\n", `{"topics":["golang"],"reason":"r"}`, "---\ntags: [golang]\n---\n# A\n", nil},
		{"a topic that needs quoting", "# A\n", `{"topics":["c: lang"],"reason":"r"}`, "---\ntags: [\"c: lang\"]\n---\n# A\n", nil},
		{"model gives none", "# A\n", `{"topics":[" ",""],"reason":"r"}`, "", ErrNoFix},
		{"already has topics", "---\ntags: [x]\n---\n# A\n", `{}`, "", ErrWarningGone},
		{"invalid frontmatter", "---\ntags: [x\n---\n# A\n", `{}`, "", ErrInvalidFrontmatter},
	}
	for _, tt := range tests {
		f, fake := fixer(tt.reply)
		e, _, err := f.ProposeTopics(t.Context(), "a.md", []byte(tt.src), existing, func([]string) string { return "fallback" }, day)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
			continue
		}
		if tt.err != nil {
			continue
		}
		got, _ := e.Patch.Apply([]byte(tt.src))
		if string(got) != tt.want || e.Kind != KindAddTopics {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if !strings.HasPrefix(e.Reason, "r") && e.Reason != "fallback" {
			t.Errorf("%s: reason = %q", tt.name, e.Reason)
		}
		call := fake.Calls()[0]
		if call.Purpose != llm.PurposeWarningFix || !strings.HasPrefix(call.User, "<app_language>English</app_language>\n") {
			t.Errorf("%s: request = %+v", tt.name, call)
		}
	}
}

func TestProposeType(t *testing.T) {
	tests := []struct {
		name, src, reply, want string
		err                    error
	}{
		{"closest type", "---\ntype: conceito\nid: x\n---\n# A\n", `{"action":"set","type":"concept","reason":"r"}`, "---\ntype: concept\nid: x\n---\n# A\n", nil},
		{"remove the field", "---\ntype: weird\nid: x\n---\n# A\n", `{"action":"remove","type":"","reason":"r"}`, "---\nid: x\n---\n# A\n", nil},
		{"invalid suggestion", "---\ntype: weird\n---\n# A\n", `{"action":"set","type":"essay","reason":"r"}`, "", &llm.Error{Kind: llm.KindInvalidResponse}},
		{"no unknown type", "---\ntype: concept\n---\n# A\n", `{}`, "", ErrWarningGone},
	}
	for _, tt := range tests {
		f, _ := fixer(tt.reply)
		e, _, err := f.ProposeType(t.Context(), "a.md", []byte(tt.src), func(library.NoteType) string { return "fb" }, day)
		if tt.err != nil {
			if err == nil || llm.KindOf(err) != llm.KindOf(tt.err) && !errors.Is(err, tt.err) {
				t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		got, _ := e.Patch.Apply([]byte(tt.src))
		if string(got) != tt.want || e.Kind != KindFixType {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestProposeFrontmatter(t *testing.T) {
	broken := "---\nid: a1\ntitle: Go: maps\ntags: [x, y\n---\n# A\n\nBody.\n"
	tests := []struct {
		name, src, reply, want string
		err                    error
	}{
		{
			"repaired, every key kept", broken, `{"repairable":true,"frontmatter":"id: a1\ntitle: \"Go: maps\"\ntags: [x, y]","reason":"r"}`,
			"---\nid: a1\ntitle: \"Go: maps\"\ntags: [x, y]\n---\n# A\n\nBody.\n", nil,
		},
		{"model says it cannot", broken, `{"repairable":false,"frontmatter":"","reason":"r"}`, "", ErrCannotRepair},
		{"result still invalid", broken, `{"repairable":true,"frontmatter":"id: a1\ntags: [x, y","reason":"r"}`, "", ErrCannotRepair},
		{"a key was dropped", broken, `{"repairable":true,"frontmatter":"id: a1\ntags: [x, y]","reason":"r"}`, "", ErrCannotRepair},
		{"nothing changed", broken, `{"repairable":true,"frontmatter":"id: a1\ntitle: Go: maps\ntags: [x, y","reason":"r"}`, "", ErrCannotRepair},
		{"frontmatter is fine", "---\nid: a\n---\n# A\n", `{}`, "", ErrWarningGone},
	}
	for _, tt := range tests {
		f, _ := fixer(tt.reply)
		e, _, err := f.ProposeFrontmatter(t.Context(), "a.md", []byte(tt.src), "fb", day)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
			continue
		}
		if tt.err != nil {
			continue
		}
		got, _ := e.Patch.Apply([]byte(tt.src))
		if string(got) != tt.want || e.Kind != KindFixFrontmatter {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestWarningFixerErrors(t *testing.T) {
	f, _ := fixer(`not json`)
	if _, _, err := f.ProposeTopics(t.Context(), "a.md", []byte("# A\n"), nil, func([]string) string { return "" }, day); llm.KindOf(err) != llm.KindInvalidResponse {
		t.Errorf("garbage answer: err = %v", err)
	}
	boom := errors.New("boom")
	g := WarningFixer{LLM: &llmtest.Fake{Replies: []llmtest.Reply{{Err: boom}}}}
	if _, _, err := g.ProposeTopics(context.Background(), "a.md", []byte("# A\n"), nil, func([]string) string { return "" }, day); !errors.Is(err, boom) {
		t.Errorf("provider error: err = %v", err)
	}
}
