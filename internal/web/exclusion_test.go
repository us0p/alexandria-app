package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/settings"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// ignoringWorkspace is a fake workspace that keeps the Exclusion Rules.
type ignoringWorkspace struct {
	fakeWorkspace
	rules   string
	preview workspace.ExclusionPreview
	setErr  error
	sets    int
	drafts  []string
}

func (w *ignoringWorkspace) ExclusionRules(context.Context) (string, error) {
	return w.rules, nil
}

func (w *ignoringWorkspace) SetExclusionRules(_ context.Context, text string) error {
	if w.setErr != nil {
		return w.setErr
	}
	if problems := library.ValidateRules(text); len(problems) > 0 {
		return &library.InvalidRulesError{Problems: problems}
	}
	w.sets++
	w.rules = text
	return nil
}

func (w *ignoringWorkspace) PreviewExclusionRules(_ context.Context, draft string) (workspace.ExclusionPreview, error) {
	w.drafts = append(w.drafts, draft)
	p := w.preview
	p.Problems = library.ValidateRules(draft)
	return p, nil
}

// exclusionServer opens the fixture Library (notes/ with three Notes, one of
// them in notes/golang/) on a workspace that keeps Exclusion Rules.
func exclusionServer(t *testing.T, rules ...string) (*Server, *ignoringWorkspace) {
	t.Helper()
	ws := &ignoringWorkspace{rules: strings.Join(rules, "\n")}
	open := func(context.Context, string) (Workspace, error) { return ws, nil }
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}, Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	return srv, ws
}

func TestSettingsShowsTheRulesCardWithTheSavedText(t *testing.T) {
	srv, ws := exclusionServer(t, "# copied", "clippings/")
	ws.preview = workspace.ExclusionPreview{Excluded: 2}
	body := do(t, srv, http.MethodGet, "/settings").Body.String()
	mustContain(t, body, `id="exclusion-card"`, "Regras de exclusão", `data-help`, "Escolher na Biblioteca…", "Salvar regras", "Prévia", "2 notas excluídas",
		`id="exclusion-text"`, "# copied\nclippings/</textarea>", `hx-trigger="input changed delay:400ms"`, `hx-post="/settings/exclusion/preview"`,
		`hx-post="/settings/exclusion"`, `hx-post="/settings/exclusion/picker"`, "formato do .gitignore")
	mustNotContain(t, body, "Pastas estudadas", "ZgotmplZ", "serão aposentadas", "linha 1")
}

func TestSettingsWithoutALibraryHasNoRulesCard(t *testing.T) {
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}})
	mustNotContain(t, do(t, srv, http.MethodGet, "/settings").Body.String(), "exclusion-card", "Regras de exclusão")
}

func TestSettingsWithAWorkspaceWithoutRulesHasNoRulesCard(t *testing.T) {
	ws := &workspaces{}
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}, Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: ws.open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, do(t, srv, http.MethodGet, "/settings").Body.String(), "exclusion-card")
	for _, p := range []string{"/settings/exclusion/preview", "/settings/exclusion/picker", "/settings/exclusion/picker/apply"} {
		if rec := postForm(t, srv, p, url.Values{}); rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", p, rec.Code)
		}
	}
	if rec := postForm(t, srv, "/settings/exclusion", url.Values{}); rec.Code != http.StatusOK {
		t.Errorf("save status = %d, want the settings screen", rec.Code)
	}
}

