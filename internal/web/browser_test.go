package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/us0p/alexandria-app/internal/library"
)

func TestNotesListAndTopics(t *testing.T) {
	srv, _ := openServer(t)
	tests := []struct {
		name    string
		path    string
		want    []string
		notWant []string
	}{
		{
			name: "every Note with the navigation",
			path: "/notes",
			want: []string{
				"Notas", "Knowledge Gaps", "Avisos", `href="/gaps"`, `href="/warnings"`,
				// Topic list with counts
				`href="/notes?topic=algorithms">algorithms <span class="c-count">2</span>`,
				`href="/notes?topic=golang">golang <span class="c-count">1</span>`,
				// Note list: title and Topics
				"Linked List", "Recursion", "Go maps", "loose.md", `c-chip--topic c-chip--small">computer_theory`,
				"Escolha uma nota para ler.",
			},
			notWant: []string{"hidden"},
		},
		{
			name:    "filtered by Topic",
			path:    "/notes?topic=golang",
			want:    []string{"Go maps", `href="/notes?path=notes%2Fgolang%2Fgo_maps.md&amp;topic=golang"`},
			notWant: []string{"Linked List", "Recursion<"},
		},
		{
			name: "unknown Topic",
			path: "/notes?topic=nope",
			want: []string{"Nenhuma nota no Topic", "Nenhuma nota."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, srv, http.MethodGet, tt.path)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			body := rec.Body.String()
			mustContain(t, body, tt.want...)
			mustNotContain(t, body, tt.notWant...)
		})
	}
}

func TestReader(t *testing.T) {
	srv, _ := openServer(t)
	body := do(t, srv, http.MethodGet, "/notes?path=notes%2Flinked_lists.md").Body.String()

	mustContain(t, body,
		`<h1>Linked List</h1>`,
		// internal links navigate inside the app
		`<a href="/notes?path=notes%2Frecursion.md" class="c-reader__link">recursion</a>`,
		`<a href="/notes?path=notes%2Frecursion.md" class="c-reader__link">recursão</a>`,
		// a link to a missing Note is a Knowledge Gap
		`<a href="/gaps?target=stack.md" class="c-reader__link c-reader__link--gap" title="Knowledge Gap: stack.md">Stack</a>`,
		`<a href="/gaps?target=tree.md" class="c-reader__link c-reader__link--gap" title="Knowledge Gap: tree.md">tree</a>`,
		// external links leave the app
		`href="https://go.dev/ref/spec" target="_blank" rel="noopener noreferrer"`,
		// header: path, type and Topics
		"notes/linked_lists.md", `c-chip--type c-chip--small">concept`, `href="/notes?topic=algorithms">algorithms`,
		// the selected Note is highlighted in the list
		`c-list__item is-active" href="/notes?path=notes%2Flinked_lists.md"`,
		// the app is boosted, so every link swaps #app
		`hx-boost="true" hx-target="#app"`,
	)
	// raw HTML is disabled
	mustNotContain(t, body, "<script>alert", "<b>bold html</b>")
}

func TestReaderTypedLinksAndWarnings(t *testing.T) {
	srv, _ := openServer(t)
	body := do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md").Body.String()
	mustContain(t, body, `class="c-reader__relations"`,
		`depende de <a class="c-reader__link c-reader__link--gap" href="/gaps?target=stack.md">Stack</a>`,
		`expande <a class="c-reader__link" href="/notes?path=notes%2Flinked_lists.md">Linked lists</a>`)

	loose := do(t, srv, http.MethodGet, "/notes?path=loose.md").Body.String()
	mustContain(t, loose, "Sem tags. Obrigatório", "Sem título. Obrigatório", "Sem id. Recomendado")
}

func TestReaderUnknownNote(t *testing.T) {
	srv, _ := openServer(t)
	rec := do(t, srv, http.MethodGet, "/notes?path=nope.md")
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	mustContain(t, rec.Body.String(), "A nota nope.md não existe nesta Library.")

	if rec := htmx(t, srv, http.MethodGet, "/notes?path=nope.md"); rec.Code != http.StatusOK {
		t.Errorf("htmx status = %d, want 200 so the notice is swapped in", rec.Code)
	}
}

func TestKnowledgeGapsView(t *testing.T) {
	srv, _ := openServer(t)

	list := do(t, srv, http.MethodGet, "/gaps").Body.String()
	mustContain(t, list, "Notas citadas que ainda não existem.",
		`href="/gaps?target=stack.md"`, "citada por 3 notas",
		`href="/gaps?target=tree.md"`, "citada por 1 nota<",
		"Escolha um Knowledge Gap para ver quem cita.")
	if strings.Index(list, "stack.md") > strings.Index(list, "tree.md") {
		t.Error("the most cited Knowledge Gap should come first")
	}

	detail := do(t, srv, http.MethodGet, "/gaps?target=stack.md").Body.String()
	mustContain(t, detail, "Citada por 3 notas:",
		`href="/notes?path=notes%2Flinked_lists.md">Linked List</a>`,
		`href="/notes?path=notes%2Frecursion.md">Recursion</a>`,
		`href="/notes?path=loose.md">loose.md</a>`)

	rec := do(t, srv, http.MethodGet, "/gaps?target=recursion.md")
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	mustContain(t, rec.Body.String(), "não é um Knowledge Gap")
}

