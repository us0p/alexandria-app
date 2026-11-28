# Embeddings spike (M7 de-risking)

**Question.** ADR 0005 says Claim embeddings come from a small model embedded in the app, run by ONNX Runtime through cgo. Is that viable on Linux, macOS and Windows, and is there a better option? Claims are short statements of fact, in Portuguese or English.

**Answer.** Keep ONNX Runtime. Use `yalue/onnxruntime_go` with the pure-Go `sugarme/tokenizer` and the int8 export of `paraphrase-multilingual-MiniLM-L12-v2`. In Go its output matches the Hugging Face Python reference to within 1e-4. A Claim takes about 10 ms on a weak CPU, and the app binary grows by only 1.6 MB. The real cost is shipping files next to the binary: a 17–45 MB runtime library per platform and a 118 MB model. ADR 0005 needs a short amendment to record that cost (see the end of this page).

Implemented in `internal/embed` (`Embedder`, `Cosine`, `Fake`, `ONNX`). Fetch the model with `make embed-model` and run the model tests with `make test-embed`.

## Setup

- Machine: Intel i3-9100F (4 cores, AVX2, no AVX-512), 16 GB, Linux. Another build was running at the same time (load average 3–6), so the timings are pessimistic.
- Go 1.26.8, the app's toolchain. ONNX Runtime 1.31.1 from the official NuGet package.
- Reference: the Python packages `tokenizers` 0.22.1 and `onnxruntime` 1.31.1, run on the same files.
- Sample: 12 Claims, PT and EN. They form 4 paraphrase pairs (EN↔PT, EN↔EN, PT↔EN, PT↔PT), 2 same-topic pairs that state different facts, and unrelated pairs. Spike code lived in a scratch module and is not committed. The committed test `TestONNXSeparatesParaphrasesFromUnrelatedClaims` keeps the core of it.

## Options tried

All options were built and run.

| | (a) ONNX Runtime + onnxruntime_go | (b1) cybertron (pure Go) | (b2) hugot Go backend (GoMLX, pure Go) | (c) llama.cpp via kelindar/search (purego) |
|---|---|---|---|---|
| Version | onnxruntime_go v1.38.0 (2026‑10‑23), ORT 1.31.1, sugarme/tokenizer v0.3.0 | v0.2.1 (2023‑11), unmaintained | hugot v0.8.6 (2026‑11‑11), gomlx v0.28.34 | search v0.5.0; `llama` submodule has no release tag |
| Multilingual model runs? | yes | **no**: needs a WordPiece `vocab.txt`, so XLM‑R vocab models fail. Tested with English all‑MiniLM‑L6‑v2 | yes, but the tokenizer is wrong (see below) | yes, from a community GGUF |
| Matches HF reference | **yes** (ids identical, vector within 1e-4) | n/a | no: 8/16 tokenizations differ | no (PT‑PT paraphrase 0.506 vs 0.603) |
| Latency per Claim, 1 thread | 11.6 ms | 24 ms | 66 ms (27 ms with `GOEXPERIMENT=simd`) | 7–9 ms |
| Latency per Claim, all cores | 9–10 ms | — | 49 ms in batch (4.5 ms with simd) | — |
| Model load | 1.0 s | 0.3 s | 1.1 s | 0.6 s |
| Peak RSS | 256 MB | 237 MB | 1.6 GB (fp32; int8 runs at 770 ms/Claim) | 284 MB |
| Binary growth | +1.6 MB stripped, measured in `cmd/alexandria` | ~+14 MB (spike binary vs hello world) | ~+29 MB (spike binary vs hello world) | ~+0.6 MB |
| Native library | libonnxruntime: 29 MB linux‑x64, 45 MB osx‑arm64, 17 MB win‑x64 (official builds) | none | none | libllama_go 7.6 MB, **built by us** per OS with CMake (2m22s here) |
| cgo | yes, on every OS including Windows (dlopen wrapper). No ORT needed at build time | no | no | no |
| Go toolchain | 1.26 is fine | 1.26 is fine | **needs Go 1.27** (go directive of hugot and gomlx) | needs Go 1.27 |
| Maturity | v1.x, stable API, official ORT binaries | dead since 2023 | pre‑1.0. gomlx ships a release every 1–2 days | wrapper plus third‑party model conversions |

Option (c) also covered `eliben/go-sentencepiece`. It supports BPE only and rejects the XLM‑R Unigram model, so it is out as a tokenizer. Microsoft's own `github.com/microsoft/onnxruntime/go` has no tagged release yet.