func TestPreviewReportsCountsDeltaAndClaimsWithoutSaving(t *testing.T) {
	srv, ws := exclusionServer(t)
	ws.preview = workspace.ExclusionPreview{Excluded: 84, NewlyExcluded: 12, NewlyIncluded: 3, ClaimsRetired: 31, ClaimsRestored: 1}
	rec := postForm(t, srv, "/settings/exclusion/preview", url.Values{"rules": {"clippings/"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	mustContain(t, body, `id="exclusion-preview"`, "84 notas excluídas", "+12 notas desde o que está salvo", "−3 notas desde o que está salvo",
		"31 Afirmações serão aposentadas", `c-exclusion__retired`, "1 Afirmação volta com o histórico", `c-exclusion__restored`)
	mustNotContain(t, body, "<html", "hx-swap-oob", "linhas que não são")
	if ws.sets != 0 {
		t.Error("a preview must not save")
	}
	if want := []string{"clippings/"}; !slices.Equal(ws.drafts, want) {
		t.Errorf("drafts = %q, want %q", ws.drafts, want)
	}

	// Nothing changes: no delta and no Claims lines.
	ws.preview = workspace.ExclusionPreview{Excluded: 1}
	body = postForm(t, srv, "/settings/exclusion/preview", url.Values{"rules": {""}}).Body.String()
	mustContain(t, body, "1 nota excluída")
	mustNotContain(t, body, "desde o que está salvo", "serão aposentadas", "Afirmação volta")
}

func TestPreviewListsInvalidLinesWithNumberAndReason(t *testing.T) {
	srv, _ := exclusionServer(t)
	body := postForm(t, srv, "/settings/exclusion/preview", url.Values{"rules": {"ok/\n[abc\n"}}).Body.String()
	mustContain(t, body, "Linhas que não são regras válidas", "linha 2:", "[abc", "padrão inválido: confira os colchetes")
	mustNotContain(t, body, "linha 1:")
}

func TestPreviewInEnglish(t *testing.T) {
	srv, ws := exclusionServer(t)
	ws.preview = workspace.ExclusionPreview{Excluded: 1, ClaimsRetired: 1}
	postForm(t, srv, "/settings/language", url.Values{"language": {"en"}})
	body := postForm(t, srv, "/settings/exclusion/preview", url.Values{"rules": {"x"}}).Body.String()
	mustContain(t, body, "Preview", "1 note excluded", "1 Claim will be retired")
	body = do(t, srv, http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "Exclusion rules", "Choose in the Library…", "Save rules")
}

func TestSavingValidRulesSavesThemAndShowsTheNotice(t *testing.T) {
	srv, ws := exclusionServer(t)
	rec := postForm(t, srv, "/settings/exclusion", url.Values{"rules": {"clippings/\n!clippings/keep.md"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	mustContain(t, rec.Body.String(), "Regras de exclusão salvas.", `id="exclusion-card"`, "clippings/\n!clippings/keep.md</textarea>")
	if ws.rules != "clippings/\n!clippings/keep.md" || ws.sets != 1 {
		t.Errorf("rules = %q after %d sets", ws.rules, ws.sets)
	}
}

func TestSavingInvalidRulesSavesNothingAndKeepsTheDraft(t *testing.T) {
	srv, ws := exclusionServer(t, "old/")
	rec := postForm(t, srv, "/settings/exclusion", url.Values{"rules": {"fine/\n[bad"}})
	body := rec.Body.String()
	mustContain(t, body, "Algumas linhas não são regras válidas", "linha 2:", "[bad", "fine/\n[bad</textarea>", `aria-invalid="true"`)
	mustNotContain(t, body, "Regras de exclusão salvas.")
	if ws.rules != "old/" || ws.sets != 0 {
		t.Errorf("rules = %q after %d sets, want the old ones untouched", ws.rules, ws.sets)
	}
}

func TestSavingRulesFailureIsReported(t *testing.T) {
	srv, ws := exclusionServer(t)
	ws.setErr = errors.New("disk full")
	body := postForm(t, srv, "/settings/exclusion", url.Values{"rules": {"x/"}}).Body.String()
	mustContain(t, body, "Não consegui salvar as regras", "disk full", "x/</textarea>")
}

func pickerBody(t *testing.T, srv *Server, form url.Values) string {
	t.Helper()
	rec := postForm(t, srv, "/settings/exclusion/picker", form)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	return rec.Body.String()
}

func TestPickerRendersTheTreeWithNoteCountsAndNoRulesTicked(t *testing.T) {
	srv, _ := exclusionServer(t)
	body := pickerBody(t, srv, url.Values{"rules": {""}})
	mustContain(t, body, `<dialog id="exclusion-dialog"`, "Escolher o que excluir", "Filtrar pastas e arquivos…", "<details", `data-picker-filter`,
		`name="pick" value="notes"`, `name="pick" value="notes/golang"`, `value="notes/golang/go_maps.md"`, "3 notas", "1 nota",
		"Nenhuma mudança nas regras ainda.", "Cancelar", "Adicionar às regras", `<input type="hidden" name="rules" value="">`,
		`hx-post="/settings/exclusion/picker/summary"`, `hx-post="/settings/exclusion/picker/apply"`)
	mustNotContain(t, body, " checked", " disabled", "pega ")
	if strings.Index(body, `value="notes"`) > strings.Index(body, `value="notes/golang"`) {
		t.Error("a folder must come before its children")
	}
}

func TestPickerShowsOwnLinesTickedAndPatternMatchesTickedDimmedAndLocked(t *testing.T) {
	srv, _ := exclusionServer(t)
	// notes/golang is excluded by its own line; recursion.md by a pattern the
	// user wrote.
	body := pickerBody(t, srv, url.Values{"rules": {"/notes/golang/\nrecursion.*"}})
	mustContain(t, body, `value="notes/golang" checked`, `value="notes/recursion.md" checked disabled`, "pega recursion.*", "is-locked")
	// The Note inside the excluded folder is locked too, by the folder's line.
	mustContain(t, body, `value="notes/golang/go_maps.md" checked disabled`, "pega /notes/golang/")
	// The folder with its own line can be unticked: it carries the summary hook.
	if !strings.Contains(body, `value="notes/golang" checked hx-post=`) {
		t.Errorf("an own-line entry must stay togglable:\n%s", body)
	}
	mustNotContain(t, body, `value="notes/linked_lists.md" checked`, `value="notes" checked`)
}

func TestPickerComputesAgainstTheDraftNotTheSavedText(t *testing.T) {
	srv, _ := exclusionServer(t, "/notes/golang/")
	body := pickerBody(t, srv, url.Values{"rules": {"/notes/recursion.md"}})
	mustContain(t, body, `value="notes/recursion.md" checked`)
	mustNotContain(t, body, `value="notes/golang" checked`)
}

func TestPickerWithAnEmptyLibrary(t *testing.T) {
	srv, _ := exclusionServer(t)
	srv.mu.Lock()
	srv.current.lib = &library.Library{}
	srv.mu.Unlock()
	mustContain(t, pickerBody(t, srv, url.Values{}), "A Biblioteca ainda não tem notas.")
}

func TestPickerSummaryCountsLinesToAddAndRemove(t *testing.T) {
	srv, _ := exclusionServer(t)
	sum := func(form url.Values) string {
		rec := postForm(t, srv, "/settings/exclusion/picker/summary", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		return rec.Body.String()
	}
	mustContain(t, sum(url.Values{"rules": {""}}), `id="picker-summary"`, "Nenhuma mudança nas regras ainda.")
	mustContain(t, sum(url.Values{"rules": {""}, "pick": {"notes/golang", "notes/recursion.md"}}), "2 linhas para adicionar")
	mustContain(t, sum(url.Values{"rules": {"/notes/golang/"}, "pick": {"notes/recursion.md"}}), "1 linha para adicionar · 1 linha para remover")
	mustContain(t, sum(url.Values{"rules": {"/notes/golang/"}}), "1 linha para remover")
}

func TestApplyWritesTheTicksIntoTheTextareaWithoutSaving(t *testing.T) {
	srv, ws := exclusionServer(t)
	ws.preview = workspace.ExclusionPreview{Excluded: 3}
	rec := postForm(t, srv, "/settings/exclusion/picker/apply", url.Values{"rules": {"# mine\n*.tmp"}, "pick": {"notes/golang", "notes/recursion.md"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	mustContain(t, body, `id="exclusion-text"`, "# mine\n*.tmp\n/notes/golang/\n/notes/recursion.md</textarea>", `id="exclusion-preview"`, `hx-swap-oob="true"`, "3 notas excluídas")
	if ws.sets != 0 {
		t.Error("applying the picker must not save")
	}
	if got := ws.drafts[len(ws.drafts)-1]; got != "# mine\n*.tmp\n/notes/golang/\n/notes/recursion.md" {
		t.Errorf("preview computed for %q", got)
	}
}

func TestApplyUntickRemovesOnlyTheExactLine(t *testing.T) {
	srv, _ := exclusionServer(t)
	body := postForm(t, srv, "/settings/exclusion/picker/apply", url.Values{"rules": {"/notes/golang/\n*.excalidraw.md\nrecursion.*"}, "pick": {}}).Body.String()
	mustContain(t, body, "*.excalidraw.md\nrecursion.*</textarea>")
	mustNotContain(t, body, "/notes/golang/")
}

func TestApplyKeepsHandWrittenPatternsLocked(t *testing.T) {
	srv, _ := exclusionServer(t)
	// recursion.md is caught by a pattern: its tick is not submitted (the box
	// is disabled), and even a forged one changes nothing.
	body := postForm(t, srv, "/settings/exclusion/picker/apply", url.Values{"rules": {"recursion.*"}, "pick": {"notes/recursion.md"}}).Body.String()
	mustContain(t, body, "recursion.*</textarea>")
	mustNotContain(t, body, "/notes/recursion.md")
}

func TestApplyPicksTable(t *testing.T) {
	notes := []string{"notes/golang/go_maps.md", "notes/recursion.md", "notes/linked_lists.md", "a[1]/x*.md"}
	tree := func(text string) []library.TreeEntry {
		rs, _ := library.ParseRules(text)
		return library.Tree(notes, rs)
	}
	tests := []struct {
		name       string
		text       string
		picked     []string
		want       string
		add, remov []string
	}{
		{name: "nothing ticked nothing excluded", text: "", want: ""},
		{name: "tick a folder", text: "", picked: []string{"notes/golang"}, want: "/notes/golang/", add: []string{"/notes/golang/"}},
		{name: "tick a file", text: "", picked: []string{"notes/recursion.md"}, want: "/notes/recursion.md", add: []string{"/notes/recursion.md"}},
		{name: "appends after a trailing newline", text: "a/\n\n", picked: []string{"notes/recursion.md"}, want: "a/\n/notes/recursion.md", add: []string{"/notes/recursion.md"}},
		{name: "special characters are escaped", text: "", picked: []string{"a[1]", "a[1]/x*.md"}, want: "/a\\[1]/\n/a\\[1]/x\\*.md", add: []string{"/a\\[1]/", "/a\\[1]/x\\*.md"}},
		{name: "untick removes its own line", text: "x\n/notes/golang/\ny", picked: nil, want: "x\ny", remov: []string{"/notes/golang/"}},
		{name: "untick keeps the pattern that also catches it", text: "go_*\n/notes/golang/", picked: nil, want: "go_*", remov: []string{"/notes/golang/"}},
		{name: "kept ticks change nothing", text: "/notes/golang/", picked: []string{"notes/golang"}, want: "/notes/golang/"},
		{name: "locked entries ignore ticks", text: "recursion.*", picked: []string{"notes/recursion.md"}, want: "recursion.*"},
		{name: "children of an excluded folder are locked", text: "/notes/", picked: []string{"notes", "notes/recursion.md"}, want: "/notes/"},
		{name: "add and remove together", text: "/notes/golang/", picked: []string{"notes/recursion.md"}, want: "/notes/recursion.md", add: []string{"/notes/recursion.md"}, remov: []string{"/notes/golang/"}},
		{name: "windows line endings", text: "x\r\n/notes/golang/\r\n", picked: nil, want: "x", remov: []string{"/notes/golang/"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			picked := map[string]bool{}
			for _, p := range tt.picked {
				picked[p] = true
			}
			got, ch := applyPicks(tt.text, tree(tt.text), picked)
			if got != tt.want {
				t.Errorf("text = %q, want %q", got, tt.want)
			}
			if !slices.Equal(ch.Add, tt.add) || !slices.Equal(ch.Remove, tt.remov) {
				t.Errorf("change = +%q -%q, want +%q -%q", ch.Add, ch.Remove, tt.add, tt.remov)
			}
			// Whatever it wrote parses.
			if p := library.ValidateRules(got); len(p) != 0 {
				t.Errorf("result has invalid lines: %v", p)
			}
		})
	}
}

func TestExcludedNotesStayListedWithAChip(t *testing.T) {
	srv, _ := exclusionServer(t, "/notes/golang/")
	list := do(t, srv, http.MethodGet, "/notes").Body.String()
	mustContain(t, list, "Go maps", "Recursion", "excluída")
	if strings.Count(list, "c-excluded-chip") != 1 {
		t.Errorf("exactly the ignored Note carries the chip:\n%s", list)
	}

	reader := do(t, srv, http.MethodGet, "/notes?path=notes%2Fgolang%2Fgo_maps.md").Body.String()
	mustContain(t, reader, "c-excluded-chip", "Go maps")
	other := do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md").Body.String()
	// The list still carries the chip for the ignored Note, the reader of a
	// studied Note does not.
	if strings.Count(other, "c-excluded-chip") != 1 {
		t.Errorf("the reader of a studied Note shows the chip:\n%s", other)
	}
}

func TestClaimsViewOfAnExcludedNoteSaysWhy(t *testing.T) {
	srv, ws := exclusionServer(t, "/notes/golang/")
	ws.set("notes/golang/go_maps.md", workspace.NoteExtraction{Status: workspace.StatusPending, ExcludedByRule: true})
	body := do(t, srv, http.MethodGet, claimsURL("notes/golang/go_maps.md")).Body.String()
	mustContain(t, body, "Uma Regra de exclusão exclui esta nota")
	mustNotContain(t, body, `c-chip--pending">Extração`)
}

func TestNarrowWidthKeepsTheEditorAndThePickerInsideTheViewport(t *testing.T) {
	css, err := os.ReadFile("static/css/components.exclusion.css")
	if err != nil {
		t.Fatal(err)
	}
	// The preview stacks, the textarea is full width, the modal fits the
	// viewport and scrolls inside, and tree rows wrap.
	for _, want := range []string{
		"@media (max-width: 759px)", "width: 100%", "max-height: calc(100dvh", "overflow-y: auto", "flex-wrap: wrap", "overflow-wrap: anywhere", "min-width: 0",
		"var(--accent-error-text)", "var(--accent-success-text)",
	} {
		if !strings.Contains(string(css), want) {
			t.Errorf("components.exclusion.css is missing %q", want)
		}
	}
	main, err := os.ReadFile("static/css/main.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), "components.exclusion.css") {
		t.Error("main.css does not import the exclusion styles")
	}
}
