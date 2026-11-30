package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/pricing"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/settings"
)

// PriceFeeds is what the AI Cost card reads from the price and exchange-rate
// feeds (pricing.Service). Every method answers from memory.
type PriceFeeds interface {
	Current(ref pricing.ModelRef) (pricing.ModelPrice, pricing.PriceStatus)
	PriceAt(ref pricing.ModelRef, t time.Time) (pricing.ModelPrice, pricing.PriceStatus)
	RateOn(day time.Time) (pricing.Rate, bool)
	Status() pricing.Availability
	// RefreshAsync fetches both feeds in the background.
	RefreshAsync()
}

// noPriceFeeds stands in when the app runs without feeds: nothing is known.
type noPriceFeeds struct{}

func (noPriceFeeds) Current(pricing.ModelRef) (pricing.ModelPrice, pricing.PriceStatus) {
	return pricing.ModelPrice{}, pricing.PriceUnavailable
}

func (noPriceFeeds) PriceAt(pricing.ModelRef, time.Time) (pricing.ModelPrice, pricing.PriceStatus) {
	return pricing.ModelPrice{}, pricing.PriceUnavailable
}
func (noPriceFeeds) RateOn(time.Time) (pricing.Rate, bool) { return pricing.Rate{}, false }
func (noPriceFeeds) Status() pricing.Availability {
	return pricing.Availability{Prices: pricing.FeedStatus{State: pricing.Failed}, Rates: pricing.FeedStatus{State: pricing.Failed}}
}
func (noPriceFeeds) RefreshAsync() {}

// usageReader is what a Workspace offers to read the AI Cost; one that does
// not has no card.
type usageReader interface {
	UsageDay(ctx context.Context, day string) (projection.UsageSummary, error)
	UsageMonth(ctx context.Context, month string) (projection.UsageSummary, error)
	UsageDays(ctx context.Context, month string) ([]projection.UsageSummary, error)
}

// usageQueryTimeout bounds the SQLite reads behind the card.
const usageQueryTimeout = 3 * time.Second

// retryRefreshDelay is when a card that just asked for a new fetch reloads
// itself, to show the outcome.
const retryRefreshDelay = "4s"

// usageView is the "Consumo de IA" card. Every text is already formatted.
type usageView struct {
	Today, Month usageStat
	Breakdown    []usageRow
	// NoUsage is true when the month has no AI call yet: the card shows one
	// line instead of the breakdown and the bars.
	NoUsage bool
	// BreakdownTitle heads the breakdown.
	BreakdownTitle string
	Bars           []usageBar
	ChartLabel     string
	// ChartSummary is the text alternative of the bars.
	ChartSummary string
	// Notes explain what the amounts leave out: calls without a price,
	// estimates, a local model.
	Notes []string
	// PriceChip is the availability of the price source; nil for a local
	// model, which is not looked up.
	PriceChip *usageChip
	// PriceLine is the current model's price per million tokens.
	PriceLine string
	// Offline explains a feed that failed.
	Offline []string
	// RateLine is the exchange rate in use and its age.
	RateLine string
	// Retry shows "Tentar de novo"; Retrying reloads the card shortly after.
	Retry, Retrying bool
	// Delay is the reload delay of a Retrying card.
	Delay string
}

type usageStat struct {
	Label  string
	Cost   string
	Detail string
	// Meter is the share of the daily limit, 0-100; HasMeter says to draw it.
	Meter      int
	HasMeter   bool
	MeterLabel string
}

type usageRow struct{ Label, Amount string }

type usageBar struct {
	// Height is the bar's share of the tallest day, 0-100.
	Height int
	Label  string
	Today  bool
}

type usageChip struct {
	OK   bool
	Text string
}

