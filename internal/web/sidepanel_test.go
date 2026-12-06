package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/noteedit"
)

var (
	versionField = regexp.MustCompile(`name="version" value="([0-9a-f]+)"`)
	noteTextArea = regexp.MustCompile(`(?s)<textarea id="note-text"[^>]*>(.*?)</textarea>`)
)

func libraryRoot(t *testing.T, srv *Server) string {
	t.Helper()
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return srv.current.root
}

func panelVersion(t *testing.T, body string) string {
	t.Helper()
	m := versionField.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no version field in %s", body)
	}
	return m[1]
}

func TestCorrectionOffersTheSidePanel(t *testing.T) {
	srv, ws := reviewServer(t, 2)
	post(t, srv, "/review/start", nil)
	b, _, err := ws.OpenBlock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	body := post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {"0"}, "answer": {"não lembro"}}).Body.String()
	mustContain(t, body, `class="c-split"`, `id="side-panel"`, `hx-get="/review/panel?path=recursion.md"`,
		`hx-target="#side-panel"`, "Editar nota", "data-panel-open")
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "/static/js/panel.js")
	// The panel starts closed: the template does not include it.
	mustNotContain(t, body, "data-side-panel", "c-noteeditor")
}

func TestSidePanelShellHasTabsAndPanes(t *testing.T) {
	srv, _ := reviewServer(t, 1)
	body := do(t, srv, http.MethodGet, "/review/panel?path=recursion.md").Body.String()
	mustContain(t, body, `data-side-panel`, `aria-label="Painel"`, `role="tablist"`,
		`role="tab" id="panel-tab-note" aria-controls="panel-pane-note" aria-selected="true" data-panel-tab="note"`,
		`>Nota</button>`, `role="tabpanel" id="panel-pane-note" aria-labelledby="panel-tab-note"`,
		`data-panel-close`, `aria-label="Fechar painel"`, "✕")
	mustNotContain(t, body, " hidden>")
}

func TestSidePanelTemplateTakesMoreTabs(t *testing.T) {
	srv, _ := reviewServer(t, 1)
	rec := httptest.NewRecorder()
	srv.renderPanel(rec, sidePanel{Active: "chat", Tabs: []panelTab{
		{Key: "chat", Label: "Conversa", Body: "<p>c</p>"},
		srv.notePanelTab(newNotePane("recursion.md")),
	}})
	body := rec.Body.String()
	mustContain(t, body,
		`aria-controls="panel-pane-chat" aria-selected="true"`, `aria-controls="panel-pane-note" aria-selected="false"`,
		`id="panel-pane-chat" aria-labelledby="panel-tab-chat"><p>c</p>`,
		`id="panel-pane-note" aria-labelledby="panel-tab-note" hidden>`)
}

func TestNoteEditorLoadsTheFileAndSavesIt(t *testing.T) {
	srv, _ := reviewServer(t, 2)
	root := libraryRoot(t, srv)
	file := filepath.Join(root, "recursion.md")

	body := do(t, srv, http.MethodGet, "/review/panel?path=recursion.md").Body.String()
	mustContain(t, body, `name="path" value="recursion.md"`, "# Recursão", "A recursão tem a propriedade 1.",
		`hx-post="/review/panel/note"`, "Salvar", "Salva direto no arquivo")
	mustNotContain(t, body, "Recarregar")
	version := panelVersion(t, body)

	text := "# Recursão\n\nA recursão tem a propriedade nova.\n"
	rec := post(t, srv, "/review/panel/note", url.Values{"path": {"recursion.md"}, "version": {version}, "text": {text}})
	mustContain(t, rec.Body.String(), "Nota salva.", "propriedade nova")
	got, _ := os.ReadFile(file)
	if string(got) != text {
		t.Errorf("file = %q, want %q", got, text)
	}
	if v := panelVersion(t, rec.Body.String()); v != noteedit.Hash(got) {
		t.Errorf("version after save = %s, want the file's", v)
	}

	// Not a Note Edit: nothing in Change Review or Note History.
	edits := do(t, srv, http.MethodGet, "/edits").Body.String()
	mustNotContain(t, edits, "propriedade nova")
	hist := do(t, srv, http.MethodGet, "/history").Body.String()
	mustNotContain(t, hist, "recursion.md")
}

