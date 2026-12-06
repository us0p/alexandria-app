# Challenge rules

The rules of the Timed Challenge and the Connection Challenge (M5, M8), implemented as pure values in `internal/challenge`. The product owner decided them. This note records the constants chosen and the reasons behind them.

## Model

- A Challenge is one Kind (Timed or Connection), one Topic and one Challenge Level. The Connection Challenge follows the same rules. Only its question source differs: Questions about Links instead of Claims.
- Levels:

  | Level | Questions | Base XP | Share of reading time |
  |-------|-----------|---------|-----------------------|
  | 1     | 10        | 30      | 100%                  |
  | 2     | 15        | 60      | 85%                   |
  | 3     | 20        | 90      | 70%                   |

- Level 2 unlocks when level 1 is completed for the Topic, and level 3 when level 2 is completed. Each Kind keeps its own Progress.
- **A level is completed only by a flawless run** (M12): every Question answered correctly before time runs out. A run that ends in time with mistakes earns its XP (with the Combo) and may set the Personal Record, but it does not complete the level, unlock the next one or earn the first-completion Coins. The level shows the best score so far ("Melhor: 8/10").
- **Options are shuffled every time a Question is drawn**, for multiple choice and cloze alike, and the order stays fixed for the rest of the run. Cloze Questions offer four words (the answer and three close distractors) instead of a text field.

## Flawless completion, best score and shuffled options (M12)

- **Completed means flawless.** `Outcome.Clears()` is the test: a run that ended in time and answered every Question right. Only a clearing run counts in `LevelProgress.Completions`, unlocks the next level, earns the 50 first-completion Coins and feeds the economy (the missions "any level" and "Connection level", and the Achievements "first level", "first flawless", "first connection" and "topic levels"). The projection applies the same test, and `Measures.LevelsCompleted` counts clearing runs.
- **A run in time with mistakes** is still an `Outcome.Completed` run for the run's own status and its XP: it earns `base × Multiplier` when it sets a new Personal Record (the first such run always does) and 0 XP otherwise, and it may set the Personal Record. The "combo of half" mission still counts it, because with the flawless rule it would otherwise be the same mission as "any level". Its Rechecks work as before.
- **Best score.** Each level keeps the best score as a fraction (`BestCorrect` of `BestQuestions`), the most Questions answered right in one run. Timed-out runs count too, so a learner who got 6 of 10 before the clock ran out sees "Melhor: 6/10". A run with no right answer leaves no score. Fractions compare exactly, since a level can be drawn with another number of Questions (`--dev-level-questions`).
- **Runs recorded before M12.** The rule is not retroactive. An Outcome carries `FlawlessRule: true` when it is written under the new rule; an older event lacks the field and still clears when it ended in time, so those completions, their unlocks and their Coins stay as they were. Only runs from now on need to be flawless. Nothing is migrated: the Challenges projector (version 4) and the Economy projector (version 3) rebuild their caches from the log. Mixed logs from two devices on different versions behave the same way, run by run.
- **Shuffle.** `challenge.ShuffleOptions(seed, questionID, options, correct)` orders the options of a multiple-choice or cloze Question when it is shown, from the run's seed (`challenge.started.seed`) and the Question's id. The same run always shows the same order, including after a reload or a restart, and the stored Question is never changed. The workspace builds each Question the run shows (`shownQuestion`) once and uses that same value to render it and to check the answer, so the index posted by the page always refers to what was on screen.
- **Cloze as four words.** A cloze Question in a Timed Challenge offers the blanked word and three wrong words as option buttons (keys 1 to 4). The wrong words are stored with a `question.distractors_added` event, keyed by Question and by the language it was shown in (a Translation changes the blanked word), so the question pool keeps them and later runs offer the same words. They are derived without the LLM (`questions.DeriveClozeDistractors`) from the words of the Topic's other Claims: content words that differ from the answer and do not already show in the prompt, closest first (same capitalization, similar length, shared ending or beginning, then alphabetical). A cloze that finds fewer than three words (a Topic with almost no vocabulary) is swapped for a true/false Question of the same Claim, or dropped from the draw. A run already open before M12 may hold a cloze with no stored words; it keeps the text field.

## Drawing Questions

- A Question is eligible when it is from the Kind's source, the user has already seen it, and its format is checked automatically (multiple choice, cloze or true/false). Repeated IDs count once.
- If fewer distinct Questions are eligible than the level needs, the level is blocked with "faltam N perguntas vistas" (or "falta 1 pergunta vista").
- The draw is a seeded shuffle without replacement over the eligible Questions sorted by ID, so no Question repeats within a run, and the same seed always gives the same run. A Question may come back in another run or another level.

