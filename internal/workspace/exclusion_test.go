package workspace_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// clippingsLibrary adds two Notes under clippings/ to the test Library.
func clippingsLibrary(t *testing.T) string {
	t.Helper()
	root := newLibrary(t)
	writeNote(t, root, "clippings/copied.md", "---\nid: cop\n---\n# Copied\n\nCopied text holds facts.\n")
	writeNote(t, root, "clippings/deep/more.md", "---\nid: mor\n---\n# More\n\nDeep notes hold facts.\n")
	return root
}

func claimIDs(t *testing.T, w *workspace.Workspace, path string) []string {
	t.Helper()
	var ids []string
	for _, c := range noteClaims(t, w, path) {
		ids = append(ids, c.ID)
	}
	slices.Sort(ids)
	return ids
}

func setIgnored(t *testing.T, w *workspace.Workspace, folders ...string) {
	t.Helper()
	if err := w.SetExclusionRules(t.Context(), library.RulesFromFolders(folders)); err != nil {
		t.Fatal(err)
	}
}

func ignoredOf(t *testing.T, w *workspace.Workspace) []string {
	t.Helper()
	text, err := w.ExclusionRules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range strings.Split(text, "\n") {
		if l != "" {
			got = append(got, l)
		}
	}
	return got
}

func setRules(t *testing.T, w *workspace.Workspace, text string) {
	t.Helper()
	if err := w.SetExclusionRules(t.Context(), text); err != nil {
		t.Fatal(err)
	}
}

// extractedLibrary scans clippingsLibrary and waits for its Claims.
func extractedLibrary(t *testing.T) (*workspace.Workspace, string) {
	t.Helper()
	root, m := clippingsLibrary(t), newMachine(t)
	w := openWith(t, root, extracting(m, &llmtest.Fake{Func: quoting}))
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, w))
	return w, root
}

func TestExclusionRulesWithGlobsAndNegation(t *testing.T) {
	w, _ := extractedLibrary(t)
	setRules(t, w, "# copied text\n**/more.md\n/clippings/*\n!/clippings/copied.md\n")
	if got := claimIDs(t, w, "clippings/copied.md"); len(got) != 1 {
		t.Errorf("the re-included Note has Claims %v, want its own", got)
	}
	if got := claimIDs(t, w, "clippings/deep/more.md"); len(got) != 0 {
		t.Errorf("an excluded Note keeps Claims %v", got)
	}
	if x := extraction(t, w, "clippings/deep/more.md"); !x.ExcludedByRule {
		t.Errorf("extraction = %+v, want excluded", x)
	}
	setRules(t, w, "")
	if got := claimIDs(t, w, "clippings/deep/more.md"); len(got) != 1 {
		t.Errorf("Claims after clearing the rules = %v, want them back", got)
	}
}

func TestInvalidRulesAreRefusedWithTheirLines(t *testing.T) {
	w, _ := extractedLibrary(t)
	err := w.SetExclusionRules(t.Context(), "clippings/\n[bad\nfine\n[worse")
	var invalid *library.InvalidRulesError
	if !errors.As(err, &invalid) || len(invalid.Problems) != 2 || invalid.Problems[0].Line != 2 || invalid.Problems[1].Line != 4 {
		t.Fatalf("err = %v, want problems on lines 2 and 4", err)
	}
	if got := ignoredOf(t, w); len(got) != 0 {
		t.Errorf("a refused text was saved: %q", got)
	}
	if got := claimIDs(t, w, "clippings/copied.md"); len(got) != 1 {
		t.Errorf("a refused text retired Claims: %v", got)
	}
}

