// Package i18n is the interface text catalog. Every user-visible string is a
// message with a stable key; a Lang picks the catalog it is read from, so a
// new language is a new catalog and no call site changes
// (docs/adr/0007-app-language-for-generated-content.md).
//
// Messages interpolate named values written as {name}. Arguments are passed
// as alternating names and values:
//
//	T(PTBR, "today.notes", "count", 3)
//
// A message with plural forms is stored under key+".one" and key+".other";
// the form is picked from the numeric argument named "count" (singular only
// for exactly 1).
//
// To add a language, add a Lang constant and its catalog to catalogs. A key
// missing from it falls back to Default, and the catalog test fails until
// every Default key has a translation.
package i18n

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/us0p/alexandria-app/internal/applang"
)

// Lang is a BCP 47 language tag of an interface catalog. It is the same type
// as applang.Language, so the interface language and the language Claims,
// Questions and Corrections are written in are one value and can never
// disagree (ADR 0007).
type Lang = applang.Language

// The languages with a catalog.
const (
	// PTBR is Brazilian Portuguese.
	PTBR = applang.PTBR
	// EN is English.
	EN = applang.EN
)

// Default is the language used when none is chosen, and the fallback for a
// key a catalog does not have yet.
const Default = PTBR

// Catalog maps message keys to their text in one language.
type Catalog map[string]string

var catalogs = map[Lang]Catalog{
	PTBR: ptBR(),
	EN:   enCatalog(),
}

// Languages lists the languages that have a catalog, sorted.
func Languages() []Lang {
	langs := make([]Lang, 0, len(catalogs))
	for l := range catalogs {
		langs = append(langs, l)
	}
	slices.Sort(langs)
	return langs
}

// Has reports whether lang has a catalog.
func Has(lang Lang) bool {
	_, ok := catalogs[lang]
	return ok
}

// Keys lists the keys of lang's catalog, sorted. A plural message appears
// once per form.
func Keys(lang Lang) []string {
	keys := make([]string, 0, len(catalogs[lang]))
	for k := range catalogs[lang] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Exists reports whether key resolves in lang, as a plain message or as a
// plural message (key+".one").
func Exists(lang Lang, key string) bool {
	c := catalogs[lang]
	if _, ok := c[key]; ok {
		return true
	}
	_, ok := c[key+".one"]
	return ok
}

// Message returns the raw text of key in lang, for tests.
func Message(lang Lang, key string) (string, bool) {
	text, ok := catalogs[lang][key]
	return text, ok
}

// T renders the message key in lang. A key missing from lang falls back to
// Default, and a key missing everywhere renders as the key itself so the gap
// is visible; the catalog test makes sure that never ships.
func T(lang Lang, key string, args ...any) string {
	vals := pairs(args)
	for _, l := range []Lang{lang, Default} {
		if text, ok := lookup(catalogs[l], key, vals); ok {
			return interpolate(text, vals)
		}
	}
	return key
}

func lookup(c Catalog, key string, vals map[string]any) (string, bool) {
	if n, ok := vals["count"]; ok {
		form := ".other"
		if isOne(n) {
			form = ".one"
		}
		if text, ok := c[key+form]; ok {
			return text, true
		}
	}
	text, ok := c[key]
	return text, ok
}

func isOne(v any) bool {
	switch n := v.(type) {
	case int:
		return n == 1
	case int64:
		return n == 1
	case uint:
		return n == 1
	case float64:
		return n == 1
	default:
		return false
	}
}

func pairs(args []any) map[string]any {
	vals := make(map[string]any, len(args)/2)
	for i := 0; i+1 < len(args); i += 2 {
		if name, ok := args[i].(string); ok {
			vals[name] = args[i+1]
		}
	}
	return vals
}

func interpolate(text string, vals map[string]any) string {
	if !strings.Contains(text, "{") {
		return text
	}
	var b strings.Builder
	for {
		open, end, ok := nextPlaceholder(text)
		if !ok {
			break
		}
		b.WriteString(text[:open])
		if v, ok := vals[text[open+1:end]]; ok {
			fmt.Fprint(&b, v)
		} else {
			b.WriteString(text[open : end+1])
		}
		text = text[end+1:]
	}
	b.WriteString(text)
	return b.String()
}

// nextPlaceholder finds the first {name} in text.
func nextPlaceholder(text string) (open, end int, ok bool) {
	open = strings.IndexByte(text, '{')
	if open < 0 {
		return 0, 0, false
	}
	rel := strings.IndexByte(text[open:], '}')
	if rel < 0 {
		return 0, 0, false
	}
	return open, open + rel, true
}

// Placeholders lists the names a message interpolates, sorted.
func Placeholders(text string) []string {
	var names []string
	for {
		open, end, ok := nextPlaceholder(text)
		if !ok {
			break
		}
		if name := text[open+1 : end]; !slices.Contains(names, name) {
			names = append(names, name)
		}
		text = text[end+1:]
	}
	sort.Strings(names)
	return names
}

func merge(parts ...Catalog) Catalog {
	out := Catalog{}
	for _, p := range parts {
		for k, v := range p {
			if _, dup := out[k]; dup {
				panic("i18n: duplicate key " + k)
			}
			out[k] = v
		}
	}
	return out
}
