package eventlog

import (
	"testing"
	"time"
)

func TestAppendSortsAfterObservedEvents(t *testing.T) {
	t10 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		writer   string
		now      time.Time
		observed Event
		wantAt   time.Time
	}{
		{
			name:     "other device ahead, its id sorts after ours: one nanosecond later",
			writer:   deviceA,
			now:      t10,
			observed: Event{At: t10.Add(time.Hour), Device: deviceB, Seq: 7},
			wantAt:   t10.Add(time.Hour + time.Nanosecond),
		},
		{
			name:     "other device ahead, its id sorts before ours: same instant is enough",
			writer:   deviceB,
			now:      t10,
			observed: Event{At: t10.Add(time.Hour), Device: deviceA, Seq: 7},
			wantAt:   t10.Add(time.Hour),
		},
		{
			name:     "same instant as the clock, other id sorts after ours",
			writer:   deviceA,
			now:      t10,
			observed: Event{At: t10, Device: deviceB, Seq: 1},
			wantAt:   t10.Add(time.Nanosecond),
		},
		{
			name:     "observed event is older: the clock wins",
			writer:   deviceA,
			now:      t10,
			observed: Event{At: t10.Add(-time.Hour), Device: deviceB, Seq: 1},
			wantAt:   t10,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := openWriter(t, t.TempDir(), tt.writer, &fakeClock{now: tt.now}, 1)
			w.observe([]Event{tt.observed})
			e := mustAppend(t, w, "x")
			if !e.At.Equal(tt.wantAt) {
				t.Errorf("at = %v, want %v", e.At, tt.wantAt)
			}
			if Compare(e, tt.observed) <= 0 {
				t.Errorf("new event does not sort after the observed one")
			}
		})
	}
}

func TestObservingOlderEventsNeverLowersTheFloor(t *testing.T) {
	t10 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	w := openWriter(t, t.TempDir(), deviceA, &fakeClock{now: t10}, 1)
	ahead := Event{At: t10.Add(time.Hour), Device: deviceB, Seq: 2}
	w.observe([]Event{ahead, {At: t10, Device: deviceB, Seq: 1}})
	w.observe([]Event{{At: t10.Add(time.Minute), Device: deviceB, Seq: 3}})
	first := mustAppend(t, w, "one")
	second := mustAppend(t, w, "two")
	if Compare(first, ahead) <= 0 || Compare(second, first) <= 0 {
		t.Errorf("order broken: ahead %v, first %v, second %v", ahead.At, first.At, second.At)
	}
	if !second.At.Equal(first.At) {
		t.Errorf("second at = %v, want %v (own events tie on At and order by Seq)", second.At, first.At)
	}
}

func TestLogAppendsSortAfterAFastDevice(t *testing.T) {
	library := t.TempDir()
	clockA := newClock("2026-11-28T10:00:00Z")
	clockB := newClock("2026-11-28T11:00:00Z") // B runs an hour ahead
	cfgA := Config{Library: library, ConfigDir: t.TempDir(), Clock: clockA, Entropy: entropy(1)}
	a, err := Open(cfgA)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(Config{Library: library, ConfigDir: t.TempDir(), Clock: clockB, Entropy: entropy(2)})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	bEvent, err := b.Append(draft(t, "b"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := a.ReadSince(nil); err != nil {
		t.Fatal(err)
	}
	aEvent, err := a.Append(draft(t, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if Compare(aEvent, bEvent) <= 0 {
		t.Errorf("A's event at %v sorts before B's at %v", aEvent.At, bEvent.At)
	}

	// After a restart the Log observes the merged log on Open, so the first
	// Append already sorts last, before any ReadSince.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	bLater, err := b.Append(draft(t, "b2"))
	if err != nil {
		t.Fatal(err)
	}
	a, err = Open(cfgA)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	again, err := a.Append(draft(t, "a2"))
	if err != nil {
		t.Fatal(err)
	}
	if Compare(again, bLater) <= 0 {
		t.Errorf("after reopen, A's event at %v sorts before B's at %v", again.At, bLater.At)
	}
	if got := mustReadAll(t, library).Events; got[len(got)-1].ID != again.ID {
		t.Errorf("A's newest event is not last in the merged log")
	}
}
