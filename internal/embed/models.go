package embed

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
)

// The pinned embedding model. This is the one source of truth for what the
// app downloads: `make embed-model` runs cmd/embedmodel, which calls
// Download with the same values. Changing any of them means every Claim
// embedding is recomputed (ADR 0005), since vectors are keyed by ModelID.
const (
	// ModelID names the model and its export in the embedding cache.
	ModelID = "paraphrase-multilingual-MiniLM-L12-v2@e8f8c21/qint8"

	modelBase    = "https://huggingface.co/sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2/resolve/e8f8c211226b894fcb81acc59f3b34ba3efd5f42"
	modelURL     = modelBase + "/onnx/model_qint8_avx512.onnx"
	modelSHA     = "783fea82d71a58179b830a4dbd2d58447e640609e98eedf9ffa12622d375a672"
	tokenizerURL = modelBase + "/tokenizer.json"
	tokenizerSHA = "2c3387be76557bd40970cec13153b3bbf80407865484b209e655e5e4729076b8" //nolint:gosec // a public checksum

	// RuntimeVersion is the ONNX Runtime release onnxruntime_go is built
	// against; upgrade both together.
	RuntimeVersion = "1.31.1"
	runtimeURL     = "https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/" + RuntimeVersion + "/microsoft.ml.onnxruntime." + RuntimeVersion + ".nupkg"
	runtimeSHA     = "6871ccbc97f3d5bdb4095a1dcec33aa78d56f6ed8de5980ef5fa1d9f2e7c679a"
)

// File names inside a model directory.
//
//nolint:gosec // file names, not credentials
const (
	ModelFile     = "model.onnx"
	TokenizerFile = "tokenizer.json"
	packageFile   = "onnxruntime.nupkg"
)

// runtimeBuild is the ONNX Runtime library for one platform inside the
// NuGet package, with the checksum of the extracted file.
type runtimeBuild struct {
	entry string
	sha   string
}

// runtimeBuilds are the official ORT builds by GOOS/GOARCH. There is no
// macOS Intel build of ORT 1.31 (docs/research/embeddings-spike.md).
var runtimeBuilds = map[string]runtimeBuild{
	"linux/amd64":   {"runtimes/linux-x64/native/libonnxruntime.so", "a96f132e5eb5ca04e23a7d2fc1078fb95aa591e8d71d0f237702ece3a1e0f4ea"},
	"linux/arm64":   {"runtimes/linux-arm64/native/libonnxruntime.so", "7e17c55d675be73f67a218dbecb55522395f61dafb3da03ebc7ade56a4c2f813"},
	"darwin/arm64":  {"runtimes/osx-arm64/native/libonnxruntime.dylib", "2685dc296147c47b0dbd8e0615547b12fc0c445d158d1f374cbd0705d9626fdc"},
	"windows/amd64": {"runtimes/win-x64/native/onnxruntime.dll", "cb2fa518b18356617f6f9f460c012501da2819ec7e5c1d80bd8f5de20492db0c"},
	"windows/arm64": {"runtimes/win-arm64/native/onnxruntime.dll", "3ec71b45c71ed057096f4914fddb379a38b9ec813794052b96fec7de81e2ea20"},
}

// Asset is one file the embedder needs, pinned by URL and checksum.
type Asset struct {
	// Name is the file name inside the model directory.
	Name string
	URL  string
	SHA  string
	// Entry, when set, is the path of the file inside the archive at URL,
	// whose own checksum is ArchiveSHA; SHA is then the extracted file's.
	Entry      string
	ArchiveSHA string
}

// ErrUnsupportedPlatform is returned when ONNX Runtime has no official
// build for this operating system and architecture.
var ErrUnsupportedPlatform = errors.New("embed: no ONNX Runtime build for this platform")

// Download sizes in bytes, for telling the user what a download costs.
const (
	// ModelBytes and TokenizerBytes are the model and tokenizer files.
	ModelBytes     = 118412398
	TokenizerBytes = 9081518
	// RuntimePackageBytes is the NuGet package the runtime library comes
	// from: every platform's build in one archive.
	RuntimePackageBytes = 159626394
)

// Assets returns the pinned files for goos/goarch: the model, its
// tokenizer and the ONNX Runtime library.
func Assets(goos, goarch string) ([]Asset, error) {
	rt, err := RuntimeAsset(goos, goarch)
	if err != nil {
		return nil, err
	}
	return append(ModelAssets(), rt), nil
}

