package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Defaults of Options.
const (
	DefaultTick         = time.Minute
	DefaultFetchTimeout = 20 * time.Second
	// rateWindowDays is how far back each PTAX fetch reaches, so a month of
	// spending (and a few days of slack) converts at the right day's rate.
	rateWindowDays = 90
)

// State tells whether a feed answered.
type State int

// The states of a feed.
const (
	// NeverFetched: no attempt has finished in this session.
	NeverFetched State = iota
	// OK: the last attempt succeeded.
	OK
	// Failed: the last attempt failed; the cached data, if any, is used.
	Failed
)

// FeedStatus is the availability of one feed.
type FeedStatus struct {
	State State
	// Reason says why the last attempt failed (State == Failed).
	Reason string
	// LastSuccess is when data was last fetched, also across restarts; zero
	// when it never was.
	LastSuccess time.Time
	// LastAttempt is when the last attempt in this session finished.
	LastAttempt time.Time
}

// Availability is the status of both feeds.
type Availability struct {
	Prices FeedStatus
	Rates  FeedStatus
}

// PriceStatus tells how a price lookup went.
type PriceStatus int

// The outcomes of PriceAt and Current.
const (
	// PriceOK: the price comes from the catalog.
	PriceOK PriceStatus = iota
	// PriceLocal: a local server, which costs zero and is not looked up.
	PriceLocal
	// PriceUnavailable: no price is known for the model at that time; the
	// caller marks the cost as unavailable, never a guess.
	PriceUnavailable
)

// ModelPrice is a price in force, with when it was observed.
type ModelPrice struct {
	InputPerToken  float64
	OutputPerToken float64
	// ObservedAt is when the app fetched this price; zero for a local model.
	ObservedAt time.Time
}

// Options configures a Service. Only CacheDir is required.
type Options struct {
	// CacheDir is the per-machine cache base, normally os.UserCacheDir().
	CacheDir string
	// Client defaults to a plain http.Client.
	Client *http.Client
	// CatalogURL and PTAXURL default to the public endpoints; tests point
	// them at a local server.
	CatalogURL string
	PTAXURL    string
	// Now defaults to time.Now; tests inject a clock.
	Now func() time.Time
	// Tick is how often Start checks whether the local date changed.
	Tick time.Duration
	Log  *slog.Logger
}

type observation struct {
	At    time.Time `json:"at"`
	Price Price     `json:"price"`
}

type cacheFile struct {
	Prices        map[string][]observation `json:"prices"`
	PricesFetched time.Time                `json:"pricesFetchedAt"`
	Rates         map[string]float64       `json:"rates"`
	RatesFetched  time.Time                `json:"ratesFetchedAt"`
}

// CachePath is the cache file under cacheDir: user cache, never the Library.
func CachePath(cacheDir string) string {
	return filepath.Join(cacheDir, "alexandria", "pricing", "feeds.json")
}

// Service owns the feeds, their cache and the background refresh. Its
// lookups never touch the network.
type Service struct {
	opt Options
	log *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	refreshMu sync.Mutex // one refresh at a time

	mu      sync.RWMutex
	data    cacheFile
	status  Availability
	lastDay string // local date of the last refresh
	started bool
}

// New builds a Service and loads the cache. It does not call the network.
// A damaged cache is ignored: the next fetch rebuilds it.
func New(opt Options) (*Service, error) {
	if opt.CacheDir == "" {
		return nil, errors.New("pricing: CacheDir is required")
	}
	if opt.Client == nil {
		opt.Client = &http.Client{}
	}
	if opt.CatalogURL == "" {
		opt.CatalogURL = DefaultCatalogURL
	}
	if opt.PTAXURL == "" {
		opt.PTAXURL = DefaultPTAXURL
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Tick <= 0 {
		opt.Tick = DefaultTick
	}
	log := opt.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Service{opt: opt, log: log}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.data = cacheFile{Prices: map[string][]observation{}, Rates: map[string]float64{}}
	if b, err := os.ReadFile(CachePath(opt.CacheDir)); err == nil {
		var f cacheFile
		if err := json.Unmarshal(b, &f); err != nil {
			log.Warn("pricing: ignoring a damaged cache", "err", err)
		} else {
			if f.Prices != nil {
				s.data.Prices = f.Prices
			}
			if f.Rates != nil {
				s.data.Rates = f.Rates
			}
			s.data.PricesFetched, s.data.RatesFetched = f.PricesFetched, f.RatesFetched
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		log.Warn("pricing: read the cache", "err", err)
	}
	s.status.Prices.LastSuccess = s.data.PricesFetched
	s.status.Rates.LastSuccess = s.data.RatesFetched
	return s, nil
}

// Start fetches both feeds in the background, now and whenever the local
// date changes, until Stop. It returns at once. A second call does nothing.
func (s *Service) Start() {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.Refresh()
		t := time.NewTicker(s.opt.Tick)
		defer t.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
				s.refreshIfDayChanged()
			}
		}
	}()
}

// Stop cancels any fetch in flight and waits for the background goroutine.
func (s *Service) Stop() {
	s.cancel()
	s.wg.Wait()
}

// refreshIfDayChanged refreshes when the local date differs from the one of
// the last refresh.
func (s *Service) refreshIfDayChanged() {
	s.mu.RLock()
	last := s.lastDay
	s.mu.RUnlock()
	if s.opt.Now().Format(DayLayout) != last {
		s.Refresh()
	}
}

// RefreshAsync starts a Refresh in the background and returns at once: for
// a "Tentar de novo" button that must not block its request.
func (s *Service) RefreshAsync() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.Refresh()
	}()
}

