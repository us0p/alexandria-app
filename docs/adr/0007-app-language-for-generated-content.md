# Claims, Questions and Corrections are written in the App Language

The interface was half Portuguese, half English, and generated content followed each Note's language, so a single session could mix three languages. The user now picks an App Language (Portuguese or English) during setup. Every string in the interface comes from a per-language catalog, domain terms included (see *Portuguese UI names* in `CONTEXT.md`). Claims, Questions and Corrections are written in the App Language, whatever language the Note is in. Notes are never translated; a Claim's quoted source passage stays in the Note's own words.

When the user switches language, existing Claims and Questions get a Translation. The Translation is linked to the original and is the same item: it keeps its schedule, answers and Feedback. Translations are generated lazily, when an item is first shown in the new language (in a session or on the Claims screen), so a switch does not spend the whole token budget at once.

## Considered Options

- **Keep generated content in each Note's language**: rejected. It is what caused the mixed screens the user complained about.
- **Regenerate everything from scratch on a switch**: rejected. New Claims would start with no review history, and regenerating a whole Library costs far more than translating what is due.
- **Translate everything eagerly on a switch**: rejected. It could exhaust the daily token budget in one go for items the user may not see for weeks.

## Consequences

- The extraction, generation and correction prompts change from "same language as the note, do not translate" to "write in the App Language". Corrections still accept answers in any language.
- Claim matching keeps working across languages because the similarity model is multilingual (`paraphrase-multilingual-MiniLM-L12-v2`).
- A Translation is recorded as an event that points at the original Claim or Question, so every device sees the same link.
- The chosen App Language is an event in the Library's log (`app.language_set`, the last one wins), so every device of the Library follows it. The per-machine setting is only the default for a Library that never chose and for the setup screen before a Library is open; it is `pt-BR` for existing installs.
- Each Claim and Question records the language it was written in. Items from before the App Language have none: their language is unknown and matches neither App Language, so each gets one Translation per language the first time it is shown, even into Portuguese. When two devices translate the same item into the same language, the Translation that sorts first in event order is the one every device uses.
