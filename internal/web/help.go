package web

import (
	"html/template"
	"net/url"

	"github.com/us0p/alexandria-app/internal/i18n"
)

// howPath is the "Como funciona" page.
const howPath = "/how-it-works"

// howSections are the sections of "Como funciona", in the order the page
// shows them. A section's anchor is "how-" + its id, and its copy is
// how.<id>.title, how.<id>.text and how.<id>.more in the catalog.
var howSections = []string{
	"notes", "review", "correction", "gaps", "challenges",
	"progress", "edits", "continuity", "language", "ai",
}

// helpTerms maps each term that carries a "?" to the "Como funciona" section
// its "Saiba mais" link opens. A term's definition is help.<term>.title and
// help.<term>.text in the catalog. Templates ask for one with
//
//	{{template "help" "gap"}}
var helpTerms = map[string]string{
	"library":       "notes",
	"scan":          "notes",
	"notes":         "notes",
	"topic":         "notes",
	"claim":         "notes",
	"mature":        "notes",
	"warnings":      "notes",
	"gap":           "gaps",
	"review":        "review",
	"blocks":        "review",
	"streak":        "review",
	"freeze":        "progress",
	"freeze_item":   "progress",
	"xp":            "progress",
	"coins":         "progress",
	"missions":      "progress",
	"achievements":  "progress",
	"topic_level":   "progress",
	"recheck":       "correction",
	"reread":        "correction",
	"dispute":       "correction",
	"bad_question":  "correction",
	"challenge":     "challenges",
	"levels":        "challenges",
	"combo":         "challenges",
	"record":        "challenges",
	"change_review": "edits",
	"conflict":      "edits",
	"history":       "edits",
	"matches":       "continuity",
	"retired":       "continuity",
	"similarity":    "continuity",
	"language":      "language",
	"ai_usage":      "ai",
	"limits":        "ai",
	"ignored":       "notes",
}

// howAnchor is the id of a section of "Como funciona".
func howAnchor(section string) string { return "how-" + section }

// helpHref is where a term's "Saiba mais" leads.
func helpHref(term string) string { return howPath + "#" + howAnchor(helpTerms[term]) }

// howView is the "Como funciona" page.
type howView struct {
	Sections []string
}

func (s *Server) registerHow() {
	s.mux.HandleFunc("GET "+howPath, s.page(s.howPage))
}

func (s *Server) howPage(url.Values) appView {
	return appView{Open: s.libraryOpen(), Screen: "how", How: &howView{Sections: howSections}}
}

// helpFuncs adds the template functions of the "?" help component and of the
// "Como funciona" page to fm.
func helpFuncs(lang i18n.Lang, fm template.FuncMap) {
	fm["helpTitle"] = func(term string) string { return i18n.T(lang, "help."+term+".title") }
	fm["helpText"] = func(term string) template.HTML {
		return template.HTML(i18n.T(lang, "help."+term+".text")) //nolint:gosec // catalog text is trusted
	}
	fm["helpHref"] = helpHref
	fm["howHref"] = func() string { return howPath }
	fm["howAnchor"] = howAnchor
	fm["howTitle"] = func(section string) string { return i18n.T(lang, "how."+section+".title") }
	fm["howText"] = func(section, part string) template.HTML {
		return template.HTML(i18n.T(lang, "how."+section+"."+part)) //nolint:gosec // catalog text is trusted
	}
}