// ModelAssets returns the model and its tokenizer: what a release
// downloads on first run, since it ships the runtime library itself.
func ModelAssets() []Asset {
	return []Asset{
		{Name: ModelFile, URL: modelURL, SHA: modelSHA},
		{Name: TokenizerFile, URL: tokenizerURL, SHA: tokenizerSHA},
	}
}

// RuntimeAsset returns the ONNX Runtime library for goos/goarch, extracted
// from the pinned NuGet package. Packaging uses it to put the library
// beside the binary.
func RuntimeAsset(goos, goarch string) (Asset, error) {
	rb, ok := runtimeBuilds[goos+"/"+goarch]
	if !ok {
		return Asset{}, fmt.Errorf("%w: %s/%s", ErrUnsupportedPlatform, goos, goarch)
	}
	return Asset{Name: runtimeLibrary(goos), URL: runtimeURL, SHA: rb.sha, Entry: rb.entry, ArchiveSHA: runtimeSHA}, nil
}

// DownloadBytes is roughly how many bytes Download fetches for assets: an
// archived asset costs its whole archive.
func DownloadBytes(assets []Asset) int64 {
	var n int64
	for _, a := range assets {
		switch {
		case a.Entry != "":
			n += RuntimePackageBytes
		case a.Name == ModelFile:
			n += ModelBytes
		case a.Name == TokenizerFile:
			n += TokenizerBytes
		}
	}
	return n
}

// BundledRuntime finds the ONNX Runtime library a release ships beside the
// executable exe, or returns "". It looks, in order, in the executable's
// folder, in its lib/ folder and, on macOS, in the app bundle's
// Contents/Frameworks.
func BundledRuntime(exe, goos string) string {
	if exe == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	name := runtimeLibrary(goos)
	candidates := []string{filepath.Join(dir, name), filepath.Join(dir, "lib", name)}
	if goos == "darwin" {
		candidates = append(candidates, filepath.Join(dir, "..", "Frameworks", name))
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			return filepath.Clean(c)
		}
	}
	return ""
}

// ModelDir is where this machine keeps the model: under the per-machine
// cache directory, never in the Library and never in git.
func ModelDir(cacheDir string) string {
	return filepath.Join(cacheDir, "alexandria", "models", "paraphrase-multilingual-MiniLM-L12-v2")
}

// Config returns the ONNXConfig for the files in dir.
func Config(dir string) ONNXConfig {
	return ONNXConfig{
		RuntimePath:   filepath.Join(dir, RuntimeLibrary()),
		ModelPath:     filepath.Join(dir, ModelFile),
		TokenizerPath: filepath.Join(dir, TokenizerFile),
	}
}

// Installed reports whether every file the embedder needs is in dir. It
// checks presence only; Download checks the content.
func Installed(dir string) bool {
	assets, err := Assets(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return false
	}
	return Present(dir, assets)
}

// Present reports whether every one of assets is in dir, by presence only.
func Present(dir string, assets []Asset) bool {
	for _, a := range assets {
		if fi, err := os.Stat(filepath.Join(dir, a.Name)); err != nil || fi.Size() == 0 {
			return false
		}
	}
	return true
}

// DownloadProgress reports a download in progress.
type DownloadProgress struct {
	// File is the asset being fetched; Index counts from 1 up to Files.
	File         string
	Index, Files int
	// Done and Total are bytes of the current file; Total is -1 when the
	// server does not say.
	Done, Total int64
}

// Downloader fetches the pinned assets into a directory.
type Downloader struct {
	// Client fetches the URLs; nil uses http.DefaultClient.
	Client *http.Client
	// Assets to fetch; nil uses Assets for this platform.
	Assets []Asset
	// Progress, when set, is called as bytes arrive.
	Progress func(DownloadProgress)
	// ArchiveDir, when set, keeps a downloaded archive there for the next
	// Download (packaging several platforms from one NuGet package);
	// otherwise the archive is deleted once its file is extracted.
	ArchiveDir string
}

// ErrChecksum is returned when a downloaded file does not match its pin.
var ErrChecksum = errors.New("embed: checksum mismatch")

