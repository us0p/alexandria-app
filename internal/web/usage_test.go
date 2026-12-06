package web

import (
	"context"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/pricing"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/settings"
)

// fakeFeeds is a PriceFeeds that never touches the network.
type fakeFeeds struct {
	mu        sync.Mutex
	avail     pricing.Availability
	price     pricing.ModelPrice
	status    pricing.PriceStatus
	rates     map[string]float64 // bulletin day -> BRL per USD
	fetched   time.Time
	refreshed int
}

func (f *fakeFeeds) Current(pricing.ModelRef) (pricing.ModelPrice, pricing.PriceStatus) {
	return f.price, f.status
}

func (f *fakeFeeds) PriceAt(pricing.ModelRef, time.Time) (pricing.ModelPrice, pricing.PriceStatus) {
	return f.price, f.status
}

func (f *fakeFeeds) RateOn(day time.Time) (pricing.Rate, bool) {
	key, best := day.Format(pricing.DayLayout), ""
	for d := range f.rates {
		if d <= key && d > best {
			best = d
		}
	}
	if best == "" {
		return pricing.Rate{}, false
	}
	return pricing.Rate{BRLPerUSD: f.rates[best], Day: best, FetchedAt: f.fetched}, true
}

func (f *fakeFeeds) Status() pricing.Availability { return f.avail }

func (f *fakeFeeds) RefreshAsync() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshed++
}

// usageWS is a workspace that reports the usage it was given.
type usageWS struct {
	*fakeWorkspace
	day, month projection.UsageSummary
	days       []projection.UsageSummary
}

func (u *usageWS) UsageDay(context.Context, string) (projection.UsageSummary, error) {
	return u.day, nil
}

func (u *usageWS) UsageMonth(context.Context, string) (projection.UsageSummary, error) {
	return u.month, nil
}

func (u *usageWS) UsageDays(context.Context, string) ([]projection.UsageSummary, error) {
	return u.days, nil
}

var usageNow = time.Date(2026, time.November, 30, 14, 12, 0, 0, time.UTC)

func daySummary(day string, usd float64) projection.UsageSummary {
	return projection.UsageSummary{Period: day, UsageTotals: projection.UsageTotals{CostUSD: usd, Calls: 1}}
}

// healthyFeeds is a Gemini setup whose feeds both answered 2 hours ago.
func healthyFeeds() *fakeFeeds {
	at := usageNow.Add(-2 * time.Hour)
	return &fakeFeeds{
		avail: pricing.Availability{
			Prices: pricing.FeedStatus{State: pricing.OK, LastSuccess: at, LastAttempt: at},
			Rates:  pricing.FeedStatus{State: pricing.OK, LastSuccess: at, LastAttempt: at},
		},
		price:   pricing.ModelPrice{InputPerToken: 0.30e-6, OutputPerToken: 2.50e-6, ObservedAt: at},
		status:  pricing.PriceOK,
		rates:   map[string]float64{"2026-11-27": 5.00, "2026-11-28": 6.00},
		fetched: at,
	}
}

func healthyUsage() *usageWS {
	return &usageWS{
		fakeWorkspace: &fakeWorkspace{},
		day:           projection.UsageSummary{Period: "2026-11-30", UsageTotals: projection.UsageTotals{CostUSD: 0.07, Tokens: 58_300}},
		month: projection.UsageSummary{
			Period:      "2026-11",
			UsageTotals: projection.UsageTotals{CostUSD: 2.07, Tokens: 1_310_000},
			ByPurpose: []projection.UsageGroup{
				{Key: llm.PurposeClaimExtraction, UsageTotals: projection.UsageTotals{CostUSD: 1.00}},
				{Key: llm.PurposeCorrection, UsageTotals: projection.UsageTotals{CostUSD: 1.07}},
				{Key: "from_the_future", UsageTotals: projection.UsageTotals{CostUSD: 0}},
			},
		},
		days: []projection.UsageSummary{daySummary("2026-11-27", 1), daySummary("2026-11-28", 1), daySummary("2026-11-30", 0.07)},
	}
}