func TestPreviewExclusionRules(t *testing.T) {
	w, _ := extractedLibrary(t)
	ctx := t.Context()
	p, err := w.PreviewExclusionRules(ctx, "/clippings/")
	if err != nil {
		t.Fatal(err)
	}
	want := workspace.ExclusionPreview{Excluded: 2, NewlyExcluded: 2, ClaimsRetired: 2}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("preview = %+v, want %+v", p, want)
	}
	if got := ignoredOf(t, w); len(got) != 0 {
		t.Errorf("a preview saved %q", got)
	}

	setRules(t, w, "/clippings/")
	p, _ = w.PreviewExclusionRules(ctx, "/clippings/deep/\n[bad")
	want = workspace.ExclusionPreview{
		Excluded: 1, NewlyIncluded: 1, ClaimsRestored: 1,
		Problems: []library.RuleProblem{{Line: 2, Text: "[bad", Reason: p.Problems[0].Reason, Code: library.ProblemMalformed}},
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("preview = %+v, want %+v", p, want)
	}
	p, _ = w.PreviewExclusionRules(ctx, "/clippings/")
	if !reflect.DeepEqual(p, workspace.ExclusionPreview{Excluded: 2}) {
		t.Errorf("preview of the saved text = %+v, want no change", p)
	}
}

func TestExclusionTreeNamesTheRuleLine(t *testing.T) {
	w, _ := extractedLibrary(t)
	setRules(t, w, "# c\n/clippings/deep/")
	tree, err := w.ExclusionTree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]library.TreeEntry{}
	for _, e := range tree {
		got[e.Path] = e
	}
	for path, line := range map[string]int{"clippings/deep": 2, "clippings/deep/more.md": 2, "clippings": 0, "clippings/copied.md": 0, "notes/stack.md": 0} {
		e, ok := got[path]
		if !ok || e.Line != line || e.Excluded != (line > 0) {
			t.Errorf("%s = %+v (%v), want line %d", path, e, ok, line)
		}
	}
	if !got["clippings"].IsDir || got["notes/stack.md"].IsDir {
		t.Error("folders and Notes are not told apart")
	}
}

// foreignEvent writes an event into another device's log, as a sync would.
func foreignEvent(t *testing.T, root, typ string, data any) {
	t.Helper()
	dir := filepath.Join(eventlog.EventsDir(root), otherDevice)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(data)
	line, _ := json.Marshal(eventlog.Event{
		ID: "0194b3a0-0000-7000-8000-000000000f02", Device: otherDevice, Seq: 1,
		At: time.Now().UTC().Add(time.Hour), Type: typ, V: 1, Data: raw,
	})
	if err := os.WriteFile(filepath.Join(dir, "2026-12.jsonl"), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestExclusionRulesArrivingFromASyncRetireTheClaimsAlreadyHeld(t *testing.T) {
	w, root := extractedLibrary(t)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	foreignEvent(t, root, library.ExclusionRulesKind.Type(), library.ExclusionRulesSet{Text: "copied.md"})
	w = openWith(t, root, extracting(newMachine(t), &llmtest.Fake{Func: quoting}))
	if got := claimIDs(t, w, "clippings/copied.md"); len(got) != 0 {
		t.Errorf("Claims %v of a Note another device excluded are still active", got)
	}
	if got := claimIDs(t, w, "clippings/deep/more.md"); len(got) != 1 {
		t.Errorf("an unrelated Note lost its Claims: %v", got)
	}
}

func TestIgnoredNotesAreNeverExtracted(t *testing.T) {
	root, m := clippingsLibrary(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}
	w := openWith(t, root, extracting(m, fake))
	setIgnored(t, w, "clippings")
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, w))

	if p := progress(t, w); p.Total != 2 || p.Remaining() != 0 {
		t.Errorf("progress = %+v, want only the two studied Notes as work", p)
	}
	if n := len(fake.Calls()); n != 2 {
		t.Errorf("model calls = %d, want one per studied Note", n)
	}
	for _, path := range []string{"clippings/copied.md", "clippings/deep/more.md"} {
		if got := noteClaims(t, w, path); len(got) != 0 {
			t.Errorf("%s has Claims %+v", path, got)
		}
		if x := extraction(t, w, path); !x.ExcludedByRule || x.Status == workspace.StatusDone {
			t.Errorf("%s extraction = %+v, want ignored and not done", path, x)
		}
	}
	if got := noteClaims(t, w, "notes/stack.md"); len(got) != 1 {
		t.Errorf("a studied Note has %d Claims, want 1", len(got))
	}
	if x := extraction(t, w, "notes/stack.md"); x.ExcludedByRule {
		t.Error("a studied Note reads as ignored")
	}
}

