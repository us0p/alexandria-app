package web

import (
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
)

func TestRenderNote(t *testing.T) {
	lib := library.New(library.Snapshot{
		Notes:       []library.Note{{Path: "notes/a.md"}, {Path: "notes/sub/b c.md"}},
		Attachments: []string{"assets/diagram.png", "notes/img/p.png", "docs/spec.pdf", "assets/go map.png"},
	})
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
			name: "embedded image becomes an image from the Library",
			body: "![[diagram.png]] ![[go map.png|a map]]",
			want: []string{
				`<img src="/library/files/assets/diagram.png" alt="diagram.png">`,
				`<img src="/library/files/assets/go%20map.png" alt="a map">`,
			},
			notWant: []string{"<a ", "data-embed", "data-wikilink"},
		},
		{
			name:    "wikilink to a PDF or image is a link to the file",
			body:    "[[spec.pdf]] and [[diagram.png|the diagram]] and ![[spec.pdf]]",
			want:    []string{`<a href="/library/files/docs/spec.pdf" class="c-reader__link">spec.pdf</a>`, `<a href="/library/files/assets/diagram.png" class="c-reader__link">the diagram</a>`},
			notWant: []string{"<img"},
		},
		{
			name:    "missing or unsupported attachment is plain text",
			body:    "![[gone.png]] and [[song.mp3]]",
			want:    []string{"<p>gone.png and song.mp3</p>"},
			notWant: []string{"<a ", "<img"},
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
			name:    "same page anchor is untouched",
			body:    "[top](#top)",
			want:    []string{`<a href="#top">top</a>`},
			notWant: []string{"c-reader__link"},
		},
		{
			name: "relative images point at the files route",
			body: "![pic](img/p.png) ![up](../docs/spec.pdf) ![root](/assets/diagram.png) ![new](img/new%20one.png?v=1#x)",
			want: []string{
				`<img src="/library/files/notes/img/p.png" alt="pic">`,
				`<img src="/library/files/docs/spec.pdf" alt="up">`,
				`<img src="/library/files/assets/diagram.png" alt="root">`,
				`<img src="/library/files/notes/img/new%20one.png" alt="new">`,
			},
		},
		{
			name: "external, escaping and unsupported images are untouched",
			body: "![web](https://x.org/a.png) ![out](../../a.png) ![page](img/a.html) ![proto](//x.org/a.png)",
			want: []string{
				`<img src="https://x.org/a.png" alt="web">`,
				`<img src="../../a.png" alt="out">`,
				`<img src="img/a.html" alt="page">`,
				`<img src="//x.org/a.png" alt="proto">`,
			},
			notWant: []string{"/library/files/"},
		},
		{
			name: "Markdown link to a PDF opens the file",
			body: "[the spec](../docs/spec.pdf)",
			want: []string{`<a href="/library/files/docs/spec.pdf" class="c-reader__link">the spec</a>`},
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
