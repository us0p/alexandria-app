# Implementation plan

The design is settled in `CONTEXT.md`, `docs/adr/` and `docs/design-system.md`. This plan orders the work as **tracer bullets**: each milestone ships a thin slice that works end to end in the real app, on top of the previous one, with its tests. Every milestone ends when `make check` is green, CI is green, and the slice can be demonstrated against a real Library (the author's own `my-alexandria/library`).

## M0. Repository and guardrails

Goal: every later line of code is born formatted, linted, tested and checked in three places.

1. **Move the design docs here.** Copy `CONTEXT.md`, `docs/adr/0001–0005`, `docs/research/` and `docs/design-system.md` from `my-alexandria`. Point `my-alexandria`'s `CLAUDE.md` and `README.md` at this repo.
2. **Go module and layout** (see *Architecture* below). Go version pinned in `go.mod`.
3. **Formatter and linter:** `golangci-lint` v2 configured in `.golangci.yml`.
   - Formatters: `gofumpt` and `goimports` (local prefix = module path).
   - Linters: the defaults plus `errorlint`, `gocritic`, `revive`, `misspell`, `unparam`, `bodyclose`, `noctx`, `sqlclosecheck`, `testifylint` (if testify is used), `gosec`.
   - An `.editorconfig` for the files that aren't Go (templates, CSS, YAML).
4. **Makefile:** the single entry point, which also pins tool versions.
   - `make fmt`, `make lint`, `make test` (`go test -race -cover ./...`), `make tidy-check` (`go mod tidy` leaves no diff), `make check` (all of these), `make tools` (installs the pinned golangci-lint and lefthook), `make dev` (`wails dev`), `make build`.
5. **Pre-commit hooks with Lefthook** (`lefthook.yml`):
   - pre-commit, run in parallel: format check and lint on staged Go files, `go test ./...`, `tidy-check`.
   - commit-msg (optional): Conventional Commits (`feat:`, `fix:`…), matching the existing history.
6. **CI** (`.github/workflows/ci.yml`), on push and pull request:
   - job `check`: setup-go from `go.mod`, a module cache, then `make lint` and `make test`.
   - job `build`: install `libgtk-4-dev` and `libwebkitgtk-6.0-dev` (Wails v3 uses GTK4 + WebKitGTK 6.0 on Linux) and run `make build`. A matrix for macOS and Windows comes with M10.
   - A branch protection rule on `main` requiring both jobs (set in GitHub, documented in the README).
7. **Wails hello window:** a native window serving one HTMX page through a Go `http.Handler`, with the ITCSS skeleton and the design tokens (settings layer) from `design-system.md`. This proves the stack before any domain code exists.

Done when the hooks block a badly formatted commit, CI passes on the first push, and `make dev` opens the window with both themes.

## Architecture

```
cmd/alexandria/        Wails entry point
internal/
  library/             Scan: walk the folder, parse frontmatter + Markdown (goldmark), Links, Knowledge Gaps, content hashes
  eventlog/            per-device append-only JSONL in .alexandria/events/<device>/, merge + replay
  cache/               SQLite projection rebuilt from the event log (modernc.org/sqlite)
  llm/                 Provider interface; Anthropic, OpenAI-compatible (covers Ollama); fakes for tests
  embed/               Embedder interface; ONNX MiniLM implementation (M7); fake for tests
  claims/              extraction, matching, Revalidation, retirement
  questions/           Question Pools, generation by difficulty, deterministic cloze and true/false
  review/              Daily Review: blocks, FSRS scheduling (go-fsrs), Correction, Dispute, Recheck
  challenge/           Timed and Connection Challenge rules: levels, time budget, Combo, XP, Personal Record
  progress/            XP, Streak, Streak Freeze, Coins, Daily Missions, Achievements, Topic Level
  noteedit/            Note Edits, Change Review, Note History, three-way merge, Edit Conflict
  web/                 HTTP handlers, html/template views, HTMX partials, static CSS and fonts
testdata/              fixture Libraries
```

Rules:
- Domain packages (`challenge`, `progress`, `review`, `claims`, `noteedit`) are pure. They take and return values and record facts as events. They never touch disk, network or clock directly: those come in through interfaces.
- Every state change is an event appended to the log, and the SQLite cache is only a projection of it (ADR 0004).
- Packages are named after `CONTEXT.md` terms.

## Milestones

Each milestone lists its slice and its demo.

| # | Slice | Demo |
|---|---|---|
| **M1** | **Library and Scan.** Folder picker; Scan with diff summary; Note parsing; three-pane browser (Topics, Notes, reader); Knowledge Gaps list; missing-`id` warnings. No LLM. | Open `my-alexandria/library`, browse by Topic, see `stack.md` and `tree.md` listed as Knowledge Gaps. |
| **M2** | **Event log and cache.** Device id, JSONL writer and reader, replay into SQLite, rebuild from scratch. The Scan state is persisted through events. | Delete the cache; reopening rebuilds the same state. Two device folders merge. |
| **M3** | **LLM provider and Claims.** Settings (provider, key, model); Claim extraction per changed Note; read-only Claims screen; daily limit on new Claims. A changed Note re-extracts and retires its old Claims (temporary rule until M7). | `recursion.md` shows its Claims with their source passages. |
| **M4** | **Questions and Daily Review.** Question generation per Claim and difficulty; FSRS; focus mode; open answers; LLM Correction (correct/partial/wrong, explanation, link to Note); Dispute; Question Feedback after each block; XP per block; Streak. | A full Daily Review of 10 Questions, with corrections and feedback. |
| **M5** | **Timed Challenge.** Levels 10/15/20; time budget from Question length (100/85/70%); Combo; XP rules (first clear, full XP on a new record); Personal Record; Recheck; unlock order; blocked state when Questions run short; Coins for first clears. | Clear level 1 of `golang`, unlock level 2, set a record. |
| **M6** | **Note Edits.** Change Review (grouped by file, side by side, deselect = postpone); add missing `id`; update Links after a rename; content correction from Disputes and Contradictions; Note History with revert; Edit Conflict editor. | Approve ids for every Note, revert one, resolve a staged conflict. |
| **M7** | **Embeddings and continuity.** ONNX MiniLM embedder; Claim matching (automatic when high, confirmed when medium); Revalidation instead of the M3 temporary rule; restoration of deleted Notes; Retired view with Purge. | Delete and recreate a Note under a new name: its history comes back. |
| **M8** | **Connections.** Questions about Links in the Daily Review with their own scheduling; Connection Challenge with the Timed Challenge rules. | Answer relationship Questions between `recursion` and `linked_lists`. |
| **M9** | **Economy and dashboard.** Today's dashboard; Daily Missions (deterministic draw, one swap); Achievements; Shop with Streak Freeze; Topic Level; celebration screens (Impecável green gradient). | A full day: missions, a freeze bought, an Achievement unlocked. |
| **M10** | **Packaging and installers.** Release workflow building Linux, macOS and Windows binaries, with fonts and the ONNX runtime bundled. **One installer per platform that also installs every runtime dependency: Supported targets: Linux x64/arm64, macOS on Apple Silicon (arm64) only, with **no Intel Mac support** (ONNX Runtime ships no Intel macOS build), and Windows x64/arm64.** `install.sh` for Linux (detects the package manager and installs GTK4 and WebKitGTK 6.0) and macOS (no system deps; installs the app bundle), and a Windows `.exe` installer (NSIS) that bundles the WebView2 bootstrapper. First-run onboarding. | On a clean machine of each OS, one command or one `.exe` installs and opens the app. |

Order rationale: M1–M2 give a usable reader and the persistence spine with no LLM cost. M3–M4 deliver the core learning loop. Gamification (M5, M9) and continuity (M7) layer on top. M6 comes before M7 because restoring history needs Note Edits and Revalidation to share the same merge machinery.

## Prerequisites on the developer machine

See the README's *Development setup*. On Linux: `sudo apt install libgtk-4-dev libwebkitgtk-6.0-dev`.

## Risks to check early

- **Wails version:** settled. v3.1.0 is stable and in use (GTK4 + WebKitGTK 6.0 on Linux, cgo backend).
- **ONNX Runtime packaging** (M7): spike it during M3 so a bad surprise doesn't land late.
- **LLM cost and latency** in the Daily Review: measure in M4. The Question Pool and the daily limit on new Claims are the levers.

## M11. Interface review (November 2026)

Fourteen pieces of user feedback, settled on 2026-11-30 against approved screen mockups. The decisions live in `CONTEXT.md` (Reread, Question Report, App Language, Translation, AI Cost, *Portuguese UI names*), `docs/design-system.md` (*Layout*), ADR 0007 (App Language) and ADR 0008 (AI Cost). Feedback numbers are in brackets.

Each stage is a thin slice with its own tests and ends with `make check` green. Stages in the same wave do not depend on each other and can run in parallel, in separate branches. A stage only depends on earlier waves where noted.

### Wave 1: no dependencies

These stages are mostly backend. Each one changes at most a few templates.

| Stage | Slice | Feedback |
|---|---|---|
| **S1. Text catalog** | Every interface string moves into a Portuguese catalog behind a template function, with the domain names from `CONTEXT.md`. No visible change apart from the renamed terms. Later stages add their copy to the catalog. | [3] |
| **S2. Usage events** | Each LLM call records model, input and output tokens and purpose as an event. The projection sums usage per day and per month across devices. The daily token limit keeps its per-device ledger. | [13] |
| **S3. Price and exchange-rate feeds** | OpenRouter catalog client with model-id mapping and a cache, and a BCB PTAX client with a cache. Both are fetched in the background at startup and when the day changes, and their availability is exposed. Fakes in tests, no network. Usage events from S2 carry the price in force once both exist. | [13] |
| **S4. Reread domain** | Events for a Reread added (wrong or partial answer in a Daily Review or a Challenge, both Notes for a Link Question) and cleared (marked as reread, or the same Claim later answered correctly). Merging by Note section, projection, and table-driven tests. | [6] |
| **S5. Question Report domain** | Event with reason and optional comment. It skips the Question without touching its schedule. A rewrite job generates a new version from the reason, and the old version retires once the new one exists. | [4] |
| **S6. App Language domain** | App Language setting. Extraction, generation and correction prompts write in it. Translation events link a translated Claim or Question to its original, generated lazily on first display. | [3] |
| **S7. Warning fixes** | A Note Edit kind per fixable contract Warning: missing or duplicate id and missing title without the LLM; missing Topic, unknown type and invalid frontmatter with the LLM. "Suggest correction" per Warning and "Suggest for all" per group, both landing in Change Review. | [8] |

### Wave 2: the new frame (after S1)

| Stage | Slice | Feedback |
|---|---|---|
| **S8. App shell and responsive layout** | The fixed-height shell where only panes scroll, a minimum window width of 300px, the new top bar (with Shop as its own tab), Note Edits and Claims moved into the Notes navigation, grids on every screen, the drawer and single-pane behaviour at narrow widths. | [1] [9] [10] [11] |

### Wave 3: screens on the new frame (after S8, independent of each other)

| Stage | Slice | Needs |
|---|---|---|
| **S9. Tabs** | The main tab bar with Today pinned and the Daily Review tab bar. Notes open in tabs, tabs close only from ✕, and each tab keeps its scroll and drafts. [5] | S8 |
| **S10. Keyboard shortcuts** | Shortcuts in the Daily Review and Challenges, key hints on buttons, and the `?` overlay with its highlighted button. [2] | S8 |
| **S11. Question screen** | The Question's origin (Note › section, as plain text) and the "Bad question" form wired to S5. [4] | S5, S8 |
| **S12. Feedback with context** | The scrollable rating page with one card per Question: Question, answer, Correction, Note passage, and the three scores with hints. [14] | S8 |
| **S13. Reread column** | The Reread column on Today grouped by day, and the Note reader scrolled to the passage, with it highlighted and a "Reread" button. [6] | S4, S8 |
| **S14. AI Cost card** | Settings card with today's and this month's cost in reais and tokens, a per-day chart, the breakdown by purpose, source availability, rate timestamp and offline messages. [13] | S2, S3, S8 |
| **S15. English and language choice** | English catalog, a Language step first in setup, a Language field in Settings, and triggering the S6 Translations on a switch. [3] | S1, S6, S8 |
| **S16. Explanations** | `?` definitions next to domain terms, an opening sentence on every screen, and the "How it works" page. [7] [12] | S1, S8 |

### Wave 4

| Stage | Slice | Needs |
|---|---|---|
| **S17. Reread opens in a tab** | Clicking a Reread item opens its Note in a main-app tab. [6] | S9, S13 |

Demo for M11: on a real Library, at 1200px and at 320px, answer a Question wrong, see it under Reread, open it in a tab and mark it as reread. Report a bad Question and see its rewrite. Switch to English and see the same Question translated with its history. Check today's AI Cost in reais.

## M12. Study tools and fixes from use (December 2026)

Fifteen improvements found while using v0.2.1, settled with the user on 2026-12-06. The decisions are recorded in these places:
- `CONTEXT.md`: Skip, Focus, Focus Session, Doubt and Ignored Folder, plus the new Streak, Change Review and Timed Challenge definitions.
- ADR 0009 (manual edits inside the app), ADR 0010 (Ignored Folders) and ADR 0011 (web search).
- `docs/economy-rules.md` (Streak, Freeze at 300 Coins) and `docs/challenge-rules.md` (flawless unlock, shuffled options, cloze choices).

Each stage ships its copy in both catalogs (pt-BR and en) and ends with `make check` green. Stages in the same wave do not depend on each other.

### Wave 1: no dependencies

| Stage | Slice | Item |
|---|---|---|
| **T1. Reject a Note Edit** | "Recusar" on each edit in Change Review, with an optional reason. An edit written by the model is regenerated with the reason. Other edits, and rejections without a reason, are dropped. | 1 |
| **T2. Ignored Folders** | Events that set the ignored folders. The Scan skips their Notes for Claims, their Claims are retired, and including a folder again restores them. Settings shows the Library's folder tree with checkboxes and how many Notes each folder holds. | 12 |
| **T3. Challenge rules** | Only a flawless run completes a level; the level shows the best score. Options are shuffled per draw. Cloze Questions get four word choices, with keys 1–4. | 6, 7, 8 |
| **T4. Streak and Freeze** | The Streak counts any exercise completed with a real answer (a block, a Challenge played to its end, a Focus Session), and the "nothing due" exception goes. The Freeze costs 300 Coins. | 9 |
| **T5. Lenient Correction** | The Correction prompt and rubric: extra true or deducible information is fine, adding something false makes the answer Partial, and Wrong means the main points are missing or contradicted. Tested on table cases. | 10 |
| **T6. Skip** | Daily Review only, with key `S`. A skip counts as Wrong, makes no model call, shows the expected answer and the passage, and adds a Reread. A block of only skips does not count. | 11 |
| **T7. Doubts** | Events, projection, and Notes › Dúvidas (open and resolved, edit, delete). A Doubt can be created from a Correction, from the Note reader or with no link. "Pedir para a IA responder" records the answer on the Doubt. | 14 |
| **T8. Focus domain** | The saved Focus (Topics and Notes), a filtered Daily Review with a count of due items outside the Focus, and the Focus Session draw: due items first, then the weakest seen, then new ones outside the daily limit. Focus Sessions are scheduled and earn half a block's XP. | 15 |
| **T9. Visual fixes** | Standard chips that never wrap (the text beside them truncates instead), one Topic per row in Desafios, and a wider, responsive rating page that stacks at narrow widths. | 4, 5 |
| **T10. Reread side column** | In the reader, the Note's Rereads sit in a sticky left column (a sticky top bar when narrow). Clicking an item scrolls to its passage and highlights only that one. | 2, 3 |
| **T11. Background Note tabs** | In the Daily Review, opening a Note creates its tab without leaving the Question tab. | 13 |

### Wave 2

| Stage | Slice | Needs |
|---|---|---|
| **T12. Talk about a Question** | After a Correction, a conversation with the model, kept per Question. It uses the provider's own web search with sources when available, and says when the model cannot search (ADR 0011). The conversation can be saved as a Doubt. | T7 |
| **T13. Edit the Note in a side panel** | A Markdown editor beside the session that saves straight to the file, with an on-disk change check (ADR 0009). | T11 |
| **T14. Focus UI** | The Focus picker on the Daily Review card, and the Focus Session button, setup (size 10/20/30, new-item count) and screens. | T8, T9 |

### Wave 3

| Stage | Slice | Needs |
|---|---|---|
| **T15. Model-proposed Note changes in the session** | From the conversation, ask the model to change the Note. The proposal shows in the panel as a diff with Approve and Reject (with a reason, as in T1). If left alone, it waits in Change Review. | T1, T12, T13 |

## M13. Exclusions, loading feedback, Disputes and the Shop (December 2026)

Six improvements found while using v0.3.1, settled with the user on 2026-12-08. The decisions are recorded in these places:
- `CONTEXT.md`: Exclusion Rule (replacing Ignored Folder), Rewrite, and the new Question Report and Dispute definitions.
- ADR 0010, amended for Exclusion Rules.

Each stage ships its copy in both catalogs (pt-BR and en) and ends with `make check` green. Stages in the same wave do not depend on each other.

### Wave 1: no dependencies

| Stage | Slice | Item |
|---|---|---|
| **U1. Exclusion Rules domain** | An event that sets the rule text, in `.gitignore` syntax with `!`. Replaying the old ignored-folder events yields one rule per folder. The Scan skips matching Notes for Claims, their Claims are retired, and a Note no rule matches any more gets its Claims back. A preview function counts the Notes excluded and the Claims retired or restored for a draft text. | 1 |
| **U2. Loading indicator** | A toast in the top-right corner for any request that takes over ~400 ms. Slow actions carry their own label (correcting, generating Questions, Scan, web search). On failure, the toast turns into the error. | 2 |
| **U3. Report after answering** | "Pergunta ruim" also on the Correction. The answer keeps its verdict, and the Question is rewritten. A new reason: the expected answer is wrong. | 3 |
| **U4. Dispute with a reason** | Disputing requires a reason, and "Reescrever a pergunta" is optional. The reason goes to the model in every later Correction of the Question and its rewrites. When a rewrite is asked for, the rewrite prompt gets the reason. | 4 |
| **U5. Why it was wrong, in Reread** | Each Reread item shows the expected answer below the user's answer, and "Por que errei" (collapsed) with the Correction's explanation. For an item missed several times, it shows the last attempt. | 5 |
| **U6. Shop layout** | Split into "Seu inventário" (Coins, Freezes held) and "Comprar". Each item's description sits behind a "?", and its price under its name so the name never clips. | 6 |

### Wave 2

| Stage | Slice | Needs |
|---|---|---|
| **U7. Visible Rewrites** | The form hints and the "?" say when a rewrite happens: in the background, right away, and in use from the next time the Claim comes up. The toast shows "Reescrevendo pergunta…", then "Pergunta reescrita" or a failure that will be retried. A rewritten Question carries a "Reescrita" chip that opens the old version and the reason. | U2, U3, U4 |
| **U8. Exclusion Rules UI** | In Settings, the rules as text with a live preview, and a button that opens a modal tree of the Library's folders and files. Ticking an entry adds its line, and what is already excluded shows ticked. | U1 |
