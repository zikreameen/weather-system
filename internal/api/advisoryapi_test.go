package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/zikriyonium/TGS/internal/advisory"
	"github.com/zikriyonium/TGS/internal/forecast"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
	"github.com/zikriyonium/TGS/internal/stations"
	"github.com/zikriyonium/TGS/internal/telemetry"
)

type fakeAdvisoryForecast struct {
	fc  forecast.Forecast
	err error
}

func (f fakeAdvisoryForecast) ForStation(context.Context, stations.StationID) (forecast.Forecast, error) {
	return f.fc, f.err
}

func floatPtr(v float64) *float64 { return &v }

type advisoryHarness struct {
	handler http.Handler
}

func newAdvisoryHarness(t *testing.T, fc advisory.ForecastSource) *advisoryHarness {
	t.Helper()
	h := newHarness(t)

	// Station C reported dry soil a minute ago.
	h.reader.SetLatest(mustID(t, stationC), telemetry.Sample{
		Key:        telemetry.RecordKey{Device: "ESP32-S3-SIM-000003", Boot: 1, Seq: 5},
		ReceivedAt: testNow.Add(-time.Minute),
		Values:     map[telemetry.Metric]float64{telemetry.MetricSoilMoisturePct: 8},
	})

	svc, err := advisory.NewService(advisory.Config{Samples: h.reader, Forecast: fc, Clock: clock.NewFake(testNow)})
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewAdvisoryAPI(svc, h.reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &advisoryHarness{handler: fakeAuth(testUsers())(a.Routes())}
}

func (h *advisoryHarness) get(user, station string) response {
	return serveJSON(h.handler, user, http.MethodGet, "/v1/stations/"+station+"/advisories", "", "")
}

func TestAdvisories(t *testing.T) {
	cold := forecast.Forecast{
		FetchedAt: testNow,
		Daily:     []forecast.Day{{Date: "2026-12-07", TemperatureMinC: floatPtr(1)}},
	}
	h := newAdvisoryHarness(t, fakeAdvisoryForecast{fc: cold})

	r := h.get("admin", stationC)
	body := decodeObject(t, r)
	items, _ := body["items"].([]any)
	if r.code != http.StatusOK || body["station_id"] != stationC || body["generated_at"] != "2026-12-06T10:00:00Z" ||
		body["forecast_available"] != true || body["forecast_stale"] != false || body["readings_at"] != "2026-12-06T09:59:00Z" || len(items) != 2 {
		t.Fatalf("GET advisories: %d %s", r.code, r.body)
	}

	first, _ := items[0].(map[string]any)
	second, _ := items[1].(map[string]any)
	if first["code"] != "frost_risk" || first["severity"] != "warning" || first["title"] != "Frost risk" || first["message"] == "" ||
		first["valid_until"] != "2026-12-07T18:30:00Z" {
		t.Fatalf("first advisory = %v", first)
	}
	if evidence, _ := first["evidence"].(map[string]any); evidence["min_temperature_c"] != float64(1) {
		t.Fatalf("evidence = %v", first["evidence"])
	}
	if windows, _ := first["windows"].([]any); windows == nil || len(windows) != 0 {
		t.Fatalf("windows must be an empty list, not null: %v", first["windows"])
	}
	if second["code"] != "irrigation_needed" || second["severity"] != "warning" {
		t.Fatalf("second advisory = %v; the soil moisture of 8%% is very dry", second)
	}
}

func TestAdvisoriesWithoutAForecastOrReadings(t *testing.T) {
	h := newAdvisoryHarness(t, fakeAdvisoryForecast{err: apperr.New(apperr.KindNotFound, "location_not_found", "no location")})

	r := h.get("admin", stationC)
	body := decodeObject(t, r)
	items, _ := body["items"].([]any)
	if r.code != http.StatusOK || body["forecast_available"] != false || len(items) != 1 {
		t.Fatalf("without a forecast the advice that needs none is still given: %d %s", r.code, r.body)
	}

	// Station B has not got a soil value and A's soil sensor is faulted: nothing to advise.
	empty := h.get("admin", stationB)
	if got := decodeObject(t, empty); empty.code != http.StatusOK || got["items"] == nil || len(got["items"].([]any)) != 0 {
		t.Fatalf("no advice: %d %s", empty.code, empty.body)
	}
}

func TestAdvisoriesPermissions(t *testing.T) {
	h := newAdvisoryHarness(t, nil)

	for _, user := range []string{"farmerA", "adminA", "admin"} {
		if r := h.get(user, stationA); r.code != http.StatusOK {
			t.Errorf("%s: %d %s, want 200", user, r.code, r.body)
		}
	}
	for _, user := range []string{"farmerB", "developer", "stranger"} {
		if r := h.get(user, stationA); r.code != http.StatusNotFound || errCode(t, r) != "station_not_found" {
			t.Errorf("%s: %d %s, want 404 station_not_found", user, r.code, r.body)
		}
	}
	if r := h.get("", stationA); r.code != http.StatusUnauthorized {
		t.Errorf("without credentials: %d, want 401", r.code)
	}
	for _, station := range []string{"018f0000-0000-7000-8000-0000000000ee", "not-a-uuid"} {
		if r := h.get("admin", station); r.code != http.StatusNotFound || errCode(t, r) != "station_not_found" {
			t.Errorf("station %s: %d %s", station, r.code, r.body)
		}
	}
	if r := serveJSON(h.handler, "admin", http.MethodGet, "/v1/nothing", "", ""); r.code != http.StatusNotFound || errCode(t, r) != "route_not_found" {
		t.Errorf("an unknown route: %d %s", r.code, r.body)
	}
}

func TestNewAdvisoryAPIValidation(t *testing.T) {
	h := newHarness(t)
	svc, err := advisory.NewService(advisory.Config{Samples: h.reader})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewAdvisoryAPI(nil, h.reader, nil); err == nil {
		t.Error("no advisory service must be refused")
	}
	if _, err := NewAdvisoryAPI(svc, nil, nil); err == nil {
		t.Error("no reader must be refused")
	}
}
