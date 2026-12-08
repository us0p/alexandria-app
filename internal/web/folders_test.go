package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/settings"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// ignoringWorkspace is a fake workspace that keeps the Exclusion Rules.
type ignoringWorkspace struct {
	fakeWorkspace
	rules  string
	counts map[string]int
	setErr error
	sets   int
}

func (w *ignoringWorkspace) ExclusionRules(context.Context) (string, error) {
	return w.rules, nil
}

func (w *ignoringWorkspace) ActiveClaimCounts(context.Context) (map[string]int, error) {
	return w.counts, nil
}

func (w *ignoringWorkspace) SetExclusionRules(_ context.Context, text string) error {
	if w.setErr != nil {
		return w.setErr
	}
	w.sets++
	w.rules = text
	return nil
}

// foldersServer opens the fixture Library (notes/ with three Notes, one of
// them in notes/golang/) on a workspace that keeps Exclusion Rules.
func foldersServer(t *testing.T, rules ...string) (*Server, *ignoringWorkspace) {
	t.Helper()
	ws := &ignoringWorkspace{rules: strings.Join(rules, "\n"), counts: map[string]int{"notes/golang/go_maps.md": 4, "notes/recursion.md": 2, "notes/linked_lists.md": 3}}
	open := func(context.Context, string) (Workspace, error) { return ws, nil }
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}, Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	return srv, ws
}

func TestSettingsShowsTheFolderTreeWithNoteCounts(t *testing.T) {
	srv, _ := foldersServer(t)
	body := do(t, srv, http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "Pastas estudadas", `id="folders-card"`, `name="studied" value="notes" checked`, `name="studied" value="notes/golang" checked`,
		`>notes</span>`, `>golang</span>`, "3 notas", "1 nota", `hx-post="/settings/folders/preview"`, `hx-post="/settings/folders"`,
		"Ao marcar de novo, as Afirmações voltam com o histórico.", `style="--depth: 1"`)
	mustNotContain(t, body, "serão aposentadas", "ZgotmplZ", ".obsidian")
	if strings.Index(body, `value="notes"`) > strings.Index(body, `value="notes/golang"`) {
		t.Error("a folder must come before its children")
	}
}

func TestSettingsWithoutALibraryHasNoFolderCard(t *testing.T) {
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}})
	mustNotContain(t, do(t, srv, http.MethodGet, "/settings").Body.String(), "folders-card", "Pastas estudadas")
}

func TestSettingsWithAWorkspaceWithoutFoldersHasNoFolderCard(t *testing.T) {
	ws := &workspaces{}
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}, Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: ws.open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, do(t, srv, http.MethodGet, "/settings").Body.String(), "folders-card")
}