// usageCard builds the AI Cost card for the open Library, or nil when there
// is none (or it cannot report usage). st is the saved settings, spent the
// tokens this computer spent today.
func (s *Server) usageCard(ctx context.Context, st settings.Settings, spent int, retrying bool) *usageView {
	ws := s.currentWorkspace()
	if ws == nil {
		return nil
	}
	rd, ok := ws.(usageReader)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, usageQueryTimeout)
	defer cancel()

	now := s.now()
	today, month := now.Format(pricing.DayLayout), now.Format("2006-01")
	todaySum, err := rd.UsageDay(ctx, today)
	if err != nil {
		s.log.Warn("read today's usage", "err", err)
		return nil
	}
	monthSum, err := rd.UsageMonth(ctx, month)
	if err != nil {
		s.log.Warn("read the month's usage", "err", err)
		return nil
	}
	days, err := rd.UsageDays(ctx, month)
	if err != nil {
		s.log.Warn("read the month's days", "err", err)
		return nil
	}

	f := formatter{lang: s.language()}
	ref := modelRef(st)
	local := pricing.IsLocal(ref.BaseURL) && ref.Provider == string(settings.ProviderOpenAI)
	avail := s.prices.Status()
	rate := func(day time.Time) (float64, bool) {
		r, ok := s.prices.RateOn(day)
		return r.BRLPerUSD, ok
	}

	// Each day converts at its own rate; when a day with spending has none,
	// the whole card shows dollars rather than mixing currencies.
	conv := convertMonth(days, now.Location(), rate)
	todayRate, todayOK := rate(now)
	// Reais need a rate for every day with spending, today included.
	useBRL := conv.OK && (todaySum.CostUSD == 0 || todayOK)
	money := f.usd
	costToday, costMonth, scale := todaySum.CostUSD, conv.USD, 1.0
	if useBRL {
		money = f.brl
		costToday, costMonth = todaySum.CostUSD*todayRate, conv.BRL
		if conv.USD > 0 {
			// The breakdown scales each purpose by the month's average rate:
			// the calls of a purpose are not split per day.
			scale = conv.BRL / conv.USD
		}
	}

	v := &usageView{Retrying: retrying, Delay: retryRefreshDelay}
	v.Today = usageStat{Label: s.t("usage.today"), Cost: money(costToday)}
	v.Today.Detail = f.tokens(todaySum.Tokens)
	if st.DailyTokenBudget > 0 {
		share := percent(spent, st.DailyTokenBudget)
		v.Today.Detail = s.t("usage.today_detail", "tokens", f.tokens(todaySum.Tokens), "share", share)
		v.Today.Meter, v.Today.HasMeter = share, true
		v.Today.MeterLabel = s.t("usage.limit_meter", "spent", f.tokens(spent), "limit", f.tokens(st.DailyTokenBudget))
	}
	elapsed := max(now.Day(), 1)
	v.Month = usageStat{
		Label:  f.monthName(now.Month()),
		Cost:   money(costMonth),
		Detail: s.t("usage.month_detail", "tokens", f.tokens(monthSum.Tokens), "avg", money(costMonth/float64(elapsed))),
	}

	v.NoUsage = monthSum.Tokens == 0 && len(monthSum.ByPurpose) == 0 && monthSum.Unpriced == 0 && monthSum.Estimated == 0
	v.BreakdownTitle = s.t("usage.by_purpose")
	for _, g := range monthSum.ByPurpose {
		v.Breakdown = append(v.Breakdown, usageRow{Label: s.purposeLabel(g.Key), Amount: money(g.CostUSD * scale)})
	}

	v.ChartLabel = s.t("usage.chart_label", "month", f.monthName(now.Month()))
	v.Bars, v.ChartSummary = s.usageBars(f, money, now, days, conv, useBRL)

	if n := monthSum.Unpriced; n > 0 {
		v.Notes = append(v.Notes, s.t("usage.unpriced", "count", n))
	}
	if n := monthSum.Estimated; n > 0 {
		v.Notes = append(v.Notes, s.t("usage.estimated", "count", n))
	}
	if local {
		v.Notes = append(v.Notes, s.t("usage.local_free"))
	}

	s.usageSources(v, f, now, ref, local, avail)
	return v
}

