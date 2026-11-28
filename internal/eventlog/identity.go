package eventlog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DataDirName is the hidden app folder inside the Library.
	DataDirName = ".alexandria"
	// appDirName is the app's folder inside per-machine base directories.
	appDirName      = "alexandria"
	libraryFileName = "library.json"
	eventsDirName   = "events"
	deviceFileName  = "device-id"
)

// ErrInvalidID is returned when a stored device or Library id is not a
// canonical UUID.
var ErrInvalidID = errors.New("eventlog: invalid id")

// ErrInsideLibrary is returned when a per-machine directory would put data
// inside the Library, where it would be synced to other devices.
var ErrInsideLibrary = errors.New("eventlog: per-machine directory is inside the Library")

// DataDir returns <library>/.alexandria.
func DataDir(library string) string { return filepath.Join(library, DataDirName) }

// EventsDir returns <library>/.alexandria/events.
func EventsDir(library string) string { return filepath.Join(DataDir(library), eventsDirName) }

// LibraryFile returns <library>/.alexandria/library.json.
func LibraryFile(library string) string { return filepath.Join(DataDir(library), libraryFileName) }

// DeviceFile returns <configDir>/alexandria/device-id. configDir is normally
// os.UserConfigDir().
func DeviceFile(configDir string) string { return filepath.Join(configDir, appDirName, deviceFileName) }

// LoadOrCreateDeviceID returns this machine's device id, creating it with
// entropy on first use. configDir is normally os.UserConfigDir() and must not
// be inside a Library.
func LoadOrCreateDeviceID(configDir string, entropy io.Reader) (string, error) {
	path := DeviceFile(configDir)
	data, err := os.ReadFile(filepath.Clean(path))
	if err == nil {
		id := strings.TrimSpace(string(data))
		if !ValidID(id) {
			return "", fmt.Errorf("%w: device id in %s", ErrInvalidID, path)
		}
		return id, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read device id: %w", err)
	}
	id, err := newUUIDv4(entropy)
	if err != nil {
		return "", err
	}
	if err := createOnce(path, []byte(id+"\n")); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return LoadOrCreateDeviceID(configDir, entropy)
		}
		return "", fmt.Errorf("write device id: %w", err)
	}
	return id, nil
}

type libraryFile struct {
	ID string `json:"id"`
}

// LoadOrCreateLibraryID returns the Library's stable id, stored in
// .alexandria/library.json, creating it with entropy on first open. The file
// is synced with the Library, so every device sees the same id.
func LoadOrCreateLibraryID(library string, entropy io.Reader) (string, error) {
	path := LibraryFile(library)
	data, err := os.ReadFile(filepath.Clean(path))
	if err == nil {
		var f libraryFile
		if err := json.Unmarshal(data, &f); err != nil {
			return "", fmt.Errorf("%w: parse %s: %w", ErrInvalidID, path, err)
		}
		if !ValidID(f.ID) {
			return "", fmt.Errorf("%w: Library id in %s", ErrInvalidID, path)
		}
		return f.ID, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read Library id: %w", err)
	}
	id, err := newUUIDv4(entropy)
	if err != nil {
		return "", err
	}
	data, err = json.MarshalIndent(libraryFile{ID: id}, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal Library id: %w", err)
	}
	if err := createOnce(path, append(data, '\n')); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return LoadOrCreateLibraryID(library, entropy)
		}
		return "", fmt.Errorf("write Library id: %w", err)
	}
	return id, nil
}

// createOnce writes data to path atomically and never overwrites an existing
// file: it writes a temporary file, fsyncs it, then hard-links it into place.
// If path already exists it returns an error wrapping fs.ErrExist. On file
// systems without hard links it falls back to a rename.
func createOnce(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmpName, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return err
		}
		if _, statErr := os.Stat(path); statErr == nil {
			return fs.ErrExist
		}
		if err := os.Rename(tmpName, path); err != nil {
			return err
		}
	}
	return syncDir(dir)
}

// syncDir fsyncs a directory so a newly created entry survives a crash. It is
// best effort: some platforms cannot open directories for syncing.
func syncDir(dir string) error {
	d, err := os.Open(filepath.Clean(dir))
	if err != nil {
		return nil //nolint:nilerr // best effort; the file itself is already synced
	}
	defer func() { _ = d.Close() }()
	_ = d.Sync()
	return nil
}

// within reports whether path is root or inside it.
func within(root, path string) (bool, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false, err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	if r, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = r
	}
	if p, err := evalExisting(absPath); err == nil {
		absPath = p
	}
	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil {
		return false, nil //nolint:nilerr // different volumes: not inside
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))), nil
}

// evalExisting resolves symlinks in the longest existing prefix of path.
func evalExisting(path string) (string, error) {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p, nil
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path, nil
	}
	p, err := evalExisting(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(p, filepath.Base(path)), nil
}

// CheckOutsideLibrary returns ErrInsideLibrary when dir is inside library.
// Per-machine data (device id, cache) must never be synced with the Library.
func CheckOutsideLibrary(library, dir string) error {
	inside, err := within(library, dir)
	if err != nil {
		return fmt.Errorf("compare paths: %w", err)
	}
	if inside {
		return fmt.Errorf("%w: %s is inside %s", ErrInsideLibrary, dir, library)
	}
	return nil
}
