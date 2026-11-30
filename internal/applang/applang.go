// Package applang is the App Language: the language the interface and every
// Claim, Question and Correction the app writes are in (ADR 0007). Notes keep
// whatever language their author wrote them in.
//
// The package holds the Language type, the line every prompt that writes
// user-facing text puts first in its user content (Header), and the event
// that records the user's choice in the Library, so the choice travels with
// the Library to every device.
package applang

import (
	"strings"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// Language is an App Language.
type Language string

// The App Languages.
const (
	// PTBR is Brazilian Portuguese, the default for existing installs.
	PTBR Language = "pt-BR"
	// EN is English.
	EN Language = "en"
)

// Default is the App Language of an install that never chose one.
const Default = PTBR

// All lists the App Languages.
var All = []Language{PTBR, EN}

// Valid reports whether l is a known App Language.
func (l Language) Valid() bool { return l == PTBR || l == EN }

// OrDefault returns l, or Default when l is not a known App Language.
func (l Language) OrDefault() Language {
	if l.Valid() {
		return l
	}
	return Default
}

// Name is the language's English name, as a prompt says it.
func (l Language) Name() string {
	if l.OrDefault() == EN {
		return "English"
	}
	return "Brazilian Portuguese"
}

// Parse reads a language tag leniently ("pt", "pt_br", "EN-us"); ok is false
// for anything that is neither Portuguese nor English.
func Parse(s string) (Language, bool) {
	s = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "_", "-"))
	switch {
	case s == "pt" || strings.HasPrefix(s, "pt-"):
		return PTBR, true
	case s == "en" || strings.HasPrefix(s, "en-"):
		return EN, true
	}
	return "", false
}

// Header is the line every prompt that writes user-facing text puts first in
// its user content, so the model knows the App Language; the system prompt
// says to write in the language named there. An unknown l is the Default.
// Any new prompt that writes text for the user takes a Language and starts
// its user content with Header.
func Header(l Language) string {
	return "<app_language>" + l.Name() + "</app_language>\n"
}

// Set records that the user chose the App Language of the Library.
type Set struct {
	Language Language `json:"language"`
}

// SetKind is the app.language_set event. The last one in log order wins, on
// every device (the projection applies events in eventlog.Compare order).
var SetKind = eventlog.NewKind[Set]("app.language_set", 1)
