// Package library reads the user's Library: it walks the folder, parses each
// Note (frontmatter, title, Links), and compares one Scan with the previous
// one. It is pure domain code: disk access comes in through an fs.FS.
package library

import "time"

// NoteType is the optional label that shapes the style of Questions
// generated from a Note.
type NoteType string

// The Note Types a Note may declare. An absent type is the empty NoteType.
const (
	NoteTypeNone     NoteType = ""
	NoteTypeConcept  NoteType = "concept"
	NoteTypePractice NoteType = "practice"
	NoteTypeDecision NoteType = "decision"
)

func (t NoteType) valid() bool {
	switch t {
	case NoteTypeNone, NoteTypeConcept, NoteTypePractice, NoteTypeDecision:
		return true
	}
	return false
}

// Note is one Markdown file of the Library, parsed. It is a plain value so a
// Snapshot of Notes can be serialized and persisted.
type Note struct {
	// Path is slash-separated and relative to the Library root.
	Path    string   `json:"path"`
	ID      string   `json:"id,omitempty"`
	Title   string   `json:"title,omitempty"`
	Type    NoteType `json:"type,omitempty"`
	Status  string   `json:"status,omitempty"`
	Created string   `json:"created,omitempty"`
	// Topics are the Note's tags, in the order written, without duplicates.
	Topics []string `json:"topics,omitempty"`
	// Body is the Markdown source after the frontmatter.
	Body string `json:"body"`
	// Hash is the hex sha256 of the whole file.
	Hash    string    `json:"hash"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	// Links are the references to other Notes, as written (not yet resolved
	// against the rest of the Library).
	Links    []Link    `json:"links,omitempty"`
	Warnings []Warning `json:"warnings,omitempty"`
}

// DisplayTitle is the Title, or the Path when the Note has no H1 heading.
func (n Note) DisplayTitle() string {
	if n.Title != "" {
		return n.Title
	}
	return n.Path
}

// LinkKind tells how a Link was written.
type LinkKind string

// The two ways of writing a Link to another Note.
const (
	// LinkMarkdown is a relative Markdown link: [text](other.md).
	LinkMarkdown LinkKind = "markdown"
	// LinkWiki is an Obsidian wikilink: [[other]] or [[other|alias]].
	LinkWiki LinkKind = "wiki"
)

// LinkType is the relationship a typed Link declares. Untyped Links use the
// empty LinkType.
type LinkType string

// The supported Link types.
const (
	LinkUntyped   LinkType = ""
	LinkDependsOn LinkType = "depends-on"
	LinkContrasts LinkType = "contrasts"
	LinkExpands   LinkType = "expands"
	LinkExampleOf LinkType = "example-of"
)

// Link is a reference from one Note to another, before resolution.
type Link struct {
	Kind LinkKind `json:"kind"`
	// Dest is the target as written, URL-decoded and without its #anchor.
	// For a wikilink it is the name before any "|alias".
	Dest string   `json:"dest"`
	Text string   `json:"text,omitempty"`
	Type LinkType `json:"type,omitempty"`
}

// Severity ranks a contract Warning.
type Severity string

// Warning severities, from the mildest.
const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
)

// WarningCode names which part of the Note contract is not met.
type WarningCode string

// The Note contract checks.
const (
	// WarnMissingID: the id is recommended (it lets a renamed Note keep its history).
	WarnMissingID WarningCode = "missing-id"
	// WarnMissingTopics: tags are required; they are the Note's Topics.
	WarnMissingTopics WarningCode = "missing-topics"
	// WarnMissingTitle: an H1 title is required.
	WarnMissingTitle WarningCode = "missing-title"
	// WarnInvalidFrontmatter: the frontmatter is not valid YAML and was ignored.
	WarnInvalidFrontmatter WarningCode = "invalid-frontmatter"
	// WarnUnknownType: the type is not concept, practice or decision and was ignored.
	WarnUnknownType WarningCode = "unknown-type"
	// WarnDuplicateID: another Note has the same id, so the id no longer
	// tells them apart. Detail lists the other paths.
	WarnDuplicateID WarningCode = "duplicate-id"
	// WarnUnreadable: the Scan could not read this file or folder and
	// skipped it. Detail is the reason.
	WarnUnreadable WarningCode = "unreadable"
)

// Severity is how serious a failed check is.
func (c WarningCode) Severity() Severity {
	switch c {
	case WarnMissingID, WarnUnknownType:
		return SeverityInfo
	default:
		return SeverityWarning
	}
}

// Warning is one failed contract check on a Note.
type Warning struct {
	Code     WarningCode `json:"code"`
	Severity Severity    `json:"severity"`
	// Detail carries the offending value, when there is one.
	Detail string `json:"detail,omitempty"`
}

func newWarning(code WarningCode, detail string) Warning {
	return Warning{Code: code, Severity: code.Severity(), Detail: detail}
}
