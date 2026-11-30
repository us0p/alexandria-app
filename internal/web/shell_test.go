package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// topBar is the markup of the top bar.
func topBar(t *testing.T, body string) string {
	t.Helper()
	_, bar, ok := strings.Cut(body, `<header class="c-topbar"`)
	if !ok {
		t.Fatal("no top bar")
	}
	bar, _, _ = strings.Cut(bar, "</header>")
	return bar
}

func TestTopBarHasNoDotWhenNothingWaits(t *testing.T) {
	srv, _ := openServer(t)
	mustNotContain(t, topBar(t, do(t, srv, http.MethodGet, "/notes").Body.String()), "c-topbar__dot")
}

func TestNotesDotWhenEditsArePending(t *testing.T) {
	root := editLibrary(t)
	srv := editServer(t, root, workspace.Config{})
	mustNotContain(t, topBar(t, do(t, srv, http.MethodGet, "/").Body.String()), "c-topbar__dot")
	post(t, srv, "/edits/ids", nil)
	bar := topBar(t, do(t, srv, http.MethodGet, "/").Body.String())
	mustContain(t, bar, `class="c-topbar__dot"`, `aria-label="Há itens esperando você em Notas"`)
	mustNotContain(t, bar, `href="/edits"`)
}

func TestNotesDotWhenClaimMatchesWait(t *testing.T) {
	ws := &continuityWorkspace{status: workspace.ContinuityStatus{Enabled: true}}
	ws.proposals = []projection.MatchProposal{proposal("n1", "a.md", "b.md", "x", "y", true)}
	srv := continuityServer(t, ws, nil)
	mustContain(t, topBar(t, do(t, srv, http.MethodGet, "/").Body.String()), "c-topbar__dot")
}

// Every Notes screen shares one side navigation, with its groups in order.
func TestNotesScreensShareTheSideNavigation(t *testing.T) {
	root := editLibrary(t)
	srv := editServer(t, root, workspace.Config{})
	groups := []string{
		`id="notes-nav"`, ">Biblioteca</h2>", `href="/notes"`, `href="/gaps"`, `href="/warnings"`,
		">Edições nas notas</h2>", `href="/edits"`, `href="/edits/conflicts"`, `href="/history"`,
		">Afirmações</h2>", `href="/continuity"`, `href="/retired"`, ">Tópicos</h2>",
	}
	for path, active := range map[string]string{
		"/notes":           `href="/notes" aria-current="page"`,
		"/gaps":            `href="/gaps" aria-current="page"`,
		"/warnings":        `href="/warnings" aria-current="page"`,
		"/edits":           `href="/edits" aria-current="page"`,
		"/edits/conflicts": `href="/edits/conflicts" aria-current="page"`,
		"/history":         `href="/history" aria-current="page"`,
		"/continuity":      `href="/continuity" aria-current="page"`,
		"/retired":         `href="/retired" aria-current="page"`,
	} {
		body := do(t, srv, http.MethodGet, path).Body.String()
		_, nav, _ := strings.Cut(body, `id="notes-nav"`)
		mustContain(t, nav, groups[1:]...)
		mustContain(t, nav, active)
		mustContain(t, body, `class="o-notes"`, `class="c-drawerbar"`)
		at := -1
		for _, g := range groups[1:] {
			i := strings.Index(nav, g)
			if i < at {
				t.Errorf("%s: %s is out of order in the navigation", path, g)
			}
			at = i
		}
	}
}

func TestNotesPaneShowsTheListOrTheReaderWhenNarrow(t *testing.T) {
	srv, _ := openServer(t)
	list := do(t, srv, http.MethodGet, "/notes").Body.String()
	mustContain(t, list, "o-panes--list")
	mustNotContain(t, list, "has-detail")
	note := do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md").Body.String()
	mustContain(t, note, "o-panes--list has-detail", `class="c-backlink" href="/notes"`, "Lista")
}

func TestLojaTabShowsTheCoinBalance(t *testing.T) {
	srv, _ := seenServer(t, 10)
	bar := topBar(t, do(t, srv, http.MethodGet, "/shop").Body.String())
	mustContain(t, bar, `href="/shop" aria-current="page">Loja`, "c-chip--coins", "Moedas")
	mustNotContain(t, bar, `href="/achievements"`)
	// Progresso is only Conquistas: no side navigation.
	body := do(t, srv, http.MethodGet, "/progress").Body.String()
	mustContain(t, body, "c-achievements")
	mustNotContain(t, body, "c-sidenav")
}

func TestTopBarCollapsesIntoAMenuButton(t *testing.T) {
	srv, _ := openServer(t)
	bar := topBar(t, do(t, srv, http.MethodGet, "/").Body.String())
	mustContain(t, bar, `data-collapsible`, `class="c-topbar__menu`, `aria-expanded="false"`, `aria-controls="main-nav"`, `id="main-nav"`)
}

// On "Hoje" the markup order is the narrow order: Revisão diária, Missões do
// dia, Para reler, then the rest.
func TestTodayCardsAreInTheNarrowOrder(t *testing.T) {
	srv, _ := seenServer(t, 10)
	body := do(t, srv, http.MethodGet, "/").Body.String()
	order := []string{"c-today__cell--review", "c-today__cell--missions", `class="c-reread"`, "c-today__cell--extraction", "c-today__cell--library"}
	at := -1
	for _, m := range order {
		i := strings.Index(body, m)
		if i < 0 {
			t.Fatalf("missing %q", m)
		}
		if i < at {
			t.Errorf("%q is out of order on Hoje", m)
		}
		at = i
	}
	mustContain(t, body, "Para reler", "Nada para reler por enquanto.")
}

func TestSettingsCardsAndTheReservedUsageSlot(t *testing.T) {
	srv := newTestServer(t)
	body := do(t, srv, http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "c-settings__grid", `<div class="c-settings__usage"></div>`, "c-settings__similarity")
}