// usageServer opens a Library on ws and returns the server.
func usageServer(t *testing.T, st settings.Settings, spent int, feeds *fakeFeeds, ws *usageWS) *Server {
	t.Helper()
	srv := newServerWith(t, Options{
		Settings:   &fakeSettings{st: st, spent: spent},
		Opener:     fakeOpener{"/lib": fixtureLibrary()}.open,
		Workspaces: func(context.Context, string) (Workspace, error) { return ws, nil },
		Prices:     feeds,
		Now:        func() time.Time { return usageNow },
	})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	return srv
}

func usageSettings() settings.Settings {
	st := settings.Defaults()
	st.DailyTokenBudget = 200_000
	return st
}

func TestUsageCardHealthy(t *testing.T) {
	srv := usageServer(t, usageSettings(), 62_000, healthyFeeds(), healthyUsage())
	body := do(t, srv, http.MethodGet, "/settings").Body.String()
	mustContain(t, body,
		"Consumo de IA", "todos os dispositivos",
		// Today: 0.07 USD at the 28/11 bulletin (6.00) = R$ 0,42.
		"R$ 0,42", "58,3 mil tokens", "31% do limite diário deste computador",
		`role="progressbar"`, `aria-valuenow="31"`,
		// Month: 1 USD at 5.00 + 1 at 6.00 + 0.07 at 6.00 = R$ 11,42.
		"Novembro", "R$ 11,42", "1,31 mi tokens", "média R$ 0,38/dia",
		"No mês, por uso", "Extrair Afirmações", "Corrigir respostas", "Outros",
		`role="img"`, "O dia mais caro foi o 28, com R$ 6,00", "c-usage__bar--today",
		"● OpenRouter disponível", "US$ 0,30 entrada", "US$ 2,50 saída por 1 mi tokens", "preço buscado às 12:12",
		"US$ 1 = R$ 6,00 · PTAX do Banco Central de 28/11 · atualizado há 2 h",
	)
	for _, absent := range []string{"Tentar de novo", "sem preço", "estimativa", "saldo", "Saldo", "não custa nada"} {
		if strings.Contains(body, absent) {
			t.Errorf("a healthy card shows %q", absent)
		}
	}
}

func TestUsageCardWithoutALibraryOrReaderIsHidden(t *testing.T) {
	fs := &fakeSettings{st: usageSettings()}
	body := do(t, newServerWith(t, Options{Settings: fs, Prices: healthyFeeds()}), http.MethodGet, "/settings").Body.String()
	if strings.Contains(body, "usage-card") {
		t.Error("no Library open, yet the card shows")
	}
	// A workspace that cannot report usage has no card either.
	ws := &workspaces{}
	srv := newServerWith(t, Options{Settings: fs, Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: ws.open, Prices: healthyFeeds()})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(do(t, srv, http.MethodGet, "/settings").Body.String(), "usage-card") {
		t.Error("a workspace without usage reads shows the card")
	}
}

func TestUsageCardPriceFeedDown(t *testing.T) {
	feeds := healthyFeeds()
	feeds.avail.Prices = pricing.FeedStatus{
		State: pricing.Failed, Reason: "timeout",
		LastSuccess: time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC),
		LastAttempt: time.Date(2026, 11, 30, 8, 12, 0, 0, time.UTC),
	}
	ws := healthyUsage()
	ws.month.Estimated = 3
	ws.month.Unpriced = 1
	body := do(t, usageServer(t, usageSettings(), 0, feeds, ws), http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "✕ OpenRouter indisponível", "A fonte de preços não respondeu às 08:12.",
		"último preço conhecido, de 27/11", "marcadas como estimativa",
		"Tentar de novo", `hx-post="/settings/usage/retry"`,
		"3 chamadas com preço estimado", "1 chamada sem preço")
	if strings.Contains(body, "● OpenRouter disponível") {
		t.Error("the feed is down but the chip says available")
	}
}

func TestUsageCardPriceFeedDownWithoutAKnownPrice(t *testing.T) {
	feeds := healthyFeeds()
	feeds.avail.Prices = pricing.FeedStatus{State: pricing.Failed, LastAttempt: usageNow}
	feeds.status = pricing.PriceUnavailable
	body := do(t, usageServer(t, usageSettings(), 0, feeds, healthyUsage()), http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "Ainda não há preço conhecido", "preço indisponível na OpenRouter", "Tentar de novo")
}

