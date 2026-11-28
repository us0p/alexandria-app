package library

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func codes(ws []Warning) []WarningCode {
	out := []WarningCode{}
	for _, w := range ws {
		out = append(out, w.Code)
	}
	return out
}

func TestParseNoteFrontmatterAndTitle(t *testing.T) {
	tests := []struct {
		name       string
		src        string
		wantID     string
		wantType   NoteType
		wantTitle  string
		wantTopics []string
		wantStatus string
		wantCreate string
		wantWarns  []WarningCode
		wantBody   string
	}{
		{
			name:       "block list tags",
			src:        "---\nid: a1\ntype: concept\nstatus: draft\ntags:\n  - golang\n  - algorithms\ncreated: 2026-06-26\n---\n# Title\nText.\n",
			wantID:     "a1",
			wantType:   NoteTypeConcept,
			wantTitle:  "Title",
			wantTopics: []string{"golang", "algorithms"},
			wantStatus: "draft",
			wantCreate: "2026-06-26",
			wantWarns:  []WarningCode{},
			wantBody:   "# Title\nText.\n",
		},
		{
			name:       "inline list tags, hash prefix and duplicates dropped",
			src:        "---\nid: a2\ntags: [golang, \"#text\", golang, \" \"]\n---\n# T\n",
			wantID:     "a2",
			wantTitle:  "T",
			wantTopics: []string{"golang", "text"},
			wantWarns:  []WarningCode{},
		},
		{
			name:       "comma separated tags string",
			src:        "---\nid: a3\ntags: golang, text\n---\n# T\n",
			wantID:     "a3",
			wantTitle:  "T",
			wantTopics: []string{"golang", "text"},
			wantWarns:  []WarningCode{},
		},
		{
			name:      "no frontmatter at all",
			src:       "# Only a title\n\nBody.\n",
			wantTitle: "Only a title",
			wantWarns: []WarningCode{WarnMissingID, WarnMissingTopics},
			wantBody:  "# Only a title\n\nBody.\n",
		},
		{
			name:      "empty file",
			src:       "",
			wantWarns: []WarningCode{WarnMissingID, WarnMissingTopics, WarnMissingTitle},
		},
		{
			name:       "missing id is only info",
			src:        "---\ntags: [x]\n---\n# T\n",
			wantTitle:  "T",
			wantTopics: []string{"x"},
			wantWarns:  []WarningCode{WarnMissingID},
		},
		{
			name:       "title is the first H1 even after other headings",
			src:        "---\nid: a\ntags: [x]\n---\n## TL;DR\nshort\n# Real *title* with `code`\n# Second\n",
			wantID:     "a",
			wantTitle:  "Real title with code",
			wantTopics: []string{"x"},
			wantWarns:  []WarningCode{},
		},
		{
			name:       "no H1 title",
			src:        "---\nid: a\ntags: [x]\n---\n## Sub\n",
			wantID:     "a",
			wantTopics: []string{"x"},
			wantWarns:  []WarningCode{WarnMissingTitle},
		},
		{
			name:       "heading inside code fence is not a title",
			src:        "---\nid: a\ntags: [x]\n---\n```\n# not a title\n```\n",
			wantID:     "a",
			wantTopics: []string{"x"},
			wantWarns:  []WarningCode{WarnMissingTitle},
		},
		{
			name:       "unknown type is ignored with an info",
			src:        "---\nid: a\ntype: recipe\ntags: [x]\n---\n# T\n",
			wantID:     "a",
			wantTitle:  "T",
			wantTopics: []string{"x"},
			wantWarns:  []WarningCode{WarnUnknownType},
		},
		{
			name:       "type is case insensitive",
			src:        "---\nid: a\ntype: Decision\ntags: [x]\n---\n# T\n",
			wantID:     "a",
			wantType:   NoteTypeDecision,
			wantTitle:  "T",
			wantTopics: []string{"x"},
			wantWarns:  []WarningCode{},
		},
		{
			name:      "invalid YAML",
			src:       "---\nid: [unclosed\n---\n# T\n",
			wantTitle: "T",
			wantWarns: []WarningCode{WarnInvalidFrontmatter, WarnMissingID, WarnMissingTopics},
			wantBody:  "# T\n",
		},
		{
			name:      "unterminated frontmatter is body",
			src:       "---\nid: a\n# T\n",
			wantTitle: "T",
			wantWarns: []WarningCode{WarnMissingID, WarnMissingTopics},
			wantBody:  "---\nid: a\n# T\n",
		},
		{
			name:       "CRLF line endings and blank lines inside",
			src:        "---\r\n\r\nid: a\r\ntags: [x]\r\n\r\n---\r\n# T\r\n",
			wantID:     "a",
			wantTitle:  "T",
			wantTopics: []string{"x"},
			wantWarns:  []WarningCode{},
		},
		{
			name:       "null tags",
			src:        "---\nid: a\ntags:\n---\n# T\n",
			wantID:     "a",
			wantTitle:  "T",
			wantWarns:  []WarningCode{WarnMissingTopics},
			wantTopics: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := ParseNote("n.md", []byte(tt.src), FileMeta{})
			if n.ID != tt.wantID {
				t.Errorf("ID = %q, want %q", n.ID, tt.wantID)
			}
			if n.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", n.Type, tt.wantType)
			}
			if n.Title != tt.wantTitle {
				t.Errorf("Title = %q, want %q", n.Title, tt.wantTitle)
			}
			if !slices.Equal(n.Topics, tt.wantTopics) {
				t.Errorf("Topics = %q, want %q", n.Topics, tt.wantTopics)
			}
			if n.Status != tt.wantStatus {
				t.Errorf("Status = %q, want %q", n.Status, tt.wantStatus)
			}
			if n.Created != tt.wantCreate {
				t.Errorf("Created = %q, want %q", n.Created, tt.wantCreate)
			}
			if got := codes(n.Warnings); !slices.Equal(got, tt.wantWarns) {
				t.Errorf("warnings = %v, want %v", got, tt.wantWarns)
			}
			if tt.wantBody != "" && n.Body != tt.wantBody {
				t.Errorf("Body = %q, want %q", n.Body, tt.wantBody)
			}
		})
	}
}

