package library

import (
	"os"
	"slices"
	"testing"
)

// fixture scans testdata/library from scratch.
func fixture(t *testing.T) *Library {
	t.Helper()
	res, err := Scan(os.DirFS("testdata/library"), Snapshot{})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return New(res.Snapshot)
}

func paths(ns []Note) []string {
	out := []string{}
	for _, n := range ns {
		out = append(out, n.Path)
	}
	return out
}

func TestFixtureNotesSortedByTitle(t *testing.T) {
	lib := fixture(t)
	want := []string{
		"notes/text/ascii_unicode.md", // ASCII, Unicode and UTF-8
		"notes/golang/go_data_types.md",
		"notes/golang/go_maps.md",
		"notes/golang/go strings.md",
		"notes/linked_lists.md",
		"no_frontmatter.md", // no title: sorted by path
		"notes/no_title.md",
		"notes/recursion.md",
	}
	if got := paths(lib.Notes("")); !slices.Equal(got, want) {
		t.Errorf("Notes = %q\nwant    %q", got, want)
	}
	if lib.Len() != len(want) {
		t.Errorf("Len = %d, want %d", lib.Len(), len(want))
	}
}

func TestNotesByTopic(t *testing.T) {
	lib := fixture(t)
	tests := []struct {
		topic string
		want  []string
	}{
		{"golang", []string{"notes/golang/go_data_types.md", "notes/golang/go_maps.md", "notes/golang/go strings.md"}},
		{"algorithms", []string{"notes/linked_lists.md", "notes/recursion.md"}},
		{"text", []string{"notes/golang/go strings.md"}},
		{"nope", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.topic, func(t *testing.T) {
			if got := paths(lib.Notes(tt.topic)); !slices.Equal(got, tt.want) {
				t.Errorf("Notes(%q) = %q, want %q", tt.topic, got, tt.want)
			}
		})
	}
}

func TestTopicsWithCounts(t *testing.T) {
	want := []Topic{
		{"algorithms", 2}, {"computer_theory", 3}, {"drafts", 1}, {"golang", 3}, {"text", 1},
	}
	if got := fixture(t).Topics(); !slices.Equal(got, want) {
		t.Errorf("Topics = %v, want %v", got, want)
	}
}

func TestNoteLookup(t *testing.T) {
	lib := fixture(t)
	n, ok := lib.Note("notes/recursion.md")
	if !ok || n.Title != "Recursion" || n.Type != NoteTypePractice {
		t.Errorf("Note(recursion) = %+v, %v", n, ok)
	}
	if _, ok := lib.Note("missing.md"); ok {
		t.Error("Note(missing.md) found a Note")
	}
}

