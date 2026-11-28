// Package cache is the per-machine SQLite projection of a Library's event log
// (ADR 0004). It is never synced and never holds data that exists nowhere
// else: it can be deleted at any time and is rebuilt from the log.
//
// Later milestones add their tables by registering a Projector. Each event is
// applied to every Projector inside a transaction, and the cache remembers how
// far it has read each device's log so a catch-up only reads new events.
package cache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver (ADR 0005)

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// SchemaVersion is the version of the cache's own tables. Bump it when they
// change: a cache with another version is dropped and rebuilt.
const SchemaVersion = 1

const (
	appDirName    = "alexandria"
	fileName      = "cache.db"
	coreComponent = "cache"
)

// Source is where the cache reads events from; *eventlog.Log satisfies it.
type Source interface {
	ReadSince(from eventlog.Positions) (eventlog.Batch, error)
}

// Projector turns events into rows of its own tables.
//
// Projections are rebuilt from scratch whenever the schema changes, so there
// are no in-place migrations: Migrate creates the projector's tables at its
// current Version on an empty database, and bumping Version triggers a full
// rebuild.
type Projector interface {
	// Name identifies the projector in the schema version table. It must be
	// unique, lowercase snake_case, and is conventionally its table prefix.
	Name() string
	// Version is the schema version of the projector's tables, from 1.
	Version() int
	// Migrate creates the projector's tables on an empty database.
	Migrate(ctx context.Context, tx *sql.Tx) error
	// Apply projects one event. It is called for every event, in log order,
	// and must ignore types it does not know: a newer app version on another
	// device may write them. Returning an error wrapping ErrSkipEvent or
	// eventlog.ErrMalformedPayload undoes this projector's writes for the
	// event, reports it and carries on; any other error aborts the catch-up.
	Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error
}

// ErrSkipEvent lets a Projector skip an event it cannot project.
var ErrSkipEvent = errors.New("cache: skip event")

// Config describes the cache of one Library.
type Config struct {
	// BaseDir is the per-machine cache base, normally os.UserCacheDir().
	// It must not be inside the Library.
	BaseDir string
	// Library, when set, is the Library root; Open then refuses a BaseDir
	// inside it, since the cache must never be synced.
	Library string
	// LibraryID is the Library's stable id; it names the cache directory.
	LibraryID string
	// Source provides the events.
	Source Source
	// Projectors build the cache's tables.
	Projectors []Projector
}

// Report describes what a catch-up or rebuild did.
type Report struct {
	// Rebuilt is true when the cache was dropped and replayed from scratch.
	Rebuilt bool
	// Reason says why it was rebuilt.
	Reason string
	// Applied counts the events applied.
	Applied int
	// Skipped lists events a projector skipped.
	Skipped []Skipped
	// Problems lists log lines and files the reader skipped.
	Problems []eventlog.Problem
}

// Skipped is an event a projector declined to project.
type Skipped struct {
	EventID   string
	Projector string
	Err       error
}

// Cache is an open SQLite projection.
type Cache struct {
	mu   sync.Mutex
	cfg  Config
	path string
	db   *sql.DB
}

var projectorName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Path returns <baseDir>/alexandria/<libraryID>/cache.db.
func Path(baseDir, libraryID string) (string, error) {
	if !eventlog.ValidID(libraryID) {
		return "", fmt.Errorf("%w: Library %q", eventlog.ErrInvalidID, libraryID)
	}
	return filepath.Join(baseDir, appDirName, libraryID, fileName), nil
}

