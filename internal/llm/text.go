package llm

import "html"

// DecodeEntities replaces HTML entities such as &ccedil; and &amp; in model
// text with the characters they stand for. Models sometimes escape accents
// that way. Use it only on free text shown to the user (statements, reasons,
// rationales, options); never on Note content that is written to disk, where
// a literal &amp; may be intended.
func DecodeEntities(s string) string { return html.UnescapeString(s) }
