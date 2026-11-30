package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestServeLibraryFiles(t *testing.T) {
	srv, lib := openServer(t)
	lib["images/pic.png"] = mdFile("PNGDATA")
	lib["images/go map.png"] = mdFile("SPACED")
	lib["docs/spec.pdf"] = mdFile("%PDF-1.7")
	lib["images/logo.svg"] = mdFile("<svg/>")
	lib["secret.png"] = mdFile("SECRET")
	lib[".obsidian/x.png"] = mdFile("SECRET")
	lib[".alexandria/x.png"] = mdFile("SECRET")
	lib[".git/x.png"] = mdFile("SECRET")
	lib["images/.hidden.png"] = mdFile("SECRET")
	lib["page.html"] = mdFile("SECRET")
	lib["script.js"] = mdFile("SECRET")
	lib["folder.png/inner.md"] = mdFile("# x")

	tests := []struct {
		name   string
		method string
		path   string
		status int
		body   string
		ctype  string
	}{
		{name: "image", path: "/library/files/images/pic.png", status: http.StatusOK, body: "PNGDATA", ctype: "image/png"},
		{name: "escaped name", path: "/library/files/images/go%20map.png", status: http.StatusOK, body: "SPACED", ctype: "image/png"},
		{name: "pdf", path: "/library/files/docs/spec.pdf", status: http.StatusOK, body: "%PDF-1.7", ctype: "application/pdf"},
		{name: "HEAD", method: http.MethodHead, path: "/library/files/images/pic.png", status: http.StatusOK, ctype: "image/png"},
		{name: "missing file", path: "/library/files/images/none.png", status: http.StatusNotFound},
		{name: "a folder", path: "/library/files/folder.png", status: http.StatusNotFound},
		{name: "dot-dot is redirected by the router, never served", path: "/library/files/images/../secret.png", status: http.StatusTemporaryRedirect},
		{name: "encoded dot-dot", path: "/library/files/%2e%2e/secret.png", status: http.StatusBadRequest},
		{name: "encoded dot-dot inside", path: "/library/files/images%2f..%2f..%2fsecret.png", status: http.StatusBadRequest},
		{name: "encoded absolute path", path: "/library/files/%2Fetc%2Fpasswd.png", status: http.StatusBadRequest},
		{name: "empty path", path: "/library/files/", status: http.StatusBadRequest},
		{name: ".obsidian", path: "/library/files/.obsidian/x.png", status: http.StatusNotFound},
		{name: ".alexandria", path: "/library/files/.alexandria/x.png", status: http.StatusNotFound},
		{name: ".git", path: "/library/files/.git/x.png", status: http.StatusNotFound},
		{name: "hidden file", path: "/library/files/images/.hidden.png", status: http.StatusNotFound},
		{name: "a Note", path: "/library/files/notes/recursion.md", status: http.StatusForbidden},
		{name: "html", path: "/library/files/page.html", status: http.StatusForbidden},
		{name: "script", path: "/library/files/script.js", status: http.StatusForbidden},
		{name: "POST", method: http.MethodPost, path: "/library/files/images/pic.png", status: http.StatusMethodNotAllowed},
		{name: "DELETE", method: http.MethodDelete, path: "/library/files/images/pic.png", status: http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method := tt.method
			if method == "" {
				method = http.MethodGet
			}
			rec := do(t, srv, method, tt.path)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tt.status, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "SECRET") {
				t.Error("served a file it must not")
			}
			if tt.body != "" && rec.Body.String() != tt.body {
				t.Errorf("body = %q, want %q", rec.Body.String(), tt.body)
			}
			if tt.ctype != "" {
				if got := rec.Header().Get("Content-Type"); got != tt.ctype {
					t.Errorf("Content-Type = %q, want %q", got, tt.ctype)
				}
				if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
					t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
				}
			}
		})
	}

	t.Run("SVG cannot run script", func(t *testing.T) {
		rec := do(t, srv, http.MethodGet, "/library/files/images/logo.svg")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("status %d, CSP %q; want 200 with a sandbox CSP", rec.Code, rec.Header().Get("Content-Security-Policy"))
		}
	})
}

func TestServeLibraryFilesWithoutLibrary(t *testing.T) {
	if rec := do(t, newTestServer(t), http.MethodGet, "/library/files/a.png"); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestServeLibraryFilesFromDisk(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "lib")
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "a.md"), "---\ntags: [x]\n---\n# A\n![p](img/p.png)\n")
	write(filepath.Join(root, "img", "p.png"), "PNG")
	write(filepath.Join(base, "outside.png"), "SECRET")
	if err := os.Symlink(filepath.Join(base, "outside.png"), filepath.Join(root, "escape.png")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(base, filepath.Join(root, "up")); err != nil {
		t.Fatal(err)
	}
	// os.Root follows relative symlinks that stay inside the folder.
	if err := os.Symlink(filepath.Join("img", "p.png"), filepath.Join(root, "inside.png")); err != nil {
		t.Fatal(err)
	}

	srv := newServerWith(t, Options{})
	if err := srv.OpenLibrary(root); err != nil {
		t.Fatalf("OpenLibrary: %v", err)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/notes?path=a.md").Body.String(), `<img src="/library/files/img/p.png" alt="p">`)

	for path, want := range map[string]int{
		"/library/files/img/p.png":          http.StatusOK,
		"/library/files/inside.png":         http.StatusOK,
		"/library/files/escape.png":         http.StatusNotFound,
		"/library/files/up/outside.png":     http.StatusNotFound,
		"/library/files/%2e%2e/outside.png": http.StatusBadRequest,
	} {
		rec := do(t, srv, http.MethodGet, path)
		if rec.Code != want {
			t.Errorf("%s: status = %d, want %d", path, rec.Code, want)
		}
		if strings.Contains(rec.Body.String(), "SECRET") {
			t.Errorf("%s: served a file outside the Library", path)
		}
	}
}

func TestRootFSRejectsEscapes(t *testing.T) {
	fsys, err := OpenDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../x", "/etc/passwd"} {
		if _, err := fsys.Open(name); err == nil {
			t.Errorf("Open(%q) succeeded", name)
		}
	}
	if err := fstest.TestFS(fsys); err != nil {
		t.Errorf("an empty folder is a valid fs.FS: %v", err)
	}
}

// A handler-set Cache-Control survives the server-wide no-store default.
func TestAttachmentKeepsItsCacheControl(t *testing.T) {
	srv, lib := openServer(t)
	lib["images/pic.png"] = mdFile("PNGDATA")
	rec := do(t, srv, http.MethodGet, "/library/files/images/pic.png")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
}
