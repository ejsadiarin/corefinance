package rates

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// liveFixture is a Live over fake live and ECB sources, on a clock the test
// moves. The ECB answers USD at 60; the live source answers at liveUSD.
type liveFixture struct {
	*Live
	clock   time.Time
	calls   int
	down    bool
	liveUSD string
}

func newLiveFixture(t *testing.T) *liveFixture {
	t.Helper()
	fx := &liveFixture{clock: time.Now().UTC(), liveUSD: "64.1"}
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fx.calls++
		if fx.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"currency": "USD",
			"rates":    map[string]string{"USD": "1", "PHP": fx.liveUSD, "JPY": "160.25", "BTC": "0.00001", "EUR": "bad"},
		}})
	}))
	t.Cleanup(live.Close)
	ecb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/currencies" {
			_ = json.NewEncoder(w).Encode(map[string]string{"USD": "", "JPY": "", "EUR": "", "PHP": ""})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"date": "2026-01-02", "rates": map[string]float64{"PHP": 60}})
	}))
	t.Cleanup(ecb.Close)
	fx.Live = NewLive(live.URL, nil, NewFrankfurter(ecb.URL, nil))
	fx.now = func() time.Time { return fx.clock }
	return fx
}

func (fx *liveFixture) rate(t *testing.T, currency string, date time.Time) string {
	t.Helper()
	r, err := fx.Rate(context.Background(), currency, date)
	if err != nil {
		t.Fatalf("Rate(%s): %v", currency, err)
	}
	return r.Value.String()
}

func TestLiveRateByDate(t *testing.T) {
	fx := newLiveFixture(t)
	for _, tc := range []struct {
		name, currency, want string
		days                 int
	}{
		{"today is live", "USD", "64.1", 0},
		{"a later date is live", "USD", "64.1", 3},
		{"a past date is the ECB's", "USD", "60", -1},
		{"a cross rate keeps eight decimals", "JPY", "0.4", 0},
		{"a currency the live source lacks is the ECB's", "EUR", "60", 0},
		{"PHP is one", "PHP", "1", 0},
	} {
		if got := fx.rate(t, tc.currency, fx.clock.AddDate(0, 0, tc.days)); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
	if _, err := fx.Rate(context.Background(), "BTC", fx.clock); !errors.Is(err, ErrUnsupportedCurrency) {
		t.Errorf("BTC: got %v, want ErrUnsupportedCurrency", err)
	}
	if fx.calls != 1 {
		t.Errorf("live source read %d times, want 1", fx.calls)
	}
}

func TestLiveRefreshesHourly(t *testing.T) {
	fx := newLiveFixture(t)
	fx.rate(t, "USD", fx.clock)
	fx.liveUSD = "65"
	fx.clock = fx.clock.Add(59 * time.Minute)
	if got := fx.rate(t, "USD", fx.clock); got != "64.1" {
		t.Errorf("within the hour: got %s", got)
	}
	fx.clock = fx.clock.Add(time.Minute)
	if got := fx.rate(t, "USD", fx.clock); got != "65" {
		t.Errorf("after the hour: got %s", got)
	}
}

func TestLiveSourceDown(t *testing.T) {
	fx := newLiveFixture(t)
	fx.rate(t, "USD", fx.clock)
	fx.down = true

	fx.clock = fx.clock.Add(2 * time.Hour)
	if got := fx.rate(t, "USD", fx.clock); got != "64.1" {
		t.Errorf("the last live rate should stand in: got %s", got)
	}
	calls := fx.calls
	fx.rate(t, "USD", fx.clock)
	if fx.calls != calls {
		t.Error("a source that just failed should not be asked again at once")
	}

	fx.clock = fx.clock.Add(24 * time.Hour)
	if got := fx.rate(t, "USD", fx.clock); got != "60" {
		t.Errorf("after a day the ECB should answer: got %s", got)
	}
}

func TestLiveOff(t *testing.T) {
	fx := newLiveFixture(t)
	fx.url = ""
	if got := fx.rate(t, "USD", fx.clock); got != "60" {
		t.Errorf("got %s, want the ECB's 60", got)
	}
	if fx.calls != 0 {
		t.Error("the live source was read while off")
	}
}

func TestRatesHandler(t *testing.T) {
	fx := newLiveFixture(t)
	h := NewHandler(fx.Live)
	call := func(f http.HandlerFunc) (int, ratesResponse) {
		w := httptest.NewRecorder()
		f(w, httptest.NewRequest(http.MethodGet, "/", nil))
		var out ratesResponse
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	code, got := call(h.Get)
	if code != http.StatusOK || got.Base != "PHP" || got.Rates["USD"].String() != "64.1" || !got.FetchedAt.Equal(fx.clock) {
		t.Fatalf("Get: %d %+v", code, got)
	}
	if _, ok := got.Rates["BTC"]; ok {
		t.Error("Get lists a coin")
	}

	fx.liveUSD = "65"
	if _, got = call(h.Refresh); got.Rates["USD"].String() != "64.1" {
		t.Error("a refresh seconds later should answer the rates it has")
	}
	fx.clock = fx.clock.Add(time.Minute)
	if _, got = call(h.Refresh); got.Rates["USD"].String() != "65" {
		t.Errorf("Refresh: got %s, want 65", got.Rates["USD"])
	}

	fx.down = true
	fx.clock = fx.clock.Add(time.Minute)
	if code, _ = call(h.Refresh); code != http.StatusServiceUnavailable {
		t.Errorf("Refresh with the source down: %d, want 503", code)
	}
	if code, _ = call(NewHandler(nil).Get); code != http.StatusServiceUnavailable {
		t.Errorf("no live source: %d, want 503", code)
	}
}