func TestUsageCardNeverFetchedPrices(t *testing.T) {
	feeds := healthyFeeds()
	feeds.avail.Prices = pricing.FeedStatus{State: pricing.NeverFetched}
	body := do(t, usageServer(t, usageSettings(), 0, feeds, healthyUsage()), http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "OpenRouter: buscando preços")
	if strings.Contains(body, "Tentar de novo") {
		t.Error("a feed still loading offers a retry")
	}
}

func TestUsageCardNoRateShowsDollars(t *testing.T) {
	feeds := healthyFeeds()
	feeds.rates = nil
	feeds.avail.Rates = pricing.FeedStatus{State: pricing.Failed, LastAttempt: usageNow}
	body := do(t, usageServer(t, usageSettings(), 0, feeds, healthyUsage()), http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "Não foi possível buscar a cotação do dólar", "US$ 0,07", "US$ 2,07", "Tentar de novo")
	if strings.Contains(body, "R$ ") {
		t.Error("no rate known, yet the card shows reais")
	}
}

func TestUsageCardCachedRateWhenTheFetchFailed(t *testing.T) {
	feeds := healthyFeeds()
	feeds.avail.Rates = pricing.FeedStatus{State: pricing.Failed, LastAttempt: usageNow}
	feeds.fetched = usageNow.Add(-50 * time.Hour)
	body := do(t, usageServer(t, usageSettings(), 0, feeds, healthyUsage()), http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "Não foi possível atualizar a cotação do dólar", "PTAX de 28/11, buscada há 2 d", "R$ 11,42", "Tentar de novo")
}

func TestUsageCardLocalModelCostsNothing(t *testing.T) {
	st := usageSettings()
	st.Provider, st.Model, st.BaseURL = settings.ProviderOpenAI, "llama3.2", "http://localhost:11434/v1"
	feeds := healthyFeeds()
	feeds.status = pricing.PriceLocal
	ws := healthyUsage()
	ws.day.CostUSD, ws.month.CostUSD = 0, 0
	ws.days = nil
	body := do(t, usageServer(t, st, 0, feeds, ws), http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "Modelo local: não custa nada", "R$ 0,00", "58,3 mil tokens")
	if strings.Contains(body, "OpenRouter") {
		t.Error("a local model is not looked up, yet the card names the price source")
	}
}

func TestUsageCardWithoutALimitHasNoMeter(t *testing.T) {
	st := usageSettings()
	st.DailyTokenBudget = 0
	body := do(t, usageServer(t, st, 10, healthyFeeds(), healthyUsage()), http.MethodGet, "/settings").Body.String()
	if strings.Contains(body, "progressbar") {
		t.Error("no daily limit, yet a meter shows")
	}
}

func TestUsageRetryAsksTheFeedsAgainAndReloads(t *testing.T) {
	feeds := healthyFeeds()
	feeds.avail.Prices = pricing.FeedStatus{State: pricing.Failed, LastAttempt: usageNow}
	srv := usageServer(t, usageSettings(), 0, feeds, healthyUsage())

	rec := post(t, srv, "/settings/usage/retry", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if feeds.refreshed != 1 {
		t.Errorf("RefreshAsync called %d times, want 1", feeds.refreshed)
	}
	body := rec.Body.String()
	mustContain(t, body, `id="usage-card"`, `hx-get="/settings/usage"`, "Buscando de novo…")
	if strings.Contains(body, "<html") {
		t.Error("the retry answers with the card only")
	}

	// The reload shows the outcome and does not fetch again.
	feeds.avail.Prices = pricing.FeedStatus{State: pricing.OK, LastSuccess: usageNow, LastAttempt: usageNow}
	rec = do(t, srv, http.MethodGet, "/settings/usage")
	mustContain(t, rec.Body.String(), "● OpenRouter disponível")
	if strings.Contains(rec.Body.String(), "hx-get") || feeds.refreshed != 1 {
		t.Error("the reloaded card polls or fetches again")
	}
}

func TestUsageRetryWithoutALibraryAnswersNoContent(t *testing.T) {
	feeds := healthyFeeds()
	srv := newServerWith(t, Options{Settings: &fakeSettings{st: usageSettings()}, Prices: feeds})
	if rec := post(t, srv, "/settings/usage/retry", nil); rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
}

func TestConvertMonthUsesEachDaysRate(t *testing.T) {
	rates := map[string]float64{"2026-11-02": 5.0, "2026-11-04": 6.0}
	rate := func(d time.Time) (float64, bool) {
		best := ""
		for k := range rates {
			if k <= d.Format(pricing.DayLayout) && k > best {
				best = k
			}
		}
		return rates[best], best != ""
	}
	tests := []struct {
		name    string
		days    []projection.UsageSummary
		wantBRL float64
		wantUSD float64
		wantOK  bool
	}{
		{"none", nil, 0, 0, true},
		{"rate change", []projection.UsageSummary{daySummary("2026-11-02", 1), daySummary("2026-11-04", 1)}, 11, 2, true},
		{"weekend uses the previous bulletin", []projection.UsageSummary{daySummary("2026-11-03", 2)}, 10, 2, true},
		{"a free day needs no rate", []projection.UsageSummary{daySummary("2026-11-01", 0), daySummary("2026-11-04", 1)}, 6, 1, true},
		{"a day before every rate", []projection.UsageSummary{daySummary("2026-11-01", 1), daySummary("2026-11-04", 1)}, 6, 2, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convertMonth(tt.days, time.UTC, rate)
			if got.OK != tt.wantOK || math.Abs(got.USD-tt.wantUSD) > 1e-9 || (got.OK && math.Abs(got.BRL-tt.wantBRL) > 1e-9) {
				t.Errorf("convertMonth = %+v, want BRL %v USD %v ok %v", got, tt.wantBRL, tt.wantUSD, tt.wantOK)
			}
		})
	}
}

