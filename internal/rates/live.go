package rates

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/sync/singleflight"
)

// DefaultLiveURL is Coinbase's public rate list: no key, every currency in
// one answer, and it moves within the day, weekends included.
const DefaultLiveURL = "https://api.coinbase.com/v2/exchange-rates?currency=USD"

const (
	// liveEvery is how often the live rates are fetched, and so how old one
	// may be before a save asks for a newer one.
	liveEvery = time.Hour
	// liveMaxAge is how long the last live rates stand in while the source is
	// down. Past it, the ECB's latest is the better answer.
	liveMaxAge = 24 * time.Hour
	// liveRetry spaces out attempts after a failure, so a source that is down
	// doesn't slow every save.
	liveRetry = 5 * time.Minute
	// liveMinGap is the least time between two fetches the owner asks for.
	liveMinGap = 30 * time.Second
	// liveTimeout is short because the ECB can still answer after it.
	liveTimeout = 5 * time.Second
	// rateDecimals is what a record's exchange_rate column keeps.
	rateDecimals = 8
)

// Snapshot is the live rates as fetched at one moment: PHP per one unit of
// each currency.
type Snapshot struct {
	FetchedAt time.Time
	PHP       map[string]decimal.Decimal
}

// Live answers today and later with a live rate and earlier dates with the
// ECB's rate of that date (ADR-0006). When the live source can't answer, the
// ECB does.
type Live struct {
	url    string // empty: no live source
	client *http.Client
	ecb    *Frankfurter
	now    func() time.Time

	mu       sync.Mutex
	snap     Snapshot
	failedAt time.Time
	group    singleflight.Group
}

// NewLive builds the provider. An empty url leaves only the ECB's rates.
func NewLive(url string, client *http.Client, ecb *Frankfurter) *Live {
	if client == nil {
		client = &http.Client{Timeout: liveTimeout}
	}
	return &Live{url: url, client: client, ecb: ecb, now: time.Now}
}

// Supports validates a currency against the ECB's list: the live source also
// lists coins, which are not currencies here.
func (l *Live) Supports(ctx context.Context, currency string) error {
	return l.ecb.Supports(ctx, currency)
}

// Rate returns the PHP rate for currency on date. "Today" is the UTC date, so
// it covers a date already begun east of UTC.
func (l *Live) Rate(ctx context.Context, currency string, date time.Time) (Rate, error) {
	c := Normalize(currency)
	if c == "PHP" || l.url == "" || DateOnly(date).Before(DateOnly(l.now())) {
		return l.ecb.Rate(ctx, c, date)
	}
	if err := l.ecb.Supports(ctx, c); err != nil {
		return Rate{}, err
	}
	snap, err := l.Current(ctx)
	if err != nil {
		slog.Warn("rates.Live.Rate: using the ECB rate", "currency", c, "error", err)
		return l.ecb.Rate(ctx, c, date)
	}
	value, ok := snap.PHP[c]
	if !ok {
		return l.ecb.Rate(ctx, c, date)
	}
	return Rate{Value: value, Date: DateOnly(snap.FetchedAt)}, nil
}

// Current returns the live rates, fetched first when they are over an hour
// old. If that fails, the last ones stand in for up to a day.
func (l *Live) Current(ctx context.Context) (Snapshot, error) {
	l.mu.Lock()
	snap, failedAt := l.snap, l.failedAt
	l.mu.Unlock()
	now := l.now()
	age := now.Sub(snap.FetchedAt)
	if age < liveEvery {
		return snap, nil
	}
	err := fmt.Errorf("%w: the live source failed moments ago", ErrRateUnavailable)
	if now.Sub(failedAt) >= liveRetry {
		var fresh Snapshot
		if fresh, err = l.fetch(ctx); err == nil {
			return fresh, nil
		}
	}
	if age < liveMaxAge {
		return snap, nil
	}
	return Snapshot{}, err
}

// Refresh fetches the live rates now, unless they are only seconds old.
func (l *Live) Refresh(ctx context.Context) (Snapshot, error) {
	l.mu.Lock()
	snap := l.snap
	l.mu.Unlock()
	if l.now().Sub(snap.FetchedAt) < liveMinGap {
		return snap, nil
	}
	return l.fetch(ctx)
}

// Run keeps the live rates fresh until ctx ends, so a save rarely waits.
func (l *Live) Run(ctx context.Context) {
	if l.url == "" {
		return
	}
	for {
		wait := liveEvery
		if _, err := l.fetch(ctx); err != nil {
			slog.Warn("rates.Live.Run: refresh failed", "error", err)
			wait = liveRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// fetch reads the source once for everyone asking at the same time, so it
// doesn't end when one of them gives up.
func (l *Live) fetch(ctx context.Context) (Snapshot, error) {
	if l.url == "" {
		return Snapshot{}, fmt.Errorf("%w: no live source", ErrRateUnavailable)
	}
	got, err, _ := l.group.Do("live", func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), liveTimeout)
		defer cancel()
		snap, err := l.read(ctx)
		l.mu.Lock()
		defer l.mu.Unlock()
		if err != nil {
			l.failedAt = l.now()
			return Snapshot{}, err
		}
		l.snap, l.failedAt = snap, time.Time{}
		return snap, nil
	})
	if err != nil {
		return Snapshot{}, err
	}
	return got.(Snapshot), nil
}

func (l *Live) read(ctx context.Context) (Snapshot, error) {
	var payload struct {
		Data struct {
			// Units of each currency per one USD.
			Rates map[string]string `json:"rates"`
		} `json:"data"`
	}
	if err := getJSON(ctx, l.client, l.url, &payload); err != nil {
		return Snapshot{}, err
	}
	php, err := decimal.NewFromString(payload.Data.Rates["PHP"])
	if err != nil || !php.IsPositive() {
		return Snapshot{}, fmt.Errorf("%w: the live source has no PHP rate", ErrRateUnavailable)
	}
	rates := make(map[string]decimal.Decimal, len(payload.Data.Rates))
	for code, raw := range payload.Data.Rates {
		perUSD, err := decimal.NewFromString(raw)
		if err != nil || !perUSD.IsPositive() {
			continue
		}
		if value := php.DivRound(perUSD, rateDecimals); value.IsPositive() {
			rates[Normalize(code)] = value
		}
	}
	return Snapshot{FetchedAt: l.now().UTC(), PHP: rates}, nil
}
