package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// fakeWorkspace is a memoryWorkspace that counts what happens to it.
type fakeWorkspace struct {
	memoryWorkspace
	mu       sync.Mutex
	applied  int
	closed   int
	applyErr error

	claims      map[string][]claims.Claim
	extractions map[string]workspace.NoteExtraction
	prog        workspace.Progress
	retried     []string
	woken       int
}

func (f *fakeWorkspace) NoteClaims(_ context.Context, path string) ([]claims.Claim, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.claims[path], nil
}

func (f *fakeWorkspace) Extraction(_ context.Context, path string) (workspace.NoteExtraction, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x, ok := f.extractions[path]
	if !ok {
		return workspace.NoteExtraction{}, workspace.ErrUnknownNote
	}
	return x, nil
}

func (f *fakeWorkspace) ExtractionProgress(context.Context) (workspace.Progress, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prog, nil
}

func (f *fakeWorkspace) RetryExtraction(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retried = append(f.retried, path)
}

func (f *fakeWorkspace) WakeExtraction() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.woken++
}

func (f *fakeWorkspace) ApplyScan(ctx context.Context, res library.ScanResult) error {
	f.mu.Lock()
	err := f.applyErr
	f.applied++
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.memoryWorkspace.ApplyScan(ctx, res)
}

func (f *fakeWorkspace) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed++
	return nil
}

// workspaces hands out one fakeWorkspace per root and remembers them.
type workspaces struct {
	mu   sync.Mutex
	byID map[string]*fakeWorkspace
	err  error
}

func (ws *workspaces) open(_ context.Context, root string) (Workspace, error) {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.err != nil {
		return nil, ws.err
	}
	if ws.byID == nil {
		ws.byID = map[string]*fakeWorkspace{}
	}
	w, ok := ws.byID[root]
	if !ok {
		w = &fakeWorkspace{}
		ws.byID[root] = w
	}
	return w, nil
}

// seeded returns a workspace whose last applied Scan is lib with one Note
// edited since.
func seeded(t *testing.T, root string) (*workspaces, fstest.MapFS) {
	t.Helper()
	lib := fixtureLibrary()
	res, err := library.Scan(lib, library.Snapshot{})
	if err != nil {
		t.Fatal(err)
	}
	ws := &workspaces{}
	w, _ := ws.open(t.Context(), root)
	_ = w.(*fakeWorkspace).memoryWorkspace.ApplyScan(t.Context(), res)
	lib["notes/recursion.md"] = &fstest.MapFile{Data: []byte("---\nid: rec\ntags: [algorithms]\n---\n# Recursion, edited\n"), ModTime: mod.Add(1)}
	return ws, lib
}

func TestLibraryInUseIsExplained(t *testing.T) {
	inUse := &workspaces{err: fmt.Errorf("open: %w", eventlog.ErrLibraryInUse)}
	srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: inUse.open})

	rec := htmx(t, srv, http.MethodPost, "/library/pick")
	mustContain(t, rec.Body.String(), "Esta Biblioteca já está aberta em outra janela do Alexandria")

	if err := srv.OpenLibrary("/lib"); !errors.Is(err, eventlog.ErrLibraryInUse) {
		t.Fatalf("OpenLibrary: %v, want ErrLibraryInUse", err)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "Esta Biblioteca já está aberta em outra janela do Alexandria")
}

func TestReopenedLibraryShowsItsStateAndWaitsOnTheDiff(t *testing.T) {
	ws, lib := seeded(t, "/lib")
	var opened []string
	srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": lib}.open, Workspaces: ws.open, OnOpen: func(r string) { opened = append(opened, r) }})

	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatalf("OpenLibrary: %v", err)
	}
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Mudanças desde a última Verificação", "1 alterada", "Aplicar")
	if w := ws.byID["/lib"]; w.applied != 0 {
		t.Errorf("a reopened Library's diff was applied without review (%d)", w.applied)
	}
	// The Library is browsable as of its last applied Scan meanwhile.
	mustContain(t, do(t, srv, http.MethodGet, "/notes?path=notes/recursion.md").Body.String(), "Recursion")
	if len(opened) == 0 || opened[0] != "/lib" {
		t.Errorf("OnOpen = %v, want /lib", opened)
	}

	htmx(t, srv, http.MethodPost, "/library/apply")
	if w := ws.byID["/lib"]; w.applied != 1 {
		t.Errorf("applied %d times, want 1", w.applied)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/notes?path=notes/recursion.md").Body.String(), "Recursion, edited")
}

func TestFirstOpenAppliesAtOnceAndRecordsIt(t *testing.T) {
	ws := &workspaces{}
	srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: ws.open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	if w := ws.byID["/lib"]; w == nil || w.applied != 1 {
		t.Fatalf("first Scan not recorded: %+v", w)
	}
	// Nothing changed since: a rescan reports so.
	mustContain(t, htmx(t, srv, http.MethodPost, "/library/scan").Body.String(), "Nenhuma mudança desde a última Verificação")
}

func TestApplyFailureIsShown(t *testing.T) {
	ws := &workspaces{}
	srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: ws.open})
	htmx(t, srv, http.MethodPost, "/library/pick")
	ws.byID["/lib"].applyErr = errors.New("disk full")

	mustContain(t, htmx(t, srv, http.MethodPost, "/library/apply").Body.String(), "Não foi possível salvar a Verificação", "disk full")
}

func TestSwitchingLibrariesClosesTheOldOne(t *testing.T) {
	ws := &workspaces{}
	opener := fakeOpener{"/a": fixtureLibrary(), "/b": fixtureLibrary()}
	srv := newServerWith(t, Options{Opener: opener.open, Workspaces: ws.open})
	if err := srv.OpenLibrary("/a"); err != nil {
		t.Fatal(err)
	}
	if err := srv.OpenLibrary("/b"); err != nil {
		t.Fatal(err)
	}
	if ws.byID["/a"].closed != 1 || ws.byID["/b"].closed != 0 {
		t.Errorf("closed a=%d b=%d, want a closed once and b open", ws.byID["/a"].closed, ws.byID["/b"].closed)
	}
	_ = srv.Close()
	if ws.byID["/b"].closed != 1 {
		t.Errorf("Server.Close left b open")
	}
}

func TestDiscardingAFirstScanClosesItsWorkspace(t *testing.T) {
	ws := &workspaces{}
	srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: ws.open})
	htmx(t, srv, http.MethodPost, "/library/pick")
	htmx(t, srv, http.MethodPost, "/library/discard")
	if ws.byID["/lib"].closed != 1 {
		t.Errorf("closed = %d, want 1", ws.byID["/lib"].closed)
	}
}

func TestEmptyFolderGetsNoWorkspace(t *testing.T) {
	ws := &workspaces{}
	srv := newServerWith(t, Options{Opener: fakeOpener{"/e": fstest.MapFS{"a.txt": mdFile("x")}}.open, Workspaces: ws.open})
	if err := srv.OpenLibrary("/e"); !errors.Is(err, ErrEmptyLibrary) {
		t.Fatalf("err = %v", err)
	}
	if len(ws.byID) != 0 {
		t.Errorf("opened a workspace for a folder without Notes")
	}
}
