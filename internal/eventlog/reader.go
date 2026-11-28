package eventlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// monthFile matches the only file names a Writer creates. Anything else in a
// device directory (a sync tool's conflict copy, a temporary file) is ignored
// and reported, so the same events are never read twice.
var monthFile = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])\.jsonl$`)

// Positions records how far each month file of each device has been consumed:
// device id -> file name -> byte offset just after the last consumed line.
//
// Offsets are kept per file, not one per device, because a sync tool may
// deliver a device's month files in any order: a later month can arrive
// before an earlier one has finished copying.
type Positions map[string]map[string]int64

// Clone returns a deep copy of p.
func (p Positions) Clone() Positions {
	out := make(Positions, len(p))
	for device, files := range p {
		out[device] = maps.Clone(files)
	}
	return out
}

// Problem is something the reader skipped instead of failing the whole read.
type Problem struct {
	Device string
	// File is the month file name, or empty for a problem with a directory.
	File string
	// Offset is the byte offset of the skipped line, when there is one.
	Offset int64
	// Truncated is true for an incomplete last line (no trailing newline),
	// left in place because a write or a sync may still complete it.
	Truncated bool
	Reason    string
}

func (p Problem) String() string {
	return fmt.Sprintf("%s/%s@%d: %s", p.Device, p.File, p.Offset, p.Reason)
}

// Batch is the result of a read.
type Batch struct {
	// Events are the newly read events in the order defined by Compare.
	Events []Event
	// Next is the position to resume from on the next read.
	Next Positions
	// Problems lists what was skipped. A read never fails because of them.
	Problems []Problem
}

// ReadAll reads every event of every device in the Library.
func ReadAll(library string) (Batch, error) { return ReadSince(library, nil) }

// ReadSince reads every event written after from and merges all devices into
// the order defined by Compare. A nil from reads everything.
//
// Damaged input never fails the read: an incomplete last line is skipped and
// not consumed (it is read again next time, in case a sync completes it); a
// complete line that does not decode is skipped, consumed and reported. Only
// an unreadable events directory is an error.
func ReadSince(library string, from Positions) (Batch, error) {
	batch := Batch{Next: from.Clone()}
	root := EventsDir(library)
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return batch, nil
	}
	if err != nil {
		return batch, fmt.Errorf("read events directory: %w", err)
	}
	for _, entry := range entries {
		device := entry.Name()
		if !entry.IsDir() || !ValidID(device) {
			batch.Problems = append(batch.Problems, Problem{Device: device, Reason: "not a device directory"})
			continue
		}
		files := batch.Next[device]
		if files == nil {
			files = map[string]int64{}
			batch.Next[device] = files
		}
		// I/O errors are already reported as problems: a read of the merged
		// log tolerates them and retries next time.
		events, problems, _ := readDevice(filepath.Join(root, device), device, files)
		batch.Events = append(batch.Events, events...)
		batch.Problems = append(batch.Problems, problems...)
	}
	Sort(batch.Events)
	return batch, nil
}

// readDevice reads one device directory, resuming each month file at the
// offset in files and updating files in place.
//
// Damaged lines and stray files are only problems. A directory or month file
// that cannot be read is also reported as a problem, and additionally returned
// as an error, so a caller that must see every event (the Writer, to continue
// Seq) can fail instead of silently working from a partial view.
func readDevice(dir, device string, files map[string]int64) ([]Event, []Problem, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, []Problem{{Device: device, Reason: "read device directory: " + err.Error()}}, fmt.Errorf("read device directory: %w", err)
	}
	var (
		events   []Event
		problems []Problem
		ioErrs   []error
	)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !monthFile.MatchString(entry.Name()) {
			problems = append(problems, Problem{Device: device, File: entry.Name(), Reason: "not a month file, ignored"})
			continue
		}
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	for _, name := range names {
		got, next, ps, err := readFile(filepath.Join(dir, name), device, name, files[name])
		events = append(events, got...)
		problems = append(problems, ps...)
		if err != nil {
			ioErrs = append(ioErrs, fmt.Errorf("%s: %w", name, err))
		}
		files[name] = next
	}
	return events, problems, errors.Join(ioErrs...)
}

// readFile reads the complete lines of one month file from offset and returns
// the events, the offset after the last complete line, and what it skipped.
// A file that cannot be read at all is reported as a problem and also returned
// as an error; see readDevice.
func readFile(path, device, name string, offset int64) ([]Event, int64, []Problem, error) {
	problem := func(at int64, truncated bool, reason string) Problem {
		return Problem{Device: device, File: name, Offset: at, Truncated: truncated, Reason: reason}
	}
	fail := func(op string, err error) ([]Event, int64, []Problem, error) {
		return nil, offset, []Problem{problem(offset, false, op+": "+err.Error())}, fmt.Errorf("%s: %w", op, err)
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return fail("open", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fail("stat", err)
	}
	if info.Size() < offset {
		return nil, offset, []Problem{problem(offset, false, "file is shorter than the consumed position")}, nil
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return fail("seek", err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return fail("read", err)
	}

	var (
		events   []Event
		problems []Problem
		pos      = offset
	)
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			problems = append(problems, problem(pos, true, "incomplete last line"))
			break
		}
		line := data[:i]
		lineAt := pos
		data = data[i+1:]
		pos += int64(i + 1)
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		e, err := decodeLine(line, device)
		if err != nil {
			problems = append(problems, problem(lineAt, false, err.Error()))
			continue
		}
		events = append(events, e)
	}
	return events, pos, problems, nil
}

func decodeLine(line []byte, device string) (Event, error) {
	var e Event
	if err := json.Unmarshal(line, &e); err != nil {
		return Event{}, fmt.Errorf("invalid event: %w", err)
	}
	switch {
	case e.Device != device:
		return Event{}, fmt.Errorf("event of device %q in the directory of %q", e.Device, device)
	case e.ID == "" || e.Type == "" || e.Seq == 0 || e.At.IsZero():
		return Event{}, errors.New("event is missing id, type, seq or at")
	}
	e.At = e.At.UTC()
	return e, nil
}