func TestResolve(t *testing.T) {
	lib := fixture(t)
	tests := []struct {
		name string
		from string
		link Link
		want Resolution
	}{
		{"sibling", "notes/linked_lists.md", Link{Kind: LinkMarkdown, Dest: "recursion.md"}, Resolution{"notes/recursion.md", true}},
		{"self with anchor", "notes/linked_lists.md", Link{Kind: LinkMarkdown, Dest: "linked_lists.md"}, Resolution{"notes/linked_lists.md", true}},
		{"parent folder", "notes/golang/go_maps.md", Link{Kind: LinkMarkdown, Dest: "../recursion.md"}, Resolution{"notes/recursion.md", true}},
		{"sub folder", "notes/recursion.md", Link{Kind: LinkMarkdown, Dest: "golang/go_maps.md"}, Resolution{"notes/golang/go_maps.md", true}},
		{"root relative", "notes/golang/go_maps.md", Link{Kind: LinkMarkdown, Dest: "/notes/recursion.md"}, Resolution{"notes/recursion.md", true}},
		{"encoded name decoded", "notes/golang/go_data_types.md", Link{Kind: LinkMarkdown, Dest: "go strings.md"}, Resolution{"notes/golang/go strings.md", true}},
		{"bare name found elsewhere", "notes/linked_lists.md", Link{Kind: LinkMarkdown, Dest: "ascii_unicode.md"}, Resolution{"notes/text/ascii_unicode.md", true}},
		{"bare name gap", "notes/linked_lists.md", Link{Kind: LinkMarkdown, Dest: "stack.md"}, Resolution{"stack.md", false}},
		{"path gap", "notes/golang/go_maps.md", Link{Kind: LinkMarkdown, Dest: "sub/missing.md"}, Resolution{"notes/golang/sub/missing.md", false}},
		{"path does not fall back to basename", "notes/golang/go_maps.md", Link{Kind: LinkMarkdown, Dest: "other/recursion.md"}, Resolution{"notes/golang/other/recursion.md", false}},
		{"wiki by basename", "no_frontmatter.md", Link{Kind: LinkWiki, Dest: "go_maps.md"}, Resolution{"notes/golang/go_maps.md", true}},
		{"wiki by path", "no_frontmatter.md", Link{Kind: LinkWiki, Dest: "notes/golang/go_maps.md"}, Resolution{"notes/golang/go_maps.md", true}},
		{"wiki partial path falls back to basename", "no_frontmatter.md", Link{Kind: LinkWiki, Dest: "golang/go_maps.md"}, Resolution{"notes/golang/go_maps.md", true}},
		{"wiki gap", "notes/recursion.md", Link{Kind: LinkWiki, Dest: "functional_programming.md"}, Resolution{"functional_programming.md", false}},
		{"wiki path gap", "notes/recursion.md", Link{Kind: LinkWiki, Dest: "fp/monads.md"}, Resolution{"fp/monads.md", false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lib.Resolve(tt.from, tt.link); got != tt.want {
				t.Errorf("Resolve(%s, %+v) = %+v, want %+v", tt.from, tt.link, got, tt.want)
			}
		})
	}
}

func TestResolvePrefersShortestPathOnDuplicateNames(t *testing.T) {
	lib := New(Snapshot{Notes: []Note{{Path: "a/b/x.md"}, {Path: "z/x.md"}, {Path: "y/x.md"}}})
	got := lib.Resolve("n.md", Link{Kind: LinkWiki, Dest: "x.md"})
	if got != (Resolution{"y/x.md", true}) {
		t.Errorf("Resolve = %+v, want y/x.md", got)
	}
}