// usageSources fills the availability chip, the price and rate lines and the
// offline explanations.
func (s *Server) usageSources(v *usageView, f formatter, now time.Time, ref pricing.ModelRef, local bool, avail pricing.Availability) {
	if !local {
		switch avail.Prices.State {
		case pricing.OK:
			v.PriceChip = &usageChip{OK: true, Text: s.t("usage.prices_ok")}
		case pricing.Failed:
			v.PriceChip = &usageChip{Text: s.t("usage.prices_down")}
		default:
			v.PriceChip = &usageChip{Text: s.t("usage.prices_loading")}
		}
		price, status := s.prices.Current(ref)
		if status == pricing.PriceOK {
			v.PriceLine = s.t("usage.price_line", "model", ref.Model,
				"in", f.usd(price.InputPerToken*1e6), "out", f.usd(price.OutputPerToken*1e6),
				"when", f.when(avail.Prices.LastSuccess, now))
		} else {
			v.PriceLine = s.t("usage.price_missing", "model", ref.Model)
		}
		if avail.Prices.State == pricing.Failed {
			text := s.t("usage.prices_offline", "when", f.when(avail.Prices.LastAttempt, now))
			if status == pricing.PriceOK {
				text += " " + s.t("usage.prices_offline_known", "date", f.day(avail.Prices.LastSuccess))
			} else {
				text += " " + s.t("usage.prices_offline_none")
			}
			v.Offline = append(v.Offline, text)
			v.Retry = true
		}
	}

	rate, ok := s.prices.RateOn(now)
	switch {
	case !ok && avail.Rates.State == pricing.Failed:
		v.RateLine = s.t("usage.rate_none")
		v.Retry = true
	case !ok:
		v.RateLine = s.t("usage.rate_loading")
	default:
		bulletin, _ := time.Parse(pricing.DayLayout, rate.Day)
		v.RateLine = s.t("usage.rate_line", "rate", f.number(rate.BRLPerUSD, 2), "date", f.day(bulletin), "age", f.ago(rate.FetchedAt, now))
		if avail.Rates.State == pricing.Failed {
			v.Offline = append(v.Offline, s.t("usage.rate_stale", "date", f.day(bulletin), "age", f.ago(rate.FetchedAt, now)))
			v.Retry = true
		}
	}
}

// usageBars is the per-day chart of the month so far and its text summary.
func (s *Server) usageBars(f formatter, money func(float64) string, now time.Time, days []projection.UsageSummary, conv monthCost, useBRL bool) ([]usageBar, string) {
	elapsed := now.Day()
	costs := make([]float64, elapsed+1) // by day of month
	var peak float64
	peakDay := 0
	for _, d := range days {
		t, err := time.ParseInLocation(pricing.DayLayout, d.Period, now.Location())
		if err != nil || t.Day() > elapsed {
			continue
		}
		c := d.CostUSD
		if useBRL {
			c = conv.PerDay[d.Period]
		}
		costs[t.Day()] = c
		if c > peak {
			peak, peakDay = c, t.Day()
		}
	}
	bars := make([]usageBar, 0, elapsed)
	for day := 1; day <= elapsed; day++ {
		h := 0
		if peak > 0 && costs[day] > 0 {
			h = max(4, int(costs[day]/peak*100))
		}
		bars = append(bars, usageBar{Height: h, Label: s.t("usage.bar", "day", day, "amount", money(costs[day])), Today: day == elapsed})
	}
	if peak == 0 {
		return bars, s.t("usage.chart_empty", "month", f.monthName(now.Month()))
	}
	return bars, s.t("usage.chart_summary", "month", f.monthName(now.Month()),
		"peak", peakDay, "amount", money(peak), "today", money(costs[elapsed]))
}

// purposeLabel is the human name of a call purpose; an unknown one counts as
// "Outros".
func (s *Server) purposeLabel(purpose string) string {
	key := "usage.purpose." + purpose
	if !i18n.Exists(s.language(), key) {
		key = "usage.purpose." + llm.PurposeUnknown
	}
	return s.t(key)
}

// modelRef is the provider setup of the saved settings, as the price feeds
// look it up.
func modelRef(st settings.Settings) pricing.ModelRef {
	ref := pricing.ModelRef{Provider: string(st.Provider), Model: st.Model}
	if st.Provider == settings.ProviderGemini && ref.Model == "" {
		ref.Model = llm.DefaultGeminiModel
	}
	if st.Provider == settings.ProviderOpenAI {
		ref.BaseURL = st.BaseURL
	}
	return ref
}

// monthCost is the month's spending converted day by day.
type monthCost struct {
	// USD is the sum of the priced calls in dollars.
	USD float64
	// BRL is each day converted at its own rate and summed; valid when OK.
	BRL float64
	// PerDay is the reais of each day ("2006-01-02"); valid when OK.
	PerDay map[string]float64
	// OK is false when a day with spending has no rate known.
	OK bool
}