func TestFolderPreviewSaysHowManyClaimsWillBeRetired(t *testing.T) {
	srv, ws := foldersServer(t)
	// notes/golang is unchecked; notes stays checked.
	rec := postForm(t, srv, "/settings/folders/preview", url.Values{"studied": {"notes"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	mustContain(t, body, `id="folders-card"`, "4 Afirmações serão aposentadas", `name="studied" value="notes" checked`)
	mustNotContain(t, body, "<html", `value="notes/golang" checked`)
	if ws.sets != 0 {
		t.Error("a preview must not save")
	}

	// Unchecking the parent retires everything below it; the child cannot be
	// toggled and keeps its own choice for when the parent comes back.
	body = postForm(t, srv, "/settings/folders/preview", url.Values{"studied": {"notes/golang"}}).Body.String()
	mustContain(t, body, "9 Afirmações serão aposentadas", "excluída com a pasta de cima", `value="notes/golang" disabled`, `<input type="hidden" name="studied" value="notes/golang">`)
	if strings.Count(body, "serão aposentadas") != 1 {
		t.Errorf("only the folder the user unchecked carries the count:\n%s", body)
	}

	// One Claim reads in the singular.
	ws.counts = map[string]int{"notes/golang/go_maps.md": 1}
	mustContain(t, postForm(t, srv, "/settings/folders/preview", url.Values{"studied": {"notes"}}).Body.String(), "1 Afirmação será aposentada")
}

func TestFolderPreviewCountsNothingForAFolderAlreadyIgnored(t *testing.T) {
	srv, _ := foldersServer(t, "/notes/golang/")
	body := do(t, srv, http.MethodGet, "/settings").Body.String()
	mustContain(t, body, `name="studied" value="notes" checked`, "is-excluded")
	mustNotContain(t, body, `value="notes/golang" checked`, "serão aposentadas")
	// Still unchecked in the form: no new retirement.
	mustNotContain(t, postForm(t, srv, "/settings/folders/preview", url.Values{"studied": {"notes"}}).Body.String(), "serão aposentadas")
}

func TestSavingFoldersRecordsTheUncheckedOnes(t *testing.T) {
	srv, ws := foldersServer(t)
	rec := postForm(t, srv, "/settings/folders", url.Values{"studied": {"notes"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	mustContain(t, rec.Body.String(), "Pastas estudadas salvas.", `id="folders-card"`)
	if ws.rules != "/notes/golang/" {
		t.Errorf("rules = %q, want /notes/golang/", ws.rules)
	}

	// Including everything again.
	postForm(t, srv, "/settings/folders", url.Values{"studied": {"notes", "notes/golang"}})
	if ws.rules != "" {
		t.Errorf("rules = %q, want none", ws.rules)
	}
	// Unchecking a parent records it once; the form's hidden child is no choice.
	postForm(t, srv, "/settings/folders", url.Values{"studied": {"notes/golang"}})
	if ws.rules != "/notes/" {
		t.Errorf("rules = %q, want only notes (its child is excluded with it)", ws.rules)
	}
}

func TestSavingFoldersKeepsTheRulesTheCardDoesNotOwn(t *testing.T) {
	srv, ws := foldersServer(t, "# mine", "*.excalidraw.md", "/notes/golang/", "!keep.md")
	// Checking the folder again drops only its own line.
	postForm(t, srv, "/settings/folders", url.Values{"studied": {"notes", "notes/golang"}})
	if want := "# mine\n*.excalidraw.md\n!keep.md"; ws.rules != want {
		t.Errorf("rules = %q, want %q", ws.rules, want)
	}
	// A folder a kept rule already excludes gets no line of its own.
	ws.rules = "golang/"
	postForm(t, srv, "/settings/folders", url.Values{"studied": {"notes"}})
	if ws.rules != "golang/" {
		t.Errorf("rules = %q, want the glob alone", ws.rules)
	}
}

func TestSavingFoldersFailureIsReported(t *testing.T) {
	srv, ws := foldersServer(t)
	ws.setErr = errors.New("disk full")
	rec := postForm(t, srv, "/settings/folders", url.Values{"studied": {"notes"}})
	mustContain(t, rec.Body.String(), "Não consegui salvar as pastas")
}

func TestFolderRoutesWithoutAFolderWorkspace(t *testing.T) {
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: settings.Defaults()}})
	if rec := postForm(t, srv, "/settings/folders/preview", url.Values{}); rec.Code != http.StatusNotFound {
		t.Errorf("preview status = %d, want 404", rec.Code)
	}
	if rec := postForm(t, srv, "/settings/folders", url.Values{}); rec.Code != http.StatusOK {
		t.Errorf("save status = %d, want the settings screen", rec.Code)
	}
}

func TestExcludedNotesStayListedWithAChip(t *testing.T) {
	srv, _ := foldersServer(t, "/notes/golang/")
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
	srv, ws := foldersServer(t, "/notes/golang/")
	ws.set("notes/golang/go_maps.md", workspace.NoteExtraction{Status: workspace.StatusPending, ExcludedByRule: true})
	body := do(t, srv, http.MethodGet, claimsURL("notes/golang/go_maps.md")).Body.String()
	mustContain(t, body, "Uma Regra de exclusão exclui esta nota")
	mustNotContain(t, body, `c-chip--pending">Extração`)
}

func TestExclusionRulesShowInEnglishToo(t *testing.T) {
	srv, _ := foldersServer(t)
	postForm(t, srv, "/settings/language", url.Values{"language": {"en"}})
	body := postForm(t, srv, "/settings/folders/preview", url.Values{"studied": {"notes"}}).Body.String()
	mustContain(t, body, "Studied folders", "4 Claims will be retired", "1 note")
}

func TestNarrowWidthKeepsTheFolderTreeInsideTheCard(t *testing.T) {
	css, err := os.ReadFile("static/css/components.folders.css")
	if err != nil {
		t.Fatal(err)
	}
	// The indent is capped and rows wrap, so a deep tree fits 300px.
	for _, want := range []string{"min(calc(var(--depth, 0) * 1.25rem), 40%)", "flex-wrap: wrap", "overflow-wrap: anywhere", "min-width: 0"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("components.folders.css is missing %q", want)
		}
	}
	main, err := os.ReadFile("static/css/main.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), "components.folders.css") {
		t.Error("main.css does not import the folder tree styles")
	}
}
