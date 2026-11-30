package web

import (
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/i18n"
)

var (
	// helpUse is a "?" in a template: template "help" "term".
	helpUse = regexp.MustCompile(`\{\{template "help" "([a-z_]+)"\}\}`)
	// hrefHow is a "Saiba mais" link in a rendered page.
	hrefHow = regexp.MustCompile(`href="/how-it-works#([a-z-]+)"`)
	idAttr  = regexp.MustCompile(`\bid="([^"]+)"`)
)

func TestEveryHelpTermHasItsCatalogKeys(t *testing.T) {
	for term, section := range helpTerms {
		if !slices.Contains(howSections, section) {
			t.Errorf("term %q points to the unknown section %q", term, section)
		}
		for _, lang := range i18n.Languages() {
			for _, part := range []string{"title", "text"} {
				if key := "help." + term + "." + part; !i18n.Exists(lang, key) {
					t.Errorf("%s: key %q is missing from the catalog", lang, key)
				}
			}
		}
	}
	for _, lang := range i18n.Languages() {
		for _, section := range howSections {
			for _, part := range []string{"title", "text", "more"} {
				if key := "how." + section + "." + part; !i18n.Exists(lang, key) {
					t.Errorf("%s: key %q is missing from the catalog", lang, key)
				}
			}
		}
	}
}

func TestEveryHelpInTheTemplatesIsATerm(t *testing.T) {
	entries, err := fs.ReadDir(templateFS, "templates")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, e := range entries {
		raw, err := fs.ReadFile(templateFS, "templates/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range helpUse.FindAllStringSubmatch(string(raw), -1) {
			used[m[1]] = true
			if _, ok := helpTerms[m[1]]; !ok {
				t.Errorf("%s asks for the unknown help term %q", e.Name(), m[1])
			}
		}
	}
	// Terms that no screen shows yet are listed here, with where they belong.
	pending := map[string]string{
		"ai_usage": "the Consumo de IA card of Configurações",
		"dispute":  "the Correção screen of the Daily Review",
		"language": "the Idioma setting",
		"scan":     "the Verificação button",
	}
	for term := range helpTerms {
		if !used[term] && pending[term] == "" {
			t.Errorf("help term %q has no ? in any template", term)
		}
	}
}

func TestHelpRendersAnAccessiblePopover(t *testing.T) {
	srv := newTestServer(t)
	fm := funcsFor(i18n.PTBR)
	if fm["helpTitle"].(func(string) string)("gap") != "Lacuna" {
		t.Fatal("helpTitle does not read the catalog")
	}
	var b strings.Builder
	if err := srv.views[i18n.PTBR].ExecuteTemplate(&b, "help", "gap"); err != nil {
		t.Fatal(err)
	}
	mustContain(t, b.String(),
		`<button class="c-help__button" type="button" data-help aria-expanded="false" aria-label="O que é Lacuna?">`,
		`role="note">`, "<code>[[pilha]]</code>", "Escrever a nota fecha a Lacuna.",
		`href="/how-it-works#how-gaps"`, `hx-boost="false"`, ">Saiba mais</a>")
}

func TestHowItWorksPage(t *testing.T) {
	srv := newTestServer(t)
	rec := do(t, srv, http.MethodGet, howPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	mustContain(t, body, "<h1 class=\"c-how__title\">Como funciona</h1>", "Você escreve notas;",
		`aria-label="Fluxo do app"`, ">Nota<", ">Afirmações<", ">Perguntas<", ">Revisão diária<", ">Correção<", ">Para reler<",
		"blocos de 10 perguntas", "<code>[[pilha]]</code>", "10, 15 e 20 perguntas", "100%, 85% e 70%",
		`aria-current="page"`)
	ids := map[string]bool{}
	for _, m := range idAttr.FindAllStringSubmatch(body, -1) {
		ids[m[1]] = true
	}
	for _, section := range howSections {
		if !ids[howAnchor(section)] {
			t.Errorf("the page has no section with the anchor %q", howAnchor(section))
		}
	}
}

// TestEverySaibaMaisLeadsToASection renders every screen that carries a "?"
// and checks that each "Saiba mais" link points to an anchor of the page.
func TestEverySaibaMaisLeadsToASection(t *testing.T) {
	srv := newTestServer(t)
	anchors := map[string]bool{}
	for _, section := range howSections {
		anchors[howAnchor(section)] = true
	}
	for term := range helpTerms {
		if !anchors[howAnchor(helpTerms[term])] {
			t.Errorf("term %q leads to a missing anchor", term)
		}
	}
	for _, path := range []string{"/", "/notes", "/settings", "/challenges", "/progress", "/shop", "/welcome?step=model", howPath} {
		body := do(t, srv, http.MethodGet, path).Body.String()
		for _, m := range hrefHow.FindAllStringSubmatch(body, -1) {
			if !anchors[m[1]] {
				t.Errorf("%s: a Saiba mais link leads to the missing anchor %q", path, m[1])
			}
		}
	}
}

func TestTopBarLinksToHowItWorks(t *testing.T) {
	srv := newTestServer(t)
	for _, path := range []string{"/", "/settings", "/shop"} {
		body := do(t, srv, http.MethodGet, path).Body.String()
		mustContain(t, body, `class="c-button c-button--ghost c-topbar__help" href="/how-it-works" aria-label="Como funciona"`)
		mustNotContain(t, body, `c-topbar__help" href="/how-it-works" aria-label="Como funciona" title="Como funciona" aria-current`)
	}
}

func TestSettingsAndWelcomeCarryHelp(t *testing.T) {
	srv := newServerWith(t, Options{FirstRun: true})
	body := do(t, srv, http.MethodGet, "/welcome?step=model").Body.String()
	mustContain(t, body, `href="/how-it-works"`, "Ver como funciona")
	body = do(t, srv, http.MethodGet, "/welcome?step=library").Body.String()
	mustNotContain(t, body, "Ver como funciona")
}
