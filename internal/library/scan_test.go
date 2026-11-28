package library

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var t0 = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

func file(content string, mod time.Time) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(content), ModTime: mod}
}

func note(id, title string) string {
	fm := "---\ntags: [x]\n"
	if id != "" {
		fm += "id: " + id + "\n"
	}
	return fm + "---\n# " + title + "\n"
}

// countingFS records which files are opened, so tests can tell whether a
// Scan read a file again.
type countingFS struct {
	fs.FS
	opened map[string]int
}

func (c *countingFS) Open(name string) (fs.File, error) {
	if c.opened == nil {
		c.opened = map[string]int{}
	}
	c.opened[name]++
	return c.FS.Open(name)
}

func mustScan(t *testing.T, fsys fs.FS, prev Snapshot) ScanResult {
	t.Helper()
	res, err := Scan(fsys, prev)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return res
}

func TestFirstScanAddsEveryNoteAndSkipsHiddenAndNonMarkdown(t *testing.T) {
	fsys := fstest.MapFS{
		"a.md":                    file(note("a", "A"), t0),
		"sub/b.md":                file(note("b", "B"), t0),
		"sub/deeper/c.MD":         file(note("c", "C"), t0),
		"sub/.hidden.md":          file("# hidden", t0),
		".obsidian/workspace.md":  file("# hidden", t0),
		".alexandria/events/x.md": file("# hidden", t0),
		".git/notes.md":           file("# hidden", t0),
		"sub/.trash/old.md":       file("# hidden", t0),
		"image.png":               file("png", t0),
		"notes.txt":               file("txt", t0),
	}
	res := mustScan(t, fsys, Snapshot{})

	want := []string{"a.md", "sub/b.md", "sub/deeper/c.MD"}
	if !slices.Equal(res.Diff.Added, want) {
		t.Errorf("Added = %q, want %q", res.Diff.Added, want)
	}
	if got := paths(res.Snapshot.Notes); !slices.Equal(got, want) {
		t.Errorf("Snapshot = %q, want %q", got, want)
	}
	if len(res.Diff.Changed)+len(res.Diff.Removed)+len(res.Diff.Renamed) != 0 {
		t.Errorf("first Scan has only additions, got %+v", res.Diff)
	}
}

func TestFixtureLibraryScan(t *testing.T) {
	res := mustScan(t, os.DirFS("testdata/library"), Snapshot{})
	if len(res.Diff.Added) != 8 {
		t.Errorf("Added %d Notes, want 8: %q", len(res.Diff.Added), res.Diff.Added)
	}
	for _, p := range res.Diff.Added {
		if strings.Contains(p, "/.") || strings.HasPrefix(p, ".") {
			t.Errorf("hidden file scanned: %s", p)
		}
	}
}

