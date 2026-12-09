package i18n

// enHelp holds the explanations: the "?" definitions of the domain terms
// (help.<term>.title and help.<term>.text) and the "How it works" page
// (how.*). The definitions come from CONTEXT.md, said from the user's side.
// The text may carry <code>; templates print it with th.
func enHelp() Catalog {
	return Catalog{
		"help.label": "What is {term}?",
		"help.more":  "Learn more",

		"help.library.title":  "Library",
		"help.library.text":   "The folder of Markdown Notes that you write and maintain with your own tools. The app only reads from it and only changes a file after you approve.",
		"help.scan.title":     "Scan",
		"help.scan.text":      "The app looks at the folder and sees which Notes were added, changed or removed since the last time. Only those are processed again.",
		"help.notes.title":    "Notes",
		"help.notes.text":     "Each Markdown file in your Library, about one subject. You write the Notes; the Questions stay with the app and are never written into them.",
		"help.topic.title":    "Topic",
		"help.topic.text":     "A tag on a Note. A Note can have several Topics; folders only organize files and do not count as Topics.",
		"help.claim.title":    "Claim",
		"help.claim.text":     "A short statement of fact the app pulls from a Note, tied to the passage it came from. The Questions and the measure of what you know start from Claims.",
		"help.mature.title":   "Mature Claim",
		"help.mature.text":    "A Claim you have retained long enough for spaced repetition to schedule it weeks apart. It is the honest measure of what you have learned.",
		"help.gap.title":      "Knowledge Gap",
		"help.gap.text":       "A link to a Note that does not exist yet, like <code>[[stack]]</code> without a <code>stack.md</code>. The app finds them on every Scan of the folder. Writing the Note closes the Knowledge Gap.",
		"help.warnings.title": "Warnings",
		"help.warnings.text":  "Places where a Note does not follow the format the app expects, such as a missing id or title. The suggested correction goes to Change Review.",

		"help.review.title":       "Daily Review",
		"help.review.text":        "The Questions that spaced repetition says are due for review today. You answer in your own words and the app corrects you, explaining the mistake and pointing to the Note.",
		"help.blocks.title":       "Blocks",
		"help.blocks.text":        "The Daily Review comes in blocks of 10 Questions, so you can stop midway. Finishing a block with at least one answer already counts for the day's Streak and earns XP.",
		"help.streak.title":       "Streak",
		"help.streak.text":        "How many days in a row you completed at least one exercise with at least one real answer: a Daily Review block, a Challenge played to its end or a Focus Session. A day with nothing done breaks the Streak, even when nothing was due.",
		"help.freeze.title":       "Streak Freeze",
		"help.freeze.text":        "A Shop item that protects the Streak from a missed day, one where you completed no exercise. It costs 300 Coins, is used automatically when you miss, and you can hold at most two.",
		"help.xp.title":           "XP",
		"help.xp.text":            "Points you earn by completing sessions: 20 per Daily Review block and the level's value in Challenges. Getting a single Question right does not give XP.",
		"help.coins.title":        "Coins",
		"help.freeze_item.title":  "Streak Freeze",
		"help.freeze_item.text":   "Protects the Streak on a missed day. It is used automatically, on the first day you complete no exercise (a Daily Review block, a Challenge or a Focus Session), even if nothing was due. You can hold up to 2.",
		"help.coins.text":         "Currency you earn by completing a Challenge level for the first time, from Achievements and from Daily Missions. You spend it in the Shop; it has nothing to do with XP.",
		"help.missions.title":     "Daily Missions",
		"help.missions.text":      "Three goals a day that earn Coins. The first is always finishing the Daily Review; the other two change each day, and you can swap one.",
		"help.achievements.title": "Achievements",
		"help.achievements.text":  "Milestones worth Coins one time only. They reward consistency, mastery and closed Knowledge Gaps, never sheer volume.",
		"help.topic_level.title":  "Topic Level",
		"help.topic_level.text":   "How well you know a Topic, from 1 to 5, by the share of its Claims that are mature. Adding Notes can lower the level.",

		"help.recheck.title":      "Recheck",
		"help.recheck.text":       "A Question you got wrong in a Challenge. It comes back in the next Daily Review without changing its schedule, to confirm the mistake or dismiss it.",
		"help.reread.title":       "Reread",
		"help.reread.text":        "Passages of Notes tied to Questions you got wrong. Each stays on the list until you mark it as reread or later answer the same Claim correctly.",
		"help.dispute.title":      "Dispute",
		"help.dispute.text":       "Your objection to a Correction you think is wrong. You must say why. It overturns the Correction, counts against the Question's Correctness and the reason goes to the AI in every later Correction of the Question. You can also ask for the Question to be rewritten: that happens right away, in the background, and the new version is used the next time the Claim comes up.",
		"help.bad_question.title": "Question Report",
		"help.bad_question.text":  "A signal, during the Daily Review or a Focus Session, that the Question is ambiguous, gives the answer away, is irrelevant, lacks context or has the wrong expected answer. Before answering, the app skips the Question; afterwards your answer still counts. Either way the Question is rewritten right away, in the background, from your reason, and the new version is used the next time the Claim comes up.",

		"help.challenge.title": "Challenge",
		"help.challenge.text":  "A voluntary session, separate from the Daily Review, with only Questions you have already seen. Answers are checked on the spot, without the AI.",
		"help.levels.title":    "Challenge Levels",
		"help.levels.text":     "There are three: 10, 15 and 20 Questions, with 100%, 85% and 70% of the reading time. Each level unlocks with the one before and is worth more XP.",
		"help.combo.title":     "Combo",
		"help.combo.text":      "The run of correct answers a Challenge ends on. Its share of the total Questions raises the XP: a Challenge with no mistakes doubles it.",
		"help.record.title":    "Personal Record",
		"help.record.text":     "The best Combo you have reached in a Topic and level, with the time left as a tiebreaker. Only a new Personal Record earns XP when you repeat a level.",

		"help.change_review.title": "Change Review",
		"help.change_review.text":  "Everything the app wants to change in your files, side by side. Nothing is written until you approve; what you deselect waits for next time.",
		"help.conflict.title":      "Edit Conflict",
		"help.conflict.text":       "A change that touches a passage you edited after the app last read it. You resolve it inside the app, choosing the result.",
		"help.history.title":       "Note History",
		"help.history.text":        "The changes the app has already applied to each file, which you can compare side by side and revert. Your own edits are not part of it.",
		"help.matches.title":       "Claims to confirm",
		"help.matches.text":        "When a Note changes, the app rereads the text. New Claims that look the same as an old one show up here; if they are the same, the review history continues.",
		"help.retired.title":       "Retired",
		"help.retired.text":        "Claims and Questions that left the sessions because the Note disappeared or stopped agreeing with them. They are kept until you purge them.",

		"help.similarity.title": "Similarity model",
		"help.similarity.text":  "A small model that runs only on this computer. It recognizes Claims from edited, renamed or deleted Notes and looks for Contradictions between Notes.",
		"help.ai_usage.title":   "AI usage",
		"help.ai_usage.text":    "The estimated cost of what the app spent on the AI provider, adding up all your devices, at the price of each call when it was made.",
		"help.limits.title":     "Limits",
		"help.limits.text":      "How much the app may spend per day: AI tokens and how many new Claims and connections enter the Daily Review.",
		"help.language.title":   "Language",
		"help.language.text":    "The language of the interface and of everything the app writes: Claims, Questions and Corrections. Your Notes stay in the language you wrote them in.",

		"welcome.how": "See how it works",

		"how.open":            "How it works",
		"how.title":           "How it works",
		"how.lede":            "You write Notes; the app turns what they claim into Questions and tracks what you remember.",
		"how.flow":            "App flow",
		"how.flow_note":       "Note",
		"how.flow_claims":     "Claims",
		"how.flow_questions":  "Questions",
		"how.flow_review":     "Daily Review",
		"how.flow_correction": "Correction",
		"how.flow_reread":     "Reread",
		"how.sections":        "Sections",

		"how.notes.title": "Notes and Claims",
		"how.notes.text":  "Each Note in your Library is read by the AI, which extracts Claims: short statements of fact, each tied to the passage it came from. Questions are asked about the Claims, not about the whole Note.",
		"how.notes.more":  "On every Scan, the app processes only what changed in the folder. Topics come from the Notes' tags, not from folders, and Warnings show Notes outside the expected format. A Mature Claim is one you have retained enough to come back weeks apart. Your Notes always stay with you: the app only reads from them.",

		"how.review.title": "Daily Review and blocks",
		"how.review.text":  "Every day, spaced repetition picks the Claims you are about to forget. They come in blocks of 10 Questions so you can stop midway: one block already counts for the day and earns 20 XP.",
		"how.review.more":  "The Streak counts the days in a row you completed at least one exercise with at least one real answer: a Daily Review block (or everything in the queue, if there were fewer than 10), a Challenge played to its end, whether completed or timed out, or a Focus Session. A day with nothing done breaks the Streak, even when nothing was due, unless a Streak Freeze covers it.",

		"how.correction.title": "Correction, Dispute and Reread",
		"how.correction.text":  "You answer in your own words and the AI corrects you, saying what was wrong and pointing to the source Note. You do not grade yourself. If you disagree, a Dispute overturns the Correction.",
		"how.correction.more":  "When you get one wrong, the passage of the Note goes to Reread, on Today, until you mark it as reread or later answer the Claim correctly. A Question Report skips the Question without touching the schedule, and the app rewrites it. A mistake in a Challenge becomes a Recheck in the next Daily Review.",

		"how.gaps.title": "Knowledge Gaps",
		"how.gaps.text":  "A Knowledge Gap is a link to a Note that does not exist yet, like <code>[[stack]]</code> without a <code>stack.md</code>. It marks a subject you know you still need to study.",
		"how.gaps.more":  "The app finds them on every Scan of the folder, looking at the links of all Notes. Writing the Note with that name closes the Knowledge Gap, and closing Knowledge Gaps earns Achievements.",

		"how.challenges.title": "Challenges, levels, Combo and Personal Record",
		"how.challenges.text":  "A Challenge is a timed session you start whenever you like, on one Topic and only with Questions you have already seen in the Daily Review. The time comes from the length of the Questions, and the level is only completed if you answer them all in time.",
		"how.challenges.more":  "There are three levels: 10, 15 and 20 Questions, with 100%, 85% and 70% of the reading time, and 30, 60 and 90 base XP. Each level unlocks with the one before. The Combo is the run of correct answers you finish on: a Challenge with no mistakes doubles the XP. The Personal Record keeps the best Combo per Topic and level; repeating a level only earns XP when you beat the record.",

		"how.progress.title": "XP, Coins, Missions and Achievements",
		"how.progress.text":  "XP measures what you did: 20 per Daily Review block and the level's value in Challenges. Coins come from the first time you complete a level (50), from Achievements and from Daily Missions, and you spend them in the Shop.",
		"how.progress.more":  "Every day there are three Daily Missions, the first always finishing the Daily Review; each earns 10 Coins, plus a 10 bonus for doing all three. A Streak Freeze costs 300 Coins and you can hold two at most. The Topic Level, from 1 to 5, grows with the share of the Topic's Claims that are mature.",

		"how.edits.title": "Changes to Notes",
		"how.edits.text":  "The app never writes to a Note without your approval. Everything it wants to change, such as adding an id or updating the links of a renamed Note, waits in Change Review.",
		"how.edits.more":  "You review the changes side by side and approve them at once; what you deselect waits for later. What the app applies goes to the Note History, where you can revert it. If you changed the same passage after the last read, the change becomes an Edit Conflict and you choose the result.",

		"how.continuity.title": "Claims to confirm and Retired Claims",
		"how.continuity.text":  "When a Note changes, the app rereads the text and generates new Claims. The ones that look the same as an old one show up in Claims to confirm. If they are the same, the review history and the Questions continue; if not, the new one starts from scratch.",
		"how.continuity.more":  "If the Note disappears or a Question stops matching the new text, the Claim or Question becomes Retired: it leaves the sessions but is kept until you purge it. The similarity model, which runs only on this computer, helps recognize these Claims.",

		"how.language.title": "Language",
		"how.language.text":  "The Language applies to the interface and to everything the app writes: Claims, Questions and Corrections. Your Notes stay as you wrote them.",
		"how.language.more":  "When you switch Language, Claims and Questions are translated and remain the same ones, with the schedule, answers and feedback they had before.",

		"how.ai.title": "AI usage",
		"how.ai.text":  "The AI reads the Notes, writes Questions and corrects answers, and that costs money at your provider. AI usage, in Settings, shows the estimated amount across all your devices.",
		"how.ai.more":  "The Limits in Settings hold the spending: tokens per day and how many new Claims and connections enter per day.",

		"today.lede":    "What there is to do today: the Daily Review, the Daily Missions and what to reread.",
		"browser.lede":  "The Notes in your Library. Open one to read it and see the Claims the app pulled from it.",
		"settings.lede": "The language, the AI provider, the daily limits and the model that runs on this computer.",
	}
}
