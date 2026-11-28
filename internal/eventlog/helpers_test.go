package eventlog

import (
	"encoding/json"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const (
	deviceA = "00000000-0000-4000-8000-00000000000a"
	deviceB = "00000000-0000-4000-8000-00000000000b"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock(s string) *fakeClock {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &fakeClock{now: t}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Set(s string) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func entropy(seed byte) io.Reader {
	var s [32]byte
	s[0] = seed
	return rand.NewChaCha8(s)
}

type tick struct {
	Name string `json:"name"`
}

var tickKind = NewKind[tick]("test.tick", 1)

func draft(t *testing.T, name string) Draft {
	t.Helper()
	d, err := tickKind.Draft(tick{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func openWriter(t *testing.T, library, device string, clock Clock, seed byte) *Writer {
	t.Helper()
	w, err := OpenWriter(library, device, clock, entropy(seed))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func mustAppend(t *testing.T, w *Writer, name string) Event {
	t.Helper()
	e, err := w.Append(draft(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func mustReadAll(t *testing.T, library string) Batch {
	t.Helper()
	b, err := ReadAll(library)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func monthPath(library, device, month string) string {
	return filepath.Join(EventsDir(library), device, month+".jsonl")
}

func appendRaw(t *testing.T, path, raw string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(raw); err != nil {
		t.Fatal(err)
	}
}

func rawEvent(t *testing.T, e Event) string {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func names(t *testing.T, events []Event) []string {
	t.Helper()
	out := make([]string, 0, len(events))
	for _, e := range events {
		p, ok, err := tickKind.Decode(e)
		if err != nil || !ok {
			out = append(out, "?"+e.Type)
			continue
		}
		out = append(out, p.Name)
	}
	return out
}