// Download fetches every asset missing from dir or whose checksum is wrong,
// verifying each against its SHA-256 before moving it into place. A file
// already present with the right checksum is kept.
func (d Downloader) Download(ctx context.Context, dir string) error {
	assets := d.Assets
	if assets == nil {
		var err error
		if assets, err = Assets(runtime.GOOS, runtime.GOARCH); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("embed: %w", err)
	}
	for i, a := range assets {
		dst := filepath.Join(dir, a.Name)
		if sum, err := fileSHA(dst); err == nil && sum == a.SHA {
			continue
		}
		report := func(done, total int64) {
			if d.Progress != nil {
				d.Progress(DownloadProgress{File: a.Name, Index: i + 1, Files: len(assets), Done: done, Total: total})
			}
		}
		if err := d.fetch(ctx, dir, a, report); err != nil {
			return err
		}
	}
	return nil
}

func (d Downloader) fetch(ctx context.Context, dir string, a Asset, report func(done, total int64)) error {
	dst := filepath.Join(dir, a.Name)
	if a.Entry == "" {
		return d.get(ctx, a.URL, dst, a.SHA, report)
	}
	archive := filepath.Join(dir, packageFile)
	if d.ArchiveDir != "" {
		if err := os.MkdirAll(d.ArchiveDir, 0o750); err != nil {
			return fmt.Errorf("embed: %w", err)
		}
		archive = filepath.Join(d.ArchiveDir, a.ArchiveSHA+"-"+packageFile)
	}
	if sum, err := fileSHA(archive); err != nil || sum != a.ArchiveSHA {
		if err := d.get(ctx, a.URL, archive, a.ArchiveSHA, report); err != nil {
			return err
		}
	}
	if err := extract(archive, a.Entry, dst, a.SHA); err != nil {
		return err
	}
	if d.ArchiveDir == "" {
		// The package holds every platform; only this one's library is kept.
		_ = os.Remove(archive)
	}
	return nil
}

// get downloads url into dst through a temporary file, keeping it only when
// its checksum is sha.
func (d Downloader) get(ctx context.Context, url, dst, sha string, report func(done, total int64)) error {
	client := d.Client
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("embed: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("embed: download %s: %w", filepath.Base(dst), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("embed: download %s: HTTP %d", filepath.Base(dst), resp.StatusCode)
	}
	total := resp.ContentLength
	part := dst + ".part"
	f, err := os.Create(part) //nolint:gosec // dst is inside the model directory the app chose
	if err != nil {
		return fmt.Errorf("embed: %w", err)
	}
	h := sha256.New()
	pw := &progressWriter{total: total, report: report}
	_, err = io.Copy(io.MultiWriter(f, h, pw), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(part)
		return fmt.Errorf("embed: download %s: %w", filepath.Base(dst), err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sha {
		_ = os.Remove(part)
		return fmt.Errorf("%w: %s is %s, want %s", ErrChecksum, filepath.Base(dst), got, sha)
	}
	if err := os.Rename(part, dst); err != nil {
		return fmt.Errorf("embed: %w", err)
	}
	return nil
}

// extract copies entry out of the zip archive into dst, keeping it only
// when its checksum is sha.
func extract(archive, entry, dst, sha string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("embed: open %s: %w", filepath.Base(archive), err)
	}
	defer func() { _ = zr.Close() }()
	for _, zf := range zr.File {
		if zf.Name != entry {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return fmt.Errorf("embed: %w", err)
		}
		defer func() { _ = rc.Close() }()
		part := dst + ".part"
		f, err := os.Create(part) //nolint:gosec // dst is inside the model directory the app chose
		if err != nil {
			return fmt.Errorf("embed: %w", err)
		}
		h := sha256.New()
		// The entry is a pinned, checksummed file from a pinned archive.
		_, err = io.Copy(io.MultiWriter(f, h), rc) //nolint:gosec // bounded by the pinned archive
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(part)
			return fmt.Errorf("embed: extract %s: %w", entry, err)
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != sha {
			_ = os.Remove(part)
			return fmt.Errorf("%w: %s is %s, want %s", ErrChecksum, entry, got, sha)
		}
		return os.Rename(part, dst)
	}
	return fmt.Errorf("embed: %s has no %s", filepath.Base(archive), entry)
}

func fileSHA(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // a file of the model directory
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type progressWriter struct {
	done, total int64
	report      func(done, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	p.report(p.done, p.total)
	return len(b), nil
}
