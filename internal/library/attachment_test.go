package library

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

func TestAttachmentType(t *testing.T) {
	tests := []struct {
		path  string
		want  string
		ok    bool
		image bool
	}{
		{"a/pic.png", "image/png", true, true},
		{"PIC.JPG", "image/jpeg", true, true},
		{"x.jpeg", "image/jpeg", true, true},
		{"x.gif", "image/gif", true, true},
		{"x.webp", "image/webp", true, true},
		{"x.svg", "image/svg+xml", true, true},
		{"doc.pdf", "application/pdf", true, false},
		{"note.md", "", false, false},
		{"script.js", "", false, false},
		{"page.html", "", false, false},
		{"noext", "", false, false},
	}
	for _, tt := range tests {
		got, ok := AttachmentType(tt.path)
		if got != tt.want || ok != tt.ok {
			t.Errorf("AttachmentType(%q) = %q, %v; want %q, %v", tt.path, got, ok, tt.want, tt.ok)
		}
		if IsImage(tt.path) != tt.image {
			t.Errorf("IsImage(%q) = %v, want %v", tt.path, !tt.image, tt.image)
		}
	}
}

func TestHidden(t *testing.T) {
	tests := map[string]bool{
		"a.png":                  false,
		"img/a.png":              false,
		".":                      false,
		"a.b/c.png":              false,
		".obsidian/x.png":        true,
		".alexandria/events.png": true,
		"sub/.git/x.png":         true,
		"sub/.hidden.png":        true,
	}
	for p, want := range tests {
		if got := Hidden(p); got != want {
			t.Errorf("Hidden(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestScanListsAttachments(t *testing.T) {
	fsys := fstest.MapFS{
		"a.md":              file(note("a", "A"), t0),
		"img/p.png":         file("png", t0),
		"img/P2.JPG":        file("jpg", t0),
		"docs/spec.pdf":     file("pdf", t0),
		"img/.hidden.png":   file("png", t0),
		".obsidian/x.png":   file("png", t0),
		"script.js":         file("js", t0),
		"notes.txt":         file("txt", t0),
		"img/diagram.excal": file("x", t0),
	}
	res := mustScan(t, fsys, Snapshot{})
	want := []string{"docs/spec.pdf", "img/P2.JPG", "img/p.png"}
	if !slices.Equal(res.Snapshot.Attachments, want) {
		t.Errorf("Attachments = %q, want %q", res.Snapshot.Attachments, want)
	}
	assertDiff(t, res.Diff, Diff{Added: []string{"a.md"}})
}

func TestResolveAttachment(t *testing.T) {
	lib := New(Snapshot{
		Notes:       []Note{{Path: "notes/a.md"}},
		Attachments: []string{"notes/img/p.png", "assets/p.png", "assets/deep/p.png", "x.png", "docs/spec.pdf"},
	})
	tests := []struct {
		name string
		kind LinkKind
		dest string
		want string
		ok   bool
	}{
		{"relative to the Note", LinkMarkdown, "img/p.png", "notes/img/p.png", true},
		{"up a folder", LinkMarkdown, "../docs/spec.pdf", "docs/spec.pdf", true},
		{"from the Library root", LinkMarkdown, "/assets/p.png", "assets/p.png", true},
		{"bare name falls back to the shortest path", LinkMarkdown, "p.png", "assets/p.png", true},
		{"missing path with a folder", LinkMarkdown, "img/none.png", "", false},
		{"escaping the root", LinkMarkdown, "../../x.png", "", false},
		{"embed by name", LinkWiki, "spec.pdf", "docs/spec.pdf", true},
		{"embed by path", LinkWiki, "assets/deep/p.png", "assets/deep/p.png", true},
		{"embed by name, shortest", LinkWiki, "p.png", "assets/p.png", true},
		{"missing embed", LinkWiki, "none.png", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := lib.ResolveAttachment("notes/a.md", tt.kind, tt.dest)
			if got != tt.want || ok != tt.ok {
				t.Errorf("ResolveAttachment(%q) = %q, %v; want %q, %v", tt.dest, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestIsEmbed(t *testing.T) {
	src := []byte("![[a.png]] [[b]]")
	doc := markdown.Parser().Parse(text.NewReader(src))
	var embeds []bool
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if l, ok := n.(*ast.Link); ok && entering {
			embeds = append(embeds, IsEmbed(l))
		}
		return ast.WalkContinue, nil
	})
	if !slices.Equal(embeds, []bool{true, false}) {
		t.Errorf("IsEmbed = %v, want [true false]", embeds)
	}
}
