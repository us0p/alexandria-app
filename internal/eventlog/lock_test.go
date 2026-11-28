package eventlog

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecondOpenOfALibraryIsRefused(t *testing.T) {
	library, config := t.TempDir(), t.TempDir()
	cfg := Config{Library: library, ConfigDir: config, Clock: newClock("2026-11-28T10:00:00Z"), Entropy: entropy(1)}
	first, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Append(draft(t, "x")); err != nil {
		t.Fatal(err)
	}

	second, err := Open(cfg)
	if !errors.Is(err, ErrLibraryInUse) {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("second Open: err = %v, want ErrLibraryInUse", err)
	}
	if _, err := os.Stat(LockFile(config, first.LibraryID(), first.DeviceID())); err != nil {
		t.Errorf("lock file not in the config dir: %v", err)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	again, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open after Close: %v", err)
	}
	defer again.Close()
	if e, err := again.Append(draft(t, "y")); err != nil || e.Seq != 2 {
		t.Errorf("Append after reopen = seq %d, %v; want seq 2", e.Seq, err)
	}

	// Another device (another config dir) on the same Library is not blocked.
	other, err := Open(Config{Library: library, ConfigDir: t.TempDir(), Clock: cfg.Clock, Entropy: entropy(2)})
	if err != nil {
		t.Fatalf("Open by another device: %v", err)
	}
	_ = other.Close()

	assertNoLockFileUnder(t, library)
}

func TestFailedOpenReleasesTheLock(t *testing.T) {
	library, config := t.TempDir(), t.TempDir()
	cfg := Config{Library: library, ConfigDir: config, Clock: newClock("2026-11-28T10:00:00Z"), Entropy: entropy(1)}
	l, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(draft(t, "x")); err != nil {
		t.Fatal(err)
	}
	device := l.DeviceID()
	_ = l.Close()
	path := monthPath(library, device, "2026-11")
	pointAtDirectory(t, path)

	if l, err := Open(cfg); err == nil || errors.Is(err, ErrLibraryInUse) {
		if l != nil {
			_ = l.Close()
		}
		t.Fatalf("Open on an unreadable log: err = %v, want an I/O error", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	l, err = Open(cfg)
	if err != nil {
		t.Fatalf("Open after a failed Open: %v (lock not released?)", err)
	}
	_ = l.Close()
}

func TestLockFileIsOutsideTheLibrary(t *testing.T) {
	got := LockFile("/cfg", "11111111-1111-4111-8111-111111111111", deviceA)
	want := filepath.Join("/cfg", "alexandria", "locks", "11111111-1111-4111-8111-111111111111."+deviceA+".lock")
	if got != want {
		t.Errorf("LockFile = %s, want %s", got, want)
	}
	if _, err := lockLibrary(t.TempDir(), "../escape", deviceA); !errors.Is(err, ErrInvalidID) {
		t.Errorf("lockLibrary with a bad id: err = %v, want ErrInvalidID", err)
	}
}

func assertNoLockFileUnder(t *testing.T, library string) {
	t.Helper()
	err := filepath.WalkDir(library, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(d.Name(), ".lock") || d.Name() == locksDirName {
			t.Errorf("lock file inside the Library: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