### Tokenizers (the hidden risk)

The multilingual MiniLM uses the XLM‑R SentencePiece **Unigram** tokenizer. Token ids were compared against Hugging Face `tokenizers` on the 12 Claims plus 4 edge cases (accents, CJK, emoji, repeated whitespace):

- `sugarme/tokenizer` v0.3.0 (pure Go, Apache‑2.0): **16/16 identical**. With e5's tokenizer, only runs of repeated whitespace differed, and `cleanText` collapses those before tokenizing.
- `gomlx/go-huggingface` v0.4.32 (used by hugot v0.8.6): 8/16 wrong for MiniLM and 16/16 wrong for e5. Version v0.4.41 fixes it, but it is only 4 days old. Its vectors still separate paraphrases, but they are not the vectors the model was trained to produce.
- `daulet/tokenizers` (the Rust tokenizers via cgo) would be exact, but it adds a second native static library per platform. Not needed.

`internal/embed/testdata/reference.json` holds the reference ids and vector heads. The `embedmodel` tests fail if the tokenizer or runtime ever drifts from them.

## Models

| Model | License | File | Paraphrase separation (min paraphrase / max unrelated / max other pair) |
|---|---|---|---|
| **paraphrase-multilingual-MiniLM-L12-v2**, int8 (`onnx/model_qint8_avx512.onnx`, same bytes as the `_arm64` file) | Apache‑2.0 | 118 MB | 0.599 / 0.187 / 0.460 |
| same, fp32 (`onnx/model.onnx`) | Apache‑2.0 | 470 MB | 0.603 / 0.170 / 0.471 |
| same, uint8 AVX2 (`model_quint8_avx2.onnx`) | Apache‑2.0 | 118 MB | 0.588 / 0.197 / 0.470 |
| multilingual-e5-small, fp32 | MIT | 470 MB | 0.917 / 0.851 / 0.904 |

The vocabulary dominates the size: 250k tokens × 384 dimensions. e5's similarities are packed into 0.76–0.96, so a paraphrase (0.917) barely beats an unrelated pair (0.904). It is a retrieval model; for Claim matching the paraphrase model is the clear choice.

Use the int8 file everywhere. Its quality matches fp32, it is 4× smaller, and it uses a quarter of the memory (256 MB vs 880 MB). One file serves x64 and arm64, so every device computes the same vector for the same Claim.

**Determinism caveat (found in this spike).** The int8 model quantizes activations with a scale computed over the whole input tensor. In a padded batch, a Claim's vector then depends on the other Claims in the batch: cosine 0.976 against the same Claim alone. `ONNX.Embed` therefore runs one text at a time, at about 10 ms instead of 7 ms per Claim. fp32 does not have this problem.

## Similarity results (cosine)

Recommended config: int8, one Claim per run. The fp32 column is for comparison.

| Pair | Kind | int8 | fp32 | hugot Go | llama.cpp | cybertron (EN model) |
|---|---|---|---|---|---|---|
| "A slice in Go is a view over an underlying array." / "Em Go, um slice é uma visão sobre um array subjacente." | paraphrase EN‑PT | 0.887 | 0.879 | 0.872 | 0.890 | 0.326 |
| "Binary search runs in logarithmic time on a sorted array." / "On sorted input, binary search takes O(log n) time." | paraphrase EN‑EN | 0.809 | 0.820 | 0.790 | 0.815 | 0.864 |
| "UTF-8 codifica cada caractere Unicode usando de um a quatro bytes." / "UTF-8 encodes every Unicode code point in one to four bytes." | paraphrase PT‑EN | 0.928 | 0.944 | 0.930 | 0.943 | 0.688 |
| "Uma função recursiva precisa de um caso base para terminar." / "Sem caso base, a recursão nunca para." | paraphrase PT‑PT | 0.599 | 0.603 | 0.603 | 0.506 | 0.592 |
| binary search / "Linear search scans every element of an unsorted list." | same topic, other fact | 0.460 | 0.471 | 0.431 | 0.468 | 0.568 |
| slice / "Um map em Go não é seguro para escritas concorrentes." | same topic, other fact | 0.170 | 0.128 | 0.108 | 0.138 | 0.090 |
| slice / photosynthesis | unrelated | 0.103 | 0.035 | 0.038 | 0.026 | −0.032 |
| binary search / Copa do Mundo | unrelated | 0.039 | 0.044 | 0.032 | 0.046 | −0.058 |
| UTF‑8 (PT) / photosynthesis | unrelated | −0.075 | −0.080 | −0.118 | −0.082 | 0.016 |
| recursão / Copa do Mundo | unrelated | −0.083 | −0.084 | −0.084 | −0.084 | 0.335 |
| slice (PT) / Copa do Mundo | unrelated | −0.005 | −0.017 | −0.013 | −0.014 | 0.363 |
| UTF‑8 (EN) / recursão | unrelated | 0.060 | 0.113 | 0.120 | 0.081 | 0.190 |
| O(log n) / map em Go | unrelated | 0.187 | 0.170 | 0.168 | 0.179 | −0.059 |
| photosynthesis / Copa do Mundo | unrelated | 0.036 | 0.038 | 0.038 | 0.032 | −0.002 |