func TestKnowledgeGapsEmpty(t *testing.T) {
	srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": fixtureLibraryWith("a.md", "---\nid: a\ntags: [x]\n---\n# A\n")}.open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/gaps").Body.String(), "Nenhum Knowledge Gap")
	mustContain(t, do(t, srv, http.MethodGet, "/warnings").Body.String(), "Nenhum aviso")
}

func fixtureLibraryWith(path, content string) fstest.MapFS {
	return fstest.MapFS{path: mdFile(content)}
}

func TestWarningsView(t *testing.T) {
	srv, _ := openServer(t)
	body := do(t, srv, http.MethodGet, "/warnings").Body.String()
	mustContain(t, body, "Obrigatório", "Recomendado", "Sem tags.", "Sem título.", "Sem id.",
		`href="/warnings?path=loose.md"`, `href="/warnings?path=notes%2Fgolang%2Fgo_maps.md"`)
	if strings.Index(body, "Obrigatório") > strings.Index(body, "Recomendado") {
		t.Error("required warnings should come before recommendations")
	}

	selected := do(t, srv, http.MethodGet, "/warnings?path=loose.md").Body.String()
	mustContain(t, selected, `c-list__item is-active" href="/warnings?path=loose.md"`, "c-prose")
}

func TestDuplicateIDWarnings(t *testing.T) {
	lib := fstest.MapFS{
		"a.md": mdFile("---\nid: same\ntags: [x]\n---\n# A\n"),
		"b.md": mdFile("---\nid: same\ntags: [x]\n---\n# B\n"),
	}
	srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": lib}.open})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatalf("OpenLibrary: %v", err)
	}
	body := do(t, srv, http.MethodGet, "/warnings").Body.String()
	mustContain(t, body, "Obrigatório", "Também usado em: b.md", "Também usado em: a.md")
	mustContain(t, do(t, srv, http.MethodGet, "/notes?path=a.md").Body.String(), "c-reader__warning", "Também usado em: b.md")
}

func TestHTMXGetsTheFragment(t *testing.T) {
	srv, _ := openServer(t)
	for _, path := range []string{"/", "/notes", "/notes?path=loose.md", "/gaps", "/warnings"} {
		t.Run(path, func(t *testing.T) {
			body := htmx(t, srv, http.MethodGet, path).Body.String()
			if strings.Contains(body, "<!doctype html>") || !strings.HasPrefix(body, `<div id="app"`) {
				t.Errorf("want only the #app fragment, got %.80q", body)
			}
		})
	}
}

func TestThemeToggleKeepsTheCurrentScreen(t *testing.T) {
	srv, _ := openServer(t)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/theme", http.NoBody)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Current-URL", "http://wails.localhost/gaps?target=stack.md")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	mustContain(t, rec.Body.String(), `data-theme="light"`, "Citada por 3 notas:")
}

func TestWarningMessages(t *testing.T) {
	tests := []struct {
		w    library.Warning
		want string
	}{
		{library.Warning{Code: library.WarnMissingID}, "Sem id."},
		{library.Warning{Code: library.WarnMissingTopics}, "Sem tags."},
		{library.Warning{Code: library.WarnMissingTitle}, "Sem título."},
		{library.Warning{Code: library.WarnInvalidFrontmatter, Detail: "line 2"}, "Frontmatter inválido, ignorado: line 2"},
		{library.Warning{Code: library.WarnUnknownType, Detail: "recipe"}, `Tipo "recipe" desconhecido`},
		{library.Warning{Code: library.WarnDuplicateID, Detail: "b.md"}, "Id repetido. Obrigatório: cada nota precisa de um id único. Também usado em: b.md"},
		{library.Warning{Code: library.WarnUnreadable, Detail: "permission denied"}, "Não foi possível ler, ignorado no Scan: permission denied"},
		{library.Warning{Code: "other"}, "other"},
	}
	for _, tt := range tests {
		if got := warningMessage(tt.w); !strings.Contains(got, tt.want) {
			t.Errorf("warningMessage(%s) = %q, want it to contain %q", tt.w.Code, got, tt.want)
		}
	}
}

func TestLinkTypeLabels(t *testing.T) {
	tests := map[library.LinkType]string{
		library.LinkDependsOn: "depende de",
		library.LinkContrasts: "contrasta com",
		library.LinkExpands:   "expande",
		library.LinkExampleOf: "é exemplo de",
		"other":               "other",
	}
	for typ, want := range tests {
		if got := linkTypeLabel(typ); got != want {
			t.Errorf("linkTypeLabel(%s) = %q, want %q", typ, got, want)
		}
	}
}

func TestPlural(t *testing.T) {
	if plural(1, "nota", "notas") != "nota" || plural(0, "nota", "notas") != "notas" || plural(2, "nota", "notas") != "notas" {
		t.Error("plural picks the wrong form")
	}
}