func TestParseNoteHashAndMeta(t *testing.T) {
	mod := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a := ParseNote("a.md", []byte("# A\n"), FileMeta{Size: 4, ModTime: mod})
	b := ParseNote("a.md", []byte("# A\n"), FileMeta{})
	c := ParseNote("a.md", []byte("# B\n"), FileMeta{})

	if want := "aa1237b773c38dbddef583c4868aaea7a44c5237ea7923aecca5513764b42d80"; a.Hash != want {
		t.Errorf("Hash = %q, want sha256 %q", a.Hash, want)
	}
	if a.Hash != b.Hash {
		t.Error("the same bytes must hash the same")
	}
	if a.Hash == c.Hash {
		t.Error("different bytes must hash differently")
	}
	if a.Size != 4 || !a.ModTime.Equal(mod) || a.Path != "a.md" {
		t.Errorf("meta not kept: %+v", a)
	}
}

func TestWarningSeverities(t *testing.T) {
	tests := []struct {
		code WarningCode
		want Severity
	}{
		{WarnMissingID, SeverityInfo},
		{WarnUnknownType, SeverityInfo},
		{WarnMissingTopics, SeverityWarning},
		{WarnMissingTitle, SeverityWarning},
		{WarnInvalidFrontmatter, SeverityWarning},
	}
	for _, tt := range tests {
		if got := tt.code.Severity(); got != tt.want {
			t.Errorf("%s severity = %s, want %s", tt.code, got, tt.want)
		}
	}
	n := ParseNote("n.md", []byte("x"), FileMeta{})
	for _, w := range n.Warnings {
		if w.Severity != w.Code.Severity() {
			t.Errorf("warning %s carries severity %s", w.Code, w.Severity)
		}
	}
}

func TestDisplayTitle(t *testing.T) {
	if got := (Note{Path: "a/b.md"}).DisplayTitle(); got != "a/b.md" {
		t.Errorf("DisplayTitle without title = %q", got)
	}
	if got := (Note{Path: "a/b.md", Title: "B"}).DisplayTitle(); got != "B" {
		t.Errorf("DisplayTitle = %q", got)
	}
}