func TestKnowledgeGapsAggregatedByTarget(t *testing.T) {
	lib := fixture(t)
	want := []KnowledgeGap{
		{Target: "stack.md", Sources: []string{"no_frontmatter.md", "notes/linked_lists.md", "notes/recursion.md"}},
		{Target: "array.md", Sources: []string{"notes/linked_lists.md"}},
		{Target: "functional_programming.md", Sources: []string{"notes/recursion.md"}},
		{Target: "go_interfaces.md", Sources: []string{"notes/golang/go_data_types.md"}},
		{Target: "iteration.md", Sources: []string{"notes/recursion.md"}},
	}
	got := lib.KnowledgeGaps()
	if len(got) != len(want) {
		t.Fatalf("KnowledgeGaps = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].Target != want[i].Target || !slices.Equal(got[i].Sources, want[i].Sources) {
			t.Errorf("gap %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	g, ok := lib.KnowledgeGap("stack.md")
	if !ok || len(g.Sources) != 3 {
		t.Errorf("KnowledgeGap(stack.md) = %+v, %v", g, ok)
	}
	if _, ok := lib.KnowledgeGap("recursion.md"); ok {
		t.Error("an existing Note is not a Knowledge Gap")
	}
}

func TestLinksOutsideTheLibraryAreNotGaps(t *testing.T) {
	lib := New(Snapshot{Notes: []Note{{Path: "a.md", Links: []Link{{Kind: LinkMarkdown, Dest: "../outside/x.md"}}}}})
	if gaps := lib.KnowledgeGaps(); len(gaps) != 0 {
		t.Errorf("KnowledgeGaps = %+v, want none", gaps)
	}
}

func TestFixtureTypedLinks(t *testing.T) {
	n, _ := fixture(t).Note("notes/recursion.md")
	got := map[string]LinkType{}
	for _, l := range n.Links {
		if l.Type != LinkUntyped {
			got[l.Dest] = l.Type
		}
	}
	want := map[string]LinkType{
		"stack.md": LinkDependsOn, "iteration.md": LinkContrasts,
		"linked_lists.md": LinkExpands, "functional_programming.md": LinkExampleOf,
	}
	if len(got) != len(want) {
		t.Fatalf("typed links = %v, want %v", got, want)
	}
	for dest, typ := range want {
		if got[dest] != typ {
			t.Errorf("%s: type %q, want %q", dest, got[dest], typ)
		}
	}
	for _, l := range n.Links {
		if l.Dest == "ghost.md" {
			t.Error("a link inside a code block was extracted")
		}
	}
}

func TestWarningsMostSevereFirst(t *testing.T) {
	got := fixture(t).Warnings()
	type key struct {
		path string
		code WarningCode
	}
	want := []key{
		{"no_frontmatter.md", WarnMissingTopics},
		{"no_frontmatter.md", WarnMissingTitle},
		{"notes/no_title.md", WarnMissingTitle},
		{"notes/golang/go_maps.md", WarnMissingID},
		{"no_frontmatter.md", WarnMissingID},
		{"notes/no_title.md", WarnUnknownType},
	}
	gotKeys := []key{}
	for _, w := range got {
		gotKeys = append(gotKeys, key{w.Path, w.Code})
	}
	if !slices.Equal(gotKeys, want) {
		t.Errorf("Warnings = %v\nwant       %v", gotKeys, want)
	}
	if got[0].Title != "no_frontmatter.md" {
		t.Errorf("a Note without title is labeled by its path, got %q", got[0].Title)
	}
}

func TestEmptyLibrary(t *testing.T) {
	res, err := Scan(os.DirFS("testdata/empty"), Snapshot{})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	lib := New(res.Snapshot)
	if lib.Len() != 0 || len(lib.Topics()) != 0 || len(lib.KnowledgeGaps()) != 0 || len(lib.Warnings()) != 0 {
		t.Errorf("empty Library is not empty: %d notes", lib.Len())
	}
	if !res.Diff.Empty() {
		t.Errorf("Diff = %+v, want empty", res.Diff)
	}
}

func TestDuplicateIDsWarnEveryNote(t *testing.T) {
	snap := Snapshot{Notes: []Note{
		{Path: "c.md", ID: "dup", Title: "C"},
		{Path: "a.md", ID: "dup", Title: "A"},
		{Path: "b.md", ID: "dup", Title: "B"},
		{Path: "own.md", ID: "own", Title: "Own"},
		{Path: "none1.md", Title: "None 1"},
		{Path: "none2.md", Title: "None 2"},
	}}
	lib := New(snap)

	want := map[string]string{"a.md": "b.md, c.md", "b.md": "a.md, c.md", "c.md": "a.md, b.md"}
	got := map[string]string{}
	for _, w := range lib.Warnings() {
		if w.Code != WarnDuplicateID {
			continue
		}
		if w.Severity != SeverityWarning {
			t.Errorf("%s: severity %q, want required (%q)", w.Path, w.Severity, SeverityWarning)
		}
		got[w.Path] = w.Detail
	}
	if len(got) != len(want) {
		t.Errorf("duplicate-id warnings on %v, want %v", got, want)
	}
	for p, others := range want {
		if got[p] != others {
			t.Errorf("%s: Detail = %q, want %q", p, got[p], others)
		}
		n, _ := lib.Note(p)
		if !slices.ContainsFunc(n.Warnings, func(w Warning) bool { return w.Code == WarnDuplicateID }) {
			t.Errorf("%s: the reader's Note has no duplicate-id warning", p)
		}
	}
	for _, n := range snap.Notes {
		if len(n.Warnings) != 0 {
			t.Errorf("New changed the Snapshot: %s has %v", n.Path, n.Warnings)
		}
	}
}
