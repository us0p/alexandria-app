package web

import (
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
)

func TestRenderNote(t *testing.T) {
	lib := library.New(library.Snapshot{Notes: []library.Note{{Path: "notes/a.md"}, {Path: "notes/sub/b c.md"}}})
	tests := []struct {
		name    string
		body    string
		want    []string
		notWant []string
	}{
		{
			name: "relative link with anchor and encoded name",
			body: "[b](sub/b%20c.md#Some%20Heading)",
			want: []string{`<a href="/notes?path=notes%2Fsub%2Fb+c.md" class="c-reader__link">b</a>`},
		},
		{
			name: "wikilink with alias",
			body: "[[b c|alias]]",
			want: []string{`<a href="/notes?path=notes%2Fsub%2Fb+c.md" class="c-reader__link">alias</a>`},
		},
		{
			name: "Knowledge Gap",
			body: "[x](missing/x.md) [[y]]",
			want: []string{
				`href="/gaps?target=notes%2Fmissing%2Fx.md" class="c-reader__link c-reader__link--gap"`,
				`href="/gaps?target=y.md" class="c-reader__link c-reader__link--gap"`,
			},
		},
		{
			name:    "attachment wikilink is plain text",
			body:    "![[diagram.png]] and [[notes.pdf]]",
			want:    []string{"<p>diagram.png and notes.pdf</p>"},
			notWant: []string{"<a "},
		},
		{
			name: "embedded Note is a link",
			body: "![[b c]]",
			want: []string{`<a href="/notes?path=notes%2Fsub%2Fb+c.md" class="c-reader__link">b c</a>`},
		},
		{
			name: "external and mail links open outside",
			body: "[go](https://go.dev) [me](mailto:a@b.c)",
			want: []string{`href="https://go.dev" target="_blank"`, `href="mailto:a@b.c" target="_blank"`},
		},
		{
			name:    "same page anchor and images are untouched",
			body:    "[top](#top) ![pic](img/p.png)",
			want:    []string{`<a href="#top">top</a>`, `<img src="img/p.png" alt="pic">`},
			notWant: []string{"c-reader__link"},
		},
		{
			name:    "raw HTML and javascript URLs are dropped",
			body:    "<div onclick=\"x()\">hi</div>\n\n[x](javascript:alert(1))",
			want:    []string{"<!-- raw HTML omitted -->", `<a href="">x</a>`},
			notWant: []string{"onclick", "javascript:"},
		},
		{
			name: "GFM tables",
			body: "| a |\n|---|\n| [[a]] |",
			want: []string{"<table>", `href="/notes?path=notes%2Fa.md"`},
		},
	}
	r := newNoteRenderer()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			html, err := r.Render(lib, library.Note{Path: "notes/a.md", Body: tt.body})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			got := string(html)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in\n%s", w, got)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(got, w) {
					t.Errorf("unexpected %q in\n%s", w, got)
				}
			}
		})
	}
}
