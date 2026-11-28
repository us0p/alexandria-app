package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/workspace"
)

type tick struct{ t time.Time }

func (c *tick) Now() time.Time { c.t = c.t.Add(time.Second); return c.t }

// editLibrary is a real Library folder with two Notes lacking an id.
func editLibrary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for p, src := range map[string]string{
		"notes/recursion.md": "---\ntags: [algorithms]\n---\n# Recursion\n\nA function that calls itself.\n",
		"notes/stack.md":     "---\nid: stk\ntags: [algorithms]\n---\n# Stack\n\nLIFO.\n",
		"loose.md":           "# Loose\n\nNo frontmatter.\n",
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

// editServer opens root with a real workspace.
func editServer(t *testing.T, root string, cfg workspace.Config) *Server {
	t.Helper()
	if cfg.ConfigDir == "" {
		cfg.ConfigDir, cfg.CacheDir = t.TempDir(), t.TempDir()
	}
	if cfg.Clock == nil {
		cfg.Clock = &tick{t: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)}
	}
	srv := newServerWith(t, Options{Workspaces: func(ctx context.Context, root string) (Workspace, error) {
		return workspace.Open(ctx, root, cfg)
	}})
	t.Cleanup(func() { _ = srv.Close() })
	if err := srv.OpenLibrary(root); err != nil {
		t.Fatal(err)
	}
	return srv
}

