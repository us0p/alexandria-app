package web

import (
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// keyLiteral matches a string literal shaped like a catalog key.
var keyLiteral = regexp.MustCompile(`"([a-z][a-z_]*(?:\.[a-z0-9_-]+)+)"`)

// namespaces are the first segments of the catalog keys.
func namespaces(lang i18n.Lang) map[string]bool {
	ns := map[string]bool{}
	for _, k := range i18n.Keys(lang) {
		ns[strings.SplitN(k, ".", 2)[0]] = true
	}
	return ns
}

// sourceKeys lists the catalog keys written as literals in the templates and
// in the non-test Go files of this package, with where each is used.
func sourceKeys(t *testing.T, lang i18n.Lang) map[string][]string {
	t.Helper()
	ns := namespaces(lang)
	used := map[string][]string{}
	scan := func(name, src string) {
		for _, m := range keyLiteral.FindAllStringSubmatch(src, -1) {
			key := m[1]
			if ns[strings.SplitN(key, ".", 2)[0]] {
				used[key] = append(used[key], name)
			}
		}
	}
	entries, err := fs.ReadDir(templateFS, "templates")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := fs.ReadFile(templateFS, "templates/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		scan("templates/"+e.Name(), string(b))
	}
	goFiles, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range goFiles {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		scan(f, string(b))
	}
	return used
}

func TestEveryKeyInTheSourceIsInTheCatalog(t *testing.T) {
	for _, lang := range i18n.Languages() {
		used := sourceKeys(t, lang)
		if len(used) < 100 {
			t.Fatalf("found only %d catalog keys in the source: the scan is broken", len(used))
		}
		for key, where := range used {
			if !i18n.Exists(lang, key) {
				t.Errorf("%s: key %q (used in %v) is missing from the catalog", lang, key, where)
			}
		}
	}
}

// TestKeysBuiltAtRunTimeAreInTheCatalog covers the key families a Go helper
// or a template builds from an id, which the literal scan cannot see.
func TestKeysBuiltAtRunTimeAreInTheCatalog(t *testing.T) {
	var keys []string
	for _, m := range economy.Missions {
		keys = append(keys, "mission."+string(m.ID)+".title", "mission."+string(m.ID)+".detail")
	}
	for _, a := range economy.Achievements {
		keys = append(keys, "achievement."+string(a.ID)+".title", "achievement."+string(a.ID)+".detail")
	}
	for _, c := range feedbackCriteria(i18n.Default) {
		keys = append(keys, "criterion."+c.Name, "criterion."+c.Name+".hint")
	}
	for _, r := range []links.Relation{links.RelationDependsOn, links.RelationContrasts, links.RelationExpands, links.RelationExampleOf, links.RelationRelated} {
		keys = append(keys, "relation."+string(r)+".verb", "relation."+string(r)+".incoming")
	}
	for _, st := range []workspace.Status{workspace.StatusPending, workspace.StatusRunning, workspace.StatusDone, workspace.StatusFailed} {
		keys = append(keys, "claims.status."+string(st))
	}
	for _, k := range kindKeys {
		keys = append(keys, k)
	}
	for _, k := range tierKeys {
		keys = append(keys, k)
	}
	for _, k := range warningKeys {
		keys = append(keys, k)
	}
	for _, k := range retireReasonKeys {
		keys = append(keys, k)
	}
	for _, kind := range []noteedit.Kind{noteedit.KindAddID, noteedit.KindUpdateLinks, noteedit.KindCorrection, noteedit.KindRevert, noteedit.KindFixDuplicateID, noteedit.KindAddTitle, noteedit.KindAddTopics, noteedit.KindFixType, noteedit.KindFixFrontmatter} {
		if _, ok := kindKeys[kind]; !ok {
			t.Errorf("Note Edit kind %q has no catalog key", kind)
		}
	}
	for _, tier := range []questions.Tier{questions.TierDefinition, questions.TierMechanism, questions.TierApplication} {
		if _, ok := tierKeys[tier]; !ok {
			t.Errorf("Question tier %q has no catalog key", tier)
		}
	}
	for _, code := range []library.WarningCode{
		library.WarnMissingID, library.WarnMissingTopics, library.WarnMissingTitle, library.WarnInvalidFrontmatter,
		library.WarnDuplicateID, library.WarnUnreadable, library.WarnUnknownType,
	} {
		if _, ok := warningKeys[code]; !ok {
			t.Errorf("contract Warning %q has no catalog key", code)
		}
	}
	for _, lang := range i18n.Languages() {
		for _, key := range keys {
			if !i18n.Exists(lang, key) {
				t.Errorf("%s: key %q is missing from the catalog", lang, key)
			}
		}
	}
}

// TestPluralKeysHaveBothForms checks that a key used with a count has a
// singular and a plural form, and that no form is alone.
func TestPluralKeysHaveBothForms(t *testing.T) {
	for _, lang := range i18n.Languages() {
		have := map[string]bool{}
		for _, k := range i18n.Keys(lang) {
			have[k] = true
		}
		for k := range have {
			if base, ok := strings.CutSuffix(k, ".one"); ok && !have[base+".other"] {
				t.Errorf("%s: %q has no %q", lang, k, base+".other")
			}
			if base, ok := strings.CutSuffix(k, ".other"); ok && !have[base+".one"] {
				t.Errorf("%s: %q has no %q", lang, k, base+".one")
			}
		}
	}
}

var (
	actionPattern = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	tagPattern    = regexp.MustCompile(`(?s)<[^>]*>`)
	entityPattern = regexp.MustCompile(`&#?\w+;`)
	letters       = regexp.MustCompile(`\p{L}`)
	unitPattern   = regexp.MustCompile(`\b(?:XP|MB)\b`)
	// textAttr is an attribute whose value the user reads.
	textAttr = regexp.MustCompile(`\b(?:title|aria-label|placeholder|alt|label)="([^"]*)"`)
)

// TestTemplatesHoldNoUserVisibleText fails when a template spells out text
// itself instead of asking the catalog: every word the user reads must come
// from a {{t ...}} call, so it can be translated.
func TestTemplatesHoldNoUserVisibleText(t *testing.T) {
	entries, err := fs.ReadDir(templateFS, "templates")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := fs.ReadFile(templateFS, "templates/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		// Text outside the actions and the tags.
		visible := actionPattern.ReplaceAllString(string(raw), "\x00")
		visible = tagPattern.ReplaceAllString(visible, " ")
		visible = entityPattern.ReplaceAllString(visible, " ")
		// A brand name is not translated.
		visible = strings.ReplaceAll(visible, "Alexandria", "")
		// Units are the same in every language.
		visible = unitPattern.ReplaceAllString(visible, " ")
		for line := range strings.SplitSeq(visible, "\n") {
			if letters.MatchString(line) {
				t.Errorf("%s spells out text %q: move it to the catalog", e.Name(), strings.TrimSpace(line))
			}
		}
		// Attribute values the user reads.
		for _, m := range textAttr.FindAllStringSubmatch(actionPattern.ReplaceAllString(string(raw), "\x00"), -1) {
			if letters.MatchString(m[1]) {
				t.Errorf("%s spells out attribute text %q: move it to the catalog", e.Name(), m[0])
			}
		}
	}
}

func TestTemplateFuncsReadTheCatalog(t *testing.T) {
	fm := funcsFor(i18n.PTBR)
	tr := fm["t"].(func(string, ...any) string)
	th := fm["th"].(func(string, ...any) template.HTML)
	if got := tr("today.diff_added", "count", 1); got != "1 nova" {
		t.Errorf("t singular = %q", got)
	}
	if got := tr("today.diff_added", "count", 3); got != "3 novas" {
		t.Errorf("t plural = %q", got)
	}
	// th keeps the catalog's markup and escapes what the caller passes in.
	got := string(th("continuity.group_same", "count", 1, "path", "<b>x</b>.md"))
	if !strings.Contains(got, `<span class="c-review-file__path">&lt;b&gt;x&lt;/b&gt;.md</span>`) {
		t.Errorf("th = %q", got)
	}
	if lang := fm["lang"].(func() string)(); lang != "pt-BR" {
		t.Errorf("lang = %q", lang)
	}
}

func TestServerRendersInTheAppLanguage(t *testing.T) {
	srv := newTestServer(t)
	if srv.language() != i18n.PTBR {
		t.Fatalf("language = %q", srv.language())
	}
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, `<html lang="pt-BR">`, "A Biblioteca ainda não foi carregada.")
}

// TestEveryCatalogKeyHasADefault checks that no language has a key the
// default language lacks.
func TestEveryCatalogKeyHasADefault(t *testing.T) {
	for _, lang := range i18n.Languages() {
		for _, key := range i18n.Keys(lang) {
			base := strings.TrimSuffix(strings.TrimSuffix(key, ".one"), ".other")
			if !i18n.Exists(i18n.Default, base) {
				t.Errorf("%s: key %q has no entry in the default catalog", lang, key)
			}
		}
	}
	if !slices.Contains(i18n.Languages(), i18n.Default) {
		t.Fatal("the default language has no catalog")
	}
}
