# AGENTS.md

Alexandria is a local desktop app (Wails + Go + HTMX) that turns a user's folder of Markdown notes into gamified spaced-repetition reviews.

## Quality gates

A change is **done** only when `make check` passes: formatting, lint and every unit test, with nothing skipped. The same gates run in three places, from one shared set of config files, so a change that passes locally passes everywhere:

1. **Locally, on demand:** `make check`.
2. **Before every commit:** Lefthook runs the pre-commit hooks in `lefthook.yml`. Run `lefthook install` once per clone. Fix the code the hook flags and commit again; keep the hooks enabled.
3. **On every push and pull request:** GitHub Actions in `.github/workflows/` run the same targets.

To change a gate, change its config file (`.golangci.yml`, `lefthook.yml`, the workflows, the `Makefile`) so every contributor and CI pick it up. Keep tool versions pinned in one place, the `Makefile`, and have hooks and CI read them from there.

## Tests

Every piece of code you write ships with unit tests in the same change, and the full suite is green before you finish.

- Domain packages (scheduling, combo and XP math, event replay, the Scan diff, three-way merge) are pure and get table-driven tests that cover edge cases: zero items due, a timeout, an Edit Conflict.
- LLM and embedding calls sit behind interfaces. Tests use fakes and never call the network.
- Library parsing is tested against fixture folders in `testdata/`.

## Language and decisions

- `CONTEXT.md` is the domain glossary. Name types, functions and UI copy with its terms (Note, Claim, Question, Scan, Note Edit, Change Review…).
- Every user-visible string lives in the catalog in `internal/i18n` (`{{t "key" ...}}` in templates, `s.t`, `s.info` and `s.fail` in `internal/web`), never in a template or in Go code. Domain terms use the Portuguese names in `CONTEXT.md`. Tests in `internal/web/catalog_test.go` fail on a missing key or on text spelled out in a template.
- `docs/adr/` records architectural decisions. Read the related ADR before changing what it covers. Write a new ADR when a decision is hard to reverse, surprising, and a real trade-off.
- `docs/design-system.md` holds the colour roles, tokens and typography. The CSS settings layer is generated from it, never invented.
- `docs/plan.md` is the implementation plan and milestone order.
