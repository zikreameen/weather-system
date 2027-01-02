package advisory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zikriyonium/TGS/internal/forecast"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
	"github.com/zikriyonium/TGS/internal/stations"
	"github.com/zikriyonium/TGS/internal/telemetry"
)

var bg = context.Background()

type fakeSamples struct {
	sample telemetry.Sample
	err    error
}

func (f fakeSamples) LatestSample(context.Context, stations.StationID) (telemetry.Sample, error) {
	return f.sample, f.err
}

type fakeForecast struct {
	fc  forecast.Forecast
	err error
}

func (f fakeForecast) ForStation(context.Context, stations.StationID) (forecast.Forecast, error) {
	return f.fc, f.err
}

func drySample() telemetry.Sample {
	return telemetry.Sample{
		ReceivedAt: now.Add(-time.Minute),
		Values: map[telemetry.Metric]float64{
			telemetry.MetricSoilMoisturePct: 12,
			telemetry.MetricTemperatureC:    22,
		},
	}
}

func newService(t *testing.T, samples SampleSource, fc ForecastSource) *Service {
	t.Helper()
	svc, err := NewService(Config{Samples: samples, Forecast: fc, Clock: clock.NewFake(now)})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return svc
}

func station(t *testing.T) stations.StationID {
	t.Helper()
	id, err := stations.NewStationID(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestServiceUsesReadingsAndForecast(t *testing.T) {
	calm := series(48, func(_ int, h *forecast.Hour) {
		h.WindKmh, h.PrecipitationMM, h.PrecipitationProbabilityPct, h.TemperatureC = f64(5), f64(0), f64(0), f64(20)
	})
	svc := newService(t, fakeSamples{sample: drySample()}, fakeForecast{fc: forecast.Forecast{Hourly: calm, Stale: true}})

	res, err := svc.ForStation(bg, station(t))
	if err != nil {
		t.Fatal(err)
	}
	if !res.ForecastAvailable || !res.ForecastStale || !res.GeneratedAt.Equal(now) || !res.ReadingsAt.Equal(now.Add(-time.Minute)) {
		t.Fatalf("result = %+v", res)
	}
	if find(res.Items, "irrigation_needed") == nil || find(res.Items, "spray_window") == nil {
		t.Fatalf("advice = %v", codes(res.Items))
	}
}

func TestServiceWorksWithoutAForecast(t *testing.T) {
	for name, fc := range map[string]ForecastSource{
		"no source":           nil,
		"no location":         fakeForecast{err: apperr.New(apperr.KindNotFound, "location_not_found", "no location")},
		"the provider failed": fakeForecast{err: apperr.New(apperr.KindUnavailable, "forecast_unavailable", "down")},
	} {
		svc := newService(t, fakeSamples{sample: drySample()}, fc)
		res, err := svc.ForStation(bg, station(t))
		if err != nil || res.ForecastAvailable || res.ForecastStale {
			t.Fatalf("%s: %+v, %v", name, res, err)
		}
		if got := codes(res.Items); len(got) != 1 || got[0] != "irrigation_needed" {
			t.Fatalf("%s: advice = %v; what needs no forecast must still be given", name, got)
		}
	}
}

func TestServiceWorksWithoutReadings(t *testing.T) {
	notReported := fakeSamples{err: apperr.New(apperr.KindNotFound, "reading_not_found", "has not reported")}
	hot := forecast.Forecast{Daily: days([4]*float64{}, [4]*float64{f64(45), nil, nil, nil})}

	res, err := newService(t, notReported, fakeForecast{fc: hot}).ForStation(bg, station(t))
	if err != nil || !res.ReadingsAt.IsZero() || !res.ForecastAvailable {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if got := codes(res.Items); len(got) != 1 || got[0] != "heat_stress" {
		t.Fatalf("advice = %v", got)
	}
}

func TestAFaultedSensorGivesNoValue(t *testing.T) {
	s := drySample()
	s.Faulted = map[telemetry.Metric]bool{telemetry.MetricSoilMoisturePct: true}
	res, err := newService(t, fakeSamples{sample: s}, nil).ForStation(bg, station(t))
	if err != nil || len(res.Items) != 0 {
		t.Fatalf("a faulted soil sensor says nothing: %+v, %v", res.Items, err)
	}
}

func TestServiceReturnsOtherErrors(t *testing.T) {
	boom := apperr.New(apperr.KindUnavailable, "db_down", "database unavailable")
	if _, err := newService(t, fakeSamples{err: boom}, nil).ForStation(bg, station(t)); apperr.CodeOf(err) != "db_down" {
		t.Errorf("a failing store: %v", err)
	}
	unknown := apperr.New(apperr.KindNotFound, "station_not_found", "no such station")
	if _, err := newService(t, fakeSamples{err: unknown}, nil).ForStation(bg, station(t)); apperr.CodeOf(err) != "station_not_found" {
		t.Errorf("an unknown station: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc := newService(t, fakeSamples{sample: drySample()}, fakeForecast{err: context.Canceled})
	if _, err := svc.ForStation(ctx, station(t)); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context: %v", err)
	}
}

func TestNewServiceValidation(t *testing.T) {
	if _, err := NewService(Config{}); apperr.KindOf(err) != apperr.KindInvalid {
		t.Errorf("no source of readings: %v", err)
	}
	th := DefaultThresholds()
	th.FrostWarningC = 10
	if _, err := NewService(Config{Samples: fakeSamples{}, Thresholds: th}); apperr.CodeOf(err) != "advisory_config_invalid" {
		t.Errorf("invalid thresholds: %v", err)
	}
	if _, err := NewService(Config{Samples: fakeSamples{}}); err != nil {
		t.Errorf("zero thresholds select the defaults: %v", err)
	}
}