// Open opens the cache of a Library, creating it if needed, and catches it up
// with the log. A cache that is missing, corrupt or of another schema version
// is dropped and rebuilt from the log; the Report says so.
func Open(ctx context.Context, cfg Config) (*Cache, Report, error) {
	if err := cfg.validate(); err != nil {
		return nil, Report{}, err
	}
	path, err := Path(cfg.BaseDir, cfg.LibraryID)
	if err != nil {
		return nil, Report{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, Report{}, fmt.Errorf("create cache directory: %w", err)
	}
	c := &Cache{cfg: cfg, path: path}

	reason := c.openExisting(ctx)
	if reason != "" {
		if err := c.create(ctx); err != nil {
			return nil, Report{}, err
		}
	}
	report, err := c.CatchUp(ctx)
	if err != nil {
		_ = c.Close()
		return nil, report, err
	}
	if reason != "" {
		report.Rebuilt, report.Reason = true, reason
	}
	return c, report, nil
}

func (cfg Config) validate() error {
	if cfg.BaseDir == "" || cfg.Source == nil {
		return errors.New("cache: BaseDir and Source are required")
	}
	if cfg.Library != "" {
		if err := eventlog.CheckOutsideLibrary(cfg.Library, cfg.BaseDir); err != nil {
			return err
		}
	}
	seen := map[string]bool{coreComponent: true}
	for _, p := range cfg.Projectors {
		name := p.Name()
		switch {
		case !projectorName.MatchString(name):
			return fmt.Errorf("cache: invalid projector name %q", name)
		case seen[name]:
			return fmt.Errorf("cache: duplicate or reserved projector name %q", name)
		case p.Version() < 1:
			return fmt.Errorf("cache: projector %q has version %d", name, p.Version())
		}
		seen[name] = true
	}
	return nil
}

// expectedVersions is the schema version table this code writes.
func (c *Cache) expectedVersions() map[string]int {
	want := map[string]int{coreComponent: SchemaVersion}
	for _, p := range c.cfg.Projectors {
		want[p.Name()] = p.Version()
	}
	return want
}

// openExisting opens the cache file if it is usable and returns "", or
// returns why it must be rebuilt (leaving c.db nil).
func (c *Cache) openExisting(ctx context.Context) string {
	if _, err := os.Stat(c.path); errors.Is(err, fs.ErrNotExist) {
		return "cache missing"
	}
	db, err := openDB(c.path)
	if err != nil {
		return "cache unreadable: " + err.Error()
	}
	if reason := checkDB(ctx, db, c.expectedVersions()); reason != "" {
		_ = db.Close()
		return reason
	}
	c.db = db
	return ""
}

func checkDB(ctx context.Context, db *sql.DB, want map[string]int) string {
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return "cache corrupt: " + err.Error()
	}
	if result != "ok" {
		return "cache corrupt: " + result
	}
	rows, err := db.QueryContext(ctx, "SELECT component, version FROM schema_version")
	if err != nil {
		return "cache corrupt: " + err.Error()
	}
	defer func() { _ = rows.Close() }()
	got := map[string]int{}
	for rows.Next() {
		var (
			component string
			version   int
		)
		if err := rows.Scan(&component, &version); err != nil {
			return "cache corrupt: " + err.Error()
		}
		got[component] = version
	}
	if err := rows.Err(); err != nil {
		return "cache corrupt: " + err.Error()
	}
	if len(got) != len(want) {
		return "schema version changed"
	}
	for component, version := range want {
		if got[component] != version {
			return "schema version changed"
		}
	}
	return ""
}

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	// One connection: writes are serialized anyway, and it keeps transactions
	// and pragmas simple.
	db.SetMaxOpenConns(1)
	return db, nil
}