func TestNoteEditorRefusesToOverwriteAChangedFile(t *testing.T) {
	srv, _ := reviewServer(t, 2)
	file := filepath.Join(libraryRoot(t, srv), "recursion.md")
	version := panelVersion(t, do(t, srv, http.MethodGet, "/review/panel?path=recursion.md").Body.String())

	other := []byte("# Recursão\n\nEditado em outro programa.\n")
	if err := os.WriteFile(file, other, 0o600); err != nil {
		t.Fatal(err)
	}
	rec := post(t, srv, "/review/panel/note", url.Values{"path": {"recursion.md"}, "version": {version}, "text": {"meu texto"}})
	body := rec.Body.String()
	mustContain(t, body, "O arquivo mudou no disco", "Recarregar", "meu texto",
		`hx-get="/review/panel/note?path=recursion.md"`, "disabled")
	if got, _ := os.ReadFile(file); string(got) != string(other) {
		t.Errorf("the other change was overwritten: %q", got)
	}

	// Recarregar shows what is on disk now, with its version.
	body = do(t, srv, http.MethodGet, "/review/panel/note?path=recursion.md").Body.String()
	mustContain(t, body, "Editado em outro programa.")
	mustNotContain(t, body, "Recarregar", "O arquivo mudou")
	if panelVersion(t, body) != noteedit.Hash(other) {
		t.Error("reloaded version is not the file's")
	}
}

func TestNoteEditorKeepsLineEndingsAndBOM(t *testing.T) {
	srv, _ := reviewServer(t, 1)
	file := filepath.Join(libraryRoot(t, srv), "recursion.md")
	if err := os.WriteFile(file, []byte("\xEF\xBB\xBF# Recursão\r\n\r\nUma linha.\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := do(t, srv, http.MethodGet, "/review/panel?path=recursion.md").Body.String()
	m := noteTextArea.FindStringSubmatch(body)
	if m == nil || strings.ContainsAny(html.UnescapeString(m[1]), "\r\uFEFF") {
		t.Fatalf("the editor shows the BOM or CR: %q", m)
	}
	// A browser submits textarea newlines as CRLF; a lone LF must also work.
	post(t, srv, "/review/panel/note", url.Values{
		"path": {"recursion.md"}, "version": {panelVersion(t, body)},
		"text": {"# Recursão\r\n\r\nDuas\nlinhas.\r\n"},
	})
	got, _ := os.ReadFile(file)
	if want := "\xEF\xBB\xBF# Recursão\r\n\r\nDuas\r\nlinhas.\r\n"; string(got) != want {
		t.Errorf("file = %q, want %q", got, want)
	}
}

func TestNoteEditorRefusesPathsOutsideTheLibrary(t *testing.T) {
	srv, _ := reviewServer(t, 1)
	root := libraryRoot(t, srv)
	outside := filepath.Join(filepath.Dir(root), "outside-"+filepath.Base(root)+".md")
	if err := os.WriteFile(outside, []byte("segredo"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(outside) })
	rel := "../" + filepath.Base(outside)

	body := do(t, srv, http.MethodGet, "/review/panel?path="+url.QueryEscape(rel)).Body.String()
	mustContain(t, body, "Não foi possível abrir a nota")
	mustNotContain(t, body, "segredo", "<textarea")

	body = post(t, srv, "/review/panel/note", url.Values{"path": {rel}, "version": {noteedit.Hash([]byte("segredo"))}, "text": {"pwned"}}).Body.String()
	mustContain(t, body, "Não foi possível salvar a nota")
	if got, _ := os.ReadFile(outside); string(got) != "segredo" {
		t.Errorf("a file outside the Library was written: %q", got)
	}
	// Only Markdown files: the app's own state and other files stay out.
	body = do(t, srv, http.MethodGet, "/review/panel?path=.gitignore").Body.String()
	mustContain(t, body, "Não foi possível abrir a nota")
}
