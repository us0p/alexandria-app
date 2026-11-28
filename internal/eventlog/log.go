package eventlog

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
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
}

// Open loads or creates the Library id and this machine's device id, and opens
// the device's Writer.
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
	w, err := OpenWriter(cfg.Library, device, cfg.Clock, cfg.Entropy)
	if err != nil {
		return nil, fmt.Errorf("open writer: %w", err)
	}
	return &Log{library: cfg.Library, libraryID: libraryID, w: w}, nil
}

// LibraryID returns the Library's stable id.
func (l *Log) LibraryID() string { return l.libraryID }

// DeviceID returns this machine's device id.
func (l *Log) DeviceID() string { return l.w.Device() }

// Append writes an event to this device's log. See Writer.Append.
func (l *Log) Append(d Draft) (Event, error) { return l.w.Append(d) }

// ReadSince reads every device's events after from. See ReadSince.
func (l *Log) ReadSince(from Positions) (Batch, error) { return ReadSince(l.library, from) }

// Close closes the Writer.
func (l *Log) Close() error { return l.w.Close() }
