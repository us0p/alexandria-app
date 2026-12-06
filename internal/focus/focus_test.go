package focus_test

import (
	"slices"
	"testing"

	"github.com/us0p/alexandria-app/internal/focus"
)

func TestNormalizeTidiesAndEqualIgnoresOrder(t *testing.T) {
	f := focus.Focus{Topics: []string{" go ", "go", "", "db"}, Notes: []string{"b.md", "a.md", "b.md"}}.Normalize()
	if !slices.Equal(f.Topics, []string{"db", "go"}) || !slices.Equal(f.Notes, []string{"a.md", "b.md"}) {
		t.Errorf("Normalize = %+v", f)
	}
	if !(focus.Focus{Topics: []string{"go", "db"}}).Equal(focus.Focus{Topics: []string{"db", "go", "go"}}) {
		t.Error("the same set in another order is not equal")
	}
	if !(focus.Focus{Topics: []string{" "}}).Normalize().Empty() {
		t.Error("blanks are not a Focus")
	}
}

func TestCoversTopicNoteAndEmpty(t *testing.T) {
	topics := map[string][]string{"a.md": {"go"}, "b.md": {"db"}, "c.md": nil}
	of := func(p string) []string { return topics[p] }
	for _, tc := range []struct {
		name  string
		f     focus.Focus
		paths []string
		want  bool
	}{
		{"empty covers everything", focus.Focus{}, []string{"c.md"}, true},
		{"a focused Topic", focus.Focus{Topics: []string{"go"}}, []string{"a.md"}, true},
		{"another Topic", focus.Focus{Topics: []string{"go"}}, []string{"b.md"}, false},
		{"a focused Note", focus.Focus{Notes: []string{"c.md"}}, []string{"c.md"}, true},
		{"a Note with no Topic is outside a Topic", focus.Focus{Topics: []string{"go"}}, []string{"c.md"}, false},
		{"a Link item with one Note inside", focus.Focus{Topics: []string{"go"}}, []string{"b.md", "a.md"}, true},
		{"a Link item with both Notes outside", focus.Focus{Topics: []string{"go"}}, []string{"b.md", "c.md"}, false},
		{"an item of no known Note", focus.Focus{Topics: []string{"go"}}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.f.CoversItem(tc.paths, of); got != tc.want {
				t.Errorf("CoversItem = %v, want %v", got, tc.want)
			}
		})
	}
}