func TestIgnoringRetiresAndIncludingRestoresWithHistory(t *testing.T) {
	root, m := clippingsLibrary(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}
	w := openWith(t, root, extracting(m, fake))
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, w))
	before := claimIDs(t, w, "clippings/copied.md")
	deepBefore := claimIDs(t, w, "clippings/deep/more.md")
	if len(before) != 1 || len(deepBefore) != 1 {
		t.Fatalf("setup: %v, %v", before, deepBefore)
	}
	calls := len(fake.Calls())

	counts, err := w.ActiveClaimCounts(t.Context())
	if err != nil || counts["clippings/copied.md"] != 1 || counts["notes/stack.md"] != 1 {
		t.Fatalf("counts = %v, %v", counts, err)
	}

	setIgnored(t, w, "clippings")
	for _, path := range []string{"clippings/copied.md", "clippings/deep/more.md"} {
		if got := claimIDs(t, w, path); len(got) != 0 {
			t.Errorf("%s still has active Claims %v after ignoring its folder", path, got)
		}
	}
	if got := claimIDs(t, w, "notes/stack.md"); len(got) != 1 {
		t.Errorf("a studied Note lost its Claims: %v", got)
	}
	if counts, _ = w.ActiveClaimCounts(t.Context()); counts["clippings/copied.md"] != 0 {
		t.Errorf("counts after ignoring = %v", counts)
	}

	setIgnored(t, w)
	if got := claimIDs(t, w, "clippings/copied.md"); !slices.Equal(got, before) {
		t.Errorf("restored Claims = %v, want the same ids %v (history kept)", got, before)
	}
	if got := claimIDs(t, w, "clippings/deep/more.md"); !slices.Equal(got, deepBefore) {
		t.Errorf("restored nested Claims = %v, want %v", got, deepBefore)
	}
	waitFor(t, "idle queue", allDone(t, w))
	if n := len(fake.Calls()); n != calls {
		t.Errorf("model calls = %d after the round trip, want no new extraction (%d)", n, calls)
	}
}

func TestSettingTheSameFoldersRecordsNothingNew(t *testing.T) {
	root, m := clippingsLibrary(t), newMachine(t)
	w := open(t, root, m)
	setIgnored(t, w, "clippings/", "clippings/deep", "./clippings")
	if got := ignoredOf(t, w); !slices.Equal(got, []string{"/clippings/"}) {
		t.Fatalf("ignored = %q, want the normalized set", got)
	}
	setIgnored(t, w, "clippings")
	if got := ignoredOf(t, w); !slices.Equal(got, []string{"/clippings/"}) {
		t.Errorf("ignored = %q", got)
	}
	setIgnored(t, w)
	if got := ignoredOf(t, w); len(got) != 0 {
		t.Errorf("ignored = %q after including everything", got)
	}
}

func TestNoteMovedIntoAndOutOfAnIgnoredFolder(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}
	w := openWith(t, root, extracting(m, fake))
	setIgnored(t, w, "clippings")
	res := scan(t, root, library.Snapshot{})
	if err := w.ApplyScan(t.Context(), res); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, w))
	want := claimIDs(t, w, "notes/stack.md")
	if len(want) != 1 {
		t.Fatalf("claims = %v", want)
	}
	moveNote := func(from, to string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, to)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
			t.Fatal(err)
		}
		next := scan(t, root, res.Snapshot)
		if len(next.Diff.Renamed) != 1 {
			t.Fatalf("diff = %+v, want one rename", next.Diff)
		}
		if err := w.ApplyScan(t.Context(), next); err != nil {
			t.Fatal(err)
		}
		res = next
	}

	moveNote("notes/stack.md", "clippings/stack.md")
	if got := claimIDs(t, w, "clippings/stack.md"); len(got) != 0 {
		t.Errorf("a Note moved into an ignored folder keeps active Claims %v", got)
	}
	if counts, _ := w.ActiveClaimCounts(t.Context()); counts["clippings/stack.md"] != 0 || counts["notes/stack.md"] != 0 {
		t.Errorf("counts = %v", counts)
	}
	if x := extraction(t, w, "clippings/stack.md"); !x.ExcludedByRule {
		t.Errorf("extraction = %+v, want ignored", x)
	}

	moveNote("clippings/stack.md", "notes/stack2.md")
	if got := claimIDs(t, w, "notes/stack2.md"); !slices.Equal(got, want) {
		t.Errorf("a Note moved out of the folder has Claims %v, want %v back", got, want)
	}
}

