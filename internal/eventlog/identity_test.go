package eventlog

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeviceIDCreatedOnceAndStable(t *testing.T) {
	config := t.TempDir()
	first, err := LoadOrCreateDeviceID(config, entropy(1))
	if err != nil {
		t.Fatal(err)
	}
	if !ValidID(first) {
		t.Fatalf("device id %q is not valid", first)
	}
	// A different entropy source must not matter once the id exists.
	second, err := LoadOrCreateDeviceID(config, entropy(2))
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Errorf("device id changed: %q then %q", first, second)
	}
	data, err := os.ReadFile(filepath.Join(config, "alexandria", "device-id"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != first {
		t.Errorf("stored id = %q, want %q", data, first)
	}
}

func TestLibraryIDCreatedOnceAndStable(t *testing.T) {
	library := t.TempDir()
	first, err := LoadOrCreateLibraryID(library, entropy(1))
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreateLibraryID(library, entropy(2))
	if err != nil {
		t.Fatal(err)
	}
	if first != second || !ValidID(first) {
		t.Errorf("Library id not stable: %q then %q", first, second)
	}
	if _, err := os.Stat(filepath.Join(library, ".alexandria", "library.json")); err != nil {
		t.Errorf("library.json not created: %v", err)
	}
}

func TestStoredIDMustBeValid(t *testing.T) {
	config := t.TempDir()
	if err := os.MkdirAll(filepath.Join(config, "alexandria"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(DeviceFile(config), []byte("../evil\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateDeviceID(config, entropy(1)); !errors.Is(err, ErrInvalidID) {
		t.Errorf("err = %v, want ErrInvalidID", err)
	}

	library := t.TempDir()
	if err := os.MkdirAll(DataDir(library), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"id":"nope"}`, `garbage`} {
		if err := os.WriteFile(LibraryFile(library), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateLibraryID(library, entropy(1)); !errors.Is(err, ErrInvalidID) {
			t.Errorf("%s: err = %v, want ErrInvalidID", body, err)
		}
	}
}

func TestCreateOnceNeverOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "f")
	if err := createOnce(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := createOnce(path, []byte("two")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second create: err = %v, want fs.ErrExist", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "one" {
		t.Errorf("content = %q, want one", data)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*tmp*"))
	if len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestCheckOutsideLibrary(t *testing.T) {
	library := t.TempDir()
	sibling := t.TempDir()
	tests := []struct {
		name   string
		dir    string
		inside bool
	}{
		{"library itself", library, true},
		{"nested, not yet created", filepath.Join(library, "a", "b"), true},
		{"dot-dot back inside", filepath.Join(library, "x", "..", "y"), true},
		{"sibling directory", sibling, false},
		{"prefix-named sibling", library + "-config", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckOutsideLibrary(library, tt.dir)
			if got := errors.Is(err, ErrInsideLibrary); got != tt.inside {
				t.Errorf("inside = %v (err %v), want %v", got, err, tt.inside)
			}
		})
	}
}

func TestOpenRejectsConfigDirInsideLibrary(t *testing.T) {
	library := t.TempDir()
	_, err := Open(Config{Library: library, ConfigDir: filepath.Join(library, "config"), Clock: newClock("2026-11-28T10:00:00Z"), Entropy: entropy(1)})
	if !errors.Is(err, ErrInsideLibrary) {
		t.Fatalf("err = %v, want ErrInsideLibrary", err)
	}
	if _, err := os.Stat(filepath.Join(library, "config")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("config dir was created inside the Library")
	}
}

func TestDeviceIDNeverWrittenUnderLibrary(t *testing.T) {
	library, config := t.TempDir(), t.TempDir()
	l, err := Open(Config{Library: library, ConfigDir: config, Clock: newClock("2026-11-28T10:00:00Z"), Entropy: entropy(1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(draft(t, "x")); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(DeviceFile(config)); err != nil {
		t.Fatalf("device id not stored in the config dir: %v", err)
	}
	err = filepath.WalkDir(library, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == "device-id" {
			t.Errorf("device id file found inside the Library: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenReportsIdentity(t *testing.T) {
	library, config := t.TempDir(), t.TempDir()
	cfg := Config{Library: library, ConfigDir: config, Clock: newClock("2026-11-28T10:00:00Z"), Entropy: entropy(1)}
	l, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Append(draft(t, "x"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Device != l.DeviceID() || !ValidID(l.LibraryID()) || l.LibraryID() == l.DeviceID() {
		t.Errorf("identity: device %q, Library %q, event device %q", l.DeviceID(), l.LibraryID(), e.Device)
	}
	_ = l.Close()
	l2, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	if l2.DeviceID() != l.DeviceID() || l2.LibraryID() != l.LibraryID() {
		t.Errorf("identity changed across reopen")
	}
	b, err := l2.ReadSince(nil)
	if err != nil || len(b.Events) != 1 || b.Events[0].ID != e.ID {
		t.Errorf("ReadSince = %+v, %v", b, err)
	}
}
