package pricing

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseCatalog(t *testing.T) {
	tests := []struct {
		name string
		json string
		id   string
		want Price
		err  bool
	}{
		{"strings", `{"data":[{"id":"a/b","pricing":{"prompt":"0.0000003","completion":"0.0000025"}}]}`, "a/b", Price{true, 0.0000003, 0.0000025}, false},
		{"free", `{"data":[{"id":"a/b","pricing":{"prompt":"0","completion":"0"}}]}`, "a/b", Price{true, 0, 0}, false},
		{"minus one", `{"data":[{"id":"a/b","pricing":{"prompt":"-1","completion":"-1"}}]}`, "a/b", Price{}, false},
		{"null", `{"data":[{"id":"a/b","pricing":{"prompt":null,"completion":"0.1"}}]}`, "a/b", Price{}, false},
		{"missing pricing", `{"data":[{"id":"a/b"}]}`, "a/b", Price{}, false},
		{"numbers", `{"data":[{"id":"a/b","pricing":{"prompt":1e-6,"completion":2e-6}}]}`, "a/b", Price{true, 1e-6, 2e-6}, false},
		{"garbage price", `{"data":[{"id":"a/b","pricing":{"prompt":"abc","completion":"1"}}]}`, "a/b", Price{}, false},
		{"empty", `{"data":[]}`, "", Price{}, true},
		{"not json", `<html>`, "", Price{}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCatalog(strings.NewReader(tc.json))
			if (err != nil) != tc.err {
				t.Fatalf("err = %v, want error %v", err, tc.err)
			}
			if tc.err {
				return
			}
			if got[tc.id] != tc.want {
				t.Errorf("price = %+v, want %+v", got[tc.id], tc.want)
			}
		})
	}
	got, _ := parseCatalog(strings.NewReader(`{"data":[{"id":"a/b"}]}`))
	if _, ok := got["x/y"]; ok {
		t.Error("a missing model must be absent")
	}
}