// Refresh fetches both feeds now and returns when they have answered or
// timed out. A failure keeps the cached data and shows in Status.
func (s *Service) Refresh() {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	now := s.opt.Now()
	s.mu.Lock()
	s.lastDay = now.Format(DayLayout)
	s.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); s.refreshPrices() }()
	go func() { defer wg.Done(); s.refreshRates(now) }()
	wg.Wait()
	s.save()
}

func (s *Service) refreshPrices() {
	ctx, cancel := context.WithTimeout(s.ctx, DefaultFetchTimeout)
	defer cancel()
	catalog, err := fetchCatalog(ctx, s.opt.Client, s.opt.CatalogURL)
	now := s.opt.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.fail(&s.status.Prices, now, err)
		return
	}
	for id, p := range catalog {
		obs := s.data.Prices[id]
		if n := len(obs); n == 0 || obs[n-1].Price != p {
			s.data.Prices[id] = append(obs, observation{At: now, Price: p})
		}
	}
	s.data.PricesFetched = now
	s.succeed(&s.status.Prices, now)
}

func (s *Service) refreshRates(now time.Time) {
	ctx, cancel := context.WithTimeout(s.ctx, DefaultFetchTimeout)
	defer cancel()
	rates, err := fetchPTAX(ctx, s.opt.Client, s.opt.PTAXURL, now.AddDate(0, 0, -rateWindowDays), now)
	if err == nil && len(rates) == 0 {
		err = errors.New("no exchange rates returned")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.fail(&s.status.Rates, now, err)
		return
	}
	for d, r := range rates {
		s.data.Rates[d] = r
	}
	s.data.RatesFetched = now
	s.succeed(&s.status.Rates, now)
}

func (s *Service) fail(f *FeedStatus, now time.Time, err error) {
	if s.ctx.Err() != nil {
		return // stopping, not a real failure
	}
	s.log.Warn("pricing: fetch failed", "err", err)
	f.State, f.Reason, f.LastAttempt = Failed, err.Error(), now
}

func (s *Service) succeed(f *FeedStatus, now time.Time) {
	f.State, f.Reason, f.LastAttempt, f.LastSuccess = OK, "", now, now
}

// save writes the cache atomically. A failure is logged: the data stays in
// memory.
func (s *Service) save() {
	s.mu.RLock()
	b, err := json.Marshal(s.data)
	s.mu.RUnlock()
	if err == nil {
		err = writeFileAtomic(CachePath(s.opt.CacheDir), b)
	}
	if err != nil {
		s.log.Warn("pricing: save the cache", "err", err)
	}
}

func writeFileAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".feeds-*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Status reports whether each feed answered.
func (s *Service) Status() Availability {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

// PriceAt returns the price in force for ref at t: the last one observed at
// or before t. A local server is free (PriceLocal). A model the catalog does
// not know, one without a usable price, or a t before any observation gives
// PriceUnavailable.
func (s *Service) PriceAt(ref ModelRef, t time.Time) (ModelPrice, PriceStatus) {
	if ref.Provider == "openai" && IsLocal(ref.BaseURL) {
		return ModelPrice{}, PriceLocal
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	id := OpenRouterID(ref, func(id string) bool { return len(s.data.Prices[id]) > 0 })
	if id == "" {
		return ModelPrice{}, PriceUnavailable
	}
	obs := s.data.Prices[id]
	for i := len(obs) - 1; i >= 0; i-- {
		if obs[i].At.After(t) {
			continue
		}
		p := obs[i].Price
		if !p.Known {
			return ModelPrice{}, PriceUnavailable
		}
		return ModelPrice{InputPerToken: p.InputPerToken, OutputPerToken: p.OutputPerToken, ObservedAt: obs[i].At}, PriceOK
	}
	return ModelPrice{}, PriceUnavailable
}

// Current returns the latest price for ref.
func (s *Service) Current(ref ModelRef) (ModelPrice, PriceStatus) {
	return s.PriceAt(ref, s.opt.Now())
}

// Rate is an exchange rate in force on a day.
type Rate struct {
	// BRLPerUSD is the selling PTAX.
	BRLPerUSD float64
	// Day is the PTAX bulletin's date ("2006-01-02"): earlier than the day
	// asked for on weekends and holidays.
	Day string
	// FetchedAt is when the app fetched the rate feed.
	FetchedAt time.Time
}

// RateOn returns the rate in force on the calendar day of day (read in its
// own location): that day's PTAX or, without one (weekend, holiday, or not
// yet published), the most recent earlier one. ok is false when no rate at
// or before that day is known.
func (s *Service) RateOn(day time.Time) (Rate, bool) {
	key := day.Format(DayLayout)
	s.mu.RLock()
	defer s.mu.RUnlock()
	best := ""
	for d := range s.data.Rates {
		if d <= key && d > best {
			best = d
		}
	}
	if best == "" {
		return Rate{}, false
	}
	return Rate{BRLPerUSD: s.data.Rates[best], Day: best, FetchedAt: s.data.RatesFetched}, true
}

// RateAt returns the BRL per USD for the calendar day of t and when the app
// fetched it (see RateOn).
func (s *Service) RateAt(day time.Time) (brlPerUSD float64, fetchedAt time.Time, ok bool) {
	r, ok := s.RateOn(day)
	return r.BRLPerUSD, r.FetchedAt, ok
}

func (st State) String() string {
	switch st {
	case OK:
		return "ok"
	case Failed:
		return "failed"
	default:
		return "never-fetched"
	}
}