// create deletes any cache file and creates an empty one at the current schema.
func (c *Cache) create(ctx context.Context) error {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := os.Remove(c.path + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove old cache: %w", err)
		}
	}
	db, err := openDB(c.path)
	if err != nil {
		return fmt.Errorf("create cache: %w", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("create cache: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := c.migrate(ctx, tx); err != nil {
		_ = db.Close()
		return err
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return fmt.Errorf("create cache: %w", err)
	}
	c.db = db
	return nil
}

const coreSchema = `
CREATE TABLE schema_version (
	component TEXT PRIMARY KEY,
	version   INTEGER NOT NULL
);
CREATE TABLE log_position (
	device      TEXT NOT NULL,
	file        TEXT NOT NULL,
	byte_offset INTEGER NOT NULL,
	PRIMARY KEY (device, file)
);
CREATE TABLE log_watermark (
	id          INTEGER PRIMARY KEY CHECK (id = 1),
	at_unix_ns  INTEGER NOT NULL,
	device      TEXT NOT NULL,
	seq         INTEGER NOT NULL
);`

// migrate creates every table on an empty database and records versions.
func (c *Cache) migrate(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, coreSchema); err != nil {
		return fmt.Errorf("create cache schema: %w", err)
	}
	for _, p := range c.cfg.Projectors {
		if err := p.Migrate(ctx, tx); err != nil {
			return fmt.Errorf("migrate projector %s: %w", p.Name(), err)
		}
	}
	for component, version := range c.expectedVersions() {
		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_version (component, version) VALUES (?, ?)", component, version); err != nil {
			return fmt.Errorf("record schema version: %w", err)
		}
	}
	return nil
}

// DB returns the database for read queries by projections' owners. Writes
// belong in projectors.
func (c *Cache) DB() *sql.DB { return c.db }

// Path returns the cache file's path.
func (c *Cache) Path() string { return c.path }

// Close closes the database.
func (c *Cache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.db == nil {
		return nil
	}
	err := c.db.Close()
	c.db = nil
	return err
}

// CatchUp reads the events written since the last catch-up and applies them.
//
// If any new event sorts before an event already applied (a device that was
// offline synced older events, or another device's clock lags), applying it
// on top would give a different state than replaying the log in order. The
// cache then rebuilds from scratch instead, so the state always equals a full
// replay of the merged log.
func (c *Cache) CatchUp(ctx context.Context) (Report, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.db == nil {
		return Report{}, errors.New("cache: closed")
	}
	from, watermark, err := c.loadProgress(ctx)
	if err != nil {
		return Report{}, err
	}
	batch, err := c.cfg.Source.ReadSince(from)
	if err != nil {
		return Report{}, fmt.Errorf("read event log: %w", err)
	}
	if len(batch.Events) > 0 && watermark != nil && eventlog.Compare(batch.Events[0], *watermark) <= 0 {
		return c.rebuild(ctx, "events arrived out of order")
	}
	return c.applyBatch(ctx, batch, false)
}

// Rebuild drops every table and replays the whole log, in one transaction:
// if it fails, the previous state is kept.
func (c *Cache) Rebuild(ctx context.Context) (Report, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.db == nil {
		return Report{}, errors.New("cache: closed")
	}
	return c.rebuild(ctx, "rebuild requested")
}

func (c *Cache) rebuild(ctx context.Context, reason string) (Report, error) {
	batch, err := c.cfg.Source.ReadSince(nil)
	if err != nil {
		return Report{}, fmt.Errorf("read event log: %w", err)
	}
	report, err := c.applyBatch(ctx, batch, true)
	report.Rebuilt, report.Reason = true, reason
	return report, err
}

// applyBatch applies a batch in one transaction, first dropping and
// recreating every table when reset is true.
func (c *Cache) applyBatch(ctx context.Context, batch eventlog.Batch, reset bool) (Report, error) {
	report := Report{Problems: batch.Problems}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return report, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if reset {
		if err := dropAll(ctx, tx); err != nil {
			return report, err
		}
		if err := c.migrate(ctx, tx); err != nil {
			return report, err
		}
	}
	for _, e := range batch.Events {
		skipped, err := c.applyEvent(ctx, tx, e)
		if err != nil {
			return report, err
		}
		report.Skipped = append(report.Skipped, skipped...)
		report.Applied++
	}
	if err := saveProgress(ctx, tx, batch); err != nil {
		return report, err
	}
	if err := tx.Commit(); err != nil {
		return report, fmt.Errorf("commit: %w", err)
	}
	return report, nil
}

