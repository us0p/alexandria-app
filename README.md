# Alexandria

A local desktop app that turns your folder of Markdown notes into gamified spaced-repetition reviews. Point it at your notes; it extracts what each note claims, asks you about it on a schedule, and keeps everything it generates in a hidden `.alexandria/` folder beside your notes.

- [CONTEXT.md](CONTEXT.md): domain glossary
- [docs/adr](docs/adr): architectural decisions
- [docs/design-system.md](docs/design-system.md): colours, typography and layout
- [docs/plan.md](docs/plan.md): implementation plan

## Development setup

1. Install Go (version in `go.mod`) and a C toolchain.
2. Install the webview libraries for your platform:
   - **Linux (Debian/Ubuntu):** `sudo apt install libgtk-4-dev libwebkitgtk-6.0-dev`
   - **macOS:** Xcode Command Line Tools (`xcode-select --install`).
   - **Windows:** WebView2 runtime (preinstalled on Windows 10/11) and a cgo-capable GCC (e.g. MSYS2 MinGW-w64).
3. `make tools hooks`: installs the pinned golangci-lint and Lefthook into `./bin` and the git hooks.
4. `make dev`: opens the app.

Flags of `cmd/alexandria`:

- `--library <folder>` opens that Library at startup. Without it, the app reopens the last Library used on this machine.
- `--serve <addr>` serves the same UI over plain HTTP instead of opening a window, so it can be tested with a browser or curl. For example, `go run ./cmd/alexandria --serve 127.0.0.1:8765 --library ~/notes`. The native folder picker is not available in this mode.
- `--config-dir <dir>` and `--cache-dir <dir>` replace the per-machine config and cache directories (by default the user's, for example `~/.config/alexandria` and `~/.cache/alexandria`), so a development run does not touch the real ones.
- `--extract-only <path,path>` limits Claim extraction to those Note paths (relative to the Library), to keep a development run cheap.
- `--dev-level-questions <n>` caps every Challenge Level at `n` Questions, to try a Challenge (for example a Connection Challenge) on a Topic with only a few seen Claims or Links. Development only: it is off by default (`0`), a value below 1 changes nothing, and the app logs a warning when it is on. Never use it for real progress, since a capped level completes with fewer Questions.

## Quality gates

`make check` runs formatting, lint, tests and the `go mod tidy` check. The pre-commit hook and CI run the same targets. Branch protection on `main` should require the **Quality gates** and **Build (Linux)** checks.
