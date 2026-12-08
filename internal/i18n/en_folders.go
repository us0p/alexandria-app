package i18n

// enFolders holds the Exclusion Rules copy: the "Studied folders" card of
// Settings (until the rules editor replaces it) and the chip on excluded
// Notes.
func enFolders() Catalog {
	return Catalog{
		"folders.title":           "Studied folders",
		"folders.lede":            "Uncheck the folders that hold notes that are not yours, such as copied text. Unchecking writes an Exclusion Rule; the notes stay visible but do not become questions.",
		"folders.tree":            "Library folders",
		"folders.notes.one":       "{count} note",
		"folders.notes.other":     "{count} notes",
		"folders.retire.one":      "{count} Claim will be retired",
		"folders.retire.other":    "{count} Claims will be retired",
		"folders.inherited":       "excluded with the folder above",
		"folders.empty":           "The Library has no folders with notes yet.",
		"folders.hint":            "When you check a folder again, its Claims come back with their history.",
		"folders.save":            "Save folders",
		"folders.saved":           "Studied folders saved.",
		"folders.save_error":      "Could not save the folders: {err}",
		"folders.unavailable":     "Open a Library to choose the studied folders.",
		"exclusion.chip":          "excluded",
		"exclusion.chip_title":    "An Exclusion Rule excludes this note: it stays here but yields no Claims.",
		"claims.excluded_by_rule": "An Exclusion Rule excludes this note, so it yields no Claims. Change the rules in Settings to study it.",

		"continuity.reason_excluded": "an Exclusion Rule excluded the note",

		"help.exclusion.title": "Exclusion Rule",
		"help.exclusion.text":  "A line, in .gitignore syntax, naming folders or files of the Library you take out of your studies. Excluded Notes stay readable but yield no Claims or Questions, and the Claims they had are Retired until no rule excludes them.",
	}
}
