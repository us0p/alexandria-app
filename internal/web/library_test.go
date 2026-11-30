package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var mod = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

func mdFile(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s), ModTime: mod} }

// fixtureLibrary is a small Library covering every reader case.
func fixtureLibrary() fstest.MapFS {
	return fstest.MapFS{
		"notes/linked_lists.md": mdFile("---\nid: ll\ntype: concept\ntags: [algorithms, computer_theory]\n---\n" +
			"# Linked List\nBuilt on a [Stack](stack.md) and [recursion](recursion.md#Base%20case), see [[recursion|recursão]] and [[tree]].\n" +
			"Read [the spec](https://go.dev/ref/spec).\n\n<script>alert('x')</script>\n\n<b>bold html</b>\n"),
		"notes/recursion.md":      mdFile("---\nid: rec\ntags: [algorithms]\n---\n# Recursion\n\n- depends-on: [Stack](stack.md)\n- expands: [Linked lists](linked_lists.md)\n"),
		"notes/golang/go_maps.md": mdFile("---\ntags: [golang]\n---\n# Go maps\nSee [lists](../linked_lists.md).\n"),
		"loose.md":                mdFile("No frontmatter, no title, a [[stack]] link.\n"),
		".obsidian/hidden.md":     mdFile("# hidden\n"),
	}
}

// fakeOpener serves fixture folders by path.
type fakeOpener map[string]fs.FS

func (f fakeOpener) open(path string) (fs.FS, error) {
	fsys, ok := f[path]
	if !ok {
		return nil, fmt.Errorf("open %s: %w", path, fs.ErrNotExist)
	}
	return fsys, nil
}

// unreadableFS fails to open one path of a MapFS, like a file without read
// permission.
type unreadableFS struct {
	m    fstest.MapFS
	path string
}

func (u unreadableFS) Open(name string) (fs.File, error) {
	if name == u.path {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return u.m.Open(name)
}

func picker(path string, err error) FolderPicker {
	return FolderPickerFunc(func(context.Context) (string, error) { return path, err })
}

// deniedFS fails to list its root, like a folder without read permission.
type deniedFS struct{}

func (deniedFS) Open(string) (fs.File, error) { return nil, fs.ErrPermission }

func htmx(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, http.NoBody)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mustContain(t *testing.T, body string, wants ...string) {
	t.Helper()
	// html/template escapes the text the catalog renders ("+" becomes &#43;),
	// which the browser shows as the same characters.
	plain := html.UnescapeString(body)
	for _, w := range wants {
		if !strings.Contains(body, w) && !strings.Contains(plain, w) {
			t.Errorf("response is missing %q", w)
		}
	}
}

func mustNotContain(t *testing.T, body string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(body, w) {
			t.Errorf("response should not contain %q", w)
		}
	}
}

// openServer has the fixture Library open, applied through the UI.
func openServer(t *testing.T) (*Server, fstest.MapFS) {
	t.Helper()
	lib := fixtureLibrary()
	srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": lib}.open})
	htmx(t, srv, http.MethodPost, "/library/pick")
	if rec := htmx(t, srv, http.MethodPost, "/library/apply"); rec.Code != http.StatusOK {
		t.Fatalf("apply: status %d", rec.Code)
	}
	return srv, lib
}

func TestTodayWithoutLibrary(t *testing.T) {
	tests := []struct {
		name     string
		opts     Options
		disabled bool
	}{
		{name: "with the native picker", opts: Options{Picker: picker("", nil)}},
		{name: "without a picker (--serve)", opts: Options{}, disabled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := do(t, newServerWith(t, tt.opts), http.MethodGet, "/").Body.String()
			mustContain(t, body, "Hoje", "Escolher pasta", `hx-post="/library/pick"`)
			mustNotContain(t, body, `href="/notes"`)
			if got := strings.Contains(body, "disabled"); got != tt.disabled {
				t.Errorf("button disabled = %v, want %v", got, tt.disabled)
			}
		})
	}
}

func TestPickErrorStates(t *testing.T) {
	tests := []struct {
		name   string
		opts   Options
		want   []string
		notice string
	}{
		{
			name:   "picker canceled",
			opts:   Options{Picker: picker("", nil)},
			want:   []string{"Nenhuma pasta escolhida."},
			notice: "c-notice--info",
		},
		{
			name:   "picker failed",
			opts:   Options{Picker: picker("", errors.New("no display"))},
			want:   []string{"Não foi possível abrir o seletor de pastas", "no display"},
			notice: "c-notice--error",
		},
		{
			name:   "no picker",
			opts:   Options{},
			want:   []string{"--library"},
			notice: "c-notice--error",
		},
		{
			name:   "folder does not exist",
			opts:   Options{Picker: picker("/gone", nil), Opener: fakeOpener{}.open},
			want:   []string{"Não foi possível ler a pasta /gone", "a pasta não existe"},
			notice: "c-notice--error",
		},
		{
			name:   "folder unreadable",
			opts:   Options{Picker: picker("/locked", nil), Opener: fakeOpener{"/locked": deniedFS{}}.open},
			want:   []string{"Não foi possível ler a pasta /locked", "sem permissão de leitura"},
			notice: "c-notice--error",
		},
		{
			name:   "empty Library",
			opts:   Options{Picker: picker("/empty", nil), Opener: fakeOpener{"/empty": fstest.MapFS{"a.txt": mdFile("x"), ".obsidian/x.md": mdFile("# x")}}.open},
			want:   []string{"Nenhuma nota encontrada em /empty"},
			notice: "c-notice--info",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServerWith(t, tt.opts)
			rec := htmx(t, srv, http.MethodPost, "/library/pick")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 so htmx swaps the notice in", rec.Code)
			}
			body := rec.Body.String()
			mustContain(t, body, tt.want...)
			mustContain(t, body, tt.notice, "Escolher pasta")
			mustNotContain(t, body, "Aplicar", "<!doctype html>")
		})
	}
}