Paraphrases score 0.60–0.93 and unrelated pairs −0.08–0.19, so the separation is clear. Two things matter for M7's thresholds:

- A paraphrase with very different wording (PT‑PT, 0.60) scores close to a same-topic pair that states a different fact (0.46). The "automatic when high, confirmed when medium" rule fits this: roughly ≥ 0.80 automatic, 0.55–0.80 confirmed by the user. Calibrate on real Claims in M7.
- Embeddings measure topic and wording, not truth. "Binary search works on unsorted arrays" will still match its contradiction, so a match must never be taken as the same fact without the LLM or the user confirming it.

## Packaging consequences

- **Model**: never in git and not in the binary. `go:embed` of 118 MB would bloat every build and keep the bytes resident. M10 installers ship `model.onnx` and `tokenizer.json` (9 MB) next to the app, or the app downloads them on first run from the pinned URL and checks the SHA‑256. `make embed-model` shows the pin.
- **Runtime library**: ship the official ORT build next to the binary. Linux: `libonnxruntime.so` beside the executable or in `lib/`. macOS: inside the `.app` (`Contents/Frameworks`), signed and notarized with the app. Windows: `onnxruntime.dll` beside the `.exe`. `onnxruntime_go` loads it with dlopen/LoadLibrary at run time, so the build machine and CI need no ORT. The path comes from `ONNXConfig.RuntimePath`.
- **Platforms**: the ORT 1.31.1 NuGet has linux‑x64, linux‑arm64, osx‑arm64, win‑x64 and win‑arm64, but **no osx‑x64**. Intel Macs would need an older ORT, which the API‑31 binding refuses, or a build of our own. Decide in M10 whether Intel Macs are supported.
- **cgo on Windows**: Wails needs cgo only on Linux and macOS. `onnxruntime_go` needs it on Windows too, so the Windows build needs MinGW‑w64. GitHub's Windows runners have it.
- **Version coupling**: `onnxruntime_go` v1.38 is compiled against ORT API 31. Upgrade the Go module and the shipped library together.
- **Downloads**: GitHub release URLs for microsoft/onnxruntime returned 404 from the spike machine. The NuGet package (one 152 MB archive with every platform) is the source the Makefile uses, and it is also a convenient source for M10.

## Build and CI impact

- New dependencies: `yalue/onnxruntime_go` (MIT, pure Go plus a small C shim) and `sugarme/tokenizer` (Apache‑2.0, pure Go, including `golang.org/x/text`). The go directive stays at 1.26.8.
- `make check` and CI stay green without any model. The always-run tests cover `Cosine`, `Fake`, batching and pooling, truncation, text cleanup and config/IO errors. The tests that need the model sit behind `//go:build embedmodel` and run only with `make test-embed`.
- Cold compile of `internal/embed` and its dependencies: 11 s, including a cold standard library. hugot's cold compile was 35 s.
- A future CI job could cache `.models/embed` (about 310 MB with the NuGet package) and run `make test-embed`. It is not added here.

## Recommendation for ADR 0005

Keep the decision: an embedded MiniLM-class model on ONNX Runtime. Amend its consequences:

1. Model: `paraphrase-multilingual-MiniLM-L12-v2`, int8 ONNX (118 MB, Apache‑2.0), shipped beside the app and not in the binary. Run one Claim per model call, because int8 batching is not deterministic.
2. cgo is required on Windows too, and there is no official macOS Intel build of ORT 1.31.
3. Tokenization uses the pure-Go `sugarme/tokenizer`, verified against the Hugging Face reference.

Revisit the pure-Go hugot/GoMLX backend once it pulls in the fixed tokenizer (go-huggingface ≥ v0.4.41) in a release at least two weeks old, the app moves to Go 1.27, and arm64 performance is known. It would remove the native library and cgo on Windows. It runs the same ONNX file, so moving to it would not require re-embedding Claims.