func TestIsLocal(t *testing.T) {
	tests := map[string]bool{
		"":                            false,
		"http://localhost:11434/v1":   true,
		"http://127.0.0.1:1234/v1":    true,
		"http://192.168.1.20:8080/v1": true,
		"http://10.0.0.5/v1":          true,
		"http://172.16.3.4/v1":        true,
		"http://100.100.1.1/v1":       true,
		"http://[::1]:11434/v1":       true,
		"http://ollama:11434/v1":      true,
		"http://box.local/v1":         true,
		"localhost:11434":             true,
		"https://api.openai.com/v1":   false,
		"https://openrouter.ai/api":   false,
		"http://8.8.8.8/v1":           false,
		"http://172.32.0.1/v1":        false,
	}
	for in, want := range tests {
		if got := IsLocal(in); got != want {
			t.Errorf("IsLocal(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestOpenRouterID(t *testing.T) {
	catalog := map[string]bool{
		"google/gemini-2.5-flash":              true,
		"google/gemini-2.5-flash-lite":         true,
		"openai/gpt-4o-mini":                   true,
		"openai/gpt-4o-mini-2024-07-18":        true,
		"openai/gpt-4o":                        true,
		"anthropic/claude-sonnet-4":            true,
		"google/gemini-2.5-pro-preview-05-06":  true,
		"google/gemini-3.5-flash-lite-preview": true,
	}
	exists := func(id string) bool { return catalog[id] }
	tests := []struct {
		name string
		ref  ModelRef
		want string
	}{
		{"gemini plain", ModelRef{Provider: "gemini", Model: "gemini-2.5-flash"}, "google/gemini-2.5-flash"},
		{"gemini models prefix", ModelRef{Provider: "gemini", Model: "models/gemini-2.5-flash"}, "google/gemini-2.5-flash"},
		{"gemini numbered", ModelRef{Provider: "gemini", Model: "gemini-2.5-flash-001"}, "google/gemini-2.5-flash"},
		{"gemini latest", ModelRef{Provider: "gemini", Model: "gemini-2.5-flash-latest"}, "google/gemini-2.5-flash"},
		{"gemini exact versioned wins", ModelRef{Provider: "gemini", Model: "gemini-2.5-pro-preview-05-06"}, "google/gemini-2.5-pro-preview-05-06"},
		{"gemini upper case", ModelRef{Provider: "gemini", Model: " Gemini-2.5-Flash "}, "google/gemini-2.5-flash"},
		{"gemini unknown", ModelRef{Provider: "gemini", Model: "gemini-9-ultra"}, ""},
		{"gemini not guessed from a neighbor", ModelRef{Provider: "gemini", Model: "gemini-3.5-flash-lite"}, ""},
		{"openai plain", ModelRef{Provider: "openai", Model: "gpt-4o-mini"}, "openai/gpt-4o-mini"},
		{"openai official base url", ModelRef{Provider: "openai", Model: "gpt-4o", BaseURL: "https://api.openai.com/v1"}, "openai/gpt-4o"},
		{"openai dated exact", ModelRef{Provider: "openai", Model: "gpt-4o-mini-2024-07-18"}, "openai/gpt-4o-mini-2024-07-18"},
		{"openai dated falls back", ModelRef{Provider: "openai", Model: "gpt-4o-2024-08-06"}, "openai/gpt-4o"},
		{"openai unknown", ModelRef{Provider: "openai", Model: "gpt-99"}, ""},
		{"openrouter endpoint", ModelRef{Provider: "openai", Model: "anthropic/claude-sonnet-4", BaseURL: "https://openrouter.ai/api/v1"}, "anthropic/claude-sonnet-4"},
		{"other host is not guessed", ModelRef{Provider: "openai", Model: "gpt-4o", BaseURL: "https://api.groq.com/openai/v1"}, ""},
		{"unknown provider", ModelRef{Provider: "x", Model: "gpt-4o"}, ""},
		{"empty model", ModelRef{Provider: "openai"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := OpenRouterID(tc.ref, exists); got != tc.want {
				t.Errorf("OpenRouterID = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParsePTAX(t *testing.T) {
	body := `{"value":[
	{"cotacaoCompra":5.0,"cotacaoVenda":5.01,"dataHoraCotacao":"2025-06-02 10:11:12.5"},
	{"cotacaoCompra":5.1,"cotacaoVenda":5.11,"dataHoraCotacao":"2025-06-02 13:03:00.0"},
	{"cotacaoCompra":5.2,"cotacaoVenda":5.21,"dataHoraCotacao":"2025-06-03 13:03:00.0"},
	{"cotacaoVenda":null,"dataHoraCotacao":"2025-06-04 13:03:00.0"},
	{"cotacaoVenda":5.3,"dataHoraCotacao":"bad"}]}`
	got, err := parsePTAX(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["2025-06-02"] != 5.11 || got["2025-06-03"] != 5.21 {
		t.Errorf("rates = %v", got)
	}
	if _, err := parsePTAX(strings.NewReader("nope")); err == nil {
		t.Error("expected an error for a body that is not JSON")
	}
}

func TestPTAXURL(t *testing.T) {
	from := time.Date(2025, 3, 7, 0, 0, 0, 0, time.UTC)
	to := time.Date(2025, 6, 5, 0, 0, 0, 0, time.UTC)
	want := "https://x/CotacaoDolarPeriodo(dataInicial=@dataInicial,dataFinalCotacao=@dataFinalCotacao)?@dataInicial='03-07-2025'&@dataFinalCotacao='06-05-2025'&$format=json"
	if got := ptaxURL("https://x/CotacaoDolarPeriodo", from, to); got != want {
		t.Errorf("url = %s, want %s", got, want)
	}
}

// --- service ---

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// feeds is a fake of both endpoints.
type feeds struct {
	mu       sync.Mutex
	catalog  string
	ptax     string
	down     bool
	catCalls atomic.Int32
	rateReqs []string
	srv      *httptest.Server
}

func newFeeds(t *testing.T) *feeds {
	f := &feeds{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/models"):
			f.catCalls.Add(1)
			_, _ = w.Write([]byte(f.catalog))
		case strings.HasPrefix(r.URL.Path, "/ptax"):
			f.rateReqs = append(f.rateReqs, r.URL.RawQuery)
			_, _ = w.Write([]byte(f.ptax))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *feeds) set(catalog, ptax string, down bool) {
	f.mu.Lock()
	f.catalog, f.ptax, f.down = catalog, ptax, down
	f.mu.Unlock()
}

func catalogJSON(prompt, completion string) string {
	return `{"data":[{"id":"google/gemini-2.5-flash","pricing":{"prompt":"` + prompt + `","completion":"` + completion + `"}},` +
		`{"id":"openai/unpriced","pricing":{"prompt":"-1","completion":"-1"}}]}`
}

const ptaxJSON = `{"value":[
{"cotacaoVenda":5.00,"dataHoraCotacao":"2025-06-05 13:03:00.0"},
{"cotacaoVenda":5.50,"dataHoraCotacao":"2025-06-06 13:03:00.0"}]}`

func newService(t *testing.T, f *feeds, dir string, clk *clock) *Service {
	t.Helper()
	s, err := New(Options{
		CacheDir: dir, CatalogURL: f.srv.URL + "/models", PTAXURL: f.srv.URL + "/ptax",
		Client: f.srv.Client(), Now: clk.Now, Tick: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s
}

var gemini = ModelRef{Provider: "gemini", Model: "gemini-2.5-flash"}

func day(d int) time.Time { return time.Date(2025, 6, d, 12, 0, 0, 0, time.UTC) }

func TestPriceAtAcrossAPriceChange(t *testing.T) {
	f := newFeeds(t)
	clk := &clock{t: day(1)}
	s := newService(t, f, t.TempDir(), clk)

	f.set(catalogJSON("0.000001", "0.000004"), ptaxJSON, false)
	s.Refresh() // observed on the 1st: $1
	clk.Set(day(6))
	f.set(catalogJSON("0.000002", "0.000008"), ptaxJSON, false)
	s.Refresh() // observed on the 6th: $2
	clk.Set(day(9))
	s.Refresh() // unchanged: no new observation

	tests := []struct {
		name   string
		at     time.Time
		want   float64
		status PriceStatus
	}{
		{"before any observation", day(1).Add(-time.Hour), 0, PriceUnavailable},
		{"on the 1st", day(1), 0.000001, PriceOK},
		{"on the 5th", day(5), 0.000001, PriceOK},
		{"the 6th at the fetch", day(6), 0.000002, PriceOK},
		{"on the 8th", day(8), 0.000002, PriceOK},
		{"in the future", day(20), 0.000002, PriceOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, st := s.PriceAt(gemini, tc.at)
			if st != tc.status || p.InputPerToken != tc.want {
				t.Errorf("PriceAt = %+v, %v; want %v, %v", p, st, tc.want, tc.status)
			}
		})
	}
	if n := len(s.data.Prices["google/gemini-2.5-flash"]); n != 2 {
		t.Errorf("observations = %d, want 2 (unchanged prices are not repeated)", n)
	}
	if p, st := s.Current(gemini); st != PriceOK || p.OutputPerToken != 0.000008 {
		t.Errorf("Current = %+v, %v", p, st)
	}
}

func TestPriceAtLocalAndUnavailable(t *testing.T) {
	f := newFeeds(t)
	f.set(catalogJSON("0.000001", "0.000004"), ptaxJSON, false)
	clk := &clock{t: day(1)}
	s := newService(t, f, t.TempDir(), clk)
	s.Refresh()

	if _, st := s.PriceAt(ModelRef{Provider: "openai", Model: "llama3", BaseURL: "http://localhost:11434/v1"}, day(2)); st != PriceLocal {
		t.Errorf("local status = %v", st)
	}
	if _, st := s.PriceAt(ModelRef{Provider: "gemini", Model: "gemini-9"}, day(2)); st != PriceUnavailable {
		t.Errorf("unknown model status = %v", st)
	}
	// Listed in the catalog but "-1": no price.
	if _, st := s.PriceAt(ModelRef{Provider: "openai", Model: "unpriced"}, day(2)); st != PriceUnavailable {
		t.Errorf("unpriced model status = %v", st)
	}
}

func TestRateAtWeekendFallback(t *testing.T) {
	f := newFeeds(t)
	// 2025-06-06 is a Friday; 07 and 08 are the weekend.
	f.set(catalogJSON("1", "1"), ptaxJSON, false)
	clk := &clock{t: day(9)}
	s := newService(t, f, t.TempDir(), clk)
	if _, _, ok := s.RateAt(day(5)); ok {
		t.Fatal("no rate before the first fetch")
	}
	s.Refresh()

	tests := []struct {
		name string
		at   time.Time
		want float64
		ok   bool
	}{
		{"before any rate", day(4), 0, false},
		{"thursday", day(5), 5.00, true},
		{"friday", day(6), 5.50, true},
		{"saturday uses friday", day(7), 5.50, true},
		{"sunday uses friday", day(8), 5.50, true},
		{"monday, not yet published", day(9), 5.50, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, at, ok := s.RateAt(tc.at)
			if ok != tc.ok || r != tc.want {
				t.Errorf("RateAt = %v, %v; want %v, %v", r, ok, tc.want, tc.ok)
			}
			if ok && !at.Equal(day(9)) {
				t.Errorf("fetchedAt = %v", at)
			}
		})
	}
	f.mu.Lock()
	q := f.rateReqs[0]
	f.mu.Unlock()
	if !strings.Contains(q, "@dataFinalCotacao='06-09-2025'") || !strings.Contains(q, "$format=json") {
		t.Errorf("PTAX query = %s", q)
	}
}

func TestRateOnReportsTheBulletinDay(t *testing.T) {
	f := newFeeds(t)
	f.set(catalogJSON("1", "1"), ptaxJSON, false)
	s := newService(t, f, t.TempDir(), &clock{t: day(9)})
	s.Refresh()
	r, ok := s.RateOn(day(8))
	if !ok || r.BRLPerUSD != 5.50 || r.Day != "2025-06-06" || !r.FetchedAt.Equal(day(9)) {
		t.Errorf("RateOn(sunday) = %+v, %v", r, ok)
	}
	if _, ok := s.RateOn(day(4)); ok {
		t.Error("a day before every bulletin has no rate")
	}
}

func TestOfflineKeepsTheCacheAndReportsFailure(t *testing.T) {
	f := newFeeds(t)
	dir := t.TempDir()
	clk := &clock{t: day(6)}
	s := newService(t, f, dir, clk)
	if got := s.Status(); got.Prices.State != NeverFetched || got.Rates.State != NeverFetched {
		t.Fatalf("fresh status = %+v", got)
	}
	f.set(catalogJSON("0.000001", "0.000004"), ptaxJSON, false)
	s.Refresh()
	if got := s.Status(); got.Prices.State != OK || got.Rates.State != OK || !got.Prices.LastSuccess.Equal(day(6)) {
		t.Fatalf("status after success = %+v", got)
	}

	// The next day the network is down.
	clk.Set(day(7))
	f.set("", "", true)
	s.Refresh()
	got := s.Status()
	for name, fs := range map[string]FeedStatus{"prices": got.Prices, "rates": got.Rates} {
		if fs.State != Failed || !strings.Contains(fs.Reason, "503") {
			t.Errorf("%s: status = %+v", name, fs)
		}
		if !fs.LastSuccess.Equal(day(6)) || !fs.LastAttempt.Equal(day(7)) {
			t.Errorf("%s: times = %v / %v", name, fs.LastSuccess, fs.LastAttempt)
		}
	}
	if p, st := s.PriceAt(gemini, day(7)); st != PriceOK || p.InputPerToken != 0.000001 {
		t.Errorf("cached price = %+v, %v", p, st)
	}
	if r, _, ok := s.RateAt(day(7)); !ok || r != 5.50 {
		t.Errorf("cached rate = %v, %v", r, ok)
	}

	// A restart while offline reads the cache and still never claims success.
	s2 := newService(t, f, dir, clk)
	if _, st := s2.PriceAt(gemini, day(7)); st != PriceOK {
		t.Errorf("price after restart = %v", st)
	}
	if got := s2.Status(); got.Prices.State != NeverFetched || !got.Prices.LastSuccess.Equal(day(6)) {
		t.Errorf("status after restart = %+v", got.Prices)
	}
	s2.Refresh()
	if got := s2.Status(); got.Prices.State != Failed {
		t.Errorf("status after offline refresh = %+v", got.Prices)
	}
}

func TestRefreshRecoversAfterFailure(t *testing.T) {
	f := newFeeds(t)
	f.set("", "", true)
	s := newService(t, f, t.TempDir(), &clock{t: day(6)})
	s.Refresh()
	if s.Status().Prices.State != Failed {
		t.Fatal("expected a failure")
	}
	f.set(catalogJSON("1", "1"), ptaxJSON, false)
	s.Refresh()
	if got := s.Status(); got.Prices.State != OK || got.Prices.Reason != "" || got.Rates.State != OK {
		t.Errorf("status = %+v", got)
	}
}

func TestMalformedBodiesFail(t *testing.T) {
	f := newFeeds(t)
	f.set("not json", `{"value":[]}`, false)
	s := newService(t, f, t.TempDir(), &clock{t: day(6)})
	s.Refresh()
	got := s.Status()
	if got.Prices.State != Failed || got.Rates.State != Failed {
		t.Errorf("status = %+v", got)
	}
}

func TestDamagedCacheIsIgnored(t *testing.T) {
	dir := t.TempDir()
	path := CachePath(dir)
	if err := os.MkdirAll(strings.TrimSuffix(path, "feeds.json"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{CacheDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, st := s.Current(gemini); st != PriceUnavailable {
		t.Errorf("status = %v", st)
	}
	if _, err := New(Options{}); err == nil {
		t.Error("CacheDir is required")
	}
}

func TestDateChangeRefresh(t *testing.T) {
	f := newFeeds(t)
	f.set(catalogJSON("1", "1"), ptaxJSON, false)
	clk := &clock{t: time.Date(2025, 6, 6, 23, 0, 0, 0, time.UTC)}
	s := newService(t, f, t.TempDir(), clk)

	s.Refresh()
	if n := f.catCalls.Load(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	// Same day, later: nothing to do.
	clk.Set(time.Date(2025, 6, 6, 23, 59, 0, 0, time.UTC))
	s.refreshIfDayChanged()
	if n := f.catCalls.Load(); n != 1 {
		t.Errorf("same-day check refetched: calls = %d", n)
	}
	// Midnight passes.
	clk.Set(time.Date(2025, 6, 7, 0, 1, 0, 0, time.UTC))
	s.refreshIfDayChanged()
	if n := f.catCalls.Load(); n != 2 {
		t.Errorf("new-day check: calls = %d, want 2", n)
	}
	s.refreshIfDayChanged()
	if n := f.catCalls.Load(); n != 2 {
		t.Errorf("a second check on the same new day refetched: calls = %d", n)
	}
}

func TestStartRefreshesInTheBackgroundAndStops(t *testing.T) {
	f := newFeeds(t)
	f.set(catalogJSON("1", "1"), ptaxJSON, false)
	clk := &clock{t: time.Date(2025, 6, 6, 23, 0, 0, 0, time.UTC)}
	s, err := New(Options{
		CacheDir: t.TempDir(), CatalogURL: f.srv.URL + "/models", PTAXURL: f.srv.URL + "/ptax",
		Client: f.srv.Client(), Now: clk.Now, Tick: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	s.Start()
	s.Start() // idempotent
	if time.Since(start) > time.Second {
		t.Error("Start blocked")
	}
	waitFor(t, func() bool { return s.Status().Prices.State == OK && s.Status().Rates.State == OK })

	clk.Set(time.Date(2025, 6, 7, 0, 5, 0, 0, time.UTC))
	waitFor(t, func() bool { return f.catCalls.Load() >= 2 })

	s.Stop()
	n := f.catCalls.Load()
	clk.Set(time.Date(2025, 6, 8, 0, 5, 0, 0, time.UTC))
	time.Sleep(30 * time.Millisecond)
	if f.catCalls.Load() != n {
		t.Error("the service kept fetching after Stop")
	}
}

func TestRefreshAsyncDoesNotBlock(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		http.Error(w, "late", http.StatusBadGateway)
	}))
	defer srv.Close()
	s, err := New(Options{CacheDir: t.TempDir(), CatalogURL: srv.URL, PTAXURL: srv.URL, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.RefreshAsync(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("RefreshAsync blocked")
	}
	close(release)
	s.Stop()
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}
