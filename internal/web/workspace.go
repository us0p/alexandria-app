package web

import (
	"context"
	"sync"

	"github.com/us0p/alexandria-app/internal/library"
)

// Workspace is an open Library as the UI needs it: the state of the last
// applied Scan, persisted through the event log. *workspace.Workspace
// satisfies it.
type Workspace interface {
	// Applied returns the last applied Scan's snapshot and whether a Scan
	// was ever applied.
	Applied() (library.Snapshot, bool)
	// Observe refreshes the unchanged Notes from a Scan that is not applied
	// and returns the applied snapshot.
	Observe(res library.ScanResult) (library.Snapshot, error)
	// ApplyScan records and applies a Scan.
	ApplyScan(ctx context.Context, res library.ScanResult) error
	// Close releases the Library.
	Close() error
}

// WorkspaceOpener opens the Library at root. It returns an error wrapping
// eventlog.ErrLibraryInUse when another window has it open.
type WorkspaceOpener func(ctx context.Context, root string) (Workspace, error)

// memoryWorkspace keeps the applied Scan in memory only, as M1 did. It backs
// a Server built without a WorkspaceOpener (tests, and a dev server that
// must not write into the Library).
type memoryWorkspace struct {
	mu   sync.Mutex
	snap library.Snapshot
	has  bool
}

func openMemoryWorkspace(context.Context, string) (Workspace, error) { return &memoryWorkspace{}, nil }

func (m *memoryWorkspace) Applied() (library.Snapshot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap, m.has
}

func (m *memoryWorkspace) Observe(res library.ScanResult) (library.Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if res.Diff.Empty() {
		m.snap = res.Snapshot
	}
	return m.snap, nil
}

func (m *memoryWorkspace) ApplyScan(_ context.Context, res library.ScanResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap, m.has = res.Snapshot, true
	return nil
}

func (m *memoryWorkspace) Close() error { return nil }
