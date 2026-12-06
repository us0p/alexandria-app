package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func staticText(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(staticFS, "static/"+name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// cssRule returns the declarations of the first rule whose selector is exactly sel.
func cssRule(t *testing.T, css, sel string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(sel) + ` \{([^}]*)\}`).FindStringSubmatch(css)
	if m == nil {
		t.Fatalf("no CSS rule for %s", sel)
	}
	return m[1]
}

// The app is the window and the focus body is the only thing that scrolls
// (the rating page once scrolled #app itself, leaving the page cut off and
// then blank): #app must not be a scroll container, and the hidden score
// radios must sit inside the scrolling body, never against a farther ancestor.
func TestFocusModeScrollsOnlyInsideTheFocusBody(t *testing.T) {
	app := cssRule(t, staticText(t, "css/objects.css"), ".o-app")
	if !strings.Contains(app, "overflow: clip;") {
		t.Errorf(".o-app must use overflow: clip (hidden still scrolls on focus):\n%s", app)
	}
	review := staticText(t, "css/components.review.css")
	if !strings.Contains(cssRule(t, review, ".c-rate__score"), "position: relative;") {
		t.Error(".c-rate__score must be position: relative, the containing block of its hidden radio")
	}
	if !strings.Contains(cssRule(t, review, ".c-rate__score input"), "position: absolute;") {
		t.Error("the score radio is expected to be hidden with position: absolute")
	}
	if !strings.Contains(cssRule(t, review, ".c-focus__body"), "overflow-y: auto;") {
		t.Error(".c-focus__body must scroll")
	}
}

// tabs.js keeps exactly one panel visible: a tab without a panel falls back
// to the pinned one, and #app is put back if anything scrolled it.
func TestTabsScriptGuardsTheVisiblePanel(t *testing.T) {
	js := staticText(t, "js/tabs.js")
	for _, want := range []string{"if (!found)", "active = st.active = PINNED", "function unscrollApp", "unscrollApp();"} {
		if !strings.Contains(js, want) {
			t.Errorf("tabs.js lacks %q", want)
		}
	}
}

// Focus moves on mousedown, so the focused criterion on the rating page must
// not change layout: a shifted neighbor moves out from under the pointer
// before the click lands. Only paint may change; the room is reserved on the
// base rule.
func TestRatingCriterionFocusDoesNotShiftLayout(t *testing.T) {
	css := staticText(t, "css/components.shortcuts.css")
	layout := regexp.MustCompile(`(?m)^\s*(padding[a-z-]*|margin[a-z-]*|border[a-z-]*|font-weight|font-size|letter-spacing|width|height|display|position|line-height):`)
	for _, sel := range []string{
		".c-rate__criterion:focus-within",
		".c-rate__criterion:focus-within .c-rate__label",
	} {
		rule := cssRule(t, css, sel)
		if m := layout.FindString(rule); m != "" {
			t.Errorf("%s must not set %q (it shifts layout on focus):\n%s", sel, strings.TrimSpace(m), rule)
		}
	}
	if r := cssRule(t, css, ".c-rate__criterion:focus-within"); !strings.Contains(r, "background:") || !strings.Contains(r, "box-shadow: inset") {
		t.Errorf("the focused criterion needs a visible, layout-neutral cue:\n%s", r)
	}
	base := cssRule(t, staticText(t, "css/components.review.css"), ".c-rate__criterion")
	if !strings.Contains(base, "padding:") || !strings.Contains(base, "margin: calc(") {
		t.Errorf(".c-rate__criterion must reserve the highlight room at all times:\n%s", base)
	}
}
