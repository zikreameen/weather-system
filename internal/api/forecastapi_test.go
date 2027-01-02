package api

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/zikriyonium/TGS/internal/forecast"
	"github.com/zikriyonium/TGS/internal/locations"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
)

type fakeForecastProvider struct {
	mu       sync.Mutex
	lat, lon float64
	calls    int
	err      error
}

func (p *fakeForecastProvider) Name() string { return "fake" }

func (p *fakeForecastProvider) Fetch(_ context.Context, lat, lon float64) (forecast.Forecast, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.lat, p.lon = lat, lon
	if p.err != nil {
		return forecast.Forecast{}, p.err
	}
	temp, humid := 12.5, 80.0
	return forecast.Forecast{
		Latitude: lat, Longitude: lon, Timezone: "Asia/Kolkata", Provider: "fake", FetchedAt: testNow,
		Hourly: []forecast.Hour{
			{Time: testNow, TemperatureC: &temp, HumidityPct: &humid},
			{Time: testNow.Add(time.Hour)},
		},
		Daily: []forecast.Day{{Date: "2026-12-06", TemperatureMaxC: &temp}},
	}, nil
}

type forecastHarness struct {
	t        *testing.T
	handler  http.Handler
	provider *fakeForecastProvider
}

func newForecastHarness(t *testing.T, withForecast bool) *forecastHarness {
	t.Helper()
	h := newHarness(t)
	store := locations.NewMemoryStore(mustID(t, stationA), mustID(t, stationB), mustID(t, stationC))
	provider := &fakeForecastProvider{}

	deps := ForecastDeps{Reader: h.reader, Locations: store, Clock: clock.NewFake(testNow)}
	if withForecast {
		svc, err := forecast.NewService(store, provider)
		if err != nil {
			t.Fatal(err)
		}
		deps.Forecast = svc
	}
	api, err := NewForecastAPI(deps)
	if err != nil {
		t.Fatal(err)
	}
	return &forecastHarness{t: t, handler: fakeAuth(testUsers())(api.Routes()), provider: provider}
}

func (h *forecastHarness) call(user, method, target, body string) response {
	contentType := ""
	if body != "" {
		contentType = "application/json"
	}
	return serveJSON(h.handler, user, method, target, body, contentType)
}

func locationURL(station string) string { return "/v1/stations/" + station + "/location" }

func forecastURL(station string) string { return "/v1/stations/" + station + "/forecast" }

func TestLocationLifecycle(t *testing.T) {
	h := newForecastHarness(t, true)

	if r := h.call("farmerA", http.MethodGet, locationURL(stationA), ""); r.code != http.StatusNotFound || errCode(t, r) != "location_not_found" {
		t.Fatalf("GET before any location: %d %s", r.code, r.body)
	}

	r := h.call("adminA", http.MethodPut, locationURL(stationA), `{"latitude":25.7649,"longitude":84.1549}`)
	body := decodeObject(t, r)
	if r.code != http.StatusOK || body["latitude"] != 25.76 || body["longitude"] != 84.15 || body["station_id"] != stationA || body["updated_at"] != "2026-12-06T10:00:00Z" {
		t.Fatalf("PUT: %d %s; the coordinates must come back rounded", r.code, r.body)
	}

	got := h.call("farmerA", http.MethodGet, locationURL(stationA), "")
	if got.code != http.StatusOK || decodeObject(t, got)["latitude"] != 25.76 {
		t.Fatalf("a farmer may read the location: %d %s", got.code, got.body)
	}

	if del := h.call("adminA", http.MethodDelete, locationURL(stationA), ""); del.code != http.StatusNoContent || len(del.body) != 0 {
		t.Fatalf("DELETE: %d %q", del.code, del.body)
	}
	if again := h.call("adminA", http.MethodDelete, locationURL(stationA), ""); again.code != http.StatusNoContent {
		t.Fatalf("deleting twice: %d", again.code)
	}
	if r := h.call("adminA", http.MethodGet, locationURL(stationA), ""); r.code != http.StatusNotFound {
		t.Fatalf("GET after a delete: %d", r.code)
	}
}

