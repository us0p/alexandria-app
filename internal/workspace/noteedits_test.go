package workspace_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// clock advances one second per reading. Background jobs (extraction, usage
// recording, the event log) read it while the test does, so it is locked.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
	return c.t
}

func editsLibrary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeNote(t, root, "notes/recursion.md", "---\ntags: [algorithms]\ncreated: 2026-01-30\n---\n# Recursion\n\nA function that calls itself.\n\nSee [stack](stack.md).\n")
	writeNote(t, root, "notes/stack.md", "---\nid: stk\ntags: [algorithms]\n---\n# Stack\n\nLIFO.\n")
	writeNote(t, root, "loose.md", "# Loose\r\n\r\nNo frontmatter, CRLF.\r\n")
	return root
}

func editsConfig(m machine) workspace.Config {
	cfg := m.cfg()
	cfg.Clock = &clock{t: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}
	return cfg
}

// applied opens root and applies its first Scan.
func applied(t *testing.T, root string, cfg workspace.Config) *workspace.Workspace {
	t.Helper()
	w := openWith(t, root, cfg)
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	return w
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func pendingIDs(t *testing.T, w *workspace.Workspace) []string {
	t.Helper()
	rows, err := w.PendingEdits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func pendingFor(t *testing.T, w *workspace.Workspace, path string) projection.EditRow {
	t.Helper()
	rows, _ := w.PendingEdits(t.Context())
	for _, r := range rows {
		if r.Path == path {
			return r
		}
	}
	t.Fatalf("no pending edit for %s", path)
	return projection.EditRow{}
}

func TestMissingIDsApproveDeselectAndPostpone(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	w := applied(t, root, editsConfig(m))
	n, err := w.ProposeMissingIDs(t.Context())
	if err != nil || n != 2 {
		t.Fatalf("proposed = %d, %v; want 2", n, err)
	}
	if n, _ := w.ProposeMissingIDs(t.Context()); n != 0 {
		t.Errorf("proposing again = %d, want 0", n)
	}
	if p, c, _ := w.EditCounts(t.Context()); p != 2 || c != 0 {
		t.Errorf("counts = %d, %d", p, c)
	}
	rec := pendingFor(t, w, "notes/recursion.md")
	loose := pendingFor(t, w, "loose.md")

	// Approve only recursion; loose is postponed.
	a, err := w.ApproveEdits(t.Context(), []string{rec.ID})
	if err != nil || a.Applied != 1 || a.Conflicts != 0 || a.Written["notes/recursion.md"] == "" {
		t.Fatalf("approval = %+v, %v", a, err)
	}
	if got := read(t, root, "notes/recursion.md"); !strings.HasPrefix(got, "---\nid: 20260130-recursion\ntags: [algorithms]\n") {
		t.Errorf("recursion.md = %q", got)
	}
	if got := read(t, root, "loose.md"); strings.Contains(got, "id:") {
		t.Error("a deselected edit must not be written")
	}
	if ids := pendingIDs(t, w); len(ids) != 1 || ids[0] != loose.ID {
		t.Errorf("pending after approval = %v, want the postponed one", ids)
	}

	if _, err := w.ApproveEdits(t.Context(), []string{loose.ID}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, root, "loose.md"); got != "---\r\nid: 20261128-loose\r\n---\r\n# Loose\r\n\r\nNo frontmatter, CRLF.\r\n" {
		t.Errorf("loose.md = %q", got)
	}
	files, _ := w.HistoryFiles(t.Context())
	if len(files) != 2 {
		t.Errorf("history files = %+v", files)
	}
	hist, _ := w.History(t.Context(), "loose.md")
	if len(hist) != 1 || hist[0].Kind != noteedit.KindAddID || hist[0].Reason == "" || hist[0].At.IsZero() {
		t.Errorf("history = %+v", hist)
	}

	// The next Scan sees the app's edits as ordinary changes.
	prev, _ := w.Applied()
	res := scan(t, root, prev)
	if len(res.Diff.Changed) != 2 {
		t.Errorf("diff after the edits = %+v", res.Diff)
	}
}

func TestApproveChangedFileBecomesConflictAndResolves(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	w := applied(t, root, editsConfig(m))
	if _, err := w.ProposeMissingIDs(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec := pendingFor(t, w, "notes/recursion.md")
	// The user edits the frontmatter's first line in the meantime.
	mine := strings.Replace(read(t, root, "notes/recursion.md"), "tags: [algorithms]", "tags: [algorithms, mine]", 1)
	writeNote(t, root, "notes/recursion.md", mine)

	a, err := w.ApproveEdits(t.Context(), []string{rec.ID})
	if err != nil || a.Applied != 0 || a.Conflicts != 1 {
		t.Fatalf("approval = %+v, %v", a, err)
	}
	if read(t, root, "notes/recursion.md") != mine {
		t.Fatal("a conflicting edit must not touch the file")
	}
	if p, c, _ := w.EditCounts(t.Context()); p != 1 || c != 1 {
		t.Errorf("counts = %d pending, %d conflicts", p, c)
	}
	st, err := w.EditConflict(t.Context(), rec.ID)
	if err != nil || st.Merge.Conflicts() != 1 {
		t.Fatalf("conflict = %+v, %v", st.Merge.Chunks, err)
	}

	// A stale form is refused.
	_, err = w.ResolveConflict(t.Context(), rec.ID, "stale", []noteedit.Resolution{{Take: noteedit.TakeApp}})
	if !errors.Is(err, workspace.ErrFileChanged) {
		t.Errorf("stale resolve: err = %v", err)
	}
	manual := "id: 20260130-recursion\ntags: [algorithms, mine]"
	if _, err := w.ResolveConflict(t.Context(), rec.ID, st.FileHash, []noteedit.Resolution{{Take: noteedit.TakeManual, Text: manual}}); err != nil {
		t.Fatal(err)
	}
	got := read(t, root, "notes/recursion.md")
	if !strings.HasPrefix(got, "---\nid: 20260130-recursion\ntags: [algorithms, mine]\ncreated:") || strings.Contains(got, "<<<<") {
		t.Errorf("resolved file = %q", got)
	}
	if _, c, _ := w.EditCounts(t.Context()); c != 0 {
		t.Errorf("conflicts after resolving = %d", c)
	}
	hist, _ := w.History(t.Context(), "notes/recursion.md")
	if len(hist) != 1 || !hist[0].Resolved {
		t.Errorf("history = %+v", hist)
	}
}

func TestApproveMergesAChangedFileWithoutOverlap(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	w := applied(t, root, editsConfig(m))
	if _, err := w.ProposeMissingIDs(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec := pendingFor(t, w, "notes/recursion.md")
	// The user edits the body, far from the frontmatter the id goes into.
	mine := strings.Replace(read(t, root, "notes/recursion.md"), "See [stack](stack.md).", "See [stack](stack.md) and queues.", 1)
	writeNote(t, root, "notes/recursion.md", mine)

	a, err := w.ApproveEdits(t.Context(), []string{rec.ID})
	if err != nil || a.Applied != 1 || a.Conflicts != 0 {
		t.Fatalf("approval = %+v, %v", a, err)
	}
	got := read(t, root, "notes/recursion.md")
	if !strings.HasPrefix(got, "---\nid: 20260130-recursion\n") || !strings.Contains(got, "and queues.") {
		t.Errorf("file = %q, want the id and the user's change", got)
	}
	if _, c, _ := w.EditCounts(t.Context()); c != 0 {
		t.Errorf("conflicts = %d", c)
	}
	hist, _ := w.History(t.Context(), "notes/recursion.md")
	if len(hist) != 1 || hist[0].Patch.From != noteedit.Hash([]byte(mine)) {
		t.Errorf("history = %+v, want the change written over the user's version", hist)
	}
}

func TestDismissAndKeepMineEndConflicts(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	w := applied(t, root, editsConfig(m))
	if _, err := w.ProposeMissingIDs(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec, loose := pendingFor(t, w, "notes/recursion.md"), pendingFor(t, w, "loose.md")
	writeNote(t, root, "notes/recursion.md", "---\nid: mine\n---\n# Recursion\n")
	writeNote(t, root, "loose.md", "---\r\nid: mine2\r\n---\r\n# Loose\r\n")
	if _, err := w.ApproveEdits(t.Context(), []string{rec.ID, loose.ID}); err != nil {
		t.Fatal(err)
	}
	if err := w.DismissConflict(t.Context(), rec.ID); err != nil {
		t.Fatal(err)
	}
	st, _ := w.EditConflict(t.Context(), loose.ID)
	keep := make([]noteedit.Resolution, st.Merge.Conflicts())
	for i := range keep {
		keep[i].Take = noteedit.TakeUser
	}
	if _, err := w.ResolveConflict(t.Context(), loose.ID, st.FileHash, keep); err != nil {
		t.Fatal(err)
	}
	if p, c, _ := w.EditCounts(t.Context()); p != 0 || c != 0 {
		t.Errorf("counts = %d, %d", p, c)
	}
	if files, _ := w.HistoryFiles(t.Context()); len(files) != 0 {
		t.Errorf("keeping my version writes nothing: %+v", files)
	}
	if err := w.DismissConflict(t.Context(), rec.ID); !errors.Is(err, workspace.ErrNotConflict) {
		t.Errorf("dismissing twice: err = %v", err)
	}
}

func approveAll(t *testing.T, w *workspace.Workspace) {
	t.Helper()
	if _, err := w.ApproveEdits(t.Context(), pendingIDs(t, w)); err != nil {
		t.Fatal(err)
	}
}

func TestRevertCleanAndWithConflict(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	w := applied(t, root, editsConfig(m))
	original := read(t, root, "notes/recursion.md")
	if _, err := w.ProposeMissingIDs(t.Context()); err != nil {
		t.Fatal(err)
	}
	approveAll(t, w)
	hist, _ := w.History(t.Context(), "notes/recursion.md")

	// The user edits the body; the revert still merges cleanly.
	edited := strings.Replace(read(t, root, "notes/recursion.md"), "calls itself.", "calls itself again.", 1)
	writeNote(t, root, "notes/recursion.md", edited)
	r, err := w.RevertEdit(t.Context(), hist[0].EditID)
	if err != nil || r.Conflict || r.Hash == "" {
		t.Fatalf("revert = %+v, %v", r, err)
	}
	if got, want := read(t, root, "notes/recursion.md"), strings.Replace(original, "calls itself.", "calls itself again.", 1); got != want {
		t.Errorf("reverted = %q, want %q", got, want)
	}
	if _, err := w.RevertEdit(t.Context(), hist[0].EditID); !errors.Is(err, workspace.ErrAlreadyReverted) {
		t.Errorf("reverting twice: err = %v", err)
	}
	hist, _ = w.History(t.Context(), "notes/recursion.md")
	if len(hist) != 2 || hist[0].Kind != noteedit.KindRevert || hist[1].RevertedBy == "" {
		t.Errorf("history = %+v", hist)
	}
	if p, _, _ := w.EditCounts(t.Context()); p != 0 {
		t.Errorf("a revert must not wait for a Change Review: %d pending", p)
	}

	// loose.md: the user changes the id line the app wrote, then reverts.
	lh, _ := w.History(t.Context(), "loose.md")
	writeNote(t, root, "loose.md", strings.Replace(read(t, root, "loose.md"), "id: 20261128-loose", "id: my-own-id", 1))
	r, err = w.RevertEdit(t.Context(), lh[0].EditID)
	if err != nil || !r.Conflict {
		t.Fatalf("revert = %+v, %v", r, err)
	}
	if _, c, _ := w.EditCounts(t.Context()); c != 1 {
		t.Errorf("conflicts = %d", c)
	}
	again, err := w.RevertEdit(t.Context(), lh[0].EditID)
	if err != nil || again.RevertID != r.RevertID {
		t.Errorf("reverting while the conflict is open = %+v, %v", again, err)
	}
	st, err := w.EditConflict(t.Context(), r.RevertID)
	if err != nil || st.Merge.Conflicts() != 1 {
		t.Fatalf("conflict = %+v, %v", st, err)
	}
	if _, err := w.ResolveConflict(t.Context(), r.RevertID, st.FileHash, []noteedit.Resolution{{Take: noteedit.TakeApp}}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, root, "loose.md"); got != "# Loose\r\n\r\nNo frontmatter, CRLF.\r\n" {
		t.Errorf("loose.md = %q", got)
	}
	lh, _ = w.History(t.Context(), "loose.md")
	if len(lh) != 2 || lh[1].RevertedBy == "" {
		t.Errorf("history = %+v", lh)
	}
}

func TestApprovedEditKeepsPermissionsAndRefusesSymlinks(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	p := filepath.Join(root, "notes", "recursion.md")
	if err := os.Chmod(p, 0o640); err != nil {
		t.Fatal(err)
	}
	w := applied(t, root, editsConfig(m))
	if _, err := w.ProposeMissingIDs(t.Context()); err != nil {
		t.Fatal(err)
	}
	// loose.md becomes a symlink to a file outside the Library.
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte(read(t, root, "loose.md")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "loose.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "loose.md")); err != nil {
		t.Fatal(err)
	}
	_, err := w.ApproveEdits(t.Context(), pendingIDs(t, w))
	if err == nil {
		t.Error("writing through a symlink should fail")
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "notes"))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Errorf("temporary file left behind: %s", e.Name())
		}
	}
	if !strings.HasPrefix(read(t, root, "notes/recursion.md"), "---\nid: ") {
		t.Error("the other file should still be written")
	}
}

func TestRenameProposesLinkUpdates(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	w := applied(t, root, editsConfig(m))
	if err := os.Rename(filepath.Join(root, "notes", "stack.md"), filepath.Join(root, "notes", "lifo.md")); err != nil {
		t.Fatal(err)
	}
	prev, _ := w.Applied()
	res := scan(t, root, prev)
	if len(res.Diff.Renamed) != 1 {
		t.Fatalf("diff = %+v", res.Diff)
	}
	if err := w.ApplyScan(t.Context(), res); err != nil {
		t.Fatal(err)
	}
	e := pendingFor(t, w, "notes/recursion.md")
	if e.Kind != noteedit.KindUpdateLinks || !strings.Contains(e.Reason, "notes/stack.md → notes/lifo.md") {
		t.Fatalf("edit = %+v", e)
	}
	approveAll(t, w)
	if got := read(t, root, "notes/recursion.md"); !strings.Contains(got, "See [stack](lifo.md).") {
		t.Errorf("recursion.md = %q", got)
	}
}

func TestFlagClaimProposesACorrection(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	extract := &llmtest.Fake{Func: quoting}
	cfg := extracting(m, extract, "notes/recursion.md")
	cfg.Clock = &clock{t: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}
	fix := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"changed": true, "lines": ["A function that calls itself until a base case."], "reason": "Faltava o caso base."}`}}}}
	cfg.NoteEdits = workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return fix, nil }}
	w := applied(t, root, cfg)
	waitFor(t, "extraction", func() bool { return len(noteClaims(t, w, "notes/recursion.md")) > 0 })
	var target claims.Claim
	for _, c := range noteClaims(t, w, "notes/recursion.md") {
		if strings.Contains(c.Text, "calls itself") {
			target = c
		}
	}
	if target.ID == "" {
		t.Fatal("no Claim about calls itself")
	}

	e, err := w.FlagClaim(t.Context(), target.ID, "falta o caso base")
	if err != nil {
		t.Fatal(err)
	}
	if e.Kind != noteedit.KindCorrection || e.ClaimID != target.ID || e.Comment != "falta o caso base" {
		t.Errorf("edit = %+v", e)
	}
	// Flagging again replaces the pending correction.
	fix.Replies = []llmtest.Reply{{Resp: llm.Response{Text: `{"changed": true, "lines": ["A function that calls itself, with a base case."], "reason": "x"}`}}}
	if _, err := w.FlagClaim(t.Context(), target.ID, ""); err != nil {
		t.Fatal(err)
	}
	if ids := pendingIDs(t, w); len(ids) != 1 {
		t.Errorf("pending = %v, want one correction", ids)
	}
	approveAll(t, w)
	if got := read(t, root, "notes/recursion.md"); !strings.Contains(got, "A function that calls itself, with a base case.\n\nSee [stack]") {
		t.Errorf("recursion.md = %q", got)
	}

	if _, err := w.FlagClaim(t.Context(), "nope", ""); !errors.Is(err, workspace.ErrUnknownClaim) {
		t.Errorf("unknown claim: err = %v", err)
	}
	off := openWith(t, editsLibrary(t), newMachine(t).cfg())
	if _, err := off.ProposeCorrection(t.Context(), target, ""); llm.KindOf(err) != llm.KindNotConfigured {
		t.Errorf("corrections off: err = %v", err)
	}
}

func TestNoteHistorySurvivesADeletedCache(t *testing.T) {
	root, m := editsLibrary(t), newMachine(t)
	w := applied(t, root, editsConfig(m))
	if _, err := w.ProposeMissingIDs(t.Context()); err != nil {
		t.Fatal(err)
	}
	approveAll(t, w)
	before, _ := w.HistoryFiles(t.Context())
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(m.cache); err != nil {
		t.Fatal(err)
	}
	w2 := open(t, root, m)
	after, _ := w2.HistoryFiles(t.Context())
	if len(after) != len(before) || len(after) != 2 {
		t.Errorf("history after rebuild = %+v, want %+v", after, before)
	}
}
