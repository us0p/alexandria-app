package i18n

// enFocus holds the Focus on "Hoje" and the Focus Session: its setup and
// its screens.
func enFocus() Catalog {
	return Catalog{
		"term.focus":         "Focus",
		"term.focus_session": "Focus Session",

		"focus.none":         "No Focus: the Daily Review asks everything that is due.",
		"focus.edit":         "Edit",
		"focus.clear":        "Clear",
		"focus.remove":       "Remove {name} from the Focus",
		"focus.in":           "In the Focus",
		"focus.out":          "Outside the Focus",
		"focus.counts":       "{in} of {total} Questions for today are in the Focus. The other {out} keep waiting.",
		"focus.counts_all":   "All {total} Questions for today are in the Focus.",
		"focus.saved":        "Focus saved.",
		"focus.cleared":      "Focus cleared.",
		"focus.save_error":   "Could not save the Focus: {err}",
		"focus.unavailable":  "Open a Library to choose the Focus.",
		"focus.picker_title": "Choose the Focus",
		"focus.picker_lede":  "The Daily Review asks only the due Questions of the chosen Topics and Notes. The others stay due.",
		"focus.topics":       "Topics",
		"focus.notes":        "Notes",
		"focus.search":       "Search",
		"focus.no_topics":    "No Topics in the Library.",
		"focus.no_notes":     "No Notes in the Library.",
		"focus.save":         "Save Focus",
		"focus.cancel":       "Cancel",

		"focus.session_open":     "Focus Session…",
		"focus.session_continue": "Continue the Focus Session",
		"focus.session_lede":     "A session you start on purpose: due items first, then the already seen ones you are weakest at, and new ones to fill it.",
		"focus.selection":        "Topics and Notes",
		"focus.selection_hint":   "With nothing ticked, the session uses the whole Library.",
		"focus.size":             "Size",
		"focus.size_n":           "{count} Questions",
		"focus.preview":          "{count} Questions: {due} due, {seen} already seen, {new} new",
		"focus.preview_note":     "New ones do not count toward the daily limit of new Claims. The session gives 1 XP per Question and counts for the Streak.",
		"focus.preview_nothing":  "There is nothing to study with this selection.",
		"focus.preview_error":    "Could not build the preview.",
		"focus.start":            "Start",
		"focus.preparing":        "Preparing the session…",
		"focus.nothing":          "There is nothing to study with this selection: no due, seen or new Question.",
		"focus.bad_size":         "A Focus Session has 10, 20 or 30 Questions.",
		"focus.prepare_error":    "Could not prepare the session: {reason}",
		"focus.session_done":     "Focus Session finished",
		"focus.session_xp":       "{xp} XP in this session",
		"focus.session_rate_ask": "Rate the Questions in this session?",
	}
}