func TestDevicesConvergeOnIgnoredFolders(t *testing.T) {
	root := clippingsLibrary(t)
	a, b := newMachine(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}

	wa := openWith(t, root, extracting(a, fake))
	if err := wa.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, wa))
	allClaims := claimIDs(t, wa, "clippings/copied.md")
	setIgnored(t, wa, "clippings")
	if err := wa.Close(); err != nil {
		t.Fatal(err)
	}

	// Device B opens the Library after the sync: same set, same Claims.
	wb := openWith(t, root, extracting(b, fake))
	if got := ignoredOf(t, wb); !slices.Equal(got, []string{"/clippings/"}) {
		t.Fatalf("B ignores %q", got)
	}
	if got := claimIDs(t, wb, "clippings/copied.md"); len(got) != 0 {
		t.Errorf("B studies Claims %v of an ignored folder", got)
	}
	if got := claimIDs(t, wb, "notes/stack.md"); len(got) != 1 {
		t.Errorf("B lost the Claims of a studied Note: %v", got)
	}

	// B includes the folder again; A, reopened, restores the same Claims.
	setIgnored(t, wb)
	if got := claimIDs(t, wb, "clippings/copied.md"); !slices.Equal(got, allClaims) {
		t.Errorf("B restored %v, want %v", got, allClaims)
	}
	if err := wb.Close(); err != nil {
		t.Fatal(err)
	}
	wa = openWith(t, root, extracting(a, fake))
	if got := ignoredOf(t, wa); len(got) != 0 {
		t.Errorf("A still ignores %q", got)
	}
	if got := claimIDs(t, wa, "clippings/copied.md"); !slices.Equal(got, allClaims) {
		t.Errorf("A has %v, want the same Claims as B: %v", got, allClaims)
	}
}

// foreignIgnored writes a library.ignored_folders_set into another device's
// log, as a sync would bring it: no Retired record comes with it.
func foreignIgnored(t *testing.T, root string, folders ...string) {
	t.Helper()
	dir := filepath.Join(eventlog.EventsDir(root), otherDevice)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(library.IgnoredFolders{Folders: folders})
	line, _ := json.Marshal(eventlog.Event{
		ID: "0194b3a0-0000-7000-8000-000000000f01", Device: otherDevice, Seq: 1,
		At: time.Now().UTC().Add(time.Hour), Type: library.IgnoredFoldersKind.Type(), V: 1, Data: data,
	})
	if err := os.WriteFile(filepath.Join(dir, "2026-12.jsonl"), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestIgnoredFoldersArrivingFromASyncRetireTheClaimsAlreadyHeld(t *testing.T) {
	root, m := clippingsLibrary(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}
	w := openWith(t, root, extracting(m, fake))
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, w))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	foreignIgnored(t, root, "clippings")
	w = openWith(t, root, extracting(m, fake))
	if got := ignoredOf(t, w); !slices.Equal(got, []string{"/clippings/"}) {
		t.Fatalf("ignored = %q", got)
	}
	if got := claimIDs(t, w, "clippings/copied.md"); len(got) != 0 {
		t.Errorf("the Claims %v of a folder another device ignored are still active", got)
	}
	if got := claimIDs(t, w, "notes/stack.md"); len(got) != 1 {
		t.Errorf("a studied Note lost its Claims: %v", got)
	}
}
