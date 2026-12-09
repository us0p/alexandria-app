package web

import (
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// cssText is the stylesheets this contract covers, by file name.
func cssText(t *testing.T) map[string]string {
	t.Helper()
	files := []string{"components", "components.browser", "components.challenges", "components.economy", "components.review", "components.shell", "components.links", "utilities"}
	out := map[string]string{}
	for _, f := range files {
		out[f] = staticText(t, "css/"+f+".css")
	}
	return out
}

// One standard chip: a fixed height, never wrapped, never shrunk. No chip
// modifier takes those back.
func TestChipIsStandardAndNeverWraps(t *testing.T) {
	css := cssText(t)
	chip := cssRule(t, css["components"], ".c-chip")
	for _, want := range []string{"flex: none;", "white-space: nowrap;", "height:"} {
		if !strings.Contains(chip, want) {
			t.Errorf(".c-chip lacks %q:\n%s", want, chip)
		}
	}
	if !strings.Contains(cssRule(t, css["components"], ".c-chip--small"), "height:") {
		t.Error(".c-chip--small must set its own fixed height")
	}
	rule := regexp.MustCompile(`(?s)([^{}]*\.c-chip[^{}]*)\{([^}]*)\}`)
	bad := regexp.MustCompile(`white-space:\s*(normal|pre-wrap)|flex(-shrink)?:\s*(1|0 1)\b|height:\s*auto`)
	for name, text := range css {
		for _, m := range rule.FindAllStringSubmatch(text, -1) {
			if bad.MatchString(m[2]) {
				t.Errorf("%s: %q lets a chip wrap or shrink:\n%s", name, strings.TrimSpace(m[1]), m[2])
			}
		}
	}
	trunc := cssRule(t, css["utilities"], ".u-truncate")
	for _, want := range []string{"min-width: 0;", "overflow: hidden;", "text-overflow: ellipsis;", "white-space: nowrap;"} {
		if !strings.Contains(trunc, want) {
			t.Errorf(".u-truncate lacks %q", want)
		}
	}
}

// The text next to a chip is what truncates: Topic names in the side
// navigation. The Shop item name wraps instead.
func TestTextBesideChipsTruncates(t *testing.T) {
	srv, _ := seenServer(t, 10)
	body := do(t, srv, http.MethodGet, "/notes").Body.String()
	mustContain(t, body, `<span class="c-sidenav__name u-truncate" title="recursao">recursao</span>`)
	body = do(t, srv, http.MethodGet, "/shop").Body.String()
	mustContain(t, body, `<h3 class="c-item__name">`)
	mustNotContain(t, body, `c-item__name u-truncate`)
}

// Desafios: one Topic per row, the Topic first and the levels after it, the
// timed levels labeled, and the levels container reflowing at 520px.
func TestDesafiosTopicRowStructure(t *testing.T) {
	srv, _ := seenServer(t, 10)
	body := do(t, srv, http.MethodGet, "/challenges").Body.String()
	mustContain(t, body, `<section class="c-challenge-topic" aria-labelledby="topic-recursao">`)
	order := []string{`class="c-challenge-topic__head"`, `class="c-challenge-topic__levels"`, `class="c-levels__kind">Cronometrado`, `<ol class="c-levels">`}
	last := -1
	for _, part := range order {
		i := strings.Index(body, part)
		if i < 0 || i < last {
			t.Fatalf("%q missing or out of order in the Topic row:\n%s", part, body)
		}
		last = i
	}
	if got := strings.Count(body, `<li class="c-level`); got != 3 {
		t.Errorf("%d timed level cards, want 3", got)
	}

	css := cssText(t)
	ch := css["components.challenges"]
	if !strings.Contains(css["components.shell"], "container-type: inline-size;") {
		t.Error("the Desafios grid must be a size container")
	}
	for _, want := range []string{"@container levels (min-width: 520px)", "repeat(3, minmax(0, 1fr))", "@container challenges (min-width: 820px)", ".c-level__best {"} {
		if !strings.Contains(ch, want) {
			t.Errorf("components.challenges.css lacks %q", want)
		}
	}
	if strings.Contains(css["components.shell"], "auto-fill, minmax(min(100%, 19rem)") {
		t.Error("Topic cards must not sit in an auto-fill grid any more")
	}
}

// The rating page: a wide body, a size container, the five scores of a
// criterion in one group, and the scroll contract untouched.
func TestRatingCardStructure(t *testing.T) {
	srv, ws := reviewServer(t, 2)
	post(t, srv, "/review/start", nil)
	b, _, _ := ws.OpenBlock(t.Context())
	if _, err := ws.Answer(t.Context(), b.ID, 0, "certo"); err != nil {
		t.Fatal(err)
	}
	body := do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/feedback").Body.String()
	mustContain(t, body, `class="c-focus__body o-stack c-focus__body--wide"`)
	_, card, _ := strings.Cut(body, `<article class="c-rate`)
	card, _, _ = strings.Cut(card, "</article>")
	if got := strings.Count(card, `<span class="c-rate__dots">`); got != 3 {
		t.Errorf("%d score groups, want 3 criteria", got)
	}
	for _, g := range strings.Split(card, `<span class="c-rate__dots">`)[1:] {
		g, _, _ = strings.Cut(g, "</span></div>")
		if got := strings.Count(g, `type="radio"`); got != 5 {
			t.Errorf("%d radios in a score group, want 5:\n%s", got, g)
		}
	}

	review := staticText(t, "css/components.review.css")
	wide := cssRule(t, review, ".c-focus__body--wide")
	if m := regexp.MustCompile(`max-width: (\d+)rem`).FindStringSubmatch(wide); m == nil || m[1] < "69" {
		t.Errorf("the rating page body must allow cards of about 1100px (70rem):\n%s", wide)
	}
	if !strings.Contains(cssRule(t, review, ".c-feedback"), "container-type: inline-size;") {
		t.Error(".c-feedback must be a size container")
	}
	if !strings.Contains(cssRule(t, review, ".c-rate__dots"), "flex-wrap: nowrap;") {
		t.Error("the five scores must stay on one line")
	}
	for _, want := range []string{"@container feedback (min-width: 800px)", "@container feedback (max-width: 420px)"} {
		if !strings.Contains(review, want) {
			t.Errorf("components.review.css lacks %q", want)
		}
	}
}

// The session bar wraps at narrow widths so "Sair" stays on screen, and its
// title and counter never break across lines.
func TestFocusBarWrapsAtNarrowWidths(t *testing.T) {
	css := staticText(t, "css/components.review.css")
	i := strings.Index(css, "@media (max-width: 639px)")
	if i < 0 {
		t.Fatal("components.review.css has no narrow-width rule for the focus bar")
	}
	narrow := css[i:]
	for _, want := range []string{".c-focus__bar", "flex-wrap: wrap;", ".c-focus__count", "white-space: nowrap;"} {
		if !strings.Contains(narrow, want) {
			t.Errorf("narrow focus bar lacks %q", want)
		}
	}
}

// The preview card's heading reuses the legend class but is not on a
// border, so it takes no legend padding.
func TestExclusionPreviewHeadingHasNoLegendPadding(t *testing.T) {
	rule := cssRule(t, staticText(t, "css/components.exclusion.css"), ".c-exclusion__preview .c-form__legend")
	if !strings.Contains(rule, "padding: 0;") {
		t.Errorf("preview heading keeps the legend padding:\n%s", rule)
	}
}

// The "?" of "Contestar correção" sits inside the form: placed after the
// <summary> it would show alone on its own line when the form is open.
func TestDisputeHelpSitsInsideTheForm(t *testing.T) {
	b, err := fs.ReadFile(templateFS, "templates/review.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `</summary>{{template "help" "dispute"}}`) {
		t.Error(`the dispute "?" follows the summary instead of sitting in the form`)
	}
}