func TestPickShowsScanDiffThenApply(t *testing.T) {
	lib := fixtureLibrary()
	srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": lib}.open})

	body := htmx(t, srv, http.MethodPost, "/library/pick").Body.String()
	mustContain(t, body, "Nova Verificação", "/lib", "4 novas", "0 alteradas", "0 removidas", "0 renomeadas",
		"c-chip--removed", `hx-post="/library/apply"`, "Aplicar", "notes/linked_lists.md")
	mustNotContain(t, body, ".obsidian")

	// Nothing is applied until "Aplicar".
	if home := do(t, srv, http.MethodGet, "/notes").Body.String(); !strings.Contains(home, "Escolha a pasta da Biblioteca") {
		t.Error("the Library opened before the Scan was applied")
	}

	rec := htmx(t, srv, http.MethodPost, "/library/apply")
	if got := rec.Header().Get("HX-Push-Url"); got != "/notes" {
		t.Errorf("HX-Push-Url = %q, want /notes", got)
	}
	mustContain(t, rec.Body.String(), "Linked List", "Recursion", "Go maps", "loose.md", "o-panes")

	again := htmx(t, srv, http.MethodPost, "/library/apply").Body.String()
	mustContain(t, again, "Não há Verificação pendente para aplicar.")
}

func TestDiscardKeepsTheLibraryClosed(t *testing.T) {
	srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open})
	htmx(t, srv, http.MethodPost, "/library/pick")
	body := htmx(t, srv, http.MethodPost, "/library/discard").Body.String()
	mustNotContain(t, body, "Aplicar")
	mustContain(t, body, "Escolher pasta")
	mustContain(t, htmx(t, srv, http.MethodPost, "/library/apply").Body.String(), "Não há Verificação pendente")
}

func TestRescan(t *testing.T) {
	t.Run("without a Library", func(t *testing.T) {
		body := htmx(t, newTestServer(t), http.MethodPost, "/library/scan").Body.String()
		mustContain(t, body, "Escolha a pasta da Biblioteca antes de verificar mudanças.")
	})

	t.Run("no changes", func(t *testing.T) {
		srv, _ := openServer(t)
		home := do(t, srv, http.MethodGet, "/").Body.String()
		mustContain(t, home, "Verificar mudanças", `hx-post="/library/scan"`, "Trocar pasta", `href="/notes"`)
		mustContain(t, htmx(t, srv, http.MethodPost, "/library/scan").Body.String(), "Nenhuma mudança desde a última Verificação.")
	})

	t.Run("changes are summarized and applied", func(t *testing.T) {
		srv, lib := openServer(t)
		lib["notes/golang/maps.md"] = lib["notes/golang/go_maps.md"] // no id, same content: renamed
		delete(lib, "notes/golang/go_maps.md")
		lib["notes/trees/recursion.md"] = lib["notes/recursion.md"] // same id: renamed
		delete(lib, "notes/recursion.md")
		lib["loose.md"] = &fstest.MapFile{Data: []byte("# Now titled\n"), ModTime: mod.Add(time.Hour)}
		lib["notes/new.md"] = mdFile("---\nid: n\ntags: [x]\n---\n# New\n")
		delete(lib, "notes/linked_lists.md")

		body := htmx(t, srv, http.MethodPost, "/library/scan").Body.String()
		mustContain(t, body, "Mudanças desde a última Verificação", "1 nova", "1 alterada", "1 removida", "2 renomeadas",
			"notes/recursion.md → notes/trees/recursion.md", "notes/golang/go_maps.md → notes/golang/maps.md")

		htmx(t, srv, http.MethodPost, "/library/apply")
		notes := do(t, srv, http.MethodGet, "/notes").Body.String()
		mustContain(t, notes, "Now titled", "New", "notes%2Ftrees%2Frecursion.md")
		mustNotContain(t, notes, "Linked List")
	})

	t.Run("a file became unreadable", func(t *testing.T) {
		lib := fixtureLibrary()
		opener := fakeOpener{"/lib": lib}
		srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: opener.open})
		htmx(t, srv, http.MethodPost, "/library/pick")
		htmx(t, srv, http.MethodPost, "/library/apply")
		lib["notes/recursion.md"] = &fstest.MapFile{Data: lib["notes/recursion.md"].Data, ModTime: mod.Add(time.Hour)}
		opener["/lib"] = unreadableFS{m: lib, path: "notes/recursion.md"}

		body := htmx(t, srv, http.MethodPost, "/library/scan").Body.String()
		mustContain(t, body, "Nenhuma mudança desde a última Verificação.")
		warnings := do(t, srv, http.MethodGet, "/warnings").Body.String()
		mustContain(t, warnings, "Obrigatório", "notes/recursion.md",
			"Não foi possível ler, ignorado na Verificação: permission denied")
		// The Note read before is still there.
		mustContain(t, do(t, srv, http.MethodGet, "/notes").Body.String(), "Recursion")
	})

	t.Run("a new unreadable file is listed but not linked", func(t *testing.T) {
		lib := fixtureLibrary()
		lib["notes/locked.md"] = mdFile("# Locked\n")
		srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": unreadableFS{m: lib, path: "notes/locked.md"}}.open})
		if err := srv.OpenLibrary("/lib"); err != nil {
			t.Fatalf("OpenLibrary: %v", err)
		}
		warnings := do(t, srv, http.MethodGet, "/warnings").Body.String()
		mustContain(t, warnings, "notes/locked.md", "ignorado na Verificação: permission denied")
		mustNotContain(t, warnings, `href="/warnings?path=notes%2Flocked.md"`)
	})

	t.Run("Library folder became unreadable", func(t *testing.T) {
		opener := fakeOpener{"/lib": fixtureLibrary()}
		srv := newServerWith(t, Options{Picker: picker("/lib", nil), Opener: opener.open})
		htmx(t, srv, http.MethodPost, "/library/pick")
		htmx(t, srv, http.MethodPost, "/library/apply")
		opener["/lib"] = deniedFS{}
		body := htmx(t, srv, http.MethodPost, "/library/scan").Body.String()
		mustContain(t, body, "c-notice--error", "sem permissão de leitura")
	})
}

