package noteedit

import (
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
)

// snapshot parses files into a Snapshot.
func snapshot(files map[string]string) library.Snapshot {
	var s library.Snapshot
	for p, src := range files {
		s.Notes = append(s.Notes, library.ParseNote(p, []byte(src), library.FileMeta{}))
	}
	return s
}

// renamed builds Renames for files with each from path moved to its to.
func renamed(files map[string]string, moves ...string) Renames {
	after := map[string]string{}
	for p, src := range files {
		after[p] = src
	}
	var rs []library.Rename
	for i := 0; i < len(moves); i += 2 {
		after[moves[i+1]] = after[moves[i]]
		delete(after, moves[i])
		rs = append(rs, library.Rename{From: moves[i], To: moves[i+1]})
	}
	return NewRenames(snapshot(files), snapshot(after), rs)
}

func TestRewriteLinks(t *testing.T) {
	const target = "# Stack\n"
	tests := []struct {
		name     string
		from     string // the linking Note
		src      string
		moves    []string
		want     string
		rewrites int
	}{
		{
			name: "relative link in the same folder", from: "notes/a.md",
			src: "See [stack](stack.md).\n", moves: []string{"notes/stack.md", "notes/lifo.md"},
			want: "See [stack](lifo.md).\n", rewrites: 1,
		},
		{
			name: "across folders keeps the anchor", from: "notes/a.md",
			src: "See [s](../ds/stack.md#push) and [s](../ds/stack.md).\n", moves: []string{"ds/stack.md", "data/structures/stack.md"},
			want: "See [s](../data/structures/stack.md#push) and [s](../data/structures/stack.md).\n", rewrites: 2,
		},
		{
			name: "from a deeper folder", from: "notes/go/maps/a.md",
			src: "[s](../../stack.md)\n", moves: []string{"notes/stack.md", "notes/go/stack.md"},
			want: "[s](../stack.md)\n", rewrites: 1,
		},
		{
			name: "URL-encoded name stays encoded", from: "notes/a.md",
			src: "[s](go%20strings.md#Base%20case)\n", moves: []string{"notes/go strings.md", "notes/go runes.md"},
			want: "[s](go%20runes.md#Base%20case)\n", rewrites: 1,
		},
		{
			name: "angle brackets keep spaces", from: "notes/a.md",
			src: "[s](<go strings.md>)\n", moves: []string{"notes/go strings.md", "notes/go runes.md"},
			want: "[s](<go runes.md>)\n", rewrites: 1,
		},
		{
			name: "a space in a new name is encoded", from: "notes/a.md",
			src: "[s](stack.md)\n", moves: []string{"notes/stack.md", "notes/the stack.md"},
			want: "[s](the%20stack.md)\n", rewrites: 1,
		},
		{
			name: "rooted link stays rooted", from: "notes/a.md",
			src: "[s](/notes/stack.md)\n", moves: []string{"notes/stack.md", "ds/stack.md"},
			want: "[s](/ds/stack.md)\n", rewrites: 1,
		},
		{
			name: "dot-slash prefix kept", from: "notes/a.md",
			src: "[s](./stack.md)\n", moves: []string{"notes/stack.md", "notes/lifo.md"},
			want: "[s](./lifo.md)\n", rewrites: 1,
		},
		{
			name: "wikilink when the name changed", from: "notes/a.md",
			src: "[[stack]], [[stack|a pilha]], [[stack#Push]] and ![[stack]]\n", moves: []string{"notes/stack.md", "notes/lifo.md"},
			want: "[[lifo]], [[lifo|a pilha]], [[lifo#Push]] and ![[lifo]]\n", rewrites: 4,
		},
		{
			name: "wikilink untouched when only the folder changed", from: "notes/a.md",
			src: "[[stack]]\n", moves: []string{"notes/stack.md", "ds/stack.md"},
			want: "[[stack]]\n",
		},
		{
			name: "wikilink with a path and .md", from: "notes/a.md",
			src: "[[notes/stack.md]]\n", moves: []string{"notes/stack.md", "ds/lifo.md"},
			want: "[[ds/lifo.md]]\n", rewrites: 1,
		},
		{
			name: "code is left alone", from: "notes/a.md",
			src: "`[s](stack.md)`\n```\n[[stack]]\n```\n[s](stack.md)\n", moves: []string{"notes/stack.md", "notes/lifo.md"},
			want: "`[s](stack.md)`\n```\n[[stack]]\n```\n[s](lifo.md)\n", rewrites: 1,
		},
		{
			name: "frontmatter is left alone", from: "notes/a.md",
			src: "---\nsee: \"[s](stack.md)\"\ntags: [a]\n---\n[s](stack.md)\n", moves: []string{"notes/stack.md", "notes/lifo.md"},
			want: "---\nsee: \"[s](stack.md)\"\ntags: [a]\n---\n[s](lifo.md)\n", rewrites: 1,
		},
		{
			name: "other links and external URLs stay", from: "notes/a.md",
			src: "[x](other.md) [g](https://stack.md) [gap](missing.md)\n", moves: []string{"notes/stack.md", "notes/lifo.md"},
			want: "[x](other.md) [g](https://stack.md) [gap](missing.md)\n",
		},
		{
			name: "CRLF kept", from: "notes/a.md",
			src: "[s](stack.md)\r\nEnd\r\n", moves: []string{"notes/stack.md", "notes/lifo.md"},
			want: "[s](lifo.md)\r\nEnd\r\n", rewrites: 1,
		},
		{
			name: "bare name found anywhere stays bare", from: "a.md",
			src: "[s](stack.md)\n", moves: []string{"notes/stack.md", "notes/lifo.md"},
			want: "[s](lifo.md)\n", rewrites: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{tt.from: tt.src, "notes/other.md": "# Other\n"}
			files[tt.moves[0]] = target
			r := renamed(files, tt.moves...)
			got, rws := RewriteLinks([]byte(tt.src), tt.from, tt.from, r)
			if string(got) != tt.want {
				t.Errorf("RewriteLinks =\n%q\nwant\n%q", got, tt.want)
			}
			if len(rws) != tt.rewrites {
				t.Errorf("rewrites = %+v, want %d", rws, tt.rewrites)
			}
			// Every rewritten link lands on the moved Note.
			n := library.ParseNote(tt.from, got, library.FileMeta{})
			for _, l := range n.Links {
				if res := r.New.Resolve(tt.from, l); !res.Exists && l.Dest != "missing.md" {
					t.Errorf("link %+v is broken after the rewrite", l)
				}
			}
		})
	}
}

