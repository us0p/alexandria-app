package eventlog

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"

	"github.com/gofrs/flock"
)

// Config locates a Library's log and this machine's identity.
type Config struct {
	// Library is the root of the user's Library folder.
	Library string
	// ConfigDir is the per-machine config base, normally os.UserConfigDir().
	// The device id is stored under it and it must not be inside Library.
	ConfigDir string
	// Clock stamps events. Defaults to SystemClock.
	Clock Clock
	// Entropy feeds ids. Defaults to crypto/rand.Reader.
	Entropy io.Reader
}

// Log is a Library's event log as seen from this device: its identity, a
// Writer for this device's own events and a reader over every device.
type Log struct {
	library   string
	libraryID string
	w         *Writer
	lock      *flock.Flock
}

// Open loads or creates the Library id and this machine's device id, takes the
// device's lock on the Library, opens the device's Writer and reads the merged
// log once, so Appends sort after every event already in it (see
// Writer.Append).
//
// The lock is an advisory file lock in ConfigDir, never in the Library. If
// another Log already holds it (a second app instance on this machine), Open
// returns ErrLibraryInUse. Close releases it.
func Open(cfg Config) (*Log, error) {
	if cfg.Library == "" || cfg.ConfigDir == "" {
		return nil, errors.New("eventlog: Library and ConfigDir are required")
	}
	if cfg.Clock == nil {
		cfg.Clock = SystemClock{}
	}
	if cfg.Entropy == nil {
		cfg.Entropy = rand.Reader
	}
	if err := CheckOutsideLibrary(cfg.Library, cfg.ConfigDir); err != nil {
		return nil, err
	}
	libraryID, err := LoadOrCreateLibraryID(cfg.Library, cfg.Entropy)
	if err != nil {
		return nil, err
	}
	device, err := LoadOrCreateDeviceID(cfg.ConfigDir, cfg.Entropy)
	if err != nil {
		return nil, err
	}
	lock, err := lockLibrary(cfg.ConfigDir, libraryID, device)
	if err != nil {
		return nil, err
	}
	w, err := OpenWriter(cfg.Library, device, cfg.Clock, cfg.Entropy)
	if err != nil {
		_ = lock.Unlock()
		return nil, fmt.Errorf("open writer: %w", err)
	}
	l := &Log{library: cfg.Library, libraryID: libraryID, w: w, lock: lock}
	// Observe the whole merged log once, so the first Append after a restart
	// already sorts after every device's events (see Writer.Append), even
	// when the caller's first ReadSince resumes from saved positions.
	if _, err := l.ReadSince(nil); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// LibraryID returns the Library's stable id.
func (l *Log) LibraryID() string { return l.libraryID }

// DeviceID returns this machine's device id.
func (l *Log) DeviceID() string { return l.w.Device() }

// Append writes an event to this device's log, stamped to sort after every
// event the Log has observed: its own and those returned by ReadSince. See
// Writer.Append.
func (l *Log) Append(d Draft) (Event, error) { return l.w.Append(d) }

// ReadSince reads every device's events after from (see ReadSince) and
// records the latest of them, so later Appends sort after them.
func (l *Log) ReadSince(from Positions) (Batch, error) {
	b, err := ReadSince(l.library, from)
	if err != nil {
		return b, err
	}
	l.w.observe(b.Events)
	return b, nil
}

// Close closes the Writer and releases the Library lock. It is safe to call
// more than once.
func (l *Log) Close() error {
	return errors.Join(l.w.Close(), l.lock.Unlock())
}