// convertMonth converts each day's dollars at that day's rate (the previous
// bulletin's on weekends and holidays) and sums them.
func convertMonth(days []projection.UsageSummary, loc *time.Location, rate func(time.Time) (float64, bool)) monthCost {
	out := monthCost{OK: true, PerDay: map[string]float64{}}
	for _, d := range days {
		out.USD += d.CostUSD
		if d.CostUSD == 0 {
			continue
		}
		day, err := time.ParseInLocation(pricing.DayLayout, d.Period, loc)
		if err != nil {
			out.OK = false
			continue
		}
		r, ok := rate(day)
		if !ok {
			out.OK = false
			continue
		}
		out.PerDay[d.Period] = d.CostUSD * r
		out.BRL += d.CostUSD * r
	}
	return out
}

// handleUsageCard re-renders the card, for the reload after a retry.
func (s *Server) handleUsageCard(w http.ResponseWriter, r *http.Request) {
	s.renderUsageCard(w, r, false)
}

// handleUsageRetry asks the feeds to fetch again, without waiting, and
// re-renders the card; the card reloads itself shortly after to show the
// outcome.
func (s *Server) handleUsageRetry(w http.ResponseWriter, r *http.Request) {
	s.prices.RefreshAsync()
	s.renderUsageCard(w, r, true)
}

func (s *Server) renderUsageCard(w http.ResponseWriter, r *http.Request, retrying bool) {
	var st settings.Settings
	spent := 0
	if s.settings != nil {
		st, _ = s.settings.Load()
		spent, _ = s.settings.SpentToday()
	}
	v := s.usageCard(r.Context(), st, spent, retrying)
	if v == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.render(w, http.StatusOK, "usageCard", v)
}

// formatter writes numbers, money, tokens and times the way a language does,
// reading its patterns from the catalog so a new language only adds keys.
type formatter struct{ lang i18n.Lang }

func (f formatter) t(key string, args ...any) string { return i18n.T(f.lang, key, args...) }

// number writes n with the given decimals and the language's separator.
func (f formatter) number(n float64, decimals int) string {
	out := formatFloat(n, decimals)
	return strings.Replace(out, ".", f.t("usage.fmt.decimal"), 1)
}

// brl writes reais; an amount under a cent reads "< R$ 0,01".
func (f formatter) brl(n float64) string { return f.money("usage.fmt.brl", n) }

// usd writes dollars.
func (f formatter) usd(n float64) string { return f.money("usage.fmt.usd", n) }

func (f formatter) money(key string, n float64) string {
	if n > 0 && n < 0.005 {
		return f.t("usage.fmt.under_cent", "amount", f.t(key, "amount", f.number(0.01, 2)))
	}
	return f.t(key, "amount", f.number(n, 2))
}

// tokens writes a token count: 850 tokens, 58,3 mil tokens, 1,31 mi tokens.
func (f formatter) tokens(n int) string {
	switch {
	case n >= 999_950:
		return f.t("usage.tokens.million", "n", f.number(float64(n)/1e6, 2))
	case n >= 1000:
		return f.t("usage.tokens.thousand", "n", f.number(float64(n)/1e3, 1))
	default:
		return f.t("usage.tokens", "count", n)
	}
}

func (f formatter) monthName(m time.Month) string { return f.t("usage.month." + strconv.Itoa(int(m))) }

// day writes a date without the year (28/11).
func (f formatter) day(t time.Time) string {
	if t.IsZero() {
		return f.t("usage.unknown_date")
	}
	return t.Format(f.t("usage.fmt.day"))
}

// when writes when something happened: the time today, the date and time
// otherwise.
func (f formatter) when(t, now time.Time) string {
	if t.IsZero() {
		return f.t("usage.unknown_date")
	}
	t = t.In(now.Location())
	if t.Format(pricing.DayLayout) == now.Format(pricing.DayLayout) {
		return f.t("usage.when_today", "time", t.Format(f.t("usage.fmt.time")))
	}
	return f.t("usage.when_other", "date", t.Format(f.t("usage.fmt.day")), "time", t.Format(f.t("usage.fmt.time")))
}

// ago writes an age: "há 2 h".
func (f formatter) ago(t, now time.Time) string {
	if t.IsZero() {
		return f.t("usage.unknown_date")
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return f.t("usage.ago.now")
	case d < time.Hour:
		return f.t("usage.ago.minutes", "count", int(d/time.Minute))
	case d < 24*time.Hour:
		return f.t("usage.ago.hours", "count", int(d/time.Hour))
	default:
		return f.t("usage.ago.days", "count", int(d/(24*time.Hour)))
	}
}

// formatFloat writes n with a dot and exactly decimals decimals.
func formatFloat(n float64, decimals int) string { return strconv.FormatFloat(n, 'f', decimals, 64) }
