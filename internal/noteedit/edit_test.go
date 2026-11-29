package noteedit

import (
	"strings"
	"testing"
	"time"
)

const note = "---\ntags: [go]\n---\n# Go maps\n\nSee [lists](lists.md).\n\nA map is a hash table.\n\nEnd.\n"

func edit(t *testing.T, kind Kind, before, after string, at time.Time) Edit {
	t.Helper()
	return NewEdit(kind, "notes/go_maps.md", "r", []byte(before), []byte(after), at)
}

func TestNewEditIDsDifferByTime(t *testing.T) {
	a := edit(t, KindAddID, note, "x"+note, day)
	b := edit(t, KindAddID, note, "x"+note, day.Add(time.Nanosecond))
	if a.ID == b.ID || a.ID != edit(t, KindAddID, note, "x"+note, day).ID {
		t.Errorf("ids: %s %s", a.ID, b.ID)
	}
}

func TestApplyEdits(t *testing.T) {
	withID := strings.Replace(note, "---\ntags", "---\nid: m\ntags", 1)
	withLink := strings.Replace(note, "lists.md", "linked_lists.md", 1)
	userEdited := strings.Replace(note, "End.", "The end.", 1)
	idEdit := edit(t, KindAddID, note, withID, day)
	linkEdit := edit(t, KindUpdateLinks, note, withLink, day)

	t.Run("one edit on the unchanged file", func(t *testing.T) {
		o := ApplyEdits([]byte(note), []Edit{idEdit})
		if string(o.Text) != withID || len(o.Applied) != 1 || len(o.Conflicts) != 0 {
			t.Fatalf("outcome = %+v", o)
		}
		if a := o.Applied[0]; a.EditID != idEdit.ID || a.Patch.From != Hash([]byte(note)) || a.Patch.To != Hash([]byte(withID)) {
			t.Errorf("applied = %+v", a)
		}
	})
	t.Run("two edits of one file chain", func(t *testing.T) {
		o := ApplyEdits([]byte(note), []Edit{idEdit, linkEdit})
		want := strings.Replace(withID, "lists.md", "linked_lists.md", 1)
		if string(o.Text) != want || len(o.Applied) != 2 || len(o.Conflicts) != 0 {
			t.Fatalf("outcome = %q %+v", o.Text, o)
		}
		if o.Applied[1].Patch.From != o.Applied[0].Patch.To {
			t.Error("the second entry should start where the first ended")
		}
	})
	t.Run("user changed the file elsewhere: clean merge", func(t *testing.T) {
		o := ApplyEdits([]byte(userEdited), []Edit{idEdit})
		want := strings.Replace(withID, "End.", "The end.", 1)
		if !o.Changed() || string(o.Text) != want || len(o.Conflicts) != 0 || len(o.Applied) != 1 {
			t.Fatalf("outcome = %q %+v", o.Text, o)
		}
		if a := o.Applied[0]; a.Patch.From != Hash([]byte(userEdited)) || a.Patch.To != Hash([]byte(want)) {
			t.Errorf("history entry = %+v, want the change from the user's version", a)
		}
	})
	t.Run("user changed the same lines: Edit Conflict", func(t *testing.T) {
		overlapping := strings.Replace(note, "---\ntags", "---\nid: mine\ntags", 1)
		o := ApplyEdits([]byte(overlapping), []Edit{idEdit})
		if o.Changed() || string(o.Text) != overlapping || len(o.Conflicts) != 1 {
			t.Fatalf("outcome = %q %+v", o.Text, o)
		}
	})
	t.Run("a later edit merges over the user's change and the earlier edit", func(t *testing.T) {
		o := ApplyEdits([]byte(userEdited), []Edit{idEdit, linkEdit})
		want := strings.Replace(strings.Replace(withID, "lists.md", "linked_lists.md", 1), "End.", "The end.", 1)
		if string(o.Text) != want || len(o.Applied) != 2 || len(o.Conflicts) != 0 {
			t.Fatalf("outcome = %q %+v", o.Text, o)
		}
	})
	t.Run("same-file edits that collide", func(t *testing.T) {
		other := edit(t, KindCorrection, note, strings.Replace(note, "lists.md", "other.md", 1), day)
		o := ApplyEdits([]byte(note), []Edit{linkEdit, other})
		if len(o.Applied) != 1 || len(o.Conflicts) != 1 || o.Conflicts[0].ID != other.ID {
			t.Fatalf("outcome = %+v", o)
		}
	})
}

