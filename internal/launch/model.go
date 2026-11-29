package launch

import (
	"context"
	"fmt"
	"runtime"
	"sync"

	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/web"
)

// modelManager keeps the similarity model under the per-machine cache: it
// downloads it on request ("Baixar modelo de similaridade") and loads it
// for Claim matching. A release ships the ONNX Runtime library beside the
// binary (runtime); only a build without one downloads the library too.
type modelManager struct {
	dir string
	// runtime is the bundled ONNX Runtime library, or "".
	runtime string
	dl      embed.Downloader

	mu          sync.Mutex
	downloading bool
	progress    embed.DownloadProgress
	err         error
}

func newModelManager(cacheDir, bundledRuntime string) *modelManager {
	m := &modelManager{dir: embed.ModelDir(cacheDir), runtime: bundledRuntime}
	if bundledRuntime != "" {
		m.dl.Assets = embed.ModelAssets()
	}
	return m
}

// assets are the files this machine downloads into dir.
func (m *modelManager) assets() []embed.Asset {
	if m.dl.Assets != nil {
		return m.dl.Assets
	}
	as, err := embed.Assets(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil
	}
	return as
}

// installed reports whether every downloaded file is in place.
func (m *modelManager) installed() bool {
	as := m.assets()
	return len(as) > 0 && embed.Present(m.dir, as)
}

// config locates the files, preferring the bundled runtime library.
func (m *modelManager) config() embed.ONNXConfig {
	c := embed.Config(m.dir)
	if m.runtime != "" {
		c.RuntimePath = m.runtime
	}
	return c
}

// ModelStatus implements web.SimilarityModel.
func (m *modelManager) ModelStatus() web.ModelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return web.ModelStatus{
		Installed: !m.downloading && m.installed(), Downloading: m.downloading,
		Progress: m.progress, Err: m.err, Dir: m.dir,
		Bytes: embed.DownloadBytes(m.assets()), BundledRuntime: m.runtime != "",
	}
}

// DownloadModel implements web.SimilarityModel.
func (m *modelManager) DownloadModel(onDone func()) {
	m.mu.Lock()
	if m.downloading {
		m.mu.Unlock()
		return
	}
	m.downloading, m.err, m.progress = true, nil, embed.DownloadProgress{}
	m.mu.Unlock()
	go func() {
		dl := m.dl
		dl.Progress = func(p embed.DownloadProgress) {
			m.mu.Lock()
			m.progress = p
			m.mu.Unlock()
		}
		err := dl.Download(context.Background(), m.dir)
		m.mu.Lock()
		m.downloading, m.err = false, err
		m.mu.Unlock()
		if err == nil && onDone != nil {
			onDone()
		}
	}()
}

// embedder loads the model, or explains that it is not installed.
func (m *modelManager) embedder() (embed.Embedder, error) {
	m.mu.Lock()
	busy := m.downloading
	m.mu.Unlock()
	if busy || !m.installed() {
		return nil, fmt.Errorf("the model is not in %s", m.dir)
	}
	return embed.NewONNX(m.config())
}