func post(t *testing.T, h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var editIDs = regexp.MustCompile(`name="edit" value="([0-9a-f]+)"`)

func TestChangeReviewApproveDeselectAndPostpone(t *testing.T) {
	root := editLibrary(t)
	srv := editServer(t, root, workspace.Config{})

	body := do(t, srv, http.MethodGet, "/edits").Body.String()
	mustContain(t, body, "Revisão de mudanças", "Gerar ids que faltam", "Nenhuma edição pendente", `href="/edits"`)

	body = post(t, srv, "/edits/ids", nil).Body.String()
	mustContain(t, body, "2 ids propostos", "loose.md", "notes/recursion.md", `name="file" value="loose.md" checked`,
		"Adicionar id", "c-diff__line--add", "id: 20261128-recursion", "Aprovar selecionadas", "Antes", "Depois",
		`id="edit-badge"`, `title="Edições esperando revisão">2`)
	ids := editIDs.FindAllStringSubmatch(body, -1)
	if len(ids) != 2 {
		t.Fatalf("edit checkboxes = %v", ids)
	}
	// The files are listed in path order: loose.md, then notes/recursion.md.
	loose, rec := ids[0][1], ids[1][1]

	// Deselect loose.md's file (its edit stays checked): it is postponed.
	body = post(t, srv, "/edits/approve", url.Values{"file": {"notes/recursion.md"}, "edit": {loose, rec}}).Body.String()
	mustContain(t, body, "1 edição escrita nas notas", "1 adiada para a próxima revisão", "loose.md")
	if got := readFile(t, root, "notes/recursion.md"); !strings.HasPrefix(got, "---\nid: 20261128-recursion\ntags:") {
		t.Errorf("recursion.md = %q", got)
	}
	if strings.Contains(readFile(t, root, "loose.md"), "id:") {
		t.Error("a deselected file must not be written")
	}
	// The app's own edit was applied as a Scan straight away.
	today := do(t, srv, http.MethodGet, "/").Body.String()
	mustNotContain(t, today, "Aplicar")
	if n, _ := srv.current.lib.Note("notes/recursion.md"); n.ID != "20261128-recursion" {
		t.Errorf("open Library still has id %q", n.ID)
	}

	// Deselect the edit itself: nothing selected.
	body = post(t, srv, "/edits/approve", url.Values{"file": {"loose.md"}}).Body.String()
	mustContain(t, body, "Nenhuma edição selecionada")
	body = post(t, srv, "/edits/approve", url.Values{"file": {"loose.md"}, "edit": {loose}}).Body.String()
	mustContain(t, body, "1 edição escrita nas notas", "Nenhuma edição pendente")
	if !strings.HasPrefix(readFile(t, root, "loose.md"), "---\nid: 20261128-loose\n---\n# Loose") {
		t.Errorf("loose.md = %q", readFile(t, root, "loose.md"))
	}
}

func approveAllIDs(t *testing.T, srv *Server) {
	t.Helper()
	body := post(t, srv, "/edits/ids", nil).Body.String()
	form := url.Values{"file": {"loose.md", "notes/recursion.md"}}
	for _, m := range editIDs.FindAllStringSubmatch(body, -1) {
		form.Add("edit", m[1])
	}
	post(t, srv, "/edits/approve", form)
}

var revertForm = regexp.MustCompile(`name="id" value="([0-9a-f]+)">\s*<input type="hidden" name="path" value="([^"]+)">\s*<button class="c-button c-button--ghost" type="submit">Desfazer`)

func TestHistoryShowsAndRevertsEdits(t *testing.T) {
	root := editLibrary(t)
	srv := editServer(t, root, workspace.Config{})
	original := readFile(t, root, "loose.md")
	approveAllIDs(t, srv)

	body := do(t, srv, http.MethodGet, "/history?path=loose.md").Body.String()
	mustContain(t, body, "Histórico das notas", "loose.md", "notes/recursion.md", "Adicionar id", "Desfazer esta edição", "c-diff")
	m := revertForm.FindStringSubmatch(body)
	if m == nil || m[2] != "loose.md" {
		t.Fatalf("no revert form in %s", body)
	}
	body = post(t, srv, "/history/revert", url.Values{"id": {m[1]}, "path": {"loose.md"}}).Body.String()
	mustContain(t, body, "Edição desfeita na nota.", "Desfeita", "Desfazer")
	if got := readFile(t, root, "loose.md"); got != original {
		t.Errorf("loose.md = %q, want the original", got)
	}
	body = post(t, srv, "/history/revert", url.Values{"id": {m[1]}, "path": {"loose.md"}}).Body.String()
	mustContain(t, body, "Esta edição já foi desfeita.")
}

var (
	conflictHash = regexp.MustCompile(`name="hash" value="([0-9a-f]+)"`)
	conflictID   = regexp.MustCompile(`name="id" value="([0-9a-f]+)">\s*<input type="hidden" name="hash"`)
)

func TestRevertConflictIsResolvedInTheEditor(t *testing.T) {
	root := editLibrary(t)
	srv := editServer(t, root, workspace.Config{})
	approveAllIDs(t, srv)
	body := do(t, srv, http.MethodGet, "/history?path=loose.md").Body.String()
	m := revertForm.FindStringSubmatch(body)
	// The user changes the id line the app wrote.
	mine := strings.Replace(readFile(t, root, "loose.md"), "id: 20261128-loose", "id: my-loose", 1)
	if err := os.WriteFile(filepath.Join(root, "loose.md"), []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := post(t, srv, "/history/revert", url.Values{"id": {m[1]}, "path": {"loose.md"}})
	body = rec.Body.String()
	mustContain(t, body, "Você mudou as mesmas linhas", "Sua versão", "Versão do app", "id: my-loose",
		"Manter a minha", "Usar a do app", "Editar manualmente", "Trecho 1", "Salvar o resultado", "Descartar a edição do app",
		`title="Conflitos para resolver">1 conflito`)
	if !strings.HasPrefix(rec.Header().Get("HX-Push-Url"), "/edits/conflicts?id=") {
		t.Errorf("push url = %q", rec.Header().Get("HX-Push-Url"))
	}
	hash := conflictHash.FindStringSubmatch(body)[1]
	id := conflictID.FindStringSubmatch(body)[1]

	// A stale form is refused and the editor is shown again.
	body = post(t, srv, "/edits/conflicts/resolve", url.Values{"id": {id}, "hash": {"old"}, "path": {"loose.md"}, "conflicts": {"1"}, "take-0": {"app"}}).Body.String()
	mustContain(t, body, "O arquivo mudou enquanto você resolvia", "Sua versão")
	body = post(t, srv, "/edits/conflicts/resolve", url.Values{"id": {id}, "hash": {hash}, "path": {"loose.md"}, "conflicts": {"1"}}).Body.String()
	mustContain(t, body, "Escolha o que fazer com o trecho 1")

	body = post(t, srv, "/edits/conflicts/resolve", url.Values{
		"id": {id}, "hash": {hash}, "path": {"loose.md"}, "conflicts": {"1"},
		"take-0": {"manual"}, "text-0": {"---\r\nid: chosen\r\ntags: [misc]\r\n---\r\n"},
	}).Body.String()
	mustContain(t, body, "Conflito resolvido e nota salva.", "Nenhum conflito para resolver.")
	got := readFile(t, root, "loose.md")
	if got != "---\nid: chosen\ntags: [misc]\n---\n# Loose\n\nNo frontmatter.\n" {
		t.Errorf("loose.md = %q", got)
	}
	if strings.Contains(got, "<<<<<<<") || strings.Contains(got, ">>>>>>>") {
		t.Error("conflict markers written")
	}
	hist := do(t, srv, http.MethodGet, "/history?path=loose.md").Body.String()
	mustContain(t, hist, "conflito resolvido", "Desfazer")
}

func TestApproveConflictCanBeDismissed(t *testing.T) {
	root := editLibrary(t)
	srv := editServer(t, root, workspace.Config{})
	body := post(t, srv, "/edits/ids", nil).Body.String()
	ids := editIDs.FindAllStringSubmatch(body, -1)
	mine := "# Loose\n\nEdited by me first.\n"
	if err := os.WriteFile(filepath.Join(root, "loose.md"), []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	body = post(t, srv, "/edits/approve", url.Values{"file": {"loose.md"}, "edit": {ids[0][1]}}).Body.String()
	mustContain(t, body, "0 edições escritas nas notas", "1 ficou em conflito com mudanças suas")

	body = do(t, srv, http.MethodGet, "/edits/conflicts").Body.String()
	// The user's change does not touch the id: the merge is clean, but
	// the file changed after the review, so the user confirms it.
	mustContain(t, body, "Conflitos", "c-chip--conflict", "loose.md", "Nenhum trecho em conflito", "Edited by me first.", `name="conflicts" value="0"`)
	id := conflictID.FindStringSubmatch(body)[1]
	body = post(t, srv, "/edits/conflicts/dismiss", url.Values{"id": {id}}).Body.String()
	mustContain(t, body, "Edição descartada", "Nenhum conflito para resolver.")
	if readFile(t, root, "loose.md") != mine {
		t.Error("dismissing must leave the file alone")
	}
}

func TestFlagClaimProposesCorrection(t *testing.T) {
	root := editLibrary(t)
	extract := &llmtest.Fake{Func: func(llm.Request) (llm.Response, error) {
		data, _ := json.Marshal(map[string]any{"claims": []map[string]any{{"statement": "A function that calls itself.", "start_line": 3, "end_line": 3}}})
		return llm.Response{Text: string(data)}, nil
	}}
	fix := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: `{"changed": true, "lines": ["A function that calls itself until a base case."], "reason": "Faltava o caso base."}`}}}}
	cfg := workspace.Config{
		Extraction: workspace.ExtractionConfig{
			NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: extract}, nil },
			Only:         []string{"notes/recursion.md"},
		},
		NoteEdits: workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return fix, nil }},
	}
	srv := editServer(t, root, cfg)
	ws := srv.currentWorkspace()
	deadline := time.Now().Add(5 * time.Second)
	var cs []claims.Claim
	for len(cs) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no Claims extracted")
		}
		time.Sleep(10 * time.Millisecond)
		cs, _ = ws.NoteClaims(t.Context(), "notes/recursion.md")
	}

	panel := do(t, srv, http.MethodGet, claimsURL("notes/recursion.md")).Body.String()
	mustContain(t, panel, "A nota está errada aqui", `hx-post="/claims/flag"`, `name="claim" value="`+cs[0].ID+`"`, "Propor correção")

	body := post(t, srv, "/claims/flag", url.Values{"path": {"notes/recursion.md"}, "claim": {cs[0].ID}, "comment": {"falta o caso base"}}).Body.String()
	mustContain(t, body, `id="claims-panel"`, "Correção proposta", `id="edit-badge" class="c-edit-badge" hx-swap-oob="true"`)
	if calls := fix.Calls(); len(calls) != 1 || !strings.Contains(calls[0].User, "<comment>falta o caso base</comment>") {
		t.Errorf("correction calls = %+v", calls)
	}
	review := do(t, srv, http.MethodGet, "/edits").Body.String()
	mustContain(t, review, "Correção", "Faltava o caso base.", "Seu comentário: falta o caso base", "until a base case.")

	// The model finding nothing to fix is explained.
	fix.Replies = []llmtest.Reply{{Resp: llm.Response{Text: `{"changed": false, "lines": [], "reason": "ok"}`}}}
	body = post(t, srv, "/claims/flag", url.Values{"path": {"notes/recursion.md"}, "claim": {cs[0].ID}}).Body.String()
	mustContain(t, body, "não encontrou o que corrigir")
}