func TestFormatterPTBR(t *testing.T) {
	f := formatter{lang: i18n.PTBR}
	now := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
	tests := []struct{ name, got, want string }{
		{"reais", f.brl(9.87), "R$ 9,87"},
		{"zero reais", f.brl(0), "R$ 0,00"},
		{"thousands of reais keep two decimals", f.brl(1234.5), "R$ 1234,50"},
		{"under a cent", f.brl(0.001), "< R$ 0,01"},
		{"dollars", f.usd(2.5), "US$ 2,50"},
		{"few tokens", f.tokens(850), "850 tokens"},
		{"one token", f.tokens(1), "1 token"},
		{"zero tokens", f.tokens(0), "0 tokens"},
		{"thousands", f.tokens(58_300), "58,3 mil tokens"},
		{"exactly a thousand", f.tokens(1000), "1,0 mil tokens"},
		{"millions", f.tokens(1_310_000), "1,31 mi tokens"},
		{"rounds up into millions", f.tokens(999_990), "1,00 mi tokens"},
		{"date", f.day(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)), "28/11"},
		{"today", f.when(now.Add(-6*time.Hour), now), "às 08:00"},
		{"another day", f.when(now.Add(-72*time.Hour), now), "em 27/11, às 14:00"},
		{"never", f.when(time.Time{}, now), "—"},
		{"just now", f.ago(now.Add(-10*time.Second), now), "agora"},
		{"minutes", f.ago(now.Add(-5*time.Minute), now), "há 5 min"},
		{"hours", f.ago(now.Add(-2*time.Hour), now), "há 2 h"},
		{"days", f.ago(now.Add(-50*time.Hour), now), "há 2 d"},
		{"month name", f.monthName(time.November), "Novembro"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestUsageCatalogKeysExist(t *testing.T) {
	for m := time.January; m <= time.December; m++ {
		key := "usage.month." + itoaMonth(m)
		if !i18n.Exists(i18n.PTBR, key) {
			t.Errorf("missing %q", key)
		}
	}
	for _, p := range []string{
		llm.PurposeUnknown, llm.PurposeClaimExtraction, llm.PurposeRevalidation, llm.PurposeQuestionGeneration,
		llm.PurposeQuestionRewrite, llm.PurposeCorrection, llm.PurposeLinkInference, llm.PurposeContradiction,
		llm.PurposeNoteCorrection, llm.PurposeTranslation, llm.PurposeWarningFix, llm.PurposeQuestionChat,
	} {
		if !i18n.Exists(i18n.PTBR, "usage.purpose."+p) {
			t.Errorf("purpose %q has no label", p)
		}
	}
}

func itoaMonth(m time.Month) string { return formatFloat(float64(m), 0) }
