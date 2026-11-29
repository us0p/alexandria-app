package library

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestNewScanAppliedCarriesIdentityFactsOnly(t *testing.T) {
	m := fstest.MapFS{
		"keep.md": file(note("keep", "Keep"), t0),
		"edit.md": file(note("edit", "Edit"), t0),
		"gone.md": file(note("gone", "Gone"), t0),
		"old.md":  file(note("mv", "Moved"), t0),
	}
	prev := mustScan(t, m, Snapshot{}).Snapshot
	later := t0.Add(1)
	delete(m, "gone.md")
	delete(m, "old.md")
	m["edit.md"] = file(note("edit", "Edited")+"secret body text\n", later)
	m["new.md"] = file(note("new", "New"), later)
	m["moved.md"] = file(note("mv", "Moved"), t0)

	ev := NewScanApplied(mustScan(t, m, prev))

	var paths []string
	for _, f := range ev.Notes {
		paths = append(paths, f.Path)
		if f.Hash == "" || f.Title == "" || len(f.Topics) == 0 || f.Size <= 0 {
			t.Errorf("%s: incomplete facts %+v", f.Path, f)
		}
	}
	if want := []string{"edit.md", "moved.md", "new.md"}; !slices.Equal(paths, want) {
		t.Errorf("notes = %v, want %v", paths, want)
	}
	if !slices.Equal(ev.Removed, []string{"gone.md"}) || len(ev.Renamed) != 1 || ev.Renamed[0].From != "old.md" {
		t.Errorf("removed %v renamed %+v", ev.Removed, ev.Renamed)
	}
	draft, err := ScanAppliedKind.Draft(ev)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(draft.Data); strings.Contains(s, "secret body text") || strings.Contains(s, `"body"`) {
		t.Errorf("event carries a Note body: %s", s)
	}
}

func TestIdentityOnlyPrevIsReadAgainAndFilledIn(t *testing.T) {
	m := fstest.MapFS{"a.md": file(note("a", "A")+"body\n", t0)}
	full := mustScan(t, m, Snapshot{}).Snapshot
	prev := Snapshot{Notes: []Note{full.Notes[0].Facts().IdentityOnly()}}
	if prev.Notes[0].Body != "" {
		t.Fatal("IdentityOnly kept a body")
	}

	res := mustScan(t, m, prev)
	if !res.Diff.Empty() {
		t.Errorf("diff = %+v, want none: the content is the same", res.Diff)
	}
	if got := res.Snapshot.Notes[0]; got.Body != full.Notes[0].Body || got.Size != full.Notes[0].Size {
		t.Errorf("note = %+v, want the body and size read again", got)
	}
}

func TestClosedGapsAreNewPathsThatLinksAlreadyPointedTo(t *testing.T) {
	m := fstest.MapFS{
		"a.md":   file(note("a", "A")+"See [stack](stack.md), [queue](queue.md) and [heap](heap.md).\n", t0),
		"old.md": file(note("old", "Old"), t0),
	}
	before := mustScan(t, m, Snapshot{}).Snapshot
	if got := ClosedGaps(before, Diff{}); got != nil {
		t.Errorf("an empty diff closes %v", got)
	}
	m["stack.md"] = file(note("stack", "Stack"), t0)
	m["tree.md"] = file(note("tree", "Tree"), t0)
	delete(m, "old.md")
	m["queue.md"] = file(note("old", "Old"), t0) // renamed onto a Gap
	res := mustScan(t, m, before)
	if got, want := ClosedGaps(before, res.Diff), []string{"queue.md", "stack.md"}; !slices.Equal(got, want) {
		t.Errorf("closed = %v, want %v (diff %+v)", got, want, res.Diff)
	}
}

// A Link written as a bare file name is filled by a Note of that name in
// any folder; a Link with a folder only at that path.
func TestClosedGapsOfBareLinksAreFilledAnywhere(t *testing.T) {
	m := fstest.MapFS{
		"notes/ai/a.md": file(note("a", "A")+"See [hooks](hooks.md), [[skills]] and [tools](../x/tools.md).\n", t0),
		"notes/b.md":    file(note("b", "B")+"Also [hooks](hooks.md).\n", t0),
	}
	before := mustScan(t, m, Snapshot{}).Snapshot
	m["notes/ai/hooks.md"] = file(note("hooks", "Hooks"), t0)
	m["other/skills.md"] = file(note("skills", "Skills"), t0)
	m["notes/y/tools.md"] = file(note("tools", "Tools"), t0)
	res := mustScan(t, m, before)
	if got, want := ClosedGaps(before, res.Diff), []string{"notes/ai/hooks.md", "other/skills.md"}; !slices.Equal(got, want) {
		t.Errorf("closed = %v, want %v", got, want)
	}
}
