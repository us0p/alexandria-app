package eventlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrClosed is returned by Append after Close.
var ErrClosed = errors.New("eventlog: writer is closed")

// Writer appends events to this device's own log. It is safe for concurrent
// use within one process. Only one Writer per device may write at a time;
// Open enforces that with a lock (see ErrLibraryInUse).
type Writer struct {
	mu      sync.Mutex
	dir     string
	device  string
	clock   Clock
	entropy io.Reader

	seq uint64
	// floor is the latest event, in Compare order, this Writer has written or
	// observed; only its At, Device and Seq are kept. Every new event is
	// stamped to sort strictly after it.
	floor  Event
	month  string
	f      *os.File
	closed bool
}

// OpenWriter opens the log of device in library. It reads the device's
// existing month files so Seq continues after the highest one already written.
//
// A month file or device directory that cannot be read is an error: starting
// from a partial view would reuse Seq numbers already written. Damaged lines
// (a truncated tail, garbage) are tolerated, as they are by readers.
func OpenWriter(library, device string, clock Clock, entropy io.Reader) (*Writer, error) {
	if !ValidID(device) {
		return nil, fmt.Errorf("%w: device %q", ErrInvalidID, device)
	}
	dir := filepath.Join(EventsDir(library), device)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create device directory: %w", err)
	}
	w := &Writer{dir: dir, device: device, clock: clock, entropy: entropy}
	// Every file is scanned, not just the latest: it costs one read at start
	// up and stays correct whatever order the files were written in.
	events, _, err := readDevice(dir, device, map[string]int64{})
	if err != nil {
		return nil, fmt.Errorf("read existing events of device %s: %w", device, err)
	}
	for _, e := range events {
		if e.Seq > w.seq {
			w.seq = e.Seq
		}
	}
	w.raiseFloor(events)
	return w, nil
}

// observe raises the floor to the latest of events, which may come from any
// device. Later appends are stamped to sort after them; see Append.
func (w *Writer) observe(events []Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.raiseFloor(events)
}

func (w *Writer) raiseFloor(events []Event) {
	for _, e := range events {
		if Compare(e, w.floor) > 0 {
			w.floor = Event{At: e.At, Device: e.Device, Seq: e.Seq}
		}
	}
}

// Device returns the id of the device this Writer writes for.
func (w *Writer) Device() string { return w.device }

// Append stamps d with a new id, the next Seq and the current time, and writes
// it as one line with a single write call, followed by an fsync, so a returned
// event survives a crash. The month file is chosen from the event's At.
//
// At is a hybrid logical clock: max(clock.Now(), the floor), where the floor
// is the latest event this Writer has written or observed (see Log.ReadSince).
// When that stamp would still not sort strictly after the floor under Compare
// (same At, and the floor's device id sorts after this one), it is moved one
// nanosecond later. So:
//
//   - At never goes backwards within a device: if the clock moved back, the
//     event gets the previous event's At, which keeps At order equal to Seq
//     order.
//   - A new local event always sorts after everything already observed, so a
//     cache that has applied the merged log catches up incrementally even when
//     another device's clock runs ahead. Without this, every local event would
//     sort before the cache's watermark and force a full rebuild.
//
// Trade-off: At is then "no earlier than anything seen", not this machine's
// wall time. A device whose clock runs ahead drags every device that reads its
// events forward by the same amount, for as long as the skew lasts, and a clock
// set far into the future would do so until real time catches up.
func (w *Writer) Append(d Draft) (Event, error) {
	if err := d.validate(); err != nil {
		return Event{}, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return Event{}, ErrClosed
	}

	at := w.clock.Now().UTC()
	if at.Before(w.floor.At) {
		at = w.floor.At
	}
	if Compare(Event{At: at, Device: w.device, Seq: w.seq + 1}, w.floor) <= 0 {
		at = at.Add(time.Nanosecond)
	}
	id, err := newUUIDv7(at, w.entropy)
	if err != nil {
		return Event{}, err
	}
	e := Event{ID: id, Device: w.device, Seq: w.seq + 1, At: at, Type: d.Type, V: d.V, Data: d.Data}
	// Encode writes one compact JSON object followed by '\n'. HTML escaping
	// is off so the stored payload equals json.Compact of the draft's.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(e); err != nil {
		return Event{}, fmt.Errorf("marshal event: %w", err)
	}
	line := buf.Bytes()

	if err := w.useMonth(at.Format("2006-01")); err != nil {
		return Event{}, err
	}
	if _, err := w.f.Write(line); err != nil {
		w.dropFile()
		return Event{}, fmt.Errorf("write event: %w", err)
	}
	if err := w.f.Sync(); err != nil {
		w.dropFile()
		return Event{}, fmt.Errorf("sync event: %w", err)
	}
	w.seq = e.Seq
	w.floor = Event{At: at, Device: w.device, Seq: e.Seq}
	// Return the event as a reader will see it: compacted payload.
	e.Data = compactJSON(d.Data)
	return e, nil
}

// useMonth makes w.f the append handle of the given month file.
func (w *Writer) useMonth(month string) error {
	if w.f != nil && w.month == month {
		return nil
	}
	w.dropFile()
	path := filepath.Join(w.dir, month+".jsonl")
	if err := trimIncompleteTail(path); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Clean(path), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("open month file: %w", err)
	}
	w.f, w.month = f, month
	return nil
}

// dropFile closes the current handle after a failure, so the next Append
// reopens the file and trims any partial line first.
func (w *Writer) dropFile() {
	if w.f != nil {
		_ = w.f.Close()
		w.f, w.month = nil, ""
	}
}

// trimIncompleteTail removes a partial last line left by a crash mid-write,
// so the next event does not get glued onto it. The file belongs to this
// device alone and the partial line was never a complete event, so nothing a
// reader has consumed is lost: readers never consume an incomplete line.
func trimIncompleteTail(path string) error {
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read month file: %w", err)
	}
	if len(data) == 0 || data[len(data)-1] == '\n' {
		return nil
	}
	keep := bytes.LastIndexByte(data, '\n') + 1
	if err := os.Truncate(path, int64(keep)); err != nil {
		return fmt.Errorf("trim partial line: %w", err)
	}
	return nil
}

func compactJSON(data json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		return data
	}
	return buf.Bytes()
}

// Close closes the current month file. Append fails afterwards.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}
