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

## Quality gates

`make check` runs formatting, lint, tests and the `go mod tidy` check. The pre-commit hook and CI run the same targets. Branch protection on `main` should require the **Quality gates** and **Build (Linux)** checks.
