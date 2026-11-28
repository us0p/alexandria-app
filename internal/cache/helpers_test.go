package cache

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

const (
	libraryID = "11111111-1111-4111-8111-111111111111"
	deviceA   = "00000000-0000-4000-8000-00000000000a"
	deviceB   = "00000000-0000-4000-8000-00000000000b"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock(s string) *fakeClock {
	c := &fakeClock{}
	c.Set(s)
	return c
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

func entropy(seed byte) io.Reader {
	var s [32]byte
	s[0] = seed
	return rand.NewChaCha8(s)
}

// librarySource reads a Library's log directly, as *eventlog.Log does.
type librarySource string

func (l librarySource) ReadSince(from eventlog.Positions) (eventlog.Batch, error) {
	return eventlog.ReadSince(string(l), from)
}

// device is one simulated machine writing into a shared Library.
type device struct {
	clock *fakeClock
	w     *eventlog.Writer
}

func newDevice(t *testing.T, library, id, now string, seed byte) *device {
	t.Helper()
	clock := newClock(now)
	w, err := eventlog.OpenWriter(library, id, clock, entropy(seed))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return &device{clock: clock, w: w}
}

func (d *device) tick(t *testing.T, at, name string) eventlog.Event {
	t.Helper()
	d.clock.Set(at)
	draft, err := tickKind.Draft(tick{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	e, err := d.w.Append(draft)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (d *device) raw(t *testing.T, at string, draft eventlog.Draft) {
	t.Helper()
	d.clock.Set(at)
	if _, err := d.w.Append(draft); err != nil {
		t.Fatal(err)
	}
}

func testConfig(library, base string, projectors ...Projector) Config {
	if projectors == nil {
		projectors = []Projector{counterProjector{}}
	}
	return Config{BaseDir: base, Library: library, LibraryID: libraryID, Source: librarySource(library), Projectors: projectors}
}

func open(t *testing.T, cfg Config) (*Cache, Report) {
	t.Helper()
	c, report, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, report
}

func catchUp(t *testing.T, c *Cache) Report {
	t.Helper()
	r, err := c.CatchUp(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// dump renders every row of every table, so two caches can be compared.
func dump(t *testing.T, db *sql.DB) string {
	t.Helper()
	var out strings.Builder
	for _, table := range tableNames(t, db) {
		fmt.Fprintf(&out, "[%s]\n", table)
		for _, line := range tableRows(t, db, table) {
			out.WriteString(line + "\n")
		}
	}
	return out.String()
}

func tableNames(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	return tables
}

// tableRows returns every row of table, rendered and sorted.
func tableRows(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "SELECT * FROM "+quoteIdent(table))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprint(vals...))
	}
	slices.Sort(lines)
	return lines
}

func counters(t *testing.T, db *sql.DB) map[string]int {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "SELECT name, count FROM counter_ticks")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var (
			name  string
			count int
		)
		if err := rows.Scan(&name, &count); err != nil {
			t.Fatal(err)
		}
		out[name] = count
	}
	return out
}
