package llm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// DefaultDailyBudget is the daily token Budget when the user sets none:
// enough to extract Claims from a few hundred short Notes with a small model.
const DefaultDailyBudget = 200_000

// Ledger stores the tokens spent per day on this machine.
type Ledger interface {
	// Spent returns the tokens recorded for day ("2006-01-02").
	Spent(day string) (int, error)
	// Add records tokens for day.
	Add(day string, tokens int) error
}

// Budget is the daily token limit of this machine. Once the tokens spent
// today reach Limit, Check fails with KindBudget until the next day.
type Budget struct {
	Ledger Ledger
	// Limit is the daily token limit; 0 or less means DefaultDailyBudget.
	Limit int
	// Now gives the local time, which decides the day.
	Now func() time.Time
}

func (b Budget) day() string {
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	return now().Format(time.DateOnly)
}

func (b Budget) limit() int {
	if b.Limit <= 0 {
		return DefaultDailyBudget
	}
	return b.Limit
}

// Status returns the tokens spent today and the limit.
func (b Budget) Status() (spent, limit int, err error) {
	spent, err = b.Ledger.Spent(b.day())
	return spent, b.limit(), err
}

// Check fails with KindBudget when today's Budget is spent.
func (b Budget) Check() error {
	spent, limit, err := b.Status()
	if err != nil {
		return fmt.Errorf("read token usage: %w", err)
	}
	if spent >= limit {
		return &Error{Kind: KindBudget, Message: fmt.Sprintf("%d de %d tokens usados hoje", spent, limit), Code: CodeBudgetSpent, Args: []any{"spent", spent, "limit", limit}}
	}
	return nil
}

// Record adds the tokens of one call to today.
func (b Budget) Record(u Usage) error {
	tokens := u.Total
	if tokens == 0 {
		tokens = u.Input + u.Output
	}
	if tokens <= 0 {
		return nil
	}
	return b.Ledger.Add(b.day(), tokens)
}

// MemoryLedger is a Ledger in memory, for tests.
type MemoryLedger struct {
	mu   sync.Mutex
	days map[string]int
}

// Spent implements Ledger.
func (m *MemoryLedger) Spent(day string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.days[day], nil
}

// Add implements Ledger.
func (m *MemoryLedger) Add(day string, tokens int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.days == nil {
		m.days = map[string]int{}
	}
	m.days[day] += tokens
	return nil
}

// FileLedger is a Ledger in a JSON file of this machine (never inside the
// Library: usage is per machine). It keeps the last ledgerDays days.
type FileLedger struct {
	Path string
	mu   sync.Mutex
}

const ledgerDays = 31

type ledgerFile struct {
	Days map[string]int `json:"days"`
}

// Spent implements Ledger.
func (f *FileLedger) Spent(day string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, err := f.load()
	return l.Days[day], err
}

// Add implements Ledger.
func (f *FileLedger) Add(day string, tokens int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, err := f.load()
	if err != nil {
		return err
	}
	l.Days[day] += tokens
	if len(l.Days) > ledgerDays {
		// Day strings sort chronologically; drop the oldest.
		days := slices.Sorted(maps.Keys(l.Days))
		for _, d := range days[:len(days)-ledgerDays] {
			delete(l.Days, d)
		}
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o750); err != nil {
		return fmt.Errorf("create usage directory: %w", err)
	}
	tmp := f.Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write usage: %w", err)
	}
	return os.Rename(tmp, f.Path)
}

func (f *FileLedger) load() (ledgerFile, error) {
	l := ledgerFile{Days: map[string]int{}}
	data, err := os.ReadFile(filepath.Clean(f.Path))
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return l, fmt.Errorf("read usage: %w", err)
	}
	if err := json.Unmarshal(data, &l); err != nil {
		// A damaged usage file must not block generation forever; start over.
		return ledgerFile{Days: map[string]int{}}, nil
	}
	if l.Days == nil {
		l.Days = map[string]int{}
	}
	return l, nil
}
