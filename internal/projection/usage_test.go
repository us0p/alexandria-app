package projection_test

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/usage"
)

const usageOtherDevice = "0194b3a0-0000-7000-8000-0000000000d2"

func usageCall(at, model, purpose string, in, out int, price *usage.Price) usage.Call {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}
	return usage.Call{Provider: "p", Model: model, Purpose: purpose, InputTokens: in, OutputTokens: out, TotalTokens: in + out, At: t, Price: price}
}

// usageHarness has this device's events appended through the log and
// another device's written into its own file, as a sync would bring them.
func usageHarness(t *testing.T, loc *time.Location, mine, theirs []usage.Call) *cache.Cache {
	t.Helper()
	lib := t.TempDir()
	dir := filepath.Join(eventlog.EventsDir(lib), usageOtherDevice)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	var lines []byte
	for i, c := range theirs {
		data, _ := json.Marshal(c)
		line, _ := json.Marshal(eventlog.Event{
			ID: fmt.Sprintf("0194b3a0-0000-7000-8000-%012d", i+1), Device: usageOtherDevice, Seq: uint64(i + 1),
			At: c.At, Type: usage.CalledKind.Type(), V: 1, Data: data,
		})
		lines = append(lines, append(line, '\n')...)
	}
	if len(lines) > 0 {
		if err := os.WriteFile(filepath.Join(dir, "2026-11.jsonl"), lines, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log, err := eventlog.Open(eventlog.Config{Library: lib, ConfigDir: t.TempDir(), Clock: &stepClock{t: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	for _, c := range mine {
		d, err := usage.CalledKind.Draft(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := log.Append(d); err != nil {
			t.Fatal(err)
		}
	}
	c, _, err := cache.Open(t.Context(), cache.Config{
		BaseDir: t.TempDir(), Library: lib, LibraryID: log.LibraryID(), Source: log,
		Projectors: []cache.Projector{projection.Usage{Location: loc}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

func TestUsageProjection(t *testing.T) {
	price := &usage.Price{USDPerInputToken: 1e-6, USDPerOutputToken: 3e-6, Source: "t"}
	estimate := &usage.Price{USDPerInputToken: 1e-6, USDPerOutputToken: 1e-6, Estimate: true}
	mine := []usage.Call{
		usageCall("2026-11-30T10:00:00Z", "m1", "claim_extraction", 100, 50, price),
		usageCall("2026-11-30T11:00:00Z", "m1", "question_generation", 200, 100, price),
		usageCall("2026-11-30T23:30:00Z", "m2", "claim_extraction", 10, 10, nil),
		usageCall("2026-12-01T00:30:00Z", "m1", "correction", 40, 10, price),
	}
	theirs := []usage.Call{
		usageCall("2026-11-30T12:00:00Z", "m2", "claim_extraction", 1000, 0, estimate),
		usageCall("2026-11-29T09:00:00Z", "m1", "link_inference", 5, 5, nil),
		usageCall("2026-12-01T08:00:00Z", "m3", "future_purpose", 7, 3, nil),
	}
	utc := time.UTC
	sp, _ := time.LoadLocation("America/Sao_Paulo")

	tests := []struct {
		name      string
		loc       *time.Location
		period    string
		month     bool
		calls     int
		tokens    int
		unpriced  int
		estimated int
		byPurpose map[string]int
		byModel   map[string]int
	}{
		{
			name: "a day sums both devices", loc: utc, period: "2026-11-30", calls: 4, tokens: 150 + 300 + 20 + 1000, unpriced: 1, estimated: 1,
			byPurpose: map[string]int{"claim_extraction": 1170, "question_generation": 300},
			byModel:   map[string]int{"m1": 450, "m2": 1020},
		},
		{
			name: "a month boundary splits at midnight", loc: utc, period: "2026-12-01", calls: 2, tokens: 50 + 10, unpriced: 1,
			byPurpose: map[string]int{"correction": 50, "future_purpose": 10},
			byModel:   map[string]int{"m1": 50, "m3": 10},
		},
		{
			name: "the month covers the whole month", loc: utc, period: "2026-11", month: true, calls: 5, tokens: 1470 + 10, unpriced: 2, estimated: 1,
			byPurpose: map[string]int{"claim_extraction": 1170, "question_generation": 300, "link_inference": 10},
			byModel:   map[string]int{"m1": 460, "m2": 1020},
		},
		{
			name: "local zone moves calls across the boundary", loc: sp, period: "2026-11-30", calls: 5, tokens: 1520, unpriced: 1, estimated: 1,
		},
		{name: "an empty day", loc: utc, period: "2026-10-01", byPurpose: map[string]int{}, byModel: map[string]int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := usageHarness(t, tt.loc, mine, theirs).DB()
			get := projection.UsageDay
			if tt.month {
				get = projection.UsageMonth
			}
			s, err := get(t.Context(), db, tt.period)
			if err != nil {
				t.Fatal(err)
			}
			if s.Calls != tt.calls || s.Tokens != tt.tokens || s.Unpriced != tt.unpriced || s.Estimated != tt.estimated {
				t.Errorf("totals = %+v, want calls %d tokens %d unpriced %d estimated %d", s.UsageTotals, tt.calls, tt.tokens, tt.unpriced, tt.estimated)
			}
			if tt.name == "a day sums both devices" {
				// m1 priced: (100+150*... ) computed below.
				want := 100*1e-6 + 50*3e-6 + 200*1e-6 + 100*3e-6 + 1000*1e-6
				if !near(s.CostUSD, want) {
					t.Errorf("cost = %v, want %v", s.CostUSD, want)
				}
			}
			if tt.byPurpose != nil {
				if got := keyed(s.ByPurpose); fmt.Sprint(got) != fmt.Sprint(tt.byPurpose) {
					t.Errorf("by purpose = %v, want %v", got, tt.byPurpose)
				}
				if got := keyed(s.ByModel); fmt.Sprint(got) != fmt.Sprint(tt.byModel) {
					t.Errorf("by model = %v, want %v", got, tt.byModel)
				}
			}
		})
	}
}

func keyed(gs []projection.UsageGroup) map[string]int {
	m := map[string]int{}
	for _, g := range gs {
		m[g.Key] = g.Tokens
	}
	return m
}

func TestUsageGroupsAreSortedAndDaysListed(t *testing.T) {
	mine := []usage.Call{
		usageCall("2026-11-02T10:00:00Z", "small", "a", 1, 1, nil),
		usageCall("2026-11-01T10:00:00Z", "big", "b", 50, 50, nil),
		usageCall("2026-11-02T11:00:00Z", "big", "b", 50, 50, nil),
	}
	db := usageHarness(t, time.UTC, mine, nil).DB()
	s, err := projection.UsageMonth(t.Context(), db, "2026-11")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ByModel) != 2 || s.ByModel[0].Key != "big" || s.ByModel[0].Tokens != 200 || s.ByPurpose[0].Key != "b" {
		t.Errorf("by model = %+v", s.ByModel)
	}
	days, err := projection.UsageDays(t.Context(), db, "2026-11")
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0].Period != "2026-11-01" || days[0].Tokens != 100 || days[1].Period != "2026-11-02" || days[1].Calls != 2 || days[1].Tokens != 102 {
		t.Errorf("days = %+v", days)
	}
	none, err := projection.UsageDays(t.Context(), db, "2026-10")
	if err != nil || len(none) != 0 {
		t.Errorf("empty month = %+v, %v", none, err)
	}
}

// usageTables are the tables of projection.Usage.
var usageTables = []string{"usage_calls"}
