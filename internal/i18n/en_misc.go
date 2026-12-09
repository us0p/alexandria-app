package i18n

// enLayout holds the app shell: the top bar, the Notes side navigation, the
// responsive panes and the one-line opening sentence of each screen.
func enLayout() Catalog {
	return Catalog{
		"nav.shop":          "Shop",
		"nav.menu":          "Menu",
		"nav.notes_pending": "There are items waiting for you in Notes",
		"nav.notes_nav":     "Notes navigation",
		"nav.group_edits":   "Edits to Notes",

		"loading.default":        "Loading…",
		"loading.correcting":     "Correcting your answer…",
		"loading.generating":     "Generating Questions…",
		"loading.scanning":       "Scanning the Library…",
		"loading.searching":      "Searching the web…",
		"loading.thinking":       "Thinking…",
		"loading.error":          "Something went wrong. Try again.",
		"loading.close":          "Dismiss notice",
		"loading.rewriting":      "Rewriting Question…",
		"loading.rewritten":      "Question rewritten. The new version comes in next time.",
		"loading.rewrite_failed": "I could not rewrite the Question; I will try again.",

		"tabs.label":            "Open tabs",
		"tabs.close":            "Close tab",
		"tabs.open":             "Open in a tab",
		"tabs.opened_elsewhere": "Note opened in another tab: {title}",
		"review.tab_question":   "Question {n}",

		"browser.back_to_list":  "List",
		"browser.warnings_lede": "Places where a Note does not follow the format the app expects. The suggested correction goes to Change Review; you approve it before the file changes.",

		"today.reread":       "Reread",
		"today.reread_empty": "Nothing to reread for now.",

		"economy.shop_lede": "Spend the Coins you earn from Challenges, Achievements and Daily Missions.",
	}
}

// enReread holds the Reread column on Today and the Reread banner in the
// Note reader.
func enReread() Catalog {
	return Catalog{
		"reread.lede":          "Passages of Notes tied to the Questions you got wrong.",
		"reread.count_label":   "{count} to reread",
		"reread.source_review": "Daily Review",
		"reread.source_chal":   "Challenge {topic} lv {level}",
		"reread.day_today":     "Today",
		"reread.day_yesterday": "Yesterday",
		"reread.date":          "{month} {day}",
		"reread.date_year":     "{month} {day}, {year}",
		"reread.times":         "×{count}",
		"reread.section":       "§ {section}",
		"reread.lines":         "lines {from}–{to}",
		"reread.line":          "line {line}",
		"reread.month_1":       "Jan",
		"reread.month_2":       "Feb",
		"reread.month_3":       "Mar",
		"reread.month_4":       "Apr",
		"reread.month_5":       "May",
		"reread.month_6":       "Jun",
		"reread.month_7":       "Jul",
		"reread.month_8":       "Aug",
		"reread.month_9":       "Sep",
		"reread.month_10":      "Oct",
		"reread.month_11":      "Nov",
		"reread.month_12":      "Dec",
		"reread.banner":        "To reread in this Note",
		"reread.column":        "To reread in this Note · {count}",
		"reread.bar":           "To reread · {count}",
		"reread.whole_note":    "Whole Note",
		"reread.answered":      "You answered: {response}",
		"reread.no_response":   "You did not answer.",
		"reread.expected":      "Expected",
		"reread.why":           "Why I got it wrong",
		"reread.last":          "last on {date}",
		"reread.done":          "✓ Reread",
		"reread.stale":         "This passage has already left Reread.",
		"reread.mark_error":    "Could not mark it now. Try again.",
		"reread.unavailable":   "Reread is not available in this Library.",
	}
}