func TestNoteEditScreensWithoutEditor(t *testing.T) {
	srv, _ := claimsServer(t)
	for _, p := range []string{"/edits", "/edits/conflicts", "/history"} {
		body := do(t, srv, http.MethodGet, p).Body.String()
		mustContain(t, body, "não estão disponíveis neste modo")
		mustNotContain(t, body, `id="edit-badge"`)
	}
	body := post(t, srv, "/edits/ids", nil).Body.String()
	mustContain(t, body, "não estão disponíveis")
	if rec := do(t, newTestServer(t), http.MethodGet, "/edits"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Escolha a pasta da Library") {
		t.Errorf("no Library open: %d", rec.Code)
	}
}

func TestCleanMergeOfAChangedFileIsConfirmed(t *testing.T) {
	root := editLibrary(t)
	srv := editServer(t, root, workspace.Config{})
	ids := editIDs.FindAllStringSubmatch(post(t, srv, "/edits/ids", nil).Body.String(), -1)
	if err := os.WriteFile(filepath.Join(root, "loose.md"), []byte("# Loose\n\nEdited by me first.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	post(t, srv, "/edits/approve", url.Values{"file": {"loose.md"}, "edit": {ids[0][1]}})
	body := do(t, srv, http.MethodGet, "/edits/conflicts").Body.String()
	hash, id := conflictHash.FindStringSubmatch(body)[1], conflictID.FindStringSubmatch(body)[1]
	body = post(t, srv, "/edits/conflicts/resolve", url.Values{"id": {id}, "hash": {hash}, "path": {"loose.md"}, "conflicts": {"0"}}).Body.String()
	mustContain(t, body, "Conflito resolvido e nota salva.")
	if got := readFile(t, root, "loose.md"); got != "---\nid: 20261128-loose\n---\n# Loose\n\nEdited by me first.\n" {
		t.Errorf("loose.md = %q", got)
	}
}
