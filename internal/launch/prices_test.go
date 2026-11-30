package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/pricing"
	"github.com/us0p/alexandria-app/internal/settings"
	"github.com/us0p/alexandria-app/internal/usage"
	"github.com/us0p/alexandria-app/internal/web"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// fakeFeeds answers from memory, like pricing.Service, and records the model
// it was asked about.
type fakeFeeds struct {
	price     pricing.ModelPrice
	status    pricing.PriceStatus
	avail     pricing.Availability
	asked     []pricing.ModelRef
	refreshed int
}

func (f *fakeFeeds) PriceAt(ref pricing.ModelRef, _ time.Time) (pricing.ModelPrice, pricing.PriceStatus) {
	f.asked = append(f.asked, ref)
	return f.price, f.status
}

func (f *fakeFeeds) Current(ref pricing.ModelRef) (pricing.ModelPrice, pricing.PriceStatus) {
	return f.PriceAt(ref, time.Time{})
}
func (f *fakeFeeds) Status() pricing.Availability { return f.avail }
func (f *fakeFeeds) RateOn(time.Time) (pricing.Rate, bool) {
	return pricing.Rate{BRLPerUSD: 5, Day: "2026-11-27"}, true
}
func (f *fakeFeeds) RefreshAsync() { f.refreshed++ }

func at(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, time.Local) }

func TestPriceSourcePriceFor(t *testing.T) {
	gemini := settings.Settings{Provider: settings.ProviderGemini}
	ollama := settings.Settings{Provider: settings.ProviderOpenAI, BaseURL: "http://localhost:11434/v1"}
	known := pricing.ModelPrice{InputPerToken: 3e-7, OutputPerToken: 2.5e-6, ObservedAt: at(20, 9)}
	tests := []struct {
		name         string
		st           settings.Settings
		loadErr      error
		provider     string
		model        string
		status       pricing.PriceStatus
		lastSuccess  time.Time
		wantOK       bool
		wantSource   string
		wantEstimate bool
		wantZero     bool
		wantRef      pricing.ModelRef
	}{
		{
			name: "priced by the catalog", st: gemini, provider: "gemini", model: "gemini-2.5-flash", status: pricing.PriceOK,
			lastSuccess: at(30, 8), wantOK: true, wantSource: "openrouter",
			wantRef: pricing.ModelRef{Provider: "gemini", Model: "gemini-2.5-flash"},
		},
		{
			name: "local model is free", st: ollama, provider: "openai", model: "llama3.2", status: pricing.PriceLocal,
			wantOK: true, wantSource: "local", wantZero: true,
			wantRef: pricing.ModelRef{Provider: "openai", Model: "llama3.2", BaseURL: "http://localhost:11434/v1"},
		},
		{
			name: "model missing from the catalog", st: gemini, provider: "gemini", model: "gemini-9", status: pricing.PriceUnavailable, wantOK: false,
			wantRef: pricing.ModelRef{Provider: "gemini", Model: "gemini-9"},
		},
		{
			name: "the feed has not answered today: estimate", st: gemini, provider: "gemini", model: "m", status: pricing.PriceOK,
			lastSuccess: at(27, 8), wantOK: true, wantSource: "openrouter", wantEstimate: true,
			wantRef: pricing.ModelRef{Provider: "gemini", Model: "m"},
		},
		{
			name: "the feed never answered but a price was observed", st: gemini, provider: "gemini", model: "m", status: pricing.PriceOK,
			wantOK: true, wantSource: "openrouter", wantEstimate: true,
			wantRef: pricing.ModelRef{Provider: "gemini", Model: "m"},
		},
		{
			name: "settings unreadable: the call's own provider and model", loadErr: errors.New("boom"), provider: "gemini", model: "m", status: pricing.PriceOK,
			lastSuccess: at(30, 8), wantOK: true, wantSource: "openrouter",
			wantRef: pricing.ModelRef{Provider: "gemini", Model: "m"},
		},
		{
			name: "empty model falls back to the settings", st: ollama, provider: "openai", status: pricing.PriceLocal, wantOK: true, wantSource: "local", wantZero: true,
			wantRef: pricing.ModelRef{Provider: "openai", BaseURL: "http://localhost:11434/v1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			feeds := &fakeFeeds{price: known, status: tt.status}
			feeds.avail.Prices.LastSuccess = tt.lastSuccess
			src := priceSource{feeds: feeds, settings: func() (settings.Settings, error) { return tt.st, tt.loadErr }}
			got, ok := src.PriceFor(t.Context(), tt.provider, tt.model, at(30, 12))
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if len(feeds.asked) != 1 || feeds.asked[0] != tt.wantRef {
				t.Errorf("asked %+v, want %+v", feeds.asked, tt.wantRef)
			}
			if !ok {
				return
			}
			if got.Source != tt.wantSource || got.Estimate != tt.wantEstimate {
				t.Errorf("price = %+v, want source %q estimate %v", got, tt.wantSource, tt.wantEstimate)
			}
			if tt.wantZero != (got.USDPerInputToken == 0 && got.USDPerOutputToken == 0) {
				t.Errorf("price = %+v, zero = %v", got, tt.wantZero)
			}
			if !tt.wantZero && (got.USDPerInputToken != known.InputPerToken || got.USDPerOutputToken != known.OutputPerToken) {
				t.Errorf("price = %+v, want the catalog's", got)
			}
		})
	}
}