func TestLocationValidation(t *testing.T) {
	h := newForecastHarness(t, true)

	tests := []struct {
		name string
		body string
		code string
	}{
		{"latitude missing", `{"longitude":84.15}`, "location_invalid"},
		{"longitude missing", `{"latitude":25.76}`, "location_invalid"},
		{"nothing", `{}`, "location_invalid"},
		{"swapped", `{"latitude":84.15,"longitude":25.76}`, "location_invalid"},
		{"outside India", `{"latitude":51.5,"longitude":-0.12}`, "location_invalid"},
		{"zero", `{"latitude":0,"longitude":0}`, "location_invalid"},
		{"a string", `{"latitude":"25.76","longitude":84.15}`, "body_invalid"},
		{"unknown field", `{"latitude":25.76,"longitude":84.15,"altitude":60}`, "body_invalid"},
		{"not JSON", `nope`, "body_invalid"},
	}
	for _, tt := range tests {
		r := h.call("adminA", http.MethodPut, locationURL(stationA), tt.body)
		if r.code != http.StatusBadRequest || errCode(t, r) != tt.code {
			t.Errorf("%s: %d %s, want 400/%s", tt.name, r.code, r.body, tt.code)
		}
	}
	if r := serveJSON(h.handler, "adminA", http.MethodPut, locationURL(stationA), `{"latitude":25.76,"longitude":84.15}`, ""); r.code != http.StatusBadRequest || errCode(t, r) != "content_type_invalid" {
		t.Errorf("no content type: %d %s", r.code, r.body)
	}
	if r := h.call("adminA", http.MethodGet, locationURL(stationA), ""); r.code != http.StatusNotFound {
		t.Errorf("a refused change must not store anything: %d %s", r.code, r.body)
	}
}

func TestForecastNeedsALocation(t *testing.T) {
	h := newForecastHarness(t, true)

	if r := h.call("farmerA", http.MethodGet, forecastURL(stationA), ""); r.code != http.StatusNotFound || errCode(t, r) != "location_not_found" {
		t.Fatalf("a station without a location: %d %s", r.code, r.body)
	}
	if h.provider.calls != 0 {
		t.Fatal("the provider must not be asked without a location")
	}

	if r := h.call("adminA", http.MethodPut, locationURL(stationA), `{"latitude":25.7649,"longitude":84.1549}`); r.code != http.StatusOK {
		t.Fatal(r.body)
	}
	r := h.call("farmerA", http.MethodGet, forecastURL(stationA), "")
	body := decodeObject(t, r)
	if r.code != http.StatusOK || body["station_id"] != stationA || body["provider"] != "fake" || body["timezone"] != "Asia/Kolkata" ||
		body["fetched_at"] != "2026-12-06T10:00:00Z" || body["stale"] != false || body["latitude"] != 25.76 || body["longitude"] != 84.15 {
		t.Fatalf("GET forecast: %d %s", r.code, r.body)
	}
	if h.provider.lat != 25.76 || h.provider.lon != 84.15 {
		t.Fatalf("the provider was asked for %v, %v", h.provider.lat, h.provider.lon)
	}

	hourly, _ := body["hourly"].([]any)
	daily, _ := body["daily"].([]any)
	if len(hourly) != 2 || len(daily) != 1 {
		t.Fatalf("hours %d, days %d", len(hourly), len(daily))
	}
	first, _ := hourly[0].(map[string]any)
	second, _ := hourly[1].(map[string]any)
	if first["time"] != "2026-12-06T10:00:00Z" || first["temperature_c"] != 12.5 || first["humidity_pct"] != 80.0 || first["wind_kmh"] != nil {
		t.Fatalf("first hour = %v", first)
	}
	if second["temperature_c"] != nil || second["precipitation_mm"] != nil {
		t.Fatalf("a value that is missing must be null: %v", second)
	}
	day, _ := daily[0].(map[string]any)
	if day["date"] != "2026-12-06" || day["temperature_max_c"] != 12.5 || day["temperature_min_c"] != nil {
		t.Fatalf("day = %v", day)
	}
}

