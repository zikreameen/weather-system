package forecast

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
)

var bg = context.Background()

var fcNow = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

const sampleResponse = `{
  "latitude": 25.75, "longitude": 84.125, "utc_offset_seconds": 19800, "timezone": "Asia/Kolkata",
  "hourly": {
    "time": ["2026-12-06T00:00", "2026-12-06T01:00", "2026-12-06T02:00"],
    "temperature_2m": [12.5, null, 200],
    "relative_humidity_2m": [80, 82, 101],
    "precipitation": [0, 0.4, -1],
    "precipitation_probability": [10, 20, 30],
    "wind_speed_10m": [5.5, 6, 7]
  },
  "daily": {
    "time": ["2026-12-06", "2026-12-07"],
    "temperature_2m_max": [24.1, 25],
    "temperature_2m_min": [9.5, null],
    "precipitation_sum": [0, 2.5],
    "precipitation_probability_max": [10, 60]
  }
}`

type fakeOM struct {
	srv *httptest.Server

	mu     sync.Mutex
	query  url.Values
	path   string
	status int
	body   string
}

func newFakeOM(t *testing.T) *fakeOM {
	t.Helper()
	f := &fakeOM{status: http.StatusOK, body: sampleResponse}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.query, f.path = r.URL.Query(), r.URL.Path
		status, body := f.status, f.body
		f.mu.Unlock()
		if status == http.StatusFound {
			http.Redirect(w, r, "http://127.0.0.1:1/elsewhere", status)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOM) set(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

func (f *fakeOM) provider(t *testing.T, mutate func(*OpenMeteoConfig)) *OpenMeteo {
	t.Helper()
	cfg := OpenMeteoConfig{BaseURL: f.srv.URL, AllowInsecureHTTP: true}
	if mutate != nil {
		mutate(&cfg)
	}
	o, err := NewOpenMeteo(cfg, clock.NewFake(fcNow))
	if err != nil {
		t.Fatalf("NewOpenMeteo() error = %v", err)
	}
	return o
}

func TestFetchAsksForTheRightThingAndReadsTheAnswer(t *testing.T) {
	f := newFakeOM(t)
	fc, err := f.provider(t, nil).Fetch(bg, 25.7649, 84.1549)
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}

	if f.path != "/v1/forecast" {
		t.Errorf("path = %q", f.path)
	}
	want := map[string]string{
		"latitude": "25.76", "longitude": "84.15", "timezone": "Asia/Kolkata", "forecast_days": "7",
		"hourly": "temperature_2m,relative_humidity_2m,precipitation,precipitation_probability,wind_speed_10m",
		"daily":  "temperature_2m_max,temperature_2m_min,precipitation_sum,precipitation_probability_max",
	}
	for k, v := range want {
		if got := f.query.Get(k); got != v {
			t.Errorf("query %s = %q, want %q", k, got, v)
		}
	}
	if f.query.Has("apikey") {
		t.Error("without a key no apikey may be sent")
	}

	if fc.Latitude != 25.76 || fc.Longitude != 84.15 || fc.Provider != "open-meteo" || fc.Timezone != "Asia/Kolkata" || !fc.FetchedAt.Equal(fcNow) || fc.Stale {
		t.Fatalf("forecast = %+v", fc)
	}
	if len(fc.Hourly) != 3 || len(fc.Daily) != 2 {
		t.Fatalf("hours %d, days %d", len(fc.Hourly), len(fc.Daily))
	}

	h0 := fc.Hourly[0]
	if !h0.Time.Equal(time.Date(2026, 12, 5, 18, 30, 0, 0, time.UTC)) {
		t.Errorf("the first hour = %v, want midnight IST as 18:30 UTC", h0.Time)
	}
	if h0.TemperatureC == nil || *h0.TemperatureC != 12.5 || *h0.HumidityPct != 80 || *h0.PrecipitationMM != 0 || *h0.PrecipitationProbabilityPct != 10 || *h0.WindKmh != 5.5 {
		t.Errorf("first hour = %+v", h0)
	}
	if h1 := fc.Hourly[1]; h1.TemperatureC != nil || h1.HumidityPct == nil || *h1.HumidityPct != 82 {
		t.Errorf("a null temperature must stay nil: %+v", h1)
	}
	h2 := fc.Hourly[2]
	if h2.TemperatureC != nil || h2.HumidityPct != nil || h2.PrecipitationMM != nil || h2.WindKmh == nil || *h2.WindKmh != 7 {
		t.Errorf("values that are not plausible must be dropped: %+v", h2)
	}

	d0, d1 := fc.Daily[0], fc.Daily[1]
	if d0.Date != "2026-12-06" || *d0.TemperatureMaxC != 24.1 || *d0.TemperatureMinC != 9.5 || *d0.PrecipitationSumMM != 0 || *d0.PrecipitationProbabilityMaxPct != 10 {
		t.Errorf("first day = %+v", d0)
	}
	if d1.Date != "2026-12-07" || d1.TemperatureMinC != nil || *d1.PrecipitationSumMM != 2.5 {
		t.Errorf("second day = %+v", d1)
	}
}

func TestTimesWithAnOffsetAndWithoutOneAreBothRead(t *testing.T) {
	f := newFakeOM(t)
	f.set(200, `{"timezone":"Asia/Kolkata","hourly":{"time":["2026-12-06T00:00+05:30"]},"daily":{"time":["2026-12-06"]}}`)
	fc, err := f.provider(t, nil).Fetch(bg, 25, 84)
	if err != nil || !fc.Hourly[0].Time.Equal(time.Date(2026, 12, 5, 18, 30, 0, 0, time.UTC)) {
		t.Fatalf("Fetch() = %+v, %v", fc, err)
	}

	f.set(200, `{"hourly":{"time":["2026-12-06T00:00"]},"daily":{"time":["2026-12-06"]}}`)
	fc, err = f.provider(t, nil).Fetch(bg, 25, 84)
	if err != nil || !fc.Hourly[0].Time.Equal(time.Date(2026, 12, 5, 18, 30, 0, 0, time.UTC)) || fc.Timezone != "Asia/Kolkata" {
		t.Fatalf("without an offset India is assumed: %+v, %v", fc, err)
	}
	if fc.Hourly[0].TemperatureC != nil {
		t.Error("a series that is missing gives nil values")
	}
}

func TestAKeyIsSentButNeverReturned(t *testing.T) {
	f := newFakeOM(t)
	const key = "very-secret-key-123"

	if _, err := f.provider(t, func(c *OpenMeteoConfig) { c.APIKey = key }).Fetch(bg, 25, 84); err != nil {
		t.Fatal(err)
	}
	if f.query.Get("apikey") != key {
		t.Errorf("apikey = %q", f.query.Get("apikey"))
	}

	failing := &errClient{}
	o, err := NewOpenMeteo(OpenMeteoConfig{APIKey: key, Client: failing}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = o.Fetch(bg, 25, 84)
	if apperr.CodeOf(err) != "forecast_unavailable" || apperr.KindOf(err) != apperr.KindUnavailable {
		t.Fatalf("a network failure: %v", err)
	}
	if strings.Contains(err.Error(), key) || strings.Contains(fmt.Sprintf("%+v", err), key) {
		t.Fatalf("the API key leaked into the error: %v", err)
	}
	if failing.url == "" || !strings.Contains(failing.url, key) {
		t.Fatalf("the test client should have seen the key in the address: %q", failing.url)
	}

	f.set(500, `{"reason":"`+key+`"}`)
	_, err = f.provider(t, func(c *OpenMeteoConfig) { c.APIKey = key }).Fetch(bg, 25, 84)
	if err == nil || strings.Contains(err.Error(), key) {
		t.Fatalf("the body of an error answer must not be passed on: %v", err)
	}
}

type errClient struct{ url string }

func (c *errClient) Do(req *http.Request) (*http.Response, error) {
	c.url = req.URL.String()
	return nil, fmt.Errorf("Get %q: connection refused", req.URL.String())
}

func TestStatusCodes(t *testing.T) {
	tests := []struct {
		status int
		code   string
		kind   apperr.Kind
	}{
		{http.StatusTooManyRequests, "forecast_rate_limited", apperr.KindUnavailable},
		{http.StatusInternalServerError, "forecast_unavailable", apperr.KindUnavailable},
		{http.StatusServiceUnavailable, "forecast_unavailable", apperr.KindUnavailable},
		{http.StatusUnauthorized, "forecast_credentials_invalid", apperr.KindInternal},
		{http.StatusForbidden, "forecast_credentials_invalid", apperr.KindInternal},
		{http.StatusBadRequest, "forecast_rejected", apperr.KindInternal},
		{http.StatusNotFound, "forecast_rejected", apperr.KindInternal},
		{http.StatusFound, "forecast_rejected", apperr.KindInternal},
	}
	f := newFakeOM(t)
	o := f.provider(t, nil)
	for _, tt := range tests {
		f.set(tt.status, `{}`)
		if _, err := o.Fetch(bg, 25, 84); apperr.CodeOf(err) != tt.code || apperr.KindOf(err) != tt.kind {
			t.Errorf("status %d: err = %v, want %s/%s", tt.status, err, tt.kind, tt.code)
		}
	}
}

func TestUnusableAnswers(t *testing.T) {
	hours := func(n int) string {
		times := make([]string, n)
		for i := range times {
			times[i] = fmt.Sprintf("2026-12-%02dT%02d:00", 1+i/24%28, i%24)
		}
		return `"` + strings.Join(times, `","`) + `"`
	}
	bodies := map[string]string{
		"not JSON":               `nope`,
		"an array":               `[1,2]`,
		"no hourly":              `{"daily":{"time":["2026-12-06"]}}`,
		"no daily":               `{"hourly":{"time":["2026-12-06T00:00"]}}`,
		"series of other length": `{"hourly":{"time":["2026-12-06T00:00","2026-12-06T01:00"],"temperature_2m":[1]},"daily":{"time":["2026-12-06"]}}`,
		"a time that is no time": `{"hourly":{"time":["yesterday"]},"daily":{"time":["2026-12-06"]}}`,
		"a date that is no date": `{"hourly":{"time":["2026-12-06T00:00"]},"daily":{"time":["6 December"]}}`,
		"an absurd offset":       `{"utc_offset_seconds":999999,"hourly":{"time":["2026-12-06T00:00"]},"daily":{"time":["2026-12-06"]}}`,
		"too many hours":         `{"hourly":{"time":[` + hours(400) + `]},"daily":{"time":["2026-12-06"]}}`,
	}
	f := newFakeOM(t)
	o := f.provider(t, nil)
	for name, body := range bodies {
		f.set(200, body)
		if _, err := o.Fetch(bg, 25, 84); apperr.CodeOf(err) != "forecast_unexpected_response" || apperr.KindOf(err) != apperr.KindInternal {
			t.Errorf("%s: err = %v, want forecast_unexpected_response", name, err)
		}
	}

	f.set(200, strings.Repeat(" ", 5<<20))
	if _, err := o.Fetch(bg, 25, 84); apperr.CodeOf(err) != "forecast_unexpected_response" {
		t.Errorf("an answer larger than 4 MiB: %v", err)
	}
}

func TestFetchRefusesBadCoordinates(t *testing.T) {
	o := newFakeOM(t).provider(t, nil)
	nan := math.NaN()
	for _, c := range [][2]float64{{nan, 80}, {20, nan}, {91, 80}, {20, 181}, {-91, 0}} {
		if _, err := o.Fetch(bg, c[0], c[1]); apperr.CodeOf(err) != "forecast_location_invalid" {
			t.Errorf("Fetch(%v, %v) = %v", c[0], c[1], err)
		}
	}
}

func TestACancelledContextIsNotAProviderFailure(t *testing.T) {
	o := newFakeOM(t).provider(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := o.Fetch(ctx, 25, 84); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestNewOpenMeteoValidation(t *testing.T) {
	bad := []OpenMeteoConfig{
		{APIKey: "line\nbreak"},
		{APIKey: strings.Repeat("k", 201)},
		{Timeout: -time.Second},
		{Days: -1},
		{Days: 17},
		{BaseURL: "http://api.example.org"},
		{BaseURL: "ftp://api.example.org"},
		{BaseURL: "not a url"},
		{BaseURL: "https://"},
	}
	for i, cfg := range bad {
		if _, err := NewOpenMeteo(cfg, nil); apperr.CodeOf(err) != "forecast_config_invalid" {
			t.Errorf("case %d: err = %v, want forecast_config_invalid", i, err)
		}
	}

	free, err := NewOpenMeteo(OpenMeteoConfig{}, nil)
	if err != nil || free.base.Host != "api.open-meteo.com" || free.cfg.Days != 7 || free.cfg.Timeout != 10*time.Second || free.Name() != "open-meteo" {
		t.Fatalf("defaults = %+v, %v", free, err)
	}
	paid, err := NewOpenMeteo(OpenMeteoConfig{APIKey: "key"}, nil)
	if err != nil || paid.base.Host != "customer-api.open-meteo.com" {
		t.Fatalf("with a key the customer host is used: %+v, %v", paid, err)
	}
	if _, err := NewOpenMeteo(OpenMeteoConfig{APIKey: "key", BaseURL: "https://proxy.example.org", Days: 16}, nil); err != nil {
		t.Errorf("an explicit https address and 16 days: %v", err)
	}
}
