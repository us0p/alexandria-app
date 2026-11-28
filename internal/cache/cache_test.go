package cache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

func TestOpenCreatesCacheOutsideLibraryAndProjects(t *testing.T) {
	library, base := t.TempDir(), t.TempDir()
	a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
	b := newDevice(t, library, deviceB, "2026-11-28T10:00:00Z", 2)
	a.tick(t, "2026-11-28T10:00:00Z", "go")
	b.tick(t, "2026-11-28T10:01:00Z", "go")
	b.tick(t, "2026-11-28T10:02:00Z", "rust")

	c, report := open(t, testConfig(library, base))
	if !report.Rebuilt || report.Reason != "cache missing" || report.Applied != 3 {
		t.Errorf("report = %+v", report)
	}
	want := filepath.Join(base, "alexandria", libraryID, "cache.db")
	if c.Path() != want {
		t.Errorf("path = %s, want %s", c.Path(), want)
	}
	if got := counters(t, c.DB()); !maps.Equal(got, map[string]int{"go": 2, "rust": 1}) {
		t.Errorf("counters = %v", got)
	}
	_ = filepath.WalkDir(library, func(path string, d fs.DirEntry, _ error) error {
		if strings.HasPrefix(d.Name(), "cache.db") {
			t.Errorf("cache file inside the Library: %s", path)
		}
		return nil
	})
}

// step is one moment in a scenario: devices append, then the incremental
// cache catches up.
type step struct {
	appends     func(t *testing.T, a, b *device)
	wantRebuild bool
}

