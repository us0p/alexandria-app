package eventlog

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSeqContinuesAcrossRestartAndMonthRollover(t *testing.T) {
	library := t.TempDir()
	clock := newClock("2026-11-30T23:59:58Z")

	w := openWriter(t, library, deviceA, clock, 1)
	e1 := mustAppend(t, w, "one")
	clock.Advance(time.Second)
	e2 := mustAppend(t, w, "two")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	clock.Set("2026-12-01T00:00:01Z")
	w = openWriter(t, library, deviceA, clock, 2)
	e3 := mustAppend(t, w, "three")
	_ = w.Close()

	// Restart again inside the new month.
	w = openWriter(t, library, deviceA, clock, 3)
	e4 := mustAppend(t, w, "four")

	for i, e := range []Event{e1, e2, e3, e4} {
		if e.Seq != uint64(i+1) {
			t.Errorf("event %d: seq = %d, want %d", i, e.Seq, i+1)
		}
	}
	for path, want := range map[string]int{
		monthPath(library, deviceA, "2026-11"): 2,
		monthPath(library, deviceA, "2026-12"): 2,
	} {
		if got := countLines(t, path); got != want {
			t.Errorf("%s: %d lines, want %d", filepath.Base(path), got, want)
		}
	}
	b := mustReadAll(t, library)
	if got := strings.Join(names(t, b.Events), ","); got != "one,two,three,four" {
		t.Errorf("events = %s", got)
	}
}

func TestAppendedEventMatchesWhatIsRead(t *testing.T) {
	library := t.TempDir()
	w := openWriter(t, library, deviceA, newClock("2026-11-28T10:00:00.123456789Z"), 1)
	e, err := w.Append(Draft{Type: "t", V: 3, Data: json.RawMessage("{ \"html\": \"<b>&</b>\" ,\n \"n\": 1 }")})
	if err != nil {
		t.Fatal(err)
	}
	b := mustReadAll(t, library)
	if len(b.Events) != 1 {
		t.Fatalf("read %d events", len(b.Events))
	}
	got := b.Events[0]
	if got.ID != e.ID || got.Seq != e.Seq || !got.At.Equal(e.At) || got.Type != e.Type || got.V != e.V || string(got.Data) != string(e.Data) {
		t.Errorf("read %+v\nwant %+v", got, e)
	}
	if string(got.Data) != `{"html":"<b>&</b>","n":1}` {
		t.Errorf("data = %s", got.Data)
	}
	if e.At.Location() != time.UTC || e.At.Nanosecond() != 123456789 {
		t.Errorf("at = %v, want UTC with nanoseconds", e.At)
	}
}

func TestAtNeverGoesBackwards(t *testing.T) {
	library := t.TempDir()
	clock := newClock("2026-12-01T00:00:05Z")
	w := openWriter(t, library, deviceA, clock, 1)
	e1 := mustAppend(t, w, "one")
	clock.Set("2026-11-30T23:00:00Z") // clock moved back across a month
	e2 := mustAppend(t, w, "two")
	if !e2.At.Equal(e1.At) || e2.Seq != 2 {
		t.Errorf("e2 at %v seq %d, want at %v seq 2", e2.At, e2.Seq, e1.At)
	}
	if _, err := os.Stat(monthPath(library, deviceA, "2026-11")); !os.IsNotExist(err) {
		t.Errorf("an earlier month file was written after a later one")
	}
	// Also across a restart.
	_ = w.Close()
	w = openWriter(t, library, deviceA, clock, 2)
	e3 := mustAppend(t, w, "three")
	if !e3.At.Equal(e1.At) || e3.Seq != 3 {
		t.Errorf("after restart: at %v seq %d", e3.At, e3.Seq)
	}
}