func TestForecastProviderFailureIs503(t *testing.T) {
	h := newForecastHarness(t, true)
	if r := h.call("adminA", http.MethodPut, locationURL(stationA), `{"latitude":25.76,"longitude":84.15}`); r.code != http.StatusOK {
		t.Fatal(r.body)
	}
	h.provider.err = apperr.New(apperr.KindUnavailable, "forecast_unavailable", "the weather service cannot be reached")

	r := h.call("farmerA", http.MethodGet, forecastURL(stationA), "")
	if r.code != http.StatusServiceUnavailable || errCode(t, r) != "forecast_unavailable" || r.header.Get("Retry-After") == "" {
		t.Fatalf("%d %s (Retry-After %q)", r.code, r.body, r.header.Get("Retry-After"))
	}
}

func TestForecastIsOffWithoutAProvider(t *testing.T) {
	h := newForecastHarness(t, false)

	if r := h.call("farmerA", http.MethodGet, forecastURL(stationA), ""); r.code != http.StatusNotFound || errCode(t, r) != "route_not_found" {
		t.Fatalf("forecast without a provider: %d %s", r.code, r.body)
	}
	if r := h.call("adminA", http.MethodPut, locationURL(stationA), `{"latitude":25.76,"longitude":84.15}`); r.code != http.StatusOK {
		t.Fatalf("the location still works: %d %s", r.code, r.body)
	}
}

func TestForecastAndLocationPermissions(t *testing.T) {
	h := newForecastHarness(t, true)
	put := `{"latitude":25.76,"longitude":84.15}`

	if r := h.call("adminA", http.MethodPut, locationURL(stationA), put); r.code != http.StatusOK {
		t.Fatal(r.body)
	}

	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		body := ""
		if method == http.MethodPut {
			body = put
		}
		if r := h.call("farmerA", method, locationURL(stationA), body); r.code != http.StatusForbidden || errCode(t, r) != "permission_denied" {
			t.Errorf("a farmer must not change the location (%s): %d %s", method, r.code, r.body)
		}
	}

	for _, user := range []string{"farmerB", "developer", "stranger"} {
		for _, c := range []struct{ method, target, body string }{
			{http.MethodGet, forecastURL(stationA), ""},
			{http.MethodGet, locationURL(stationA), ""},
			{http.MethodPut, locationURL(stationA), put},
			{http.MethodDelete, locationURL(stationA), ""},
		} {
			if r := h.call(user, c.method, c.target, c.body); r.code != http.StatusNotFound || errCode(t, r) != "station_not_found" {
				t.Errorf("%s %s %s: %d %s, want 404 station_not_found", user, c.method, c.target, r.code, r.body)
			}
		}
	}

	if r := h.call("adminA", http.MethodPut, locationURL(stationB), put); r.code != http.StatusNotFound {
		t.Errorf("a station admin must not change another station: %d %s", r.code, r.body)
	}
	if r := h.call("admin", http.MethodPut, locationURL(stationB), put); r.code != http.StatusOK {
		t.Errorf("a platform admin may change any station: %d %s", r.code, r.body)
	}
	if r := h.call("", http.MethodGet, forecastURL(stationA), ""); r.code != http.StatusUnauthorized {
		t.Errorf("without credentials: %d, want 401", r.code)
	}
	for _, target := range []string{
		"/v1/stations/018f0000-0000-7000-8000-0000000000ee/forecast",
		"/v1/stations/not-a-uuid/location",
	} {
		if r := h.call("admin", http.MethodGet, target, ""); r.code != http.StatusNotFound || errCode(t, r) != "station_not_found" {
			t.Errorf("GET %s: %d %s", target, r.code, r.body)
		}
	}
	if r := h.call("admin", http.MethodGet, "/v1/nothing", ""); r.code != http.StatusNotFound || errCode(t, r) != "route_not_found" {
		t.Errorf("an unknown route: %d %s", r.code, r.body)
	}
}

func TestNewForecastAPIValidation(t *testing.T) {
	h := newHarness(t)
	if _, err := NewForecastAPI(ForecastDeps{Locations: locations.NewMemoryStore()}); err == nil {
		t.Error("no reader must be refused")
	}
	if _, err := NewForecastAPI(ForecastDeps{Reader: h.reader}); err == nil {
		t.Error("no location store must be refused")
	}
}
