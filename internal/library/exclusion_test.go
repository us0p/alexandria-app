package library_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
)

func TestNormalizeFolders(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"nothing", nil, nil},
		{"sorted and deduplicated", []string{"b", "a", "b"}, []string{"a", "b"}},
		{"cleaned", []string{" a/b/ ", "./c", "d//e", `f\g`}, []string{"a/b", "c", "d/e", "f/g"}},
		{"root and escapes dropped", []string{"", ".", "/", "..", "../x", "ok"}, []string{"ok"}},
		{"child of a listed folder is dropped", []string{"a/b", "a", "a/b/c"}, []string{"a"}},
		{"a sibling with the same prefix stays", []string{"a", "a-b", "ab/c"}, []string{"a", "a-b", "ab/c"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := library.NormalizeFolders(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("NormalizeFolders(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestRulesFromFolders(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want string
	}{
		{"none", nil, ""},
		{"one line per folder, anchored", []string{"clippings", "notes/refs"}, "/clippings/\n/notes/refs/"},
		{"child dropped", []string{"a", "a/b"}, "/a/"},
		{"special characters escaped", []string{"a*b", "c[1]"}, "/a\\*b/\n/c\\[1]/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := library.RulesFromFolders(tt.in)
			if got != tt.want {
				t.Fatalf("RulesFromFolders(%q) = %q, want %q", tt.in, got, tt.want)
			}
			// The text must exclude the same Notes the folders did.
			rs, problems := library.ParseRules(got)
			if len(problems) != 0 {
				t.Fatalf("problems: %+v", problems)
			}
			for _, f := range library.NormalizeFolders(tt.in) {
				if !rs.Excludes(f + "/x.md") {
					t.Errorf("a Note in %q is not excluded by %q", f, got)
				}
			}
		})
	}
}

func TestFolderRulesMatchLikeIgnoredFolders(t *testing.T) {
	rs, _ := library.ParseRules(library.RulesFromFolders([]string{"clippings", "notes/refs"}))
	tests := []struct {
		note string
		want bool
	}{
		{"clippings/x.md", true},
		{"clippings/2026/jan/x.md", true},
		{"notes/refs/x.md", true},
		{"notes/other/x.md", false},
		{"clippings2/x.md", false},
		{"clippings.md", false},
		{"x.md", false},
		{"notes/clippings/x.md", false},
	}
	for _, tt := range tests {
		if got := rs.Excludes(tt.note); got != tt.want {
			t.Errorf("Excludes(%q) = %v, want %v", tt.note, got, tt.want)
		}
	}
}

func TestRuleMatching(t *testing.T) {
	type probe struct {
		path  string
		isDir bool
		want  bool
	}
	f := func(p string, want bool) probe { return probe{p, false, want} }
	d := func(p string, want bool) probe { return probe{p, true, want} }
	tests := []struct {
		name   string
		rules  string
		probes []probe
	}{
		{"empty text", "", []probe{f("a.md", false), f("a/b.md", false)}},
		{"comments and blank lines", "# a.md\n\n   \n#b.md", []probe{f("a.md", false), f("b.md", false), f("#b.md", false)}},
		{"escaped hash", `\#a.md`, []probe{f("#a.md", true), f("a.md", false)}},
		{"escaped bang", `\!a.md`, []probe{f("!a.md", true)}},
		{"dir slash matches folders only", "build/", []probe{d("build", true), f("build", false), f("build/a.md", true), f("x/build/a.md", true), d("x/build", true)}},
		{"leading slash anchors", "/build", []probe{f("build", true), f("build/a.md", true), f("x/build/a.md", false), f("x/build", false)}},
		{"leading slash and dir", "/notes/", []probe{f("notes/a.md", true), f("a/notes/b.md", false)}},
		{"no slash matches at any depth", "draft.md", []probe{f("draft.md", true), f("a/draft.md", true), f("a/b/draft.md", true), f("a/draft.md.bak", false), f("mydraft.md", false)}},
		{"inner slash anchors", "a/b.md", []probe{f("a/b.md", true), f("x/a/b.md", false)}},
		{"star", "*.excalidraw.md", []probe{f("a.excalidraw.md", true), f("x/y/a.excalidraw.md", true), f("a.md", false)}},
		{"star does not cross slashes", "/a/*.md", []probe{f("a/x.md", true), f("a/b/x.md", false)}},
		{"question mark", "/n?te.md", []probe{f("note.md", true), f("nte.md", false), f("noote.md", false), f("n/te.md", false)}},
		{"class", "/[ab].md", []probe{f("a.md", true), f("b.md", true), f("c.md", false)}},
		{"negated class", "/[!ab].md", []probe{f("a.md", false), f("c.md", true)}},
		{"double star prefix", "**/x.md", []probe{f("x.md", true), f("a/x.md", true), f("a/b/x.md", true)}},
		{"double star suffix matches inside", "a/**", []probe{f("a/x.md", true), f("a/b/x.md", true), d("a", false), f("b/a/x.md", false)}},
		{"double star in the middle", "a/**/z.md", []probe{f("a/z.md", true), f("a/b/z.md", true), f("a/b/c/z.md", true), f("b/z.md", false)}},
		{"negation includes a file again", "*.md\n!keep.md", []probe{f("a.md", true), f("keep.md", false), f("x/keep.md", false)}},
		{"later rule wins", "!keep.md\n*.md", []probe{f("keep.md", true)}},
		{"excluded, included, excluded again", "*.md\n!keep.md\nkeep.md", []probe{f("keep.md", true)}},
		{"negation cannot reach inside an excluded folder", "docs/\n!docs/keep.md", []probe{f("docs/keep.md", true), f("docs/a.md", true)}},
		{"negating the folder includes it, then a file is excluded", "docs/\n!docs/\ndocs/a.md", []probe{f("docs/a.md", true), f("docs/b.md", false)}},
		{"include a folder's file by excluding its contents", "docs/*\n!docs/keep.md", []probe{f("docs/keep.md", false), f("docs/a.md", true)}},
		{"trailing spaces ignored", "a.md   ", []probe{f("a.md", true)}},
		{"escaped trailing space kept", `a.md\ `, []probe{f("a.md ", true), f("a.md", false)}},
		{"windows line endings", "a.md\r\nb.md\r\n", []probe{f("a.md", true), f("b.md", true)}},
		{"folder name with a dot", "/.obsidian/", []probe{f(".obsidian/x.md", true)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs, problems := library.ParseRules(tt.rules)
			if len(problems) != 0 {
				t.Fatalf("problems: %+v", problems)
			}
			for _, p := range tt.probes {
				if got, _ := rs.Match(p.path, p.isDir); got != p.want {
					t.Errorf("Match(%q, dir=%v) = %v, want %v\nrules:\n%s", p.path, p.isDir, got, p.want, tt.rules)
				}
			}
		})
	}
}

func TestMatchReportsTheRuleLine(t *testing.T) {
	rs, _ := library.ParseRules("# comment\n\n/clippings/\n*.excalidraw.md\n!/keep.excalidraw.md\n")
	tests := []struct {
		path     string
		isDir    bool
		excluded bool
		line     int
	}{
		{"clippings/a/b.md", false, true, 3},
		{"clippings", true, true, 3},
		{"x/a.excalidraw.md", false, true, 4},
		{"keep.excalidraw.md", false, false, 0},
		{"plain.md", false, false, 0},
	}
	for _, tt := range tests {
		ex, line := rs.Match(tt.path, tt.isDir)
		if ex != tt.excluded || line != tt.line {
			t.Errorf("Match(%q) = %v, line %d; want %v, line %d", tt.path, ex, line, tt.excluded, tt.line)
		}
	}
}

func TestNilRulesExcludeNothing(t *testing.T) {
	var rs *library.Rules
	if rs.Excludes("a.md") {
		t.Error("nil rules exclude a Note")
	}
	if ex, _ := (&library.Rules{}).Match("", true); ex {
		t.Error("the root is excluded")
	}
}

func TestParseRulesReportsInvalidLines(t *testing.T) {
	text := "ok.md\n[unclosed\n\n/\n!\nfine/\na//b\n"
	rs, problems := library.ParseRules(text)
	var lines []int
	for _, p := range problems {
		lines = append(lines, p.Line)
		if p.Text == "" || p.Reason == "" {
			t.Errorf("problem without text or reason: %+v", p)
		}
	}
	if want := []int{2, 4, 5, 7}; !reflect.DeepEqual(lines, want) {
		t.Errorf("invalid lines = %v, want %v (%+v)", lines, want, problems)
	}
	if !rs.Excludes("ok.md") || !rs.Excludes("fine/x.md") {
		t.Error("valid lines must still apply")
	}
	if len(library.ValidateRules("a\nb/\n**/c")) != 0 {
		t.Error("valid text reported as invalid")
	}
	err := &library.InvalidRulesError{Problems: problems}
	if !strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), "line 7") {
		t.Errorf("error = %q", err)
	}
}