func TestRescan(t *testing.T) {
	base := fstest.MapFS{
		"keep.md":    file(note("keep", "Keep"), t0),
		"touch.md":   file(note("touch", "Touch"), t0),
		"edit.md":    file(note("edit", "Edit"), t0),
		"gone.md":    file(note("gone", "Gone"), t0),
		"old/mv.md":  file(note("mv", "Move"), t0),
		"old/mv2.md": file(note("mv2", "Move and edit"), t0),
		"noid.md":    file(note("", "No id"), t0),
	}
	later := t0.Add(time.Hour)

	tests := []struct {
		name   string
		mutate func(fstest.MapFS)
		want   Diff
	}{
		{
			name:   "nothing changed",
			mutate: func(fstest.MapFS) {},
			want:   Diff{},
		},
		{
			name:   "touched but same content is not changed",
			mutate: func(m fstest.MapFS) { m["touch.md"] = file(note("touch", "Touch"), later) },
			want:   Diff{},
		},
		{
			name:   "edited content is changed",
			mutate: func(m fstest.MapFS) { m["edit.md"] = file(note("edit", "Edited!"), later) },
			want:   Diff{Changed: []string{"edit.md"}},
		},
		{
			name:   "edit with same mtime but new size is changed",
			mutate: func(m fstest.MapFS) { m["edit.md"] = file(note("edit", "Edit, longer"), t0) },
			want:   Diff{Changed: []string{"edit.md"}},
		},
		{
			name:   "added",
			mutate: func(m fstest.MapFS) { m["new/n.md"] = file(note("n", "New"), later) },
			want:   Diff{Added: []string{"new/n.md"}},
		},
		{
			name:   "removed",
			mutate: func(m fstest.MapFS) { delete(m, "gone.md") },
			want:   Diff{Removed: []string{"gone.md"}},
		},
		{
			name: "renamed keeps its id",
			mutate: func(m fstest.MapFS) {
				m["new/mv.md"] = m["old/mv.md"]
				delete(m, "old/mv.md")
			},
			want: Diff{Renamed: []Rename{{ID: "mv", From: "old/mv.md", To: "new/mv.md"}}},
		},
		{
			name: "renamed and edited",
			mutate: func(m fstest.MapFS) {
				m["new/mv2.md"] = file(note("mv2", "Moved and edited"), later)
				delete(m, "old/mv2.md")
			},
			want: Diff{Renamed: []Rename{{ID: "mv2", From: "old/mv2.md", To: "new/mv2.md", Changed: true}}},
		},
		{
			name: "moving a Note without id keeps it by content hash",
			mutate: func(m fstest.MapFS) {
				m["moved/noid.md"] = m["noid.md"]
				delete(m, "noid.md")
			},
			want: Diff{Renamed: []Rename{{From: "noid.md", To: "moved/noid.md"}}},
		},
		{
			name: "moving and editing a Note without id is a removal and an addition",
			mutate: func(m fstest.MapFS) {
				m["moved/noid.md"] = file(note("", "No id, edited"), later)
				delete(m, "noid.md")
			},
			want: Diff{Added: []string{"moved/noid.md"}, Removed: []string{"noid.md"}},
		},
		{
			name: "a Note with an id never pairs by hash with one without",
			mutate: func(m fstest.MapFS) {
				m["moved/noid.md"] = file(note("given", "No id"), later)
				delete(m, "noid.md")
			},
			want: Diff{Added: []string{"moved/noid.md"}, Removed: []string{"noid.md"}},
		},
		{
			name: "a new Note reusing a removed id is a rename",
			mutate: func(m fstest.MapFS) {
				delete(m, "gone.md")
				m["other.md"] = file(note("gone", "Different"), later)
			},
			want: Diff{Renamed: []Rename{{ID: "gone", From: "gone.md", To: "other.md", Changed: true}}},
		},
		{
			name: "everything at once",
			mutate: func(m fstest.MapFS) {
				m["edit.md"] = file(note("edit", "Edited!"), later)
				m["z.md"] = file(note("z", "Z"), later)
				delete(m, "gone.md")
				m["new/mv.md"] = m["old/mv.md"]
				delete(m, "old/mv.md")
			},
			want: Diff{
				Added:   []string{"z.md"},
				Changed: []string{"edit.md"},
				Removed: []string{"gone.md"},
				Renamed: []Rename{{ID: "mv", From: "old/mv.md", To: "new/mv.md"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			for k, v := range base {
				fsys[k] = v
			}
			prev := mustScan(t, fsys, Snapshot{}).Snapshot
			tt.mutate(fsys)
			res := mustScan(t, fsys, prev)
			assertDiff(t, res.Diff, tt.want)

			// Applying the result and scanning again finds nothing new.
			if again := mustScan(t, fsys, res.Snapshot); !again.Diff.Empty() {
				t.Errorf("second Scan Diff = %+v, want empty", again.Diff)
			}
		})
	}
}

func assertDiff(t *testing.T, got, want Diff) {
	t.Helper()
	if !slices.Equal(got.Added, want.Added) {
		t.Errorf("Added = %q, want %q", got.Added, want.Added)
	}
	if !slices.Equal(got.Changed, want.Changed) {
		t.Errorf("Changed = %q, want %q", got.Changed, want.Changed)
	}
	if !slices.Equal(got.Removed, want.Removed) {
		t.Errorf("Removed = %q, want %q", got.Removed, want.Removed)
	}
	if !slices.Equal(got.Renamed, want.Renamed) {
		t.Errorf("Renamed = %+v, want %+v", got.Renamed, want.Renamed)
	}
	if got.Empty() != want.Empty() {
		t.Errorf("Empty = %v, want %v", got.Empty(), want.Empty())
	}
}

func TestDuplicateIDsPairInOrder(t *testing.T) {
	fsys := fstest.MapFS{"a/x.md": file(note("dup", "1"), t0), "b/x.md": file(note("dup", "2"), t0)}
	prev := mustScan(t, fsys, Snapshot{}).Snapshot
	fsys["c/x.md"], fsys["d/x.md"] = fsys["a/x.md"], fsys["b/x.md"]
	delete(fsys, "a/x.md")
	delete(fsys, "b/x.md")

	for range 5 { // map order must not matter
		res := mustScan(t, fsys, prev)
		assertDiff(t, res.Diff, Diff{Renamed: []Rename{
			{ID: "dup", From: "a/x.md", To: "c/x.md"},
			{ID: "dup", From: "b/x.md", To: "d/x.md"},
		}})
	}
}

func TestDuplicateIDsMoreAddedThanRemoved(t *testing.T) {
	fsys := fstest.MapFS{"a.md": file(note("dup", "A"), t0), "keep.md": file(note("dup", "Keep"), t0)}
	prev := mustScan(t, fsys, Snapshot{}).Snapshot
	delete(fsys, "a.md")
	fsys["z.md"], fsys["m.md"] = file(note("dup", "Z"), t0), file(note("dup", "M"), t0)

	for range 5 {
		res := mustScan(t, fsys, prev)
		assertDiff(t, res.Diff, Diff{
			Added:   []string{"z.md"},
			Renamed: []Rename{{ID: "dup", From: "a.md", To: "m.md", Changed: true}},
		})
	}
}

func TestNotesWithoutIDPairByHashInPathOrder(t *testing.T) {
	same := note("", "Same content")
	fsys := fstest.MapFS{
		"a.md":     file(same, t0),
		"b.md":     file(same, t0),
		"c.md":     file(note("", "Other"), t0),
		"keep.md":  file(same, t0),
		"other.md": file(note("", "Unrelated"), t0),
	}
	prev := mustScan(t, fsys, Snapshot{}).Snapshot
	for _, p := range []string{"a.md", "b.md", "c.md"} {
		delete(fsys, p)
	}
	// Three copies of the same content appear; only two were removed.
	fsys["x/1.md"], fsys["x/2.md"], fsys["x/3.md"] = file(same, t0), file(same, t0), file(same, t0)

	for range 5 { // map order must not matter
		res := mustScan(t, fsys, prev)
		assertDiff(t, res.Diff, Diff{
			Added:   []string{"x/3.md"},
			Removed: []string{"c.md"},
			Renamed: []Rename{{From: "a.md", To: "x/1.md"}, {From: "b.md", To: "x/2.md"}},
		})
	}
}

func TestScanReadsOnlyWhatChanged(t *testing.T) {
	m := fstest.MapFS{
		"same.md":  file(note("s", "Same"), t0),
		"touch.md": file(note("t", "Touch"), t0),
	}
	fsys := &countingFS{FS: m}
	prev := mustScan(t, fsys, Snapshot{}).Snapshot

	fsys.opened = nil
	later := t0.Add(time.Minute)
	m["touch.md"] = file(note("t", "Touch"), later)
	res := mustScan(t, fsys, prev)

	if fsys.opened["same.md"] != 0 {
		t.Errorf("unchanged size and mtime: same.md was read %d times", fsys.opened["same.md"])
	}
	if fsys.opened["touch.md"] == 0 {
		t.Error("touch.md has a new mtime and must be read to compare its hash")
	}
	if !res.Diff.Empty() {
		t.Errorf("Diff = %+v, want empty", res.Diff)
	}
	for _, n := range res.Snapshot.Notes {
		if n.Path == "touch.md" && !n.ModTime.Equal(later) {
			t.Errorf("touch.md ModTime = %v, want the new %v so the next Scan skips it", n.ModTime, later)
		}
	}
}

func TestScanReusesParsedNoteWhenUnchanged(t *testing.T) {
	m := fstest.MapFS{"a.md": file(note("a", "A"), t0)}
	prev := mustScan(t, m, Snapshot{}).Snapshot
	// Pretend the previous parse is different: an unchanged file must keep it.
	prev.Notes[0].Title = "From the snapshot"
	res := mustScan(t, m, prev)
	if got := res.Snapshot.Notes[0].Title; got != "From the snapshot" {
		t.Errorf("Title = %q, want the reused Note", got)
	}
}

func TestSnapshotSurvivesJSON(t *testing.T) {
	m := fstest.MapFS{"a.md": file(note("a", "A")+"[x](b.md) [[c]]", t0), "b.md": file(note("b", "B"), t0)}
	snap := mustScan(t, m, Snapshot{}).Snapshot

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var back Snapshot
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if res := mustScan(t, m, back); !res.Diff.Empty() {
		t.Errorf("a Snapshot read back from JSON should match the folder, Diff = %+v", res.Diff)
	}
	if len(back.Notes[0].Links) != 2 {
		t.Errorf("Links lost in JSON: %+v", back.Notes[0].Links)
	}
}

// failingFS only implements Open, so every read goes through it.
type failingFS struct {
	m    fstest.MapFS
	fail string
}

var errDenied = errors.New("permission denied")

func (f failingFS) Open(name string) (fs.File, error) {
	if name == f.fail {
		return nil, errDenied
	}
	return f.m.Open(name)
}

func TestOnlyAnUnreadableRootFailsTheScan(t *testing.T) {
	tests := []struct {
		name string
		fsys fs.FS
	}{
		{"missing folder", os.DirFS("testdata/does-not-exist")},
		{"unreadable root", failingFS{m: fstest.MapFS{"a.md": file("# A", t0)}, fail: "."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Scan(tt.fsys, Snapshot{}); err == nil {
				t.Error("Scan succeeded, want an error")
			}
		})
	}
}

func TestUnreadableFilesAreSkipped(t *testing.T) {
	m := fstest.MapFS{
		"a.md":     file(note("a", "A"), t0),
		"bad.md":   file(note("bad", "Bad"), t0),
		"sub/b.md": file(note("b", "B"), t0),
		"sub/c.md": file(note("c", "C"), t0),
		"ok/d.md":  file(note("d", "D"), t0),
	}

	t.Run("first Scan", func(t *testing.T) {
		res := mustScan(t, failingFS{m: m, fail: "bad.md"}, Snapshot{})
		assertDiff(t, res.Diff, Diff{Added: []string{"a.md", "ok/d.md", "sub/b.md", "sub/c.md"}})
		want := []Unreadable{{Path: "bad.md", Reason: errDenied.Error()}}
		if !slices.Equal(res.Snapshot.Unreadable, want) {
			t.Errorf("Unreadable = %+v, want %+v", res.Snapshot.Unreadable, want)
		}
	})

	t.Run("an unreadable folder is skipped whole", func(t *testing.T) {
		res := mustScan(t, failingFS{m: m, fail: "sub"}, Snapshot{})
		assertDiff(t, res.Diff, Diff{Added: []string{"a.md", "bad.md", "ok/d.md"}})
		if len(res.Snapshot.Unreadable) != 1 || res.Snapshot.Unreadable[0].Path != "sub" {
			t.Errorf("Unreadable = %+v, want sub", res.Snapshot.Unreadable)
		}
	})

	t.Run("Notes that become unreadable are kept, not removed", func(t *testing.T) {
		prev := mustScan(t, m, Snapshot{}).Snapshot
		later := t0.Add(time.Hour)
		edited := fstest.MapFS{}
		for k, v := range m {
			edited[k] = v
		}
		edited["bad.md"] = file(note("bad", "Bad, edited"), later) // must be read again
		for fail, fsys := range map[string]fstest.MapFS{"bad.md": edited, "sub": m} {
			res := mustScan(t, failingFS{m: fsys, fail: fail}, prev)
			assertDiff(t, res.Diff, Diff{})
			if got := paths(res.Snapshot.Notes); !slices.Equal(got, paths(prev.Notes)) {
				t.Errorf("%s: Notes = %q, want the previous %q", fail, got, paths(prev.Notes))
			}
		}
	})

	t.Run("the warning reaches the Library", func(t *testing.T) {
		lib := New(mustScan(t, failingFS{m: m, fail: "bad.md"}, Snapshot{}).Snapshot)
		var found bool
		for _, w := range lib.Warnings() {
			if w.Code == WarnUnreadable {
				found = true
				if w.Path != "bad.md" || w.Severity != SeverityWarning || w.Detail != errDenied.Error() {
					t.Errorf("warning = %+v, want bad.md, required, with the reason", w)
				}
			}
		}
		if !found {
			t.Error("no unreadable warning in the Library")
		}
	})
}
