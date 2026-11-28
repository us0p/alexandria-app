package noteedit

import (
	"errors"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/library"
)

var day = time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)

func TestNewID(t *testing.T) {
	tests := []struct {
		path, created string
		taken         map[string]bool
		want          string
	}{
		{"notes/recursion.md", "", nil, "20261128-recursion"},
		{"notes/recursion.md", "2026-01-30", nil, "20260130-recursion"},
		{"notes/recursion.md", "draft", nil, "20261128-recursion"},
		{"notes/golang/go strings.md", "", nil, "20261128-go_strings"},
		{"curso.dev.md", "", nil, "20261128-curso_dev"},
		{"Ação Rápida.md", "", nil, "20261128-ação_rápida"},
		{"!!!.md", "", nil, "20261128-note"},
		{"a.md", "", map[string]bool{"20261128-a": true, "20261128-a-2": true}, "20261128-a-3"},
	}
	for _, tt := range tests {
		if got := NewID(tt.path, tt.created, day, tt.taken); got != tt.want {
			t.Errorf("NewID(%q, %q) = %q, want %q", tt.path, tt.created, got, tt.want)
		}
	}
}

func TestAddID(t *testing.T) {
	tests := []struct {
		name, src, want string
	}{
		{
			name: "no frontmatter",
			src:  "# Title\n\nBody.\n",
			want: "---\nid: x-1\n---\n# Title\n\nBody.\n",
		},
		{
			name: "existing frontmatter",
			src:  "---\ntags: [a]\ntype: concept\n---\n# Title\n",
			want: "---\nid: x-1\ntags: [a]\ntype: concept\n---\n# Title\n",
		},
		{
			name: "empty id key is filled",
			src:  "---\ntags: [a]\nid:\n---\n# T\n",
			want: "---\ntags: [a]\nid: x-1\n---\n# T\n",
		},
		{
			name: "CRLF line endings",
			src:  "---\r\ntags: [a]\r\n---\r\n# T\r\n",
			want: "---\r\nid: x-1\r\ntags: [a]\r\n---\r\n# T\r\n",
		},
		{
			name: "CRLF without frontmatter",
			src:  "# T\r\nBody\r\n",
			want: "---\r\nid: x-1\r\n---\r\n# T\r\nBody\r\n",
		},
		{
			name: "BOM with frontmatter",
			src:  bom + "---\ntags: [a]\n---\n# T\n",
			want: bom + "---\nid: x-1\ntags: [a]\n---\n# T\n",
		},
		{
			name: "BOM without frontmatter",
			src:  bom + "# T\n",
			want: bom + "---\nid: x-1\n---\n# T\n",
		},
		{
			name: "no final newline",
			src:  "# T",
			want: "---\nid: x-1\n---\n# T",
		},
		{
			name: "blank lines and trailing spaces in the frontmatter stay",
			src:  "---  \n\nexcalidraw-plugin: parsed\ntags: [excalidraw]\n\n---\nbody\n",
			want: "---  \nid: x-1\n\nexcalidraw-plugin: parsed\ntags: [excalidraw]\n\n---\nbody\n",
		},
		{
			name: "an unclosed opening line is not frontmatter",
			src:  "---\nnot closed\n",
			want: "---\nid: x-1\n---\n---\nnot closed\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := AddID([]byte(tt.src), "x-1")
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("AddID =\n%q\nwant\n%q", got, tt.want)
			}
			if n := library.ParseNote("n.md", got, library.FileMeta{}); n.ID != "x-1" {
				t.Errorf("the Scan reads id %q", n.ID)
			}
		})
	}
}

func TestAddIDRefusesExistingID(t *testing.T) {
	if _, err := AddID([]byte("---\nid: abc\n---\n"), "x"); !errors.Is(err, ErrHasID) {
		t.Errorf("err = %v", err)
	}
}

func TestProposeAddID(t *testing.T) {
	src := []byte("---\r\ntags: [go]\r\n---\r\n# Go maps\r\n\r\nA map.\r\n")
	e, err := ProposeAddID("notes/go_maps.md", src, "20261128-go_maps", day)
	if err != nil {
		t.Fatal(err)
	}
	if e.Kind != KindAddID || e.Path != "notes/go_maps.md" || e.ID == "" || e.Patch.From != Hash(src) {
		t.Fatalf("edit = %+v", e)
	}
	out, err := e.Patch.Apply(src)
	if err != nil {
		t.Fatal(err)
	}
	if want := "---\r\nid: 20261128-go_maps\r\ntags: [go]\r\n---\r\n# Go maps\r\n\r\nA map.\r\n"; string(out) != want {
		t.Errorf("applied = %q", out)
	}
	if removed, added := e.Patch.Stats(); removed != 0 || added != 1 {
		t.Errorf("stats = -%d +%d", removed, added)
	}

	if _, err := ProposeAddID("a.md", []byte("---\nid: a\n---\n"), "x", day); !errors.Is(err, ErrHasID) {
		t.Errorf("note with an id: err = %v", err)
	}
	if _, err := ProposeAddID("a.md", []byte("---\ntags: [a\n---\n"), "x", day); !errors.Is(err, ErrInvalidFrontmatter) {
		t.Errorf("invalid frontmatter: err = %v", err)
	}
}
