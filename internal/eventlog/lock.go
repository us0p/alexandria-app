package eventlog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

const locksDirName = "locks"

// ErrLibraryInUse is returned by Open when another Log, in this process or
// another app instance on this machine, already has the Library open for the
// same device. Two writers for one device would hand out the same Seq.
var ErrLibraryInUse = errors.New("eventlog: Library is already open by another app instance on this machine")

// LockFile returns <configDir>/alexandria/locks/<libraryID>.<device>.lock, the
// advisory lock that keeps a Library's device log to one writer. It lives in
// the per-machine config directory, never inside the Library, so it is never
// synced.
func LockFile(configDir, libraryID, device string) string {
	return filepath.Join(configDir, appDirName, locksDirName, libraryID+"."+device+".lock")
}

// lockLibrary takes the exclusive lock for (libraryID, device) without
// blocking. It returns ErrLibraryInUse when someone else holds it.
func lockLibrary(configDir, libraryID, device string) (*flock.Flock, error) {
	if !ValidID(libraryID) || !ValidID(device) {
		return nil, fmt.Errorf("%w: lock for Library %q, device %q", ErrInvalidID, libraryID, device)
	}
	path := LockFile(configDir, libraryID, device)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create lock directory: %w", err)
	}
	l := flock.New(path)
	ok, err := l.TryLock()
	if err != nil {
		return nil, fmt.Errorf("lock Library: %w", err)
	}
	if !ok {
		return nil, ErrLibraryInUse
	}
	return l, nil
}
