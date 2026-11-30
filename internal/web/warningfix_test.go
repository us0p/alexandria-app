package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/workspace"
)

func warnFixLibrary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for p, src := range map[string]string{
		"noid.md":     "---\ntags: [x]\n---\n# No id\n",
		"noid2.md":    "---\ntags: [x]\n---\n# No id 2\n",
		"notopics.md": "---\nid: nt\n---\n# Maps\n\nAbout maps.\n",
		"dup/a.md":    "---\nid: same\ncreated: 2026-01-01\ntags: [x]\n---\n# A\n",
		"dup/b.md":    "---\nid: same\ntags: [x]\n---\n# B\n",
		"bad.md":      "---\nid: bad\ntags: [x]\n---\n# Bad\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestWarningsOfferFixesAndMarkPendingOnes(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"topics":["x"],"reason":"Trata de mapas."}`}}}}
	cfg := workspace.Config{NoteEdits: workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return fake, nil }}}
	root := warnFixLibrary(t)
	srv := editServer(t, root, cfg)

	body := do(t, srv, http.MethodGet, "/warnings").Body.String()
	mustContain(t, body, `id="warning-list"`, "Sem id", "Sugerir para todos (2)", "Sugerir correção", `hx-post="/warnings/fix"`,
		`hx-post="/warnings/fix-all"`, `name="code" value="missing-id"`, `name="code" value="missing-topics"`, "Fica com o id", "htmx-indicator")
	mustNotContain(t, body, "Em Mudanças pendentes")

	// One fix lands in Change Review; the badge is swapped out of band.
	got := post(t, srv, "/warnings/fix", url.Values{"path": {"noid.md"}, "code": {"missing-id"}}).Body.String()
	mustContain(t, got, "Correção proposta para noid.md", "✓ Em Mudanças pendentes", "Sugerir para todos (1)", `id="edit-badge" class="c-edit-badge" hx-swap-oob="true"`)
	if strings.Contains(got, "<html") {
		t.Error("a fix answers with the list fragment")
	}
	review := do(t, srv, http.MethodGet, "/edits").Body.String()
	mustContain(t, review, "Adicionar id", "noid.md")
	if strings.Contains(readFile(t, root, "noid.md"), "id:") {
		t.Error("nothing is written before approval")
	}

	// Asking again does not propose twice.
	again := post(t, srv, "/warnings/fix", url.Values{"path": {"noid.md"}, "code": {"missing-id"}}).Body.String()
	mustContain(t, again, "já está em Mudanças pendentes")

	// "All of this kind" skips the pending one.
	all := post(t, srv, "/warnings/fix-all", url.Values{"code": {"missing-id"}}).Body.String()
	mustContain(t, all, "1 correção proposta", "1 já estava em Mudanças pendentes")
	mustNotContain(t, all, "Sugerir para todos (2)")

	// The keeper of a duplicated id gets an explanation, the other a fix.
	keeper := post(t, srv, "/warnings/fix", url.Values{"path": {"dup/a.md"}, "code": {"duplicate-id"}}).Body.String()
	mustContain(t, keeper, "fica com o id")
	other := post(t, srv, "/warnings/fix", url.Values{"path": {"dup/b.md"}, "code": {"duplicate-id"}}).Body.String()
	mustContain(t, other, "Correção proposta para dup/b.md")

	// An LLM fix.
	llmFix := post(t, srv, "/warnings/fix", url.Values{"path": {"notopics.md"}, "code": {"missing-topics"}}).Body.String()
	mustContain(t, llmFix, "Correção proposta para notopics.md")
	if calls := fake.Calls(); len(calls) != 1 || calls[0].Purpose != llm.PurposeWarningFix {
		t.Errorf("calls = %+v", calls)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/edits").Body.String(), "Adicionar Tópicos", "Trata de mapas.", "Corrigir id repetido")
}

func TestWarningFixErrorsAreNotices(t *testing.T) {
	srv := editServer(t, warnFixLibrary(t), workspace.Config{})
	// No LLM configured: an error notice, nothing proposed.
	body := post(t, srv, "/warnings/fix", url.Values{"path": {"notopics.md"}, "code": {"missing-topics"}}).Body.String()
	mustContain(t, body, "c-notice--error")
	body = post(t, srv, "/warnings/fix-all", url.Values{"code": {"missing-topics"}}).Body.String()
	mustContain(t, body, "c-notice--error")
	// An unreadable file has no fix.
	body = post(t, srv, "/warnings/fix", url.Values{"path": {"x.md"}, "code": {"unreadable"}}).Body.String()
	mustContain(t, body, "não tem correção automática")
}

func TestWarningFixWithoutEditor(t *testing.T) {
	srv, _ := openServer(t)
	body := post(t, srv, "/warnings/fix", url.Values{"path": {"loose.md"}, "code": {"missing-id"}}).Body.String()
	mustContain(t, body, "não estão disponíveis neste modo")
	mustNotContain(t, body, "Sugerir correção")
	mustNotContain(t, do(t, srv, http.MethodGet, "/warnings").Body.String(), "Sugerir correção")
}
