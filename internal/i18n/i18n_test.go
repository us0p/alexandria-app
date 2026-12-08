package i18n

import (
	"slices"
	"strings"
	"testing"
)

// withCatalogs swaps the catalogs for a test.
func withCatalogs(t *testing.T, cs map[Lang]Catalog) {
	t.Helper()
	old := catalogs
	catalogs = cs
	t.Cleanup(func() { catalogs = old })
}

func TestTInterpolates(t *testing.T) {
	withCatalogs(t, map[Lang]Catalog{PTBR: {
		"plain":    "Olá",
		"named":    "Nota {path} no Tópico {topic}.",
		"repeated": "{x} e {x}",
		"braces":   "sem fechar {x",
	}})
	tests := []struct {
		name string
		key  string
		args []any
		want string
	}{
		{"no placeholders", "plain", nil, "Olá"},
		{"named values", "named", []any{"path", "a.md", "topic", "go"}, "Nota a.md no Tópico go."},
		{"a value used twice", "repeated", []any{"x", 7}, "7 e 7"},
		{"a missing value stays visible", "named", []any{"path", "a.md"}, "Nota a.md no Tópico {topic}."},
		{"an unclosed brace is left alone", "braces", []any{"x", 1}, "sem fechar {x"},
		{"an odd trailing argument is ignored", "named", []any{"path", "a.md", "topic"}, "Nota a.md no Tópico {topic}."},
		{"a missing key renders as the key", "nope.key", nil, "nope.key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := T(PTBR, tt.key, tt.args...); got != tt.want {
				t.Errorf("T(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestTPicksThePluralForm(t *testing.T) {
	withCatalogs(t, map[Lang]Catalog{PTBR: {
		"notes.one":   "{count} nota",
		"notes.other": "{count} notas",
		"fixed":       "sempre igual",
	}})
	tests := []struct {
		name  string
		key   string
		count any
		want  string
	}{
		{"one", "notes", 1, "1 nota"},
		{"zero is plural", "notes", 0, "0 notas"},
		{"many", "notes", 2, "2 notas"},
		{"negative is plural", "notes", -1, "-1 notas"},
		{"an int64 count", "notes", int64(1), "1 nota"},
		{"a float count", "notes", 1.0, "1 nota"},
		{"a non-numeric count is plural", "notes", "1", "1 notas"},
		{"one falls back to the plain key", "fixed", 1, "sempre igual"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := T(PTBR, tt.key, "count", tt.count); got != tt.want {
				t.Errorf("T(%q, count=%v) = %q, want %q", tt.key, tt.count, got, tt.want)
			}
		})
	}
	if got := T(PTBR, "notes"); got != "notes" {
		t.Errorf("a plural key without a count = %q, want the key", got)
	}
}

func TestTFallsBackToTheDefaultLanguage(t *testing.T) {
	withCatalogs(t, map[Lang]Catalog{
		PTBR:   {"a": "pt a", "b": "pt b"},
		"en":   {"a": "en a"},
		"xx-b": {},
	})
	tests := []struct {
		lang Lang
		key  string
		want string
	}{
		{"en", "a", "en a"},
		{"en", "b", "pt b"},
		{"en", "c", "c"},
		{"xx-b", "a", "pt a"},
		{"unknown", "a", "pt a"},
	}
	for _, tt := range tests {
		if got := T(tt.lang, tt.key); got != tt.want {
			t.Errorf("T(%s, %q) = %q, want %q", tt.lang, tt.key, got, tt.want)
		}
	}
	if !Has("en") || Has("unknown") {
		t.Error("Has reports the wrong languages")
	}
	if got := Languages(); !slices.Equal(got, []Lang{"en", PTBR, "xx-b"}) {
		t.Errorf("Languages() = %v", got)
	}
}

func TestExistsSeesPluralMessages(t *testing.T) {
	withCatalogs(t, map[Lang]Catalog{PTBR: {"plain": "x", "n.one": "1", "n.other": "n"}})
	for key, want := range map[string]bool{"plain": true, "n": true, "n.one": true, "missing": false, "n.few": false} {
		if got := Exists(PTBR, key); got != want {
			t.Errorf("Exists(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestPlaceholders(t *testing.T) {
	tests := []struct {
		text string
		want []string
	}{
		{"nada", nil},
		{"{b} e {a} e {b}", []string{"a", "b"}},
		{"aberto {x", nil},
		{`<span class="x">{path}</span>`, []string{"path"}},
	}
	for _, tt := range tests {
		if got := Placeholders(tt.text); !slices.Equal(got, tt.want) {
			t.Errorf("Placeholders(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
}

func TestMergeRejectsDuplicateKeys(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("merge accepted a key defined twice")
		}
	}()
	merge(Catalog{"a": "1"}, Catalog{"a": "2"})
}

// TestBuiltInCatalogs checks every shipped catalog: no empty text, singular
// and plural forms in pairs, balanced placeholders, and the same
// placeholders in the forms of one message.
func TestBuiltInCatalogs(t *testing.T) {
	for _, lang := range Languages() {
		keys := Keys(lang)
		if len(keys) == 0 {
			t.Fatalf("%s: empty catalog", lang)
		}
		for _, key := range keys {
			text, _ := catalogs[lang][key]
			if strings.TrimSpace(text) == "" {
				t.Errorf("%s: %q is empty", lang, key)
			}
			if strings.Count(text, "{") != strings.Count(text, "}") {
				t.Errorf("%s: %q has unbalanced braces: %q", lang, key, text)
			}
			if base, ok := strings.CutSuffix(key, ".one"); ok {
				other, has := catalogs[lang][base+".other"]
				if !has {
					t.Errorf("%s: %q has no plural form", lang, key)
					continue
				}
				// {count} may be left out of a form that spells the number out.
				if !slices.Equal(withoutCount(Placeholders(text)), withoutCount(Placeholders(other))) {
					t.Errorf("%s: %q and its plural use different placeholders", lang, base)
				}
			}
			if base, ok := strings.CutSuffix(key, ".other"); ok && catalogs[lang][base+".one"] == "" {
				t.Errorf("%s: %q has no singular form", lang, key)
			}
		}
	}
}

// TestEveryLanguageCoversTheDefault makes a new language complete before it
// ships: a key it lacks would silently fall back to Portuguese.
func TestEveryLanguageCoversTheDefault(t *testing.T) {
	for _, lang := range Languages() {
		for _, key := range Keys(Default) {
			if _, ok := catalogs[lang][key]; !ok {
				t.Errorf("%s: missing key %q", lang, key)
			}
		}
		for _, key := range Keys(lang) {
			if _, ok := catalogs[Default][key]; !ok {
				t.Errorf("%s: key %q has no default text", lang, key)
			}
			if !slices.Equal(Placeholders(catalogs[lang][key]), Placeholders(catalogs[Default][key])) {
				t.Errorf("%s: %q uses other placeholders than the default", lang, key)
			}
		}
	}
}

func withoutCount(names []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == "count" })
}

func TestEnglishIsABuiltInLanguage(t *testing.T) {
	if !Has(EN) || !Has(PTBR) {
		t.Fatalf("Languages() = %v, want pt-BR and en", Languages())
	}
	tests := []struct {
		key, want string
		args      []any
	}{
		{"term.daily_review", "Daily Review", nil},
		{"term.gaps", "Knowledge Gaps", nil},
		{"term.change_review", "Change Review", nil},
		{"count.claims", "1 Claim", []any{"count", 1}},
		{"count.claims", "2 Claims", []any{"count", 2}},
		{"usage.fmt.brl", "R$9.87", []any{"amount", "9.87"}},
	}
	for _, tt := range tests {
		if got := T(EN, tt.key, tt.args...); got != tt.want {
			t.Errorf("T(en, %q) = %q, want %q", tt.key, got, tt.want)
		}
	}
	// A language tag from the App Language package is a catalog key as is.
	if got := T(Lang("en"), "nav.today"); got != "Today" {
		t.Errorf("T(en, nav.today) = %q", got)
	}
}

// Every exercise that keeps the Streak is named wherever the Streak is
// explained, the Focus Session included.
func TestStreakTextsMentionTheFocusSession(t *testing.T) {
	for lang, want := range map[Lang]string{"pt-BR": "Sessão de foco", "en": "Focus Session"} {
		for _, key := range []string{"review.at_risk", "help.streak.text", "how.review.more", "help.freeze_item.text"} {
			if text := catalogs[lang][key]; !strings.Contains(text, want) {
				t.Errorf("%s: %q = %q, want it to mention %q", lang, key, text, want)
			}
		}
	}
}