## Time budget

Each Question costs `ReadingBase + words × PerWord`, where the words come from the prompt and every option:

- `ReadingBase = 5 s`: getting oriented on a new Question and picking an answer.
- `PerWord = 0.3 s`: 200 words a minute, a careful pace for technical text.

A typical short multiple-choice Question has a 12-word prompt and four 3-word options (24 words), so it costs 12.2 s. Level 1 then allows 10 × 12.2 s = 2:02, and the same Questions give 2:35 at level 2 and 2:50 at level 3. The level's share is applied to the sum and the result is truncated to whole seconds. These numbers avoid the risk the research flagged: 20 Questions in 1:30 (4.5 s each, less than reading time) favoured guessing over recall. Even at 70%, level 3 leaves about 8.5 s for a typical Question.

## Outcome of a run

- Questions are answered in the drawn order. An answer at exactly the budget is in time. A later answer, or the caller's `Timeout`, ends the run as timed out.
- **Combo**: the consecutive correct answers the run ends on. A wrong answer scores nothing and resets the Combo to 0.
- **Multiplier**: `1 + Combo / Questions`. A flawless run gives 2.0×.
- **Completed run XP**: `base × Multiplier`, computed with exact integer arithmetic and rounded to the nearest XP, with halves rounded up.
- **Timed-out run XP**: `base × answered / Questions`, with wrong answers counted as answered. No multiplier applies, and the run is not a completion: it unlocks nothing, earns no Coins and sets no record. This partial XP is paid only until the level has been completed once (see "Partial XP" below).
- **Rechecks**: every wrongly answered Question, for the caller to flag. A Challenge never changes FSRS schedules.
- **Impecável**: level 3 completed with every answer correct (`EarnsImpecavel`). Its Achievement is in `docs/economy-rules.md`.

### Worked example

Level 2 has 15 Questions and base XP 60. With 14 right and the 10th wrong, answers 11 to 15 are correct, five in a row, so the final Combo is **5**, not 4. The multiplier is 1 + 5/15 = 1.333×, and the XP is 60 × 20/15 = **80**. The test `level 2 wrong on the 10th ends on a Combo of 5` covers this case.

## Personal Record and replays

- The Personal Record for each (Topic, Level) is the best completed run. A higher multiplier wins. If two runs have the same multiplier, the one with more time left wins. Multipliers are compared as exact fractions.
- The first completion of a level earns its full XP and 50 Coins.
- A later completion earns its full XP only when it sets a new Personal Record. Otherwise it earns 0 XP. It never earns Coins.
- A timed-out run earns its partial XP only while the level has never been completed for that Topic and Kind. After the first completion it earns 0 XP (see the next section).

## Partial XP: only until the first completion

**The product owner decided this rule** (`PartialXP = PartialXPUntilCompleted`). A timed-out run earns its partial XP only while its level has never been completed for that Topic and Kind. After the first completion, a timeout earns 0 XP, and only a completion that sets a new Personal Record earns XP. The Timed and the Connection Challenge keep separate Progress, so a Topic's Conexões level 1 still pays partial XP after its Timed level 1 is completed.

Why: paying partial XP on *every* timed-out run opens the farming loop the research describes (arXiv 2203.16175: XP farming by replaying timed content). Wrong answers count as answered, so a user could click through 9 of 10 answers at random and let the clock run out, earning 90% of the base XP every time, with no learning and no record needed. Once a level had been completed, a careless timeout paid more than a careful replay that fell short of the record, which earns 0: the incentive pointed the wrong way. With this rule a learner still working towards the first clear gets credit for progress; after that, timeouts follow the same rule as replays, and XP has to be earned by doing better. A softer alternative, counting only correct answers in partial XP, was not chosen because it still pays for every replay.

The earlier rule, `PartialXPEveryRun`, stays in the code: `Progress.ApplyWith` accepts either policy, and both are tested. A timeout that the policy did not pay carries `Reward.PartialXPWithheld`, so the outcome screen and the "Sair" notice can say why it earned nothing ("o nível já foi concluído"). The Challenges projector is at version 3, so a cache derived under the earlier rule rebuilds.

## Sessions (how the app runs the rules)

`internal/workspace/challenge.go` drives a run; the rules above stay in `internal/challenge`.

