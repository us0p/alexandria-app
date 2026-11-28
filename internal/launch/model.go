package launch

import (
	"context"
	"fmt"
	"sync"

	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/web"
)

// modelManager keeps the similarity model under the per-machine cache: it
// downloads it on request ("Baixar modelo de similaridade") and loads it
// for Claim matching.
type modelManager struct {
	dir string
	dl  embed.Downloader

	mu          sync.Mutex
	downloading bool
	progress    embed.DownloadProgress
	err         error
}

func newModelManager(cacheDir string) *modelManager {
	return &modelManager{dir: embed.ModelDir(cacheDir)}
}

// ModelStatus implements web.SimilarityModel.
func (m *modelManager) ModelStatus() web.ModelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return web.ModelStatus{
		Installed: !m.downloading && embed.Installed(m.dir), Downloading: m.downloading,
		Progress: m.progress, Err: m.err, Dir: m.dir,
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
	if busy || !embed.Installed(m.dir) {
		return nil, fmt.Errorf("the model is not in %s", m.dir)
	}
	return embed.NewONNX(embed.Config(m.dir))
}