// applyEvent applies e to every projector, each inside a savepoint so a
// skipped event leaves no partial writes behind.
func (c *Cache) applyEvent(ctx context.Context, tx *sql.Tx, e eventlog.Event) ([]Skipped, error) {
	var skipped []Skipped
	for _, p := range c.cfg.Projectors {
		if _, err := tx.ExecContext(ctx, "SAVEPOINT apply_event"); err != nil {
			return nil, fmt.Errorf("savepoint: %w", err)
		}
		err := p.Apply(ctx, tx, e)
		if err != nil && !errors.Is(err, ErrSkipEvent) && !errors.Is(err, eventlog.ErrMalformedPayload) {
			return nil, fmt.Errorf("projector %s, event %s: %w", p.Name(), e.ID, err)
		}
		if err != nil {
			skipped = append(skipped, Skipped{EventID: e.ID, Projector: p.Name(), Err: err})
			if _, err := tx.ExecContext(ctx, "ROLLBACK TO apply_event"); err != nil {
				return nil, fmt.Errorf("rollback to savepoint: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, "RELEASE apply_event"); err != nil {
			return nil, fmt.Errorf("release savepoint: %w", err)
		}
	}
	return skipped, nil
}

func dropAll(ctx context.Context, tx *sql.Tx) error {
	stmts, err := dropStatements(ctx, tx)
	if err != nil {
		return fmt.Errorf("list tables: %w", err)
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("drop: %w", err)
		}
	}
	return nil
}

// dropStatements lists a DROP for every view and table, views first.
func dropStatements(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT type, name FROM sqlite_master
		WHERE type IN ('view', 'table') AND name NOT LIKE 'sqlite_%'
		ORDER BY type DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var stmts []string
	for rows.Next() {
		var typ, name string
		if err := rows.Scan(&typ, &name); err != nil {
			return nil, err
		}
		stmts = append(stmts, "DROP "+strings.ToUpper(typ)+" "+quoteIdent(name))
	}
	return stmts, rows.Err()
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// loadProgress returns the consumed positions and the last applied event.
func (c *Cache) loadProgress(ctx context.Context) (eventlog.Positions, *eventlog.Event, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT device, file, byte_offset FROM log_position")
	if err != nil {
		return nil, nil, fmt.Errorf("load positions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	pos := eventlog.Positions{}
	for rows.Next() {
		var (
			device, file string
			offset       int64
		)
		if err := rows.Scan(&device, &file, &offset); err != nil {
			return nil, nil, fmt.Errorf("load positions: %w", err)
		}
		if pos[device] == nil {
			pos[device] = map[string]int64{}
		}
		pos[device][file] = offset
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("load positions: %w", err)
	}

	var (
		atNS int64
		e    eventlog.Event
	)
	err = c.db.QueryRowContext(ctx, "SELECT at_unix_ns, device, seq FROM log_watermark WHERE id = 1").Scan(&atNS, &e.Device, &e.Seq)
	if errors.Is(err, sql.ErrNoRows) {
		return pos, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load watermark: %w", err)
	}
	e.At = time.Unix(0, atNS).UTC()
	return pos, &e, nil
}

func saveProgress(ctx context.Context, tx *sql.Tx, batch eventlog.Batch) error {
	for device, files := range batch.Next {
		for file, offset := range files {
			_, err := tx.ExecContext(ctx, `INSERT INTO log_position (device, file, byte_offset) VALUES (?, ?, ?)
				ON CONFLICT (device, file) DO UPDATE SET byte_offset = excluded.byte_offset`, device, file, offset)
			if err != nil {
				return fmt.Errorf("save position: %w", err)
			}
		}
	}
	if len(batch.Events) == 0 {
		return nil
	}
	last := batch.Events[len(batch.Events)-1]
	_, err := tx.ExecContext(ctx, `INSERT INTO log_watermark (id, at_unix_ns, device, seq) VALUES (1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET at_unix_ns = excluded.at_unix_ns, device = excluded.device, seq = excluded.seq`,
		last.At.UnixNano(), last.Device, last.Seq)
	if err != nil {
		return fmt.Errorf("save watermark: %w", err)
	}
	return nil
}