- **Seen** means the Claim has at least one answer in the Daily Review. The draw is over a Topic's seen Claims, so a level is blocked until enough Claims are seen.
- **Preparation** happens before the clock starts. Each drawn Claim gets one auto-checked Question at the tier of its Knowledge Level. A usable Question already in the pool comes first. Missing Questions are made in one batch, in a format that rotates over the run (multiple choice, cloze, true/false). Cloze and true statements are derived without the LLM, so a failing LLM still leaves a playable run. `challenge.started` is recorded only when every Question is ready.
- **Distractors** get closer as the Claim's Knowledge Level rises (`questions.DistractorRule`). At the definition tier the wrong options are plausible, of the same category and unit as the answer. At the mechanism and application tiers they are near misses that differ in one key detail ("1000 GB" against "1024 GB"). A multiple-choice Question whose options state quantities in different units, or spell one differently ("1000 Megabytes" against "1024 Gigabytes"), gives its answer away by its surface: it is dropped when generated and never selected from the pool (`questions.SurfaceGiveaway`). Other surface features need judgement and are left to the prompt and to Question Feedback.
- **Timing** is the server's. `challenge.started` carries the start time. Each answer is timed against it, and that duration is recorded in `challenge.answered`. The countdown in the page is for display only. When it reaches zero, it asks the server for the run.
- **Ending.** A run past its budget ends as a timeout when it is next looked at. So does a run the user leaves ("Sair") and a run left open when the app closed. These end as an abandoned timeout, never as a completion.
- **Events:** `challenge.started`, `challenge.answered`, `challenge.finished` (the Outcome) and `challenge.impecavel_met` (for the Achievements in M9). A wrong answer raises a `review.recheck_flagged` with source `challenge`; a Challenge never records a Daily Review answer, so FSRS schedules do not change.
- **Rewards are derived, not recorded.** The projection replays the `challenge.finished` Outcomes through `Progress.Apply` in the log's order (`eventlog.Compare`), and the Reward that returns is what the run earned: its XP, its Coins, a new record, an unlock. Nothing records Coins next to a run, so a crash cannot keep the end and lose the Coins. When two devices both first-complete a level offline, the merged log has one first completion, the run that sorts first: it earns the full XP and the 50 Coins, and the other is a replay. Likewise, a timeout from one device that sorts after the other device's first completion earns 0 XP once the logs merge, though it showed partial XP on its own device before the sync. The outcome screen reads the Reward from the projection right after the end is recorded, so it shows what the ledger holds. Before a sync, a device shows its own view, which the merge can change. `coins.earned` stays for Coins no other event implies; the Coins of Daily Missions and Achievements (M9) must be derived from their own events the same way.

## Connection Challenge sessions (M8)

The Connection Challenge runs the same session code (`StartConnectionChallenge`) with Link items in place of Claims.

- **Link items.** A Link from one existing Note to another, where both Notes have at least one active Claim, is a knowledge item (`internal/links`). Knowledge Gaps and attachments never are. Its id comes from its two Notes (their ids, or their paths when they have none), and the projection moves it with renames. A Link removed from its source Note is Retired (`link.retired`) and keeps its card and answers; when the Link comes back, so does the item. Several Links from one Note to the same target are one item.
- **Relation.** A typed Link carries its relation. An untyped one gets it from the LLM (`links.InferPrompt`, version 1): one of the four types or "related", with a one-sentence rationale grounded in the lines around the Link and both Notes' Claims. The extraction queue infers one relation at a time when no Note waits, under the same Budget and pauses. It infers again when either Note version changes; until then the old relation stays in use.
- **Daily Review.** Each item has its own FSRS card in the Review tables, keyed by its id (`link:…`). New items enter through their own intake, `NewLinksPerDay` (3 by default). Their open Question ("Como Recursão se relaciona com Stack?") is derived without the LLM and corrected by the usual Correction prompt, against the relation, the lines around the Link and both Notes' Claims. Disputes, voiding, Rechecks and Knowledge Level work as they do for Claims. "A nota está errada" is not offered, because a Link rests on no single passage.
- **Scope and seen.** A Topic's Connection Challenge draws from the items whose two Notes share the Topic, among those answered at least once in the Daily Review.
- **Questions.** All three formats are derived without the LLM, at the tier of the item's Knowledge Level:
  - multiple choice on the relation type;
  - "which Note completes this sentence?", with the Topic's other Notes as options. At the definition tier these are Notes linked to neither Note. Above it, they are linked Notes, which are closer distractors;
  - true/false. The false statement swaps in a clearly different relation at the definition tier, and the most confusable relation above it.
  A "related" item gets only the "which Note" format, because any type would be arguable.
- **Progress** is kept per Kind, so the Conexões levels of a Topic unlock, set records and pay first-completion Coins apart from its Timed Challenge.
- **Development.** `--dev-level-questions N` caps every level at N Questions, to try a Connection Challenge on a Topic with a few Links.
