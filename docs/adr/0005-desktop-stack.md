# Desktop stack: Wails + Go + HTMX, with an embedded embedding model

The app is built with **Wails**: a Go backend in a native webview window. The UI is served by a Go `http.Handler`, so **HTMX** and vanilla CSS (BEM + ITCSS) work as on a web server. Supporting pieces: goldmark (Markdown), go-fsrs (the official FSRS scheduler), fsnotify plus content hashes (detecting changed files), a SQLite cache and a three-way diff library (Note History). The LLM sits behind a provider interface that supports online providers (the user's own key) and local ones (Ollama). Claim embeddings come from a **small model embedded in the app** (MiniLM-class, via ONNX Runtime). Embedding short Claims is fast even on weak machines, so no Ollama or online provider is needed for it.

## Considered Options

- **Tauri**: Rust core, or Go as a sidecar process. A second language for no gain.
- **Electron**: heavy, ships a whole Chromium.
- **Fyne**: pure Go native UI. It would drop HTML/CSS and the BEM/ITCSS practice.
- **Embeddings from an online provider or Ollama**: rejected. It needs a second API key, or makes weak machines slow.

## Consequences

- The build needs cgo and ships the ONNX Runtime shared library. Wails already needs cgo on Linux and macOS, so the extra cost is mostly packaging.
- Changing the embedded embedding model means recomputing every Claim embedding.

## Amendment: embeddings spike (2026-11-28)

The spike (`docs/research/embeddings-spike.md`) confirmed ONNX Runtime and settled the details:

- The model is `paraphrase-multilingual-MiniLM-L12-v2`, int8 ONNX export (118 MB, Apache-2.0). It ships next to the app or is downloaded on first run with a pinned checksum, never inside the binary or in git. Each Claim runs through the model on its own, because int8 batching makes a vector depend on its batch.
- Go calls ONNX Runtime through `yalue/onnxruntime_go`, which loads the library at run time. Tokenization uses the pure-Go `sugarme/tokenizer`, verified against the Hugging Face reference.
- cgo is needed on Windows as well. ONNX Runtime 1.31 has no official macOS Intel build.
