package i18n

// enFolders holds the Ignored Folders: the "Studied folders" card of
// Settings and the chip on ignored Notes.
func enFolders() Catalog {
	return Catalog{
		"folders.title":         "Studied folders",
		"folders.lede":          "Uncheck the folders that hold notes that are not yours, such as copied text. They stay visible but do not become questions.",
		"folders.tree":          "Library folders",
		"folders.notes.one":     "{count} note",
		"folders.notes.other":   "{count} notes",
		"folders.retire.one":    "{count} Claim will be retired",
		"folders.retire.other":  "{count} Claims will be retired",
		"folders.inherited":     "ignored with the folder above",
		"folders.empty":         "The Library has no folders with notes yet.",
		"folders.hint":          "When you check a folder again, its Claims come back with their history.",
		"folders.save":          "Save folders",
		"folders.saved":         "Studied folders saved.",
		"folders.save_error":    "Could not save the folders: {err}",
		"folders.unavailable":   "Open a Library to choose the studied folders.",
		"folders.ignored_chip":  "ignored",
		"folders.ignored_title": "This note is in an ignored folder: it stays here but yields no Claims.",
		"claims.ignored":        "This note is in an ignored folder, so it yields no Claims. Check the folder again in Settings to study it.",

		"continuity.reason_ignored": "the folder was ignored",

		"help.ignored.title": "Ignored Folder",
		"help.ignored.text":  "A Library folder you take out of your studies. Its Notes stay readable but yield no Claims or Questions, and the Claims they had are Retired until you check the folder again.",
	}
}
