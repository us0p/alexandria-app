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
