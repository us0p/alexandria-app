# Alexandria

A local desktop app that turns your folder of Markdown notes into gamified spaced-repetition reviews. Point it at your notes; it extracts what each note claims, asks you about it on a schedule, and keeps everything it generates in a hidden `.alexandria/` folder beside your notes.

- [CONTEXT.md](CONTEXT.md): domain glossary
- [docs/adr](docs/adr): architectural decisions
- [docs/design-system.md](docs/design-system.md): colours, typography and layout
- [docs/plan.md](docs/plan.md): implementation plan

## Install

Releases ship for **Linux** (x64, arm64), **macOS on Apple Silicon** (Intel Macs are not supported: ONNX Runtime has no macOS x64 build) and **Windows** (x64, arm64). Each package carries the ONNX Runtime library the similarity model needs; the model itself (about 122 MB) is downloaded on first run, if you want it, from the guide or from Configurações.

**Linux and macOS**: one command.

```sh
curl -fsSL https://raw.githubusercontent.com/us0p/alexandria-app/main/install.sh | sh
```

- It detects the OS and architecture, downloads the matching archive from GitHub Releases over HTTPS only (redirects included) and checks its SHA-256 against the release's `checksums.txt` before installing anything. `ALEXANDRIA_RELEASE_URL` points it at a mirror; it must be `https://`, and plain `http://` is accepted only on `localhost`, `127.0.0.1` or `[::1]`, for local tests, with a warning.
- On Linux it installs the GTK 4 and WebKitGTK 6.0 runtime packages with apt, dnf, zypper or pacman (asking for sudo only for that step), puts the app in `~/.local/share/alexandria`, the `alexandria` launcher in `~/.local/bin` and a menu entry with its icon. The build needs glibc 2.39 or newer (Ubuntu 24.04, Fedora 40, Debian 13, current Arch).
- On macOS it installs `Alexandria.app` into `~/Applications`.
- Options: `--version v1.2.3` (or `ALEXANDRIA_VERSION`) pins a release, `--system` installs for every user (`/opt/alexandria` or `/Applications`, with sudo), `--no-deps` skips the system packages. Running it again upgrades.
- `sh -s -- --uninstall` (after the `curl … |`) removes the app. It never touches your notes, the `.alexandria/` folders, your settings or the downloaded model.

| Distribution | Packages installed |
|---|---|
| Debian, Ubuntu (apt) | `libgtk-4-1 libwebkitgtk-6.0-4` |
| Fedora (dnf) | `gtk4 webkitgtk6.0` |
| openSUSE (zypper) | `libgtk-4-1 libwebkitgtk-6_0-4` |
| Arch (pacman) | `gtk4 webkitgtk-6.0` (pacman syncs and upgrades with `-Syu`, as Arch requires) |

**Windows**: download `alexandria-windows-amd64-setup.exe` (or `-arm64-`) from the [releases page](https://github.com/us0p/alexandria-app/releases) and run it. It installs for your user only (no administrator rights) into `%LOCALAPPDATA%\Programs\Alexandria`, adds a Start menu shortcut and, if you tick it, a desktop shortcut, and installs the WebView2 runtime only when it is missing. Uninstall from Settings → Apps; your notes, settings (`%APPDATA%\alexandria`) and the model (`%LOCALAPPDATA%\alexandria`) stay.

### Opening an unsigned app

The packages are not code-signed yet (that needs paid Apple and Microsoft accounts), so the first launch shows a warning when the app did not come through `install.sh`:

- **macOS** (Gatekeeper, "Alexandria cannot be opened because the developer cannot be verified"): in Finder, right-click (or Control-click) `Alexandria.app` → **Open** → **Open**. Or, in Terminal: `xattr -dr com.apple.quarantine ~/Applications/Alexandria.app`. `install.sh` downloads with curl, which does not quarantine the file, so it opens directly.
- **Windows** (SmartScreen, "Windows protected your PC"): click **More info** → **Run anyway**.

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
- `--version` prints the version stamped into the build (`make build` and `make package` stamp `git describe`).
- `--dev-level-questions <n>` caps every Challenge Level at `n` Questions, to try a Challenge (for example a Connection Challenge) on a Topic with only a few seen Claims or Links. Development only: it is off by default (`0`), a value below 1 changes nothing, and the app logs a warning when it is on. Never use it for real progress, since a capped level completes with fewer Questions.

## Quality gates

`make check` runs formatting, lint, tests and the `go mod tidy` check. The pre-commit hook and CI run the same targets. Branch protection on `main` should require the **Quality gates** and **Build (Linux)** checks.

`make check` also runs ShellCheck on `install.sh` and `scripts/*.sh` (`make lint-scripts`).

## Packaging and releases

- `make package` builds the release package for this machine into `dist/`: `alexandria-linux-<arch>.tar.gz`, `alexandria-darwin-arm64.zip` (an ad-hoc signed `Alexandria.app`) or `alexandria-windows-<arch>-setup.exe` (NSIS). It downloads the pinned ONNX Runtime NuGet package once into `build/ort/cache`, checks its SHA-256 and the library's, and puts the library beside the binary (in `Contents/Frameworks` on macOS). The app looks there first and falls back to the per-machine cache. The script is `scripts/package.sh`; its header lists the settings (cross compiler, signing hooks).
- Windows needs NSIS 3 and a cgo compiler; the release uses [llvm-mingw](https://github.com/mstorsjo/llvm-mingw). The same toolchain cross-compiles from Linux: `GOOS=windows GOARCH=arm64 CC=aarch64-w64-mingw32-clang make package`.
- `scripts/package-in-docker.sh` runs the Linux build inside `ubuntu:24.04`, like the release, so a newer distribution does not raise the glibc requirement.
- `make test-install` tests `install.sh` in clean `ubuntu:24.04`, `fedora:44` and Arch containers against a fake release served from `dist/` (`ALEXANDRIA_RELEASE_URL`): dependencies, checksum, `--version`, a checksum mismatch, upgrade, `--uninstall`, unsupported platforms and the refusal of a non-local `http://` release URL.
- `.github/workflows/release.yml` builds every target on a native runner with `make package`, runs the install tests and writes `checksums.txt`. A pushed `v*` tag then creates the GitHub Release with every package, `checksums.txt` and `install.sh`. Running the workflow by hand (**Actions → Release → Run workflow**) is a dry run: the same builds and tests, with the packages kept as workflow artifacts. Code signing and notarization steps are in place and skip themselves until their secrets exist (listed at the top of the workflow).

## License

Alexandria is released under the [MIT License](LICENSE), copyright (c) 2026 Luan Lopes. Every package ships a `licenses/` folder (in `Contents/Resources/licenses` on macOS) with this license and the notices of what it bundles: ONNX Runtime (MIT) and the IBM Plex fonts (SIL Open Font License 1.1).
