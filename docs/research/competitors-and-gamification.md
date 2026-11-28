# Competitors and gamification: research (Nov 2026)

Two web research passes made while designing the app. Prices and some claims come from vendor blogs and third-party listings, so treat them as approximate.

## 1. AI note → flashcard / quiz tools

| Product | Generation | AI grounded/verified | Note changes after cards exist | Grading | SRS | Import |
|---|---|---|---|---|---|---|
| RemNote | Manual inline + AI (preview) | Human preview only | Card lives in note, edited together | Self-grade or AI grades typed answer + explains | FSRS v6 / SM-2 | MD, Anki, Notion, Roam, PDF |
| Anki + Obsidian_to_Anki | Manual syntax in .md | n/a | Writes ID comment into file; deletes are manual | Self-grade | FSRS | Markdown via AnkiConnect |
| Anki AI add-ons | AI via CLI/add-on | No | Not handled | Self-grade | FSRS | Varied |
| Obsidian Spaced Repetition | Manual (`::`, cloze) | n/a | Schedule stored in note comment | Self-grade | FSRS / SM-2-OSR | Vault only |
| Obsidian AI plugins (Grill, True Recall, RecallFlow, Rehearse) | AI | Grill: per-question rubric; Rehearse cites source | Not documented | Grill/True Recall: AI grades typed answer | FSRS | Local vault, BYO key |
| Mochi | Manual + AI templates | No | Cards are own markdown | Self-grade | Own | MD, Anki, Obsidian (Pro) |
| Knowt | AI from notes/PDF/video | No | No | AI grading in Learn mode | Basic | PDF, slides, Quizlet |
| Quizlet | Manual + AI | No | No | Learn mode / Q-Chat | Learn (paid) | Docs, PDF |
| Revisely, Jungle AI (ex-Wisdolia) | AI from PDF/web/video | No | No | AI feedback / quiz | Basic | PDF, PPT, video |
| Readwise Mastery | User turns highlight into Q&A/cloze | n/a | n/a | Self-grade | Opaque half-life | Highlights |
| NotebookLM | AI from sources | Grounded, not verified | Regenerate | Got it / Missed it | None | Drive, PDF, web, YouTube |

**Closest competitor:** the Grill plugin for Obsidian. It has AI grading with a rubric and a memory of mistakes, and uses links to ask foundational notes first. It is local, takes the user's own API key, and does not say what happens when a note changes.

**Gaps our design fills (not found elsewhere):** a lifecycle for Questions when a Note changes (Revalidation, recognition by Claim); Claim extraction before generation; post-session feedback on three dimensions, with reuse; Knowledge Gaps from links to missing Notes; ingesting a live external vault (zip, Drive, GitHub) into a web app; multiple formats on top of real SRS.

**Where competitors are stronger:** mature FSRS with a parameter optimizer (use the official implementation, e.g. go-fsrs); zero cost and local-first privacy; mobile and offline; editing a card in place; non-Markdown sources (PDF, video). AI graders wrongly reject paraphrased answers (a common Knowt complaint), so Correction must tolerate paraphrase.

**Known risk of AI cards:** users on r/Anki report 0–70% incorrect or verbose AI-generated cards.

Sources: remnote.com/feature/fsrs · remnote.com/feature/ai-flashcards · forum.obsidian.md/t/grill-learn-your-notes-using-spaced-repetition/116354 · github.com/ObsidianToAnki/Obsidian_to_Anki/issues/407 · community.obsidian.md/plugins/obsidian-spaced-repetition · engineered.at/articles/ai-generated-anki-cards-are-not-to-be-trusted · g2.com/products/knowt-knowt/reviews · workspaceupdates.googleblog.com/2025/09/flashcards-quizzes-reports-notebook-lm-google-education.html · docs.readwise.io/readwise/guides/mastery

## 2. Gamification

Most evidence measures engagement, not learning. Duolingo's numbers come from internal A/B tests.

**What works**
- Streaks increase usage and, modestly, outcomes. An RCT with 60k students (Northwestern IPR WP-26-05, 2026) found it, but streak messaging did no better than personalised reminders on grades.
- Easy-to-keep streaks retain more. Duolingo decoupled the streak from the daily goal (one lesson is enough): +3.3% D14 retention. Freeze (max 2) and the streak wager improved retention too.
- Meta-analyses find positive effects of variable size (g≈0.46 in formal education). Narrative beats points, badges and leaderboards.

**What backfires**
- Duolingo forum study (L@S 2022, arXiv 2203.16175): XP farming by replaying easy or timed content, binge without retention, streak and league anxiety, new lessons seen as obstacles. Its recommendations: XP proportional to difficulty and decreasing on repeats, flexible streaks, optional gamification, reward quality over volume.
- Time pressure lowers accuracy and hurts recall of elaborated material most (Benjamin & Bjork 2000). Harder but successful retrievals are worth more.
- Self-grading is fragile. The successful commercial SRS apps grade by machine.

**How others combine SRS and games**
- Duolingo: XP Ramp Up has 3 levels with shrinking time and resets on failure. Match Madness gives 1:45 per level. Legendary requires near-perfection.
- Brilliant gives no XP for replaying a finished lesson.
- Quizlet and Memrise keep timed games separate from SRS.
- Anki add-ons (Pokemanki) have pets that grow with mastery.

**Risks the research flagged in our planned mechanics**
1. A combo counted at the end makes a late mistake cost far more than an early one.
2. Level 3 (20 questions in 1:30) leaves 4.5 s per question, less than reading time for conceptual questions. That favours recognition and guessing over recall.
3. Mistakes made under time pressure feed noise into SRS scheduling.
4. Replayable challenge XP lets farming move away from the Daily Review.
5. A coin economy based only on one-time achievements dries up for veteran users.
6. A 10-question minimum for the streak is the opposite of Duolingo's lesson, and breaks when fewer than 10 items are due.

Sources: blog.duolingo.com/improving-the-streak · blog.duolingo.com/how-duolingo-streak-builds-habit · arxiv.org/abs/2203.16175 · ipr.northwestern.edu/documents/working-papers/2026/wp-26-05.pdf · bjorklab.psych.ucla.edu (Benjamin & Bjork 2000) · brilliant.org/help/features/what-is-xp · help.quizlet.com (Spaced Repetition, Blast) · newsletter.duoplanet.com/posts/when-duolingo-makes-you-sweat-2
