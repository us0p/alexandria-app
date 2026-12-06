package library_test

import (
	"reflect"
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
		{"child of an ignored folder is dropped", []string{"a/b", "a", "a/b/c"}, []string{"a"}},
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

func TestInIgnoredFolder(t *testing.T) {
	tests := []struct {
		name    string
		ignored []string
		note    string
		want    bool
	}{
		{"no folders ignored", nil, "a/b.md", false},
		{"direct child", []string{"clippings"}, "clippings/x.md", true},
		{"nested at any depth", []string{"clippings"}, "clippings/2026/jan/x.md", true},
		{"the folder is a nested one", []string{"notes/refs"}, "notes/refs/x.md", true},
		{"a sibling folder is not ignored", []string{"notes/refs"}, "notes/other/x.md", false},
		{"matches whole segments only", []string{"refs"}, "refs2/x.md", false},
		{"a Note named like the folder", []string{"refs"}, "refs.md", false},
		{"a Note in the root", []string{"refs"}, "x.md", false},
		{"the same name deeper down is not ignored", []string{"refs"}, "notes/refs/x.md", false},
		{"moved into an ignored folder", []string{"clippings"}, "clippings/x.md", true},
		{"moved out of an ignored folder", []string{"clippings"}, "notes/x.md", false},
		{"renamed folder no longer matches", []string{"clippings"}, "clips/x.md", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := library.InIgnoredFolder(tt.ignored, tt.note); got != tt.want {
				t.Errorf("InIgnoredFolder(%q, %q) = %v, want %v", tt.ignored, tt.note, got, tt.want)
			}
		})
	}
}

func TestFolderTree(t *testing.T) {
	notes := []string{"a/1.md", "a/x/2.md", "a/x/3.md", "a-b/4.md", "root.md", "z/y/5.md"}
	tests := []struct {
		name    string
		ignored []string
		want    []library.FolderNode
	}{
		{"nothing ignored", nil, []library.FolderNode{
			{Path: "a", Name: "a", Depth: 0, Notes: 3},
			{Path: "a/x", Name: "x", Depth: 1, Notes: 2},
			{Path: "a-b", Name: "a-b", Depth: 0, Notes: 1},
			{Path: "z", Name: "z", Depth: 0, Notes: 1},
			{Path: "z/y", Name: "y", Depth: 1, Notes: 1},
		}},
		{"a parent ignores its children", []string{"a"}, []library.FolderNode{
			{Path: "a", Name: "a", Depth: 0, Notes: 3, Own: true, Ignored: true},
			{Path: "a/x", Name: "x", Depth: 1, Notes: 2, Ignored: true, Inherited: true},
			{Path: "a-b", Name: "a-b", Depth: 0, Notes: 1},
			{Path: "z", Name: "z", Depth: 0, Notes: 1},
			{Path: "z/y", Name: "y", Depth: 1, Notes: 1},
		}},
		{"a child alone", []string{"z/y"}, []library.FolderNode{
			{Path: "a", Name: "a", Depth: 0, Notes: 3},
			{Path: "a/x", Name: "x", Depth: 1, Notes: 2},
			{Path: "a-b", Name: "a-b", Depth: 0, Notes: 1},
			{Path: "z", Name: "z", Depth: 0, Notes: 1},
			{Path: "z/y", Name: "y", Depth: 1, Notes: 1, Own: true, Ignored: true},
		}},
		{"a folder with no Note left stays listed", []string{"gone/old"}, []library.FolderNode{
			{Path: "a", Name: "a", Depth: 0, Notes: 3},
			{Path: "a/x", Name: "x", Depth: 1, Notes: 2},
			{Path: "a-b", Name: "a-b", Depth: 0, Notes: 1},
			{Path: "gone", Name: "gone", Depth: 0},
			{Path: "gone/old", Name: "old", Depth: 1, Own: true, Ignored: true},
			{Path: "z", Name: "z", Depth: 0, Notes: 1},
			{Path: "z/y", Name: "y", Depth: 1, Notes: 1},
		}},
		{"both a parent and its child listed", []string{"a", "a/x"}, []library.FolderNode{
			{Path: "a", Name: "a", Depth: 0, Notes: 3, Own: true, Ignored: true},
			{Path: "a/x", Name: "x", Depth: 1, Notes: 2, Own: true, Ignored: true, Inherited: true},
			{Path: "a-b", Name: "a-b", Depth: 0, Notes: 1},
			{Path: "z", Name: "z", Depth: 0, Notes: 1},
			{Path: "z/y", Name: "y", Depth: 1, Notes: 1},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := library.FolderTree(notes, tt.ignored); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("FolderTree = %+v\nwant %+v", got, tt.want)
			}
		})
	}
	if got := library.FolderTree([]string{"root.md"}, nil); len(got) != 0 {
		t.Errorf("a Library with no folders = %+v", got)
	}
}