// TestRecorderStampsThePriceOfTheFeeds wires the adapter into the usage
// Recorder the way the workspace does.
func TestRecorderStampsThePriceOfTheFeeds(t *testing.T) {
	feeds := &fakeFeeds{price: pricing.ModelPrice{InputPerToken: 1e-6, OutputPerToken: 4e-6}, status: pricing.PriceOK}
	feeds.avail.Prices.LastSuccess = time.Now()
	var drafts []eventlog.Draft
	rec := usage.Recorder{
		Prices: priceSource{feeds: feeds, settings: func() (settings.Settings, error) { return settings.Defaults(), nil }},
		Append: func(_ context.Context, d eventlog.Draft) error { drafts = append(drafts, d); return nil },
	}
	resp := llm.Response{Provider: "gemini", Model: "gemini-2.5-flash", Usage: llm.Usage{Input: 100, Output: 50}}
	if err := rec.Record(t.Context(), llm.Request{Purpose: llm.PurposeCorrection}, resp); err != nil {
		t.Fatal(err)
	}
	var call usage.Call
	if len(drafts) != 1 || json.Unmarshal(drafts[0].Data, &call) != nil || call.Price == nil || call.Price.USDPerInputToken != 1e-6 || call.Price.Estimate {
		t.Errorf("the usage event carries no price: %+v", drafts)
	}
}

func TestWirePrices(t *testing.T) {
	store := &settings.Store{ConfigDir: t.TempDir()}
	var cfg workspace.Config
	wirePrices(&cfg, store, nil)
	if cfg.Prices != nil {
		t.Error("without feeds calls must stay unpriced")
	}
	wirePrices(&cfg, store, &fakeFeeds{})
	if cfg.Prices == nil {
		t.Error("feeds given, but the Library would not price its calls")
	}
}

func postRetry(t *testing.T, h http.Handler) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/settings/usage/retry", http.NoBody)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// TestNewServerHandsTheFeedsToSettings builds the whole stack with a fake
// feed service: offline, no network.
func TestNewServerHandsTheFeedsToSettings(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("---\nid: a\ntags: [x]\n---\n# Alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	feeds := &fakeFeeds{status: pricing.PriceOK, price: pricing.ModelPrice{InputPerToken: 3e-7, OutputPerToken: 2.5e-6}}
	feeds.avail.Prices.State = pricing.Failed
	var logs bytes.Buffer
	c := Config{Library: dir, ConfigDir: t.TempDir(), CacheDir: t.TempDir()}
	srv, err := NewServer(testLog(&logs), c, web.Options{Prices: feeds})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	body := get(t, srv, "/settings")
	for _, want := range []string{"Consumo de IA", "✕ OpenRouter indisponível", "Tentar de novo"} {
		if !strings.Contains(body, want) {
			t.Errorf("settings is missing %q", want)
		}
	}
	rec := postRetry(t, srv)
	if rec != http.StatusOK || feeds.refreshed != 1 {
		t.Errorf("retry status %d, refreshed %d", rec, feeds.refreshed)
	}
}