func TestRevertAndApplyRevert(t *testing.T) {
	withID := strings.Replace(note, "---\ntags", "---\nid: m\ntags", 1)
	applied := ApplyEdits([]byte(note), []Edit{edit(t, KindAddID, note, withID, day)}).Applied[0]
	r := Revert(applied, day.Add(time.Hour))
	if r.Kind != KindRevert || r.RevertOf != applied.EditID || r.Patch.From != applied.Patch.To {
		t.Fatalf("revert = %+v", r)
	}

	tests := []struct {
		name      string
		current   string
		want      string
		conflicts int
	}{
		{name: "clean", current: withID, want: note},
		{name: "user edited elsewhere", current: strings.Replace(withID, "End.", "The end.", 1), want: strings.Replace(note, "End.", "The end.", 1)},
		{name: "user changed the id line", current: strings.Replace(withID, "id: m", "id: mine", 1), conflicts: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := ApplyRevert([]byte(tt.current), r)
			if len(o.Conflicts) != tt.conflicts {
				t.Fatalf("conflicts = %d", len(o.Conflicts))
			}
			if tt.conflicts > 0 {
				if o.Changed() {
					t.Error("a conflicting revert must not write")
				}
				m := r.Merge([]byte(tt.current))
				if m.Conflicts() != 1 {
					t.Fatalf("merge = %+v", m.Chunks)
				}
				c := m.Chunks[1].Conflict
				if JoinLines(c.User) != "id: mine\n" || len(c.App) != 0 || JoinLines(c.Base) != "id: m\n" {
					t.Errorf("conflict = %+v", c)
				}
				return
			}
			if string(o.Text) != tt.want || o.Applied[0].RevertOf != applied.EditID {
				t.Errorf("outcome = %q %+v", o.Text, o.Applied)
			}
		})
	}
}

func TestResolvedEntry(t *testing.T) {
	e := edit(t, KindAddID, note, "x"+note, day)
	a := e.Resolved([]byte("cur"), []byte("res"))
	if !a.Resolved || a.Patch.From != Hash([]byte("cur")) || a.Patch.To != Hash([]byte("res")) {
		t.Errorf("entry = %+v", a)
	}
}

// The Source of an Edit stays on what applying it writes, merged, resolved
// or not, but a revert is the user's own action.
func TestSourceIsCarriedToTheHistory(t *testing.T) {
	e := edit(t, KindCorrection, note, strings.Replace(note, "hash table", "hash map", 1), day)
	e.Source = SourceContradiction
	clean := ApplyEdits([]byte(note), []Edit{e}).Applied[0]
	merged := ApplyEdits([]byte(strings.Replace(note, "End.", "Fim.", 1)), []Edit{e}).Applied[0]
	resolved := e.Resolved([]byte("cur"), []byte("res"))
	for _, a := range []Applied{clean, merged, resolved} {
		if a.Source != SourceContradiction {
			t.Errorf("entry = %+v, want its Source", a)
		}
	}
	if r := Revert(clean, day.Add(time.Hour)); r.Source != "" {
		t.Errorf("revert = %+v, want no Source", r)
	}
}

func TestSideBySide(t *testing.T) {
	before := JoinLines(numbered(20))
	after := strings.Replace(before, "line 10\n", "line ten\nline 10b\n", 1)
	after = strings.Replace(after, "line 2\n", "", 1)
	rows := SideBySide(MakePatch(before, after))
	kinds := map[RowKind]int{}
	for _, r := range rows {
		kinds[r.Kind]++
	}
	if kinds[RowChanged] != 1 || kinds[RowAdded] != 1 || kinds[RowRemoved] != 1 || kinds[RowGap] != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	for _, r := range rows {
		switch r.Kind {
		case RowChanged:
			if r.LeftNo != 10 || r.Left != "line 10" || r.RightNo != 9 || r.Right != "line ten" {
				t.Errorf("changed row = %+v", r)
			}
		case RowRemoved:
			if r.LeftNo != 2 || r.RightNo != 0 {
				t.Errorf("removed row = %+v", r)
			}
		case RowAdded:
			if r.RightNo != 10 || r.Right != "line 10b" || r.LeftNo != 0 {
				t.Errorf("added row = %+v", r)
			}
		}
	}
}
