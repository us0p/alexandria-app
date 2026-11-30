package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// quoting answers with one Claim per content line of the note, stating
// the line itself.
func quoting(req llm.Request) (llm.Response, error) {
	type item struct {
		Statement string `json:"statement"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	var items []item
	for _, line := range strings.Split(req.User, "\n") {
		num, text, ok := strings.Cut(line, "| ")
		n, err := strconv.Atoi(num)
		if !ok || err != nil || strings.HasPrefix(text, "#") {
			continue
		}
		items = append(items, item{Statement: text, StartLine: n, EndLine: n})
	}
	data, _ := json.Marshal(map[string]any{"claims": items})
	return llm.Response{Text: string(data), Model: "fake-model", Usage: llm.Usage{Input: 100, Output: 20, Total: 120}}, nil
}

func extracting(m machine, fake *llmtest.Fake, only ...string) workspace.Config {
	cfg := m.cfg()
	cfg.Extraction = workspace.ExtractionConfig{
		NewExtractor: func(context.Context) (claims.Extractor, error) {
			return claims.Extractor{LLM: fake, Model: "fake-model"}, nil
		},
		Only:    only,
		Recheck: 10 * time.Millisecond,
	}
	return cfg
}

func openWith(t *testing.T, root string, cfg workspace.Config) *workspace.Workspace {
	t.Helper()
	w, err := workspace.Open(t.Context(), root, cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// waitFor polls cond until it holds or the test times out.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func progress(t *testing.T, w *workspace.Workspace) workspace.Progress {
	t.Helper()
	p, err := w.ExtractionProgress(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func allDone(t *testing.T, w *workspace.Workspace) func() bool {
	return func() bool { p := progress(t, w); return p.Total > 0 && p.Done == p.Total && p.Running == "" }
}

func noteClaims(t *testing.T, w *workspace.Workspace, path string) []claims.Claim {
	t.Helper()
	cs, err := w.NoteClaims(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func extraction(t *testing.T, w *workspace.Workspace, path string) workspace.NoteExtraction {
	t.Helper()
	x, err := w.Extraction(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestApplyingAScanExtractsClaimsInTheBackground(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}
	w := openWith(t, root, extracting(m, fake))
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, w))

	cs := noteClaims(t, w, "notes/recursion.md")
	if len(cs) != 1 || cs[0].Quote != "A function that calls itself." || cs[0].Section != "Recursion" || cs[0].NoteID != "rec" || cs[0].Model != "fake-model" {
		t.Fatalf("claims = %+v", cs)
	}
	x := extraction(t, w, "notes/recursion.md")
	if x.Status != workspace.StatusDone || x.Claims != 1 || x.Usage.Total != 120 {
		t.Errorf("extraction = %+v", x)
	}
	if len(fake.Calls()) != 2 {
		t.Errorf("calls = %d, want one per Note", len(fake.Calls()))
	}
}

func TestChangedNoteRevalidatesThenExtractsWhatIsNew(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}
	w := openWith(t, root, extracting(m, fake))
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first extraction", allDone(t, w))
	old := noteClaims(t, w, "notes/recursion.md")

	writeNote(t, root, "notes/recursion.md", "---\nid: rec\ntags: [algorithms]\n---\n# Recursion\n\nA function that calls itself until a base case.\n")
	later := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(root, "notes/recursion.md"), later, later)
	if err := os.Rename(filepath.Join(root, "notes/stack.md"), filepath.Join(root, "notes/pilha.md")); err != nil {
		t.Fatal(err)
	}
	applied, _ := w.Applied()
	res := scan(t, root, applied)
	if len(res.Diff.Changed) != 1 || len(res.Diff.Renamed) != 1 {
		t.Fatalf("diff = %+v", res.Diff)
	}
	stackClaims := noteClaims(t, w, "notes/stack.md")
	if err := w.ApplyScan(t.Context(), res); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "re-extraction", allDone(t, w))

	now := noteClaims(t, w, "notes/recursion.md")
	if len(now) != 1 || now[0].ID == old[0].ID || !strings.Contains(now[0].Quote, "base case") {
		t.Errorf("claims after edit = %+v, want only the new version's", now)
	}
	if moved := noteClaims(t, w, "notes/pilha.md"); len(moved) != 1 || moved[0].ID != stackClaims[0].ID {
		t.Errorf("renamed Note claims = %+v, want the same Claim as before", moved)
	}
	// Two first extractions, then Revalidation (the fake supports nothing)
	// and extraction of the changed Note; the rename costs nothing.
	if len(fake.Calls()) != 4 || fake.Calls()[2].System != claims.RevalidationPrompt {
		t.Errorf("calls = %d, want 4: the rename is not extracted again", len(fake.Calls()))
	}

	if err := os.Remove(filepath.Join(root, "notes/pilha.md")); err != nil {
		t.Fatal(err)
	}
	applied, _ = w.Applied()
	if err := w.ApplyScan(t.Context(), scan(t, root, applied)); err != nil {
		t.Fatal(err)
	}
	if gone := noteClaims(t, w, "notes/pilha.md"); len(gone) != 0 {
		t.Errorf("removed Note still has claims: %+v", gone)
	}
}

func TestFailedNoteCanBeRetried(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	var mu sync.Mutex
	broken := true
	fake := &llmtest.Fake{Func: func(req llm.Request) (llm.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		if broken && strings.Contains(req.User, "Stack") {
			return llm.Response{Text: "not json"}, nil
		}
		return quoting(req)
	}}
	w := openWith(t, root, extracting(m, fake))
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a failure", func() bool { return progress(t, w).Failed == 1 })

	x := extraction(t, w, "notes/stack.md")
	if x.Status != workspace.StatusFailed || llm.KindOf(x.Err) != llm.KindInvalidResponse {
		t.Fatalf("stack = %+v", x)
	}
	if extraction(t, w, "notes/recursion.md").Status != workspace.StatusDone {
		t.Error("one failure stopped the other Notes")
	}

	mu.Lock()
	broken = false
	mu.Unlock()
	w.RetryExtraction("notes/stack.md")
	waitFor(t, "the retry", allDone(t, w))
	if len(noteClaims(t, w, "notes/stack.md")) != 1 {
		t.Error("retry extracted nothing")
	}
}

func TestBudgetPausesTheQueueAndSaysWhy(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	budget := &llm.Budget{Ledger: &llm.MemoryLedger{}, Limit: 100}
	fake := &llmtest.Fake{Func: quoting}
	cfg := m.cfg()
	cfg.Extraction = workspace.ExtractionConfig{
		NewExtractor: func(context.Context) (claims.Extractor, error) {
			return claims.Extractor{LLM: llm.NewClient(fake, llm.Options{Budget: budget})}, nil
		},
		Recheck: time.Hour,
	}
	w := openWith(t, root, cfg)
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the pause", func() bool { return progress(t, w).Paused != nil })

	p := progress(t, w)
	if llm.KindOf(p.Paused) != llm.KindBudget || p.Done != 1 || p.Remaining() != 1 {
		t.Errorf("progress = %+v, want one Note done and a Budget pause", p)
	}
	x := extraction(t, w, "notes/stack.md")
	if x.Status != workspace.StatusPending || llm.KindOf(x.Err) != llm.KindBudget {
		t.Errorf("waiting Note = %+v, want pending because of the Budget", x)
	}
	if len(fake.Calls()) != 1 {
		t.Errorf("calls = %d, want none after the Budget ran out", len(fake.Calls()))
	}
}

func TestNotConfiguredPausesUntilWoken(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	var mu sync.Mutex
	key := ""
	fake := &llmtest.Fake{Func: quoting}
	cfg := m.cfg()
	cfg.Extraction = workspace.ExtractionConfig{
		NewExtractor: func(context.Context) (claims.Extractor, error) {
			mu.Lock()
			defer mu.Unlock()
			if key == "" {
				return claims.Extractor{}, &llm.Error{Kind: llm.KindNotConfigured}
			}
			return claims.Extractor{LLM: fake}, nil
		},
		Recheck: 5 * time.Millisecond,
	}
	w := openWith(t, root, cfg)
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the pause", func() bool { return progress(t, w).Paused != nil })
	time.Sleep(30 * time.Millisecond)
	if llm.KindOf(progress(t, w).Paused) != llm.KindNotConfigured {
		t.Fatal("a missing key should keep the queue paused, not retry on a timer")
	}

	mu.Lock()
	key = "set"
	mu.Unlock()
	w.WakeExtraction()
	waitFor(t, "extraction after the key is set", allDone(t, w))
}

func TestQueueResumesAfterRestart(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	w, err := workspace.Open(t.Context(), root, m.cfg()) // no extraction
	if err != nil {
		t.Fatal(err)
	}
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	if x := extraction(t, w, "notes/stack.md"); x.Status != workspace.StatusPending || x.Err == nil {
		t.Errorf("without a queue = %+v, want pending with a reason", x)
	}
	if p := progress(t, w); p.Enabled || p.Remaining() != 2 {
		t.Errorf("progress = %+v", p)
	}
	_ = w.Close()

	fake := &llmtest.Fake{Func: quoting}
	again := openWith(t, root, extracting(m, fake))
	// The bodies come from the local snapshot file, so the queue starts
	// without waiting for a Scan.
	waitFor(t, "resumed extraction", allDone(t, again))
	if len(fake.Calls()) != 2 {
		t.Errorf("calls = %d, want 2", len(fake.Calls()))
	}
}

func TestOnlyFilterLimitsExtraction(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}
	w := openWith(t, root, extracting(m, fake, "notes/stack.md"))
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "filtered extraction", allDone(t, w))
	p := progress(t, w)
	if !p.Filtered || p.Total != 1 || len(fake.Calls()) != 1 {
		t.Errorf("progress = %+v calls %d", p, len(fake.Calls()))
	}
	if x := extraction(t, w, "notes/recursion.md"); x.Status != workspace.StatusPending || !x.Excluded {
		t.Errorf("excluded Note = %+v", x)
	}
	if _, err := w.Extraction(t.Context(), "nope.md"); !errors.Is(err, workspace.ErrUnknownNote) {
		t.Errorf("unknown Note: %v", err)
	}
}

func TestDeletedCacheKeepsClaims(t *testing.T) {
	root, m := newLibrary(t), newMachine(t)
	fake := &llmtest.Fake{Func: quoting}
	w := openWith(t, root, extracting(m, fake))
	if err := w.ApplyScan(t.Context(), scan(t, root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, w))
	before := noteClaims(t, w, "notes/recursion.md")
	_ = w.Close()
	if err := os.RemoveAll(m.cache); err != nil {
		t.Fatal(err)
	}

	again := openWith(t, root, extracting(m, fake))
	after := noteClaims(t, again, "notes/recursion.md")
	if len(after) != 1 || after[0] != before[0] {
		t.Errorf("claims after rebuild = %+v, want %+v", after, before)
	}
	if len(fake.Calls()) != 2 {
		t.Errorf("rebuild called the LLM again (%d calls)", len(fake.Calls()))
	}
}