func TestRewriteLinksOfTheMovedNoteItself(t *testing.T) {
	files := map[string]string{
		"notes/a.md":      "[b](sub/b.md) [bare](b.md) [self](a.md#top) [[b]]\n",
		"notes/sub/b.md":  "# B\n",
		"notes/deep/x.md": "x\n",
	}
	r := renamed(files, "notes/a.md", "notes/deep/a.md")
	got, rws := RewriteLinks([]byte(files["notes/a.md"]), "notes/deep/a.md", r.OldPath("notes/deep/a.md"), r)
	if want := "[b](../sub/b.md) [bare](b.md) [self](a.md#top) [[b]]\n"; string(got) != want {
		t.Errorf("RewriteLinks = %q, want %q", got, want)
	}
	if len(rws) != 1 {
		t.Errorf("rewrites = %+v", rws)
	}
}

func TestProposeLinkUpdates(t *testing.T) {
	files := map[string]string{
		"notes/a.md":     "---\nid: a\ntags: [x]\n---\n# A\n\nSee [stack](stack.md) and [[stack]].\n",
		"notes/stack.md": "# Stack\n",
	}
	r := renamed(files, "notes/stack.md", "notes/lifo.md")
	e, ok, err := ProposeLinkUpdates("notes/a.md", []byte(files["notes/a.md"]), r, day)
	if err != nil || !ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	if e.Kind != KindUpdateLinks || !strings.Contains(e.Reason, "notes/stack.md → notes/lifo.md") || !strings.Contains(e.Reason, "2 Links") {
		t.Errorf("edit = %+v", e)
	}
	out, err := e.Patch.Apply([]byte(files["notes/a.md"]))
	if err != nil || !strings.Contains(string(out), "[stack](lifo.md) and [[lifo]]") {
		t.Errorf("applied = %q, %v", out, err)
	}
	if _, ok, _ := ProposeLinkUpdates("notes/lifo.md", []byte(target()), r, day); ok {
		t.Error("a Note without broken links needs no edit")
	}
}

func target() string { return "# Stack\n" }

func TestRelPath(t *testing.T) {
	tests := []struct{ dir, target, want string }{
		{".", "a.md", "a.md"},
		{"notes", "notes/a.md", "a.md"},
		{"notes", "a.md", "../a.md"},
		{"notes/go", "notes/ds/a.md", "../ds/a.md"},
		{".", "notes/a.md", "notes/a.md"},
		{"a/b/c", "x.md", "../../../x.md"},
	}
	for _, tt := range tests {
		if got := relPath(tt.dir, tt.target); got != tt.want {
			t.Errorf("relPath(%q, %q) = %q, want %q", tt.dir, tt.target, got, tt.want)
		}
	}
}