func TestParseNoteLinks(t *testing.T) {
	src := strings.Join([]string{
		"# Links",
		"Plain [stack](stack.md) and [anchored](linked_lists.md#The%20Sentinel%20Pattern).",
		"Encoded [name](go%20strings.md), parent [up](../recursion.md), sub [down](sub/x.md).",
		"Wiki [[functional_programming]], aliased [[go_maps|mapas]], anchored [[queue#Ops]], folder [[golang/go_maps]], embed ![[embedded]], ! [[spaced]].",
		"Ignored: [web](https://go.dev), [plain](http://x.org/a.md), [mail](mailto:a@b.c), [self](#top), [img](pic.png), <https://auto.link>, ![[shot.png]], [[ ]].",
		"",
		"- depends-on: [Stack](stack.md)",
		"- Contrasts: [Queue](queue.md) and [Deque](deque.md)",
		"- expands:[[trees]]",
		"- example-of: [Recursion](recursion.md)",
		"- see also [Heap](heap.md)",
		"- related: [Graph](graph.md)",
		"",
		"```",
		"[in code](ghost.md)",
		"```",
		"`[inline code](ghost2.md)`",
	}, "\n")
	n := ParseNote("notes/links.md", []byte(src), FileMeta{})

	want := []Link{
		{Kind: LinkMarkdown, Dest: "stack.md", Text: "stack"},
		{Kind: LinkMarkdown, Dest: "linked_lists.md", Text: "anchored"},
		{Kind: LinkMarkdown, Dest: "go strings.md", Text: "name"},
		{Kind: LinkMarkdown, Dest: "../recursion.md", Text: "up"},
		{Kind: LinkMarkdown, Dest: "sub/x.md", Text: "down"},
		{Kind: LinkWiki, Dest: "functional_programming.md", Text: "functional_programming"},
		{Kind: LinkWiki, Dest: "go_maps.md", Text: "mapas"},
		{Kind: LinkWiki, Dest: "queue.md", Text: "queue#Ops"},
		{Kind: LinkWiki, Dest: "golang/go_maps.md", Text: "golang/go_maps"},
		{Kind: LinkWiki, Dest: "embedded.md", Text: "embedded"},
		{Kind: LinkWiki, Dest: "spaced.md", Text: "spaced"},
		{Kind: LinkMarkdown, Dest: "stack.md", Text: "Stack", Type: LinkDependsOn},
		{Kind: LinkMarkdown, Dest: "queue.md", Text: "Queue", Type: LinkContrasts},
		{Kind: LinkMarkdown, Dest: "deque.md", Text: "Deque", Type: LinkContrasts},
		{Kind: LinkWiki, Dest: "trees.md", Text: "trees", Type: LinkExpands},
		{Kind: LinkMarkdown, Dest: "recursion.md", Text: "Recursion", Type: LinkExampleOf},
		{Kind: LinkMarkdown, Dest: "heap.md", Text: "Heap"},
		{Kind: LinkMarkdown, Dest: "graph.md", Text: "Graph"},
	}
	if len(n.Links) != len(want) {
		t.Fatalf("got %d links, want %d:\n%+v", len(n.Links), len(want), n.Links)
	}
	for i := range want {
		if n.Links[i] != want[i] {
			t.Errorf("link %d = %+v, want %+v", i, n.Links[i], want[i])
		}
	}
}

func TestNoteDestination(t *testing.T) {
	tests := []struct {
		name   string
		kind   LinkKind
		raw    string
		want   string
		wantOK bool
	}{
		{"relative md", LinkMarkdown, "stack.md", "stack.md", true},
		{"anchor stripped and decoded", LinkMarkdown, "linked_lists.md#The%20Sentinel%20Pattern", "linked_lists.md", true},
		{"encoded file name", LinkMarkdown, "go%20strings.md", "go strings.md", true},
		{"query stripped", LinkMarkdown, "a.md?x=1", "a.md", true},
		{"upper case extension", LinkMarkdown, "A.MD", "A.MD", true},
		{"root relative", LinkMarkdown, "/notes/a.md", "/notes/a.md", true},
		{"bad escape kept as written", LinkMarkdown, "100%.md", "100%.md", true},
		{"http", LinkMarkdown, "http://x.org/a.md", "", false},
		{"https", LinkMarkdown, "https://go.dev", "", false},
		{"mailto", LinkMarkdown, "mailto:a@b.c", "", false},
		{"protocol relative", LinkMarkdown, "//x.org/a.md", "", false},
		{"same page anchor", LinkMarkdown, "#top", "", false},
		{"not markdown", LinkMarkdown, "image.png", "", false},
		{"empty", LinkMarkdown, "", "", false},
		{"wiki name", LinkWiki, "stack", "stack.md", true},
		{"wiki with md", LinkWiki, "stack.md", "stack.md", true},
		{"wiki heading", LinkWiki, "stack#Push", "stack.md", true},
		{"wiki dotted name", LinkWiki, "go 1.21", "go 1.21.md", true},
		{"wiki image", LinkWiki, "Pasted image 2026.png", "", false},
		{"wiki only heading", LinkWiki, "#Heading", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := NoteDestination(tt.kind, tt.raw)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("NoteDestination(%s, %q) = %q, %v; want %q, %v", tt.kind, tt.raw, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestLinksInsideTablesAndTaskLists(t *testing.T) {
	src := "# T\n\n| a | b |\n|---|---|\n| [x](x.md) | [[y]] |\n\n- [ ] [z](z.md)\n"
	n := ParseNote("t.md", []byte(src), FileMeta{})
	var got []string
	for _, l := range n.Links {
		got = append(got, l.Dest)
	}
	if want := []string{"x.md", "y.md", "z.md"}; !slices.Equal(got, want) {
		t.Errorf("links = %q, want %q", got, want)
	}
}