func TestPickingTheOpenFolderAgainScansAgainstIt(t *testing.T) {
	srv, _ := openServer(t)
	body := htmx(t, srv, http.MethodPost, "/library/pick").Body.String()
	mustContain(t, body, "Nenhuma mudança desde a última Verificação.")
}

func TestBrowserRoutesWithoutLibrary(t *testing.T) {
	for _, path := range []string{"/notes", "/notes?path=a.md", "/gaps", "/warnings"} {
		t.Run(path, func(t *testing.T) {
			rec := do(t, newTestServer(t), http.MethodGet, path)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			mustContain(t, rec.Body.String(), "Escolha a pasta da Biblioteca para navegar pelas notas.", "Escolher pasta")
		})
	}
}

func TestOpenLibrary(t *testing.T) {
	t.Run("opens and applies at once", func(t *testing.T) {
		srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": fixtureLibrary()}.open})
		if err := srv.OpenLibrary("/lib"); err != nil {
			t.Fatalf("OpenLibrary: %v", err)
		}
		body := do(t, srv, http.MethodGet, "/").Body.String()
		mustContain(t, body, "/lib", "<dd>4</dd>", "Abrir notas")
		mustNotContain(t, body, "Aplicar")
	})

	tests := []struct {
		name    string
		opener  fakeOpener
		wantErr error
	}{
		{"missing folder", fakeOpener{}, fs.ErrNotExist},
		{"unreadable folder", fakeOpener{"/lib": deniedFS{}}, fs.ErrPermission},
		{"empty folder", fakeOpener{"/lib": fstest.MapFS{}}, ErrEmptyLibrary},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServerWith(t, Options{Opener: tt.opener.open})
			if err := srv.OpenLibrary("/lib"); !errors.Is(err, tt.wantErr) {
				t.Errorf("OpenLibrary error = %v, want %v", err, tt.wantErr)
			}
			mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "A Biblioteca ainda não foi carregada")
		})
	}
}

func TestOpenDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("# A\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fsys, err := OpenDir(dir)
	if err != nil {
		t.Fatalf("OpenDir(dir): %v", err)
	}
	if _, err := fs.Stat(fsys, "a.md"); err != nil {
		t.Errorf("a.md not readable through the FS: %v", err)
	}
	if _, err := OpenDir(filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing folder: err = %v", err)
	}
	if _, err := OpenDir(filepath.Join(dir, "a.md")); !errors.Is(err, errNotAFolder) {
		t.Errorf("a file: err = %v, want errNotAFolder", err)
	}
}

func TestDescribeFSError(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{fs.ErrNotExist, "a pasta não existe"},
		{fmt.Errorf("x: %w", fs.ErrPermission), "sem permissão de leitura"},
		{errNotAFolder, "não é uma pasta"},
		{errors.New("disk on fire"), "disk on fire"},
	}
	for _, tt := range tests {
		if got := newTestServer(t).describeFSError(tt.err); got != tt.want {
			t.Errorf("describeFSError(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}