func TestConcurrentAppendsDoNotInterleave(t *testing.T) {
	library := t.TempDir()
	w := openWriter(t, library, deviceA, newClock("2026-11-28T10:00:00Z"), 1)
	const goroutines, each = 16, 50
	d := draft(t, strings.Repeat("x", 8192)) // lines larger than a page
	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	for range goroutines {
		wg.Go(func() {
			for range each {
				if _, err := w.Append(d); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	f, err := os.Open(monthPath(library, deviceA, "2026-11"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	seen := map[uint64]bool{}
	for sc.Scan() {
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("line %d is not one event: %v", len(seen)+1, err)
		}
		if seen[e.Seq] {
			t.Fatalf("seq %d written twice", e.Seq)
		}
		seen[e.Seq] = true
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) != goroutines*each {
		t.Errorf("%d events, want %d", len(seen), goroutines*each)
	}
	for s := uint64(1); s <= goroutines*each; s++ {
		if !seen[s] {
			t.Fatalf("seq %d missing", s)
		}
	}
}

func TestWriterTrimsPartialLineLeftByCrash(t *testing.T) {
	library := t.TempDir()
	clock := newClock("2026-11-28T10:00:00Z")
	w := openWriter(t, library, deviceA, clock, 1)
	mustAppend(t, w, "one")
	_ = w.Close()
	path := monthPath(library, deviceA, "2026-11")
	appendRaw(t, path, `{"id":"half-writ`)

	w = openWriter(t, library, deviceA, clock, 2)
	e := mustAppend(t, w, "two")
	if e.Seq != 2 {
		t.Errorf("seq = %d, want 2", e.Seq)
	}
	b := mustReadAll(t, library)
	if got := strings.Join(names(t, b.Events), ","); got != "one,two" || len(b.Problems) != 0 {
		t.Errorf("events = %s, problems = %v", got, b.Problems)
	}
}

func TestWriterErrors(t *testing.T) {
	library := t.TempDir()
	if _, err := OpenWriter(library, "not-a-device", newClock("2026-11-28T10:00:00Z"), entropy(1)); !errors.Is(err, ErrInvalidID) {
		t.Errorf("OpenWriter with bad device: %v", err)
	}
	w := openWriter(t, library, deviceA, newClock("2026-11-28T10:00:00Z"), 1)
	if _, err := w.Append(Draft{Type: "x", V: 1, Data: json.RawMessage("{")}); !errors.Is(err, ErrInvalidDraft) {
		t.Errorf("invalid draft: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, err := w.Append(draft(t, "x")); !errors.Is(err, ErrClosed) {
		t.Errorf("Append after Close: %v", err)
	}
	if _, err := w.Append(Draft{}); !errors.Is(err, ErrInvalidDraft) {
		t.Errorf("invalid draft after close: %v", err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

func TestAppendFailsWithoutEntropy(t *testing.T) {
	w, err := OpenWriter(t.TempDir(), deviceA, newClock("2026-11-28T10:00:00Z"), failingReader{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.Append(draft(t, "x")); err == nil {
		t.Error("Append succeeded without entropy")
	}
	if _, err := LoadOrCreateDeviceID(t.TempDir(), failingReader{}); err == nil {
		t.Error("LoadOrCreateDeviceID succeeded without entropy")
	}
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

func TestOpenWriterFailsOnUnreadableMonthFile(t *testing.T) {
	tests := []struct {
		name   string
		damage func(t *testing.T, path string)
	}{
		{"permission denied", func(t *testing.T, path string) {
			if err := os.Chmod(path, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
			if f, err := os.Open(path); err == nil {
				// Root ignores permissions; make the file unreadable another way.
				_ = f.Close()
				pointAtDirectory(t, path)
			}
		}},
		{"month file is a link to a directory", pointAtDirectory},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			library := t.TempDir()
			clock := newClock("2026-11-28T10:00:00Z")
			w := openWriter(t, library, deviceA, clock, 1)
			mustAppend(t, w, "one")
			_ = w.Close()
			tt.damage(t, monthPath(library, deviceA, "2026-11"))

			w2, err := OpenWriter(library, deviceA, clock, entropy(2))
			if err == nil {
				_ = w2.Close()
				t.Fatal("OpenWriter succeeded on an unreadable month file; Seq would restart")
			}
		})
	}
}

// pointAtDirectory replaces the file at path with a symlink to a directory,
// which lists as a month file but fails to read.
func pointAtDirectory(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(filepath.Dir(path), "real"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", path); err != nil {
		t.Fatal(err)
	}
}

func TestOpenWriterToleratesDamagedLines(t *testing.T) {
	library := t.TempDir()
	clock := newClock("2026-11-28T10:00:00Z")
	w := openWriter(t, library, deviceA, clock, 1)
	mustAppend(t, w, "one")
	mustAppend(t, w, "two")
	_ = w.Close()
	appendRaw(t, monthPath(library, deviceA, "2026-11"), "\x00 garbage\n{\"id\":\"trunc")

	w = openWriter(t, library, deviceA, clock, 2)
	if e := mustAppend(t, w, "three"); e.Seq != 3 {
		t.Errorf("seq = %d, want 3", e.Seq)
	}
}
