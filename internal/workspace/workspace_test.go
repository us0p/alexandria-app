package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// machine is one computer's per-machine directories.
type machine struct{ config, cache string }

func newMachine(t *testing.T) machine {
	t.Helper()
	return machine{config: t.TempDir(), cache: t.TempDir()}
}

// cfg is a Config on the machine. Its Challenges draw with testSeed, so
// no test depends on a random draw.
func (m machine) cfg() workspace.Config {
	return workspace.Config{ConfigDir: m.config, CacheDir: m.cache, Challenges: seeded(testSeed)}
}

// testSeed is the seed every test Challenge draws with unless it picks
// another one.
const testSeed = 1

// seeded is a ChallengeConfig whose draws all use seed.
func seeded(seed uint64) workspace.ChallengeConfig {
	return workspace.ChallengeConfig{Seed: func() uint64 { return seed }}
}

func writeNote(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newLibrary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeNote(t, root, "notes/recursion.md", "---\nid: rec\ntags: [algorithms]\n---\n# Recursion\n\nA function that calls itself.\n")
	writeNote(t, root, "notes/stack.md", "---\nid: stk\ntags: [algorithms]\n---\n# Stack\n\nLIFO.\n")
	return root
}

func open(t *testing.T, root string, m machine) *workspace.Workspace {
	t.Helper()
	w, err := workspace.Open(t.Context(), root, m.cfg())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func scan(t *testing.T, root string, prev library.Snapshot) library.ScanResult {
	t.Helper()
	res, err := library.Scan(os.DirFS(root), prev)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestOpenApplyCloseReopenGivesTheSameState(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	w := open(t, root, m)
	if _, has := w.Applied(); has {
		t.Fatal("new Library already has state")
	}
	res := scan(t, root, library.Snapshot{})
	if err := w.ApplyScan(t.Context(), res); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	again := open(t, root, m)
	got, has := again.Applied()
	if !has {
		t.Fatal("reopened Library lost its state")
	}
	if !reflect.DeepEqual(normalize(got), normalize(res.Snapshot)) {
		t.Errorf("reopened snapshot differs:\n got %+v\nwant %+v", got, res.Snapshot)
	}
	if next := scan(t, root, got); !next.Diff.Empty() {
		t.Errorf("rescan after reopen: diff %+v, want none", next.Diff)
	}
}

// normalize drops monotonic clock readings so snapshots compare by value.
func normalize(s library.Snapshot) library.Snapshot {
	for i := range s.Notes {
		s.Notes[i].ModTime = s.Notes[i].ModTime.UTC().Round(0)
	}
	return s
}

func TestDeletedCacheRebuildsFromEventsAndFolder(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	w := open(t, root, m)
	res := scan(t, root, library.Snapshot{})
	if err := w.ApplyScan(t.Context(), res); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := os.RemoveAll(m.cache); err != nil {
		t.Fatal(err)
	}

	again := open(t, root, m)
	applied, has := again.Applied()
	if !has || len(applied.Notes) != 2 {
		t.Fatalf("rebuilt state: has=%v notes=%d, want 2 Notes from the events", has, len(applied.Notes))
	}
	for _, n := range applied.Notes {
		if n.Body != "" || n.Size != -1 || n.Hash == "" || n.Title == "" {
			t.Errorf("%s: want identity facts only before the folder is read, got %+v", n.Path, n)
		}
	}
	next := scan(t, root, applied)
	if !next.Diff.Empty() {
		t.Fatalf("diff after rebuild = %+v, want none: nothing changed", next.Diff)
	}
	filled, err := again.Observe(next)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range filled.Notes {
		if n.Body == "" || n.Size <= 0 {
			t.Errorf("%s: body not filled in from the folder", n.Path)
		}
	}
}

func TestChangesSinceTheLastAppliedScanShowAsADiff(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	w := open(t, root, m)
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	writeNote(t, root, "notes/stack.md", "---\nid: stk\ntags: [algorithms]\n---\n# Stack\n\nLast in, first out.\n")
	later := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(root, "notes/stack.md"), later, later)
	if err := os.Remove(filepath.Join(root, "notes/recursion.md")); err != nil {
		t.Fatal(err)
	}

	again := open(t, root, m)
	applied, _ := again.Applied()
	res := scan(t, root, applied)
	if len(res.Diff.Changed) != 1 || len(res.Diff.Removed) != 1 {
		t.Fatalf("diff = %+v, want stack changed and recursion removed", res.Diff)
	}
	if err := again.ApplyScan(t.Context(), res); err != nil {
		t.Fatal(err)
	}
	if got, _ := again.Applied(); len(got.Notes) != 1 || got.Notes[0].Path != "notes/stack.md" {
		t.Errorf("applied = %+v", got.Notes)
	}
}

func TestSecondOpenOnTheSameMachineIsInUse(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	_ = open(t, root, m)
	_, err := workspace.Open(t.Context(), root, m.cfg())
	if !errors.Is(err, workspace.ErrLibraryInUse) || !workspace.IsInUse(err) {
		t.Fatalf("second Open: %v, want ErrLibraryInUse", err)
	}
}

func TestPerMachineFilesStayOutsideTheLibrary(t *testing.T) {
	root := newLibrary(t)
	inside := machine{config: filepath.Join(root, "cfg"), cache: t.TempDir()}
	if _, err := workspace.Open(t.Context(), root, inside.cfg()); !errors.Is(err, eventlog.ErrInsideLibrary) {
		t.Errorf("config inside the Library: %v, want ErrInsideLibrary", err)
	}
	if _, err := workspace.Open(t.Context(), root, workspace.Config{}); err == nil {
		t.Error("Open without directories: want an error")
	}
}

func TestDamagedSnapshotFileIsIgnored(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	w := open(t, root, m)
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	matches, _ := filepath.Glob(filepath.Join(m.cache, "alexandria", "*", "snapshot.json"))
	if len(matches) != 1 {
		t.Fatalf("snapshot files = %v", matches)
	}
	if err := os.WriteFile(matches[0], []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := open(t, root, m)
	applied, has := again.Applied()
	if !has || len(applied.Notes) != 2 || applied.Notes[0].Size != -1 {
		t.Errorf("applied = %+v, want identity facts from the events", applied)
	}
}