func TestIncrementalCatchUpEqualsFullRebuild(t *testing.T) {
	tests := []struct {
		name  string
		steps []step
	}{
		{
			name: "two devices interleaved, in order",
			steps: []step{
				{appends: func(t *testing.T, a, b *device) {
					a.tick(t, "2026-11-28T10:00:00Z", "go")
					b.tick(t, "2026-11-28T10:00:00Z", "go") // same instant: device breaks the tie
				}},
				{appends: func(t *testing.T, a, b *device) {
					b.tick(t, "2026-11-28T10:05:00Z", "rust")
					a.tick(t, "2026-11-28T10:06:00Z", "go")
				}},
				{appends: func(t *testing.T, a, b *device) {
					a.tick(t, "2026-11-30T23:59:59Z", "go")
					b.tick(t, "2026-12-01T00:00:01Z", "go") // month rollover
				}},
				{appends: func(*testing.T, *device, *device) {}}, // nothing new
			},
		},
		{
			name: "offline device syncs older events later",
			steps: []step{
				{appends: func(t *testing.T, a, _ *device) {
					a.tick(t, "2026-11-28T10:00:00Z", "go")
					a.tick(t, "2026-11-28T11:00:00Z", "go")
				}},
				{appends: func(t *testing.T, _, b *device) {
					b.tick(t, "2026-11-28T10:30:00Z", "go") // sorts between a's two
				}, wantRebuild: true},
				{appends: func(t *testing.T, a, b *device) {
					a.tick(t, "2026-11-28T12:00:00Z", "rust")
					b.tick(t, "2026-11-28T12:00:01Z", "go")
				}},
			},
		},
		{
			name: "unknown and skipped events mixed in",
			steps: []step{
				{appends: func(t *testing.T, a, b *device) {
					a.raw(t, "2026-11-28T10:00:00Z", eventlog.Draft{Type: "from.the.future", V: 1, Data: json.RawMessage(`{"x":1}`)})
					b.tick(t, "2026-11-28T10:01:00Z", "skip-me")
				}},
				{appends: func(t *testing.T, a, _ *device) {
					a.tick(t, "2026-11-28T10:02:00Z", "go")
					a.raw(t, "2026-11-28T10:03:00Z", eventlog.Draft{Type: "test.tick", V: 1, Data: json.RawMessage(`{"name":42}`)})
				}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			library := t.TempDir()
			a := newDevice(t, library, deviceA, "2026-11-28T00:00:00Z", 1)
			b := newDevice(t, library, deviceB, "2026-11-28T00:00:00Z", 2)
			projectors := []Projector{counterProjector{}, journalProjector{}}
			incremental, _ := open(t, testConfig(library, t.TempDir(), projectors...))

			for i, s := range tt.steps {
				s.appends(t, a, b)
				report := catchUp(t, incremental)
				if report.Rebuilt != s.wantRebuild {
					t.Errorf("step %d: rebuilt = %v (%s), want %v", i, report.Rebuilt, report.Reason, s.wantRebuild)
				}
				full, _ := open(t, testConfig(library, t.TempDir(), projectors...))
				if got, want := dump(t, incremental.DB()), dump(t, full.DB()); got != want {
					t.Fatalf("step %d: incremental state differs from a full rebuild\nincremental:\n%s\nfull:\n%s", i, got, want)
				}
			}
		})
	}
}

func TestDeletingCacheRebuildsIdenticalState(t *testing.T) {
	library, base := t.TempDir(), t.TempDir()
	a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
	b := newDevice(t, library, deviceB, "2026-11-28T10:00:00Z", 2)
	a.tick(t, "2026-11-28T10:00:00Z", "go")
	c, _ := open(t, testConfig(library, base))
	b.tick(t, "2026-11-28T10:01:00Z", "go")
	a.tick(t, "2026-11-28T10:02:00Z", "rust")
	catchUp(t, c)
	before := dump(t, c.DB())
	path := c.Path()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}

	c2, report := open(t, testConfig(library, base))
	if !report.Rebuilt || report.Reason != "cache missing" {
		t.Errorf("report = %+v", report)
	}
	if after := dump(t, c2.DB()); after != before {
		t.Errorf("state after rebuild differs\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestReopenCatchesUpWithoutRebuilding(t *testing.T) {
	library, base := t.TempDir(), t.TempDir()
	a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
	a.tick(t, "2026-11-28T10:00:00Z", "go")
	c, _ := open(t, testConfig(library, base))
	_ = c.Close()
	a.tick(t, "2026-11-28T10:01:00Z", "go")
	c2, report := open(t, testConfig(library, base))
	if report.Rebuilt || report.Applied != 1 {
		t.Errorf("report = %+v, want one event applied incrementally", report)
	}
	if got := counters(t, c2.DB()); got["go"] != 2 {
		t.Errorf("counters = %v", got)
	}
}

func TestSchemaVersionChangeTriggersRebuild(t *testing.T) {
	tests := []struct {
		name       string
		reopenWith []Projector
		tamper     string // SQL run on the old cache before reopening
	}{
		{name: "projector version bumped", reopenWith: []Projector{counterProjector{version: 2}}},
		{name: "projector added", reopenWith: []Projector{counterProjector{}, journalProjector{}}},
		{name: "projector removed", reopenWith: []Projector{}},
		{name: "cache core version differs", reopenWith: []Projector{counterProjector{}}, tamper: "UPDATE schema_version SET version = 99 WHERE component = 'cache'"},
		{name: "version table missing", reopenWith: []Projector{counterProjector{}}, tamper: "DROP TABLE schema_version"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			library, base := t.TempDir(), t.TempDir()
			a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
			a.tick(t, "2026-11-28T10:00:00Z", "go")
			c, _ := open(t, testConfig(library, base, counterProjector{}))
			if _, err := c.DB().ExecContext(context.Background(), "INSERT INTO counter_ticks VALUES ('stale', 9, 'x', 'y')"); err != nil {
				t.Fatal(err)
			}
			if tt.tamper != "" {
				if _, err := c.DB().ExecContext(context.Background(), tt.tamper); err != nil {
					t.Fatal(err)
				}
			}
			_ = c.Close()

			cfg := testConfig(library, base, tt.reopenWith...)
			cfg.Projectors = tt.reopenWith
			c2, report := open(t, cfg)
			if !report.Rebuilt || !strings.Contains(report.Reason, "schema version") && !strings.Contains(report.Reason, "corrupt") {
				t.Fatalf("report = %+v, want a rebuild", report)
			}
			var stale int
			err := c2.DB().QueryRowContext(context.Background(), "SELECT count(*) FROM counter_ticks WHERE name = 'stale'").Scan(&stale)
			if err == nil && stale != 0 {
				t.Errorf("stale row survived the rebuild")
			}
		})
	}
}

func TestCorruptCacheIsRebuilt(t *testing.T) {
	library, base := t.TempDir(), t.TempDir()
	a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
	a.tick(t, "2026-11-28T10:00:00Z", "go")
	path, err := Path(base, libraryID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("this is not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	c, report := open(t, testConfig(library, base))
	if !report.Rebuilt || !strings.Contains(report.Reason, "corrupt") {
		t.Errorf("report = %+v", report)
	}
	if got := counters(t, c.DB()); got["go"] != 1 {
		t.Errorf("counters = %v", got)
	}
}

func TestUnknownEventTypeIsSkipped(t *testing.T) {
	library := t.TempDir()
	a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
	a.raw(t, "2026-11-28T10:00:00Z", eventlog.Draft{Type: "from.the.future", V: 3, Data: json.RawMessage(`{"name":"go"}`)})
	a.raw(t, "2026-11-28T10:00:01Z", eventlog.Draft{Type: "test.tick", V: 2, Data: json.RawMessage(`{"name":"go"}`)}) // newer version
	a.tick(t, "2026-11-28T10:00:02Z", "go")
	c, report := open(t, testConfig(library, t.TempDir()))
	if report.Applied != 3 || len(report.Skipped) != 0 {
		t.Errorf("report = %+v", report)
	}
	if got := counters(t, c.DB()); !maps.Equal(got, map[string]int{"go": 1}) {
		t.Errorf("counters = %v", got)
	}
}

func TestSkippedEventLeavesNoPartialWrites(t *testing.T) {
	library := t.TempDir()
	a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
	a.tick(t, "2026-11-28T10:00:00Z", "skip-me")
	a.raw(t, "2026-11-28T10:00:01Z", eventlog.Draft{Type: "test.tick", V: 1, Data: json.RawMessage(`{"name":7}`)})
	a.tick(t, "2026-11-28T10:00:02Z", "kept")
	c, report := open(t, testConfig(library, t.TempDir(), counterProjector{}, journalProjector{}))
	// skip-me: journal skips; the malformed tick: both projectors skip.
	if len(report.Skipped) != 3 {
		t.Fatalf("skipped = %+v", report.Skipped)
	}
	var names []string
	rows, err := c.DB().QueryContext(context.Background(), "SELECT name FROM journal_entries ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		names = append(names, n)
	}
	if strings.Join(names, ",") != "kept" {
		t.Errorf("journal = %v, want only kept", names)
	}
	if got := counters(t, c.DB()); !maps.Equal(got, map[string]int{"skip-me": 1, "kept": 1}) {
		t.Errorf("counters = %v", got)
	}
}

func TestProjectorErrorAbortsWithoutAdvancing(t *testing.T) {
	library, base := t.TempDir(), t.TempDir()
	a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
	a.tick(t, "2026-11-28T10:00:00Z", "go")
	c, _ := open(t, testConfig(library, base, counterProjector{}, journalProjector{}))
	before := dump(t, c.DB())
	a.tick(t, "2026-11-28T10:01:00Z", "go")
	a.tick(t, "2026-11-28T10:02:00Z", "explode")
	if _, err := c.CatchUp(context.Background()); err == nil || !strings.Contains(err.Error(), "projector bug") {
		t.Fatalf("CatchUp err = %v", err)
	}
	if after := dump(t, c.DB()); after != before {
		t.Errorf("failed catch-up changed state\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, err := c.Rebuild(context.Background()); err == nil {
		t.Errorf("Rebuild succeeded past a projector bug")
	}
	if after := dump(t, c.DB()); after != before {
		t.Errorf("failed rebuild changed state")
	}
	_ = c.Close()
	if _, _, err := Open(context.Background(), testConfig(library, t.TempDir(), counterProjector{}, journalProjector{})); err == nil {
		t.Errorf("Open succeeded past a projector bug")
	}
}

func TestDamagedLogLinesDoNotFailCatchUp(t *testing.T) {
	library := t.TempDir()
	a := newDevice(t, library, deviceA, "2026-11-28T10:00:00Z", 1)
	a.tick(t, "2026-11-28T10:00:00Z", "go")
	c, _ := open(t, testConfig(library, t.TempDir()))

	e := eventlog.Event{ID: "019ac9a0-0000-7000-8000-0000000000b1", Device: deviceB, Seq: 1, Type: "test.tick", V: 1, Data: json.RawMessage(`{"name":"go"}`)}
	e.At = a.clock.Now().Add(60e9)
	line, _ := json.Marshal(e)
	path := filepath.Join(eventlog.EventsDir(library), deviceB, "2026-11.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, line[:30], 0o600); err != nil { // sync mid-copy
		t.Fatal(err)
	}
	report := catchUp(t, c)
	if report.Applied != 0 || len(report.Problems) != 1 || !report.Problems[0].Truncated {
		t.Fatalf("report = %+v", report)
	}
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil { // copy completes
		t.Fatal(err)
	}
	report = catchUp(t, c)
	if report.Applied != 1 || len(report.Problems) != 0 || report.Rebuilt {
		t.Fatalf("report = %+v", report)
	}
	if got := counters(t, c.DB()); got["go"] != 2 {
		t.Errorf("counters = %v", got)
	}
}

type failingSource struct{}

func (failingSource) ReadSince(eventlog.Positions) (eventlog.Batch, error) {
	return eventlog.Batch{}, errors.New("disk on fire")
}

func TestConfigValidation(t *testing.T) {
	library := t.TempDir()
	good := testConfig(library, t.TempDir())
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"missing base dir", func(c *Config) { c.BaseDir = "" }},
		{"missing source", func(c *Config) { c.Source = nil }},
		{"invalid Library id", func(c *Config) { c.LibraryID = "../escape" }},
		{"base dir inside Library", func(c *Config) { c.BaseDir = filepath.Join(library, ".cache") }},
		{"duplicate projector", func(c *Config) { c.Projectors = []Projector{counterProjector{}, counterProjector{}} }},
		{"bad projector version", func(c *Config) { c.Projectors = []Projector{counterProjector{version: -1}} }},
		{"reserved projector name", func(c *Config) { c.Projectors = []Projector{named{"cache"}} }},
		{"invalid projector name", func(c *Config) { c.Projectors = []Projector{named{"Bad-Name"}} }},
		{"source fails", func(c *Config) { c.Source = failingSource{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := good
			tt.mutate(&cfg)
			if c, _, err := Open(context.Background(), cfg); err == nil {
				_ = c.Close()
				t.Errorf("Open succeeded")
			}
		})
	}
}

type named struct{ name string }

func (n named) Name() string { return n.name }
func (named) Version() int   { return 1 }
func (named) Migrate(context.Context, *sql.Tx) error {
	return nil
}

func (named) Apply(context.Context, *sql.Tx, eventlog.Event) error { return nil }

func TestClosedCache(t *testing.T) {
	c, _ := open(t, testConfig(t.TempDir(), t.TempDir()))
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, err := c.CatchUp(context.Background()); err == nil {
		t.Error("CatchUp on a closed cache succeeded")
	}
	if _, err := c.Rebuild(context.Background()); err == nil {
		t.Error("Rebuild on a closed cache succeeded")
	}
}

func TestWorksWithEventlogLog(t *testing.T) {
	library, config, base := t.TempDir(), t.TempDir(), t.TempDir()
	l, err := eventlog.Open(eventlog.Config{Library: library, ConfigDir: config, Clock: newClock("2026-11-28T10:00:00Z"), Entropy: entropy(9)})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	d, _ := tickKind.Draft(tick{Name: "go"})
	if _, err := l.Append(d); err != nil {
		t.Fatal(err)
	}
	c, _ := open(t, Config{BaseDir: base, Library: library, LibraryID: l.LibraryID(), Source: l, Projectors: []Projector{counterProjector{}}})
	if got := counters(t, c.DB()); got["go"] != 1 {
		t.Errorf("counters = %v", got)
	}
}

// A device whose clock runs ahead must not turn every local answer into a full
// rebuild: once the Log has read the fast device's events, its own appends are
// stamped to sort after them, so catch-ups stay incremental.
func TestFastDeviceClockDoesNotForceRebuilds(t *testing.T) {
	library, base := t.TempDir(), t.TempDir()
	clockA := newClock("2026-11-28T10:00:00Z")
	a, err := eventlog.Open(eventlog.Config{Library: library, ConfigDir: t.TempDir(), Clock: clockA, Entropy: entropy(1)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b := newDevice(t, library, deviceB, "2026-11-28T11:00:00Z", 2) // an hour ahead
	appendA := func(name string) {
		t.Helper()
		d, _ := tickKind.Draft(tick{Name: name})
		if _, err := a.Append(d); err != nil {
			t.Fatal(err)
		}
	}
	appendA("go")
	b.tick(t, "2026-11-28T11:00:00Z", "rust")

	cfg := Config{BaseDir: base, Library: library, LibraryID: a.LibraryID(), Source: a, Projectors: []Projector{counterProjector{}, journalProjector{}}}
	c, _ := open(t, cfg) // reads B's events through the Log

	for i := range 5 {
		clockA.Set(fmt.Sprintf("2026-11-28T10:%02d:00Z", i+1))
		appendA("go")
		if i == 2 {
			b.tick(t, "2026-11-28T11:04:00Z", "rust")
		}
		report := catchUp(t, c)
		if report.Rebuilt || report.Applied == 0 {
			t.Fatalf("answer %d: report = %+v, want an incremental catch-up", i, report)
		}
		fullCfg := cfg
		fullCfg.BaseDir = t.TempDir()
		full, _ := open(t, fullCfg)
		if got, want := dump(t, c.DB()), dump(t, full.DB()); got != want {
			t.Fatalf("answer %d: incremental state differs from a full rebuild\nincremental:\n%s\nfull:\n%s", i, got, want)
		}
	}
	if got := counters(t, c.DB()); got["go"] != 6 || got["rust"] != 2 {
		t.Errorf("counters = %v", got)
	}
}
