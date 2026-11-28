package eventlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTwoDevicesMergeInOrder(t *testing.T) {
	library := t.TempDir()
	clockA := newClock("2026-11-28T10:00:00Z")
	clockB := newClock("2026-11-28T10:00:00Z")
	a := openWriter(t, library, deviceA, clockA, 1)
	b := openWriter(t, library, deviceB, clockB, 2)

	mustAppend(t, b, "b1@10:00") // ties with a1 on at: device breaks it
	mustAppend(t, a, "a1@10:00")
	clockA.Advance(time.Minute)
	mustAppend(t, a, "a2@10:01")
	clockB.Advance(30 * time.Second)
	mustAppend(t, b, "b2@10:00:30")
	clockB.Set("2026-12-01T09:00:00Z")
	mustAppend(t, b, "b3@dec")
	clockA.Set("2026-11-30T09:00:00Z")
	mustAppend(t, a, "a3@nov30")

	got := names(t, mustReadAll(t, library).Events)
	want := "a1@10:00,b1@10:00,b2@10:00:30,a2@10:01,a3@nov30,b3@dec"
	if strings.Join(got, ",") != want {
		t.Errorf("order = %s\nwant    %s", strings.Join(got, ","), want)
	}
}

func TestDamagedLinesAreSkippedAndReported(t *testing.T) {
	tests := []struct {
		name          string
		tail          string
		wantTruncated bool
		consumed      bool
	}{
		{"truncated last line", `{"id":"0190","device":"` + deviceA + `","se`, true, false},
		{"garbage last line", "\x00\x01 not json at all\n", false, true},
		{"complete line of another device", `{"id":"x","device":"` + deviceB + `","seq":9,"at":"2026-11-28T10:00:00Z","type":"t","v":1,"data":{}}` + "\n", false, true},
		{"event missing fields", `{"id":"x","device":"` + deviceA + `"}` + "\n", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			library := t.TempDir()
			w := openWriter(t, library, deviceA, newClock("2026-11-28T10:00:00Z"), 1)
			mustAppend(t, w, "good")
			_ = w.Close()
			path := monthPath(library, deviceA, "2026-11")
			before, _ := os.Stat(path)
			appendRaw(t, path, tt.tail)

			b := mustReadAll(t, library)
			if got := strings.Join(names(t, b.Events), ","); got != "good" {
				t.Errorf("events = %s, want good", got)
			}
			if len(b.Problems) != 1 {
				t.Fatalf("problems = %v, want one", b.Problems)
			}
			p := b.Problems[0]
			if p.Device != deviceA || p.File != "2026-11.jsonl" || p.Offset != before.Size() || p.Truncated != tt.wantTruncated {
				t.Errorf("problem = %+v", p)
			}
			wantNext := before.Size()
			if tt.consumed {
				wantNext += int64(len(tt.tail))
			}
			if got := b.Next[deviceA]["2026-11.jsonl"]; got != wantNext {
				t.Errorf("next offset = %d, want %d", got, wantNext)
			}
		})
	}
}

func TestIncrementalReadResumesAndCompletesTruncatedLine(t *testing.T) {
	library := t.TempDir()
	clock := newClock("2026-11-28T10:00:00Z")
	w := openWriter(t, library, deviceA, clock, 1)
	mustAppend(t, w, "one")
	first := mustReadAll(t, library)

	// A sync tool delivers half of the next line, then the rest.
	e := Event{ID: "019ac9a0-0000-7000-8000-000000000001", Device: deviceA, Seq: 2, At: clock.Now().Add(time.Second), Type: "test.tick", V: 1, Data: json.RawMessage(`{"name":"two"}`)}
	line := rawEvent(t, e)
	path := monthPath(library, deviceA, "2026-11")
	appendRaw(t, path, line[:20])

	second, err := ReadSince(library, first.Next)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Events) != 0 || len(second.Problems) != 1 || !second.Problems[0].Truncated {
		t.Fatalf("second read: events %v, problems %v", names(t, second.Events), second.Problems)
	}
	appendRaw(t, path, line[20:])
	third, err := ReadSince(library, second.Next)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names(t, third.Events), ","); got != "two" || len(third.Problems) != 0 {
		t.Errorf("third read: %s, problems %v", got, third.Problems)
	}
	if len(first.Next[deviceA]) != 1 || first.Next[deviceA]["2026-11.jsonl"] == third.Next[deviceA]["2026-11.jsonl"] {
		t.Errorf("ReadSince mutated its input or did not advance: first %v third %v", first.Next, third.Next)
	}
}