func TestTree(t *testing.T) {
	notes := []string{"a/1.md", "a/x/2.md", "a-b/4.md", "root.md"}
	rs, _ := library.ParseRules("# c\n/a/\n!/a/x/\nroot.md")
	want := []library.TreeEntry{
		{Path: "a", Name: "a", IsDir: true, Notes: 2, Excluded: true, Line: 2},
		{Path: "a/1.md", Name: "1.md", Depth: 1, Notes: 1, Excluded: true, Line: 2},
		{Path: "a/x", Name: "x", Depth: 1, IsDir: true, Notes: 1, Excluded: true, Line: 2},
		{Path: "a/x/2.md", Name: "2.md", Depth: 2, Notes: 1, Excluded: true, Line: 2},
		{Path: "a-b", Name: "a-b", IsDir: true, Notes: 1},
		{Path: "a-b/4.md", Name: "4.md", Depth: 1, Notes: 1},
		{Path: "root.md", Name: "root.md", Notes: 1, Excluded: true, Line: 4},
	}
	if got := library.Tree(notes, rs); !reflect.DeepEqual(got, want) {
		t.Errorf("Tree = %+v\nwant %+v", got, want)
	}
	if got := library.Tree(nil, nil); len(got) != 0 {
		t.Errorf("an empty Library = %+v", got)
	}
}