// enUsage holds the "AI usage" card of Settings (AI Cost) and the patterns
// that format its numbers, money and times. Money stays in reais, since the
// user pays in BRL, written the English way.
func enUsage() Catalog {
	return Catalog{ //nolint:gosec // G101 reads "tokens" and "price" in the keys as credentials; this is UI copy
		"usage.title":         "AI usage",
		"usage.all_devices":   "all devices",
		"usage.today":         "Today",
		"usage.today_detail":  "{tokens} · {share}% of this computer's daily limit",
		"usage.limit_meter":   "This computer's daily limit: {spent} of {limit}",
		"usage.month_detail":  "{tokens} · average {avg}/day",
		"usage.by_purpose":    "This month, by use",
		"usage.chart_label":   "Cost per day in {month}",
		"usage.bar":           "Day {day}: {amount}",
		"usage.chart_summary": "Cost per day in {month}. The most expensive day was the {peak}, at {amount}. Today: {today}.",
		"usage.chart_empty":   "No cost in {month} so far.",

		"usage.unpriced.one":         "1 call without a price: it is not included in the amounts.",
		"usage.unpriced.other":       "{count} calls without a price: they are not included in the amounts.",
		"usage.estimated.one":        "1 call with an estimated price (estimate).",
		"usage.estimated.other":      "{count} calls with an estimated price (estimate).",
		"usage.local_free":           "Local model: it costs nothing. Tokens are still counted.",
		"usage.prices_ok":            "● OpenRouter available",
		"usage.prices_down":          "✕ OpenRouter unavailable",
		"usage.prices_loading":       "… OpenRouter: fetching prices",
		"usage.price_line":           "{model}: {in} input · {out} output per 1M tokens · price fetched {when}",
		"usage.price_missing":        "{model}: price unavailable on OpenRouter, so its calls have no price.",
		"usage.prices_offline":       "The price source did not answer {when}.",
		"usage.prices_offline_known": "Costs use the last known price, from {date}; today's calls are marked as an estimate until the source is back.",
		"usage.prices_offline_none":  "There is no known price yet; calls stay without a price until the source is back.",
		"usage.rate_none":            "Could not fetch the dollar exchange rate. Amounts are shown in dollars (US$) until it is back.",
		"usage.rate_loading":         "Fetching the dollar exchange rate…",
		"usage.rate_line":            "US$1 = R${rate} · Central Bank of Brazil PTAX of {date} · updated {age}",
		"usage.rate_stale":           "Could not update the dollar exchange rate. Amounts use the last one saved: PTAX of {date}, fetched {age}.",
		"usage.retry":                "Try again",
		"usage.retrying":             "Fetching again…",

		"usage.fmt.decimal":     ".",
		"usage.fmt.brl":         "R${amount}",
		"usage.fmt.usd":         "US${amount}",
		"usage.fmt.under_cent":  "< {amount}",
		"usage.fmt.day":         "01/02",
		"usage.fmt.time":        "3:04 PM",
		"usage.tokens.one":      "{count} token",
		"usage.tokens.other":    "{count} tokens",
		"usage.tokens.thousand": "{n}k tokens",
		"usage.tokens.million":  "{n}M tokens",
		"usage.when_today":      "at {time}",
		"usage.when_other":      "on {date}, at {time}",
		"usage.unknown_date":    "—",
		"usage.ago.now":         "just now",
		"usage.none_month":      "No AI usage this month yet.",
		"usage.ago.minutes":     "{count} min ago",
		"usage.ago.hours":       "{count} h ago",
		"usage.ago.days":        "{count} d ago",

		"usage.month.1":  "January",
		"usage.month.2":  "February",
		"usage.month.3":  "March",
		"usage.month.4":  "April",
		"usage.month.5":  "May",
		"usage.month.6":  "June",
		"usage.month.7":  "July",
		"usage.month.8":  "August",
		"usage.month.9":  "September",
		"usage.month.10": "October",
		"usage.month.11": "November",
		"usage.month.12": "December",

		"usage.purpose.claim_extraction":    "Extracting Claims",
		"usage.purpose.question_generation": "Generating Questions",
		"usage.purpose.question_rewrite":    "Rewriting Questions",
		"usage.purpose.correction":          "Correcting answers",
		"usage.purpose.link_inference":      "Inferring links",
		"usage.purpose.contradiction":       "Contradictions",
		"usage.purpose.note_correction":     "Note corrections",
		"usage.purpose.translation":         "Translation",
		"usage.purpose.warning_fix":         "Warning fixes",
		"usage.purpose.edit_regeneration":   "Redone changes",
		"usage.purpose.revalidation":        "Revalidation",
		"usage.purpose.unknown":             "Other",
	}
}

// enShortcuts holds the keyboard shortcuts overlay and the leave
// confirmation of the Daily Review and Challenges.
func enShortcuts() Catalog {
	return Catalog{
		"shortcuts.button":          "Shortcuts",
		"shortcuts.title":           "Shortcuts",
		"shortcuts.close":           "Close",
		"shortcuts.group_general":   "General",
		"shortcuts.help":            "Show this list",
		"shortcuts.leave":           "Leave the session (asks for confirmation)",
		"shortcuts.next":            "Next Question",
		"shortcuts.dispute":         "Dispute the Correction",
		"shortcuts.skip":            "Skip the Question (counts as wrong)",
		"shortcuts.open_note":       "Open the Note in a tab",
		"shortcuts.goto_tab":        "Go to the tab",
		"shortcuts.rate":            "Score the focused criterion",
		"shortcuts.next_criterion":  "Move to the next criterion",
		"shortcuts.choose":          "Choose the option",
		"shortcuts.true_false":      "True or false",
		"shortcuts.cloze":           "Answer (fill in the blank)",
		"shortcuts.leave_title":     "Leave the session?",
		"shortcuts.leave_review":    "You can resume the block later, where you left off.",
		"shortcuts.leave_challenge": "Leaving counts as time out: the Challenge ends now, keeping the XP already earned.",
		"shortcuts.leave_confirm":   "Leave",
		"shortcuts.leave_cancel":    "Continue",
	}
}