func TestIncrementalReadHandlesMonthFilesArrivingOutOfOrder(t *testing.T) {
	library := t.TempDir()
	clock := newClock("2026-11-28T10:00:00Z")
	w := openWriter(t, library, deviceB, clock, 1)
	mustAppend(t, w, "nov")
	clock.Set("2026-12-02T10:00:00Z")
	mustAppend(t, w, "dec")
	_ = w.Close()

	// Simulate the December file being synced before the November one.
	dir := filepath.Join(EventsDir(library), deviceB)
	if err := os.Remove(filepath.Join(dir, "2026-11.jsonl")); err != nil {
		t.Fatal(err)
	}
	first := mustReadAll(t, library)
	if got := strings.Join(names(t, first.Events), ","); got != "dec" {
		t.Fatalf("first read = %s", got)
	}
	// Now November arrives.
	nov := Event{ID: "019ac9a0-0000-7000-8000-000000000002", Device: deviceB, Seq: 1, At: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC), Type: "test.tick", V: 1, Data: json.RawMessage(`{"name":"nov"}`)}
	appendRaw(t, filepath.Join(dir, "2026-11.jsonl"), rawEvent(t, nov))
	second, err := ReadSince(library, first.Next)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names(t, second.Events), ","); got != "nov" {
		t.Errorf("second read = %s, want nov", got)
	}
}

func TestUnknownEventTypesArePreserved(t *testing.T) {
	library := t.TempDir()
	w := openWriter(t, library, deviceA, newClock("2026-11-28T10:00:00Z"), 1)
	data := `{"from":"a newer app","nested":{"x":[1,2]}}`
	if _, err := w.Append(Draft{Type: "future.thing", V: 7, Data: json.RawMessage(data)}); err != nil {
		t.Fatal(err)
	}
	mustAppend(t, w, "known")
	b := mustReadAll(t, library)
	if len(b.Events) != 2 || len(b.Problems) != 0 {
		t.Fatalf("events %d, problems %v", len(b.Events), b.Problems)
	}
	if b.Events[0].Type != "future.thing" || b.Events[0].V != 7 || string(b.Events[0].Data) != data {
		t.Errorf("unknown event not preserved: %+v", b.Events[0])
	}
	if got := strings.Join(names(t, b.Events), ","); got != "?future.thing,known" {
		t.Errorf("names = %s", got)
	}
}

func TestStrayFilesAreIgnoredAndReported(t *testing.T) {
	library := t.TempDir()
	w := openWriter(t, library, deviceA, newClock("2026-11-28T10:00:00Z"), 1)
	mustAppend(t, w, "one")
	_ = w.Close()
	copyPath := filepath.Join(EventsDir(library), deviceA, "2026-11 (1).jsonl")
	data, _ := os.ReadFile(monthPath(library, deviceA, "2026-11"))
	if err := os.WriteFile(copyPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(EventsDir(library), "not-a-device"), 0o750); err != nil {
		t.Fatal(err)
	}
	b := mustReadAll(t, library)
	if got := strings.Join(names(t, b.Events), ","); got != "one" {
		t.Errorf("events = %s, want one (conflict copy must not duplicate)", got)
	}
	if len(b.Problems) != 2 {
		t.Errorf("problems = %v, want 2", b.Problems)
	}
}

func TestReadWithoutLog(t *testing.T) {
	b, err := ReadAll(t.TempDir())
	if err != nil || len(b.Events) != 0 || b.Next == nil {
		t.Errorf("ReadAll on an empty Library = %+v, %v", b, err)
	}
}

func TestShrunkFileIsReported(t *testing.T) {
	library := t.TempDir()
	w := openWriter(t, library, deviceA, newClock("2026-11-28T10:00:00Z"), 1)
	mustAppend(t, w, "one")
	_ = w.Close()
	b, err := ReadSince(library, Positions{deviceA: {"2026-11.jsonl": 1 << 20}})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Events) != 0 || len(b.Problems) != 1 || b.Next[deviceA]["2026-11.jsonl"] != 1<<20 {
		t.Errorf("batch = %+v", b)
	}
	if !strings.Contains(b.Problems[0].String(), "shorter") {
		t.Errorf("problem = %s", b.Problems[0])
	}
}
