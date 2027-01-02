package advisory

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/zikriyonium/TGS/internal/forecast"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
	"github.com/zikriyonium/TGS/internal/stations"
	"github.com/zikriyonium/TGS/internal/telemetry"
)

// ForecastSource gives the forecast of a station. *forecast.Service
// implements it.
type ForecastSource interface {
	ForStation(ctx context.Context, station stations.StationID) (forecast.Forecast, error)
}

// SampleSource gives the newest reading of a station. api.Reader implements
// it; it returns KindNotFound with code reading_not_found when the station has
// not reported.
type SampleSource interface {
	LatestSample(ctx context.Context, id stations.StationID) (telemetry.Sample, error)
}

// Config configures a Service.
type Config struct {
	// Samples gives the readings. Required.
	Samples SampleSource

	// Forecast gives the forecast. Nil means there is none; the advice that
	// needs no forecast is still given.
	Forecast ForecastSource

	// Thresholds are the limits of the rules. The zero value selects
	// DefaultThresholds.
	Thresholds Thresholds

	// Clock supplies the current time. Nil uses the system clock.
	Clock clock.Clock

	// Logger receives warnings. Nil uses slog.Default().
	Logger *slog.Logger
}

// Service works out the advice for a station.
type Service struct {
	cfg Config
}

// NewService creates a Service.
func NewService(cfg Config) (*Service, error) {
	if cfg.Samples == nil {
		return nil, apperr.New(apperr.KindInvalid, "advisory_config_invalid", "a source of readings is required")
	}
	if cfg.Thresholds == (Thresholds{}) {
		cfg.Thresholds = DefaultThresholds()
	}
	if err := cfg.Thresholds.Validate(); err != nil {
		return nil, err
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.System{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Service{cfg: cfg}, nil
}

// Result is the advice for a station and what it is based on.
type Result struct {
	GeneratedAt time.Time

	// ForecastAvailable is false when there is no forecast (no location, no
	// weather service, or the weather service failed). ForecastStale is true
	// when the forecast is an older one.
	ForecastAvailable bool
	ForecastStale     bool

	// ReadingsAt is when the newest reading was received; zero when the
	// station has not reported.
	ReadingsAt time.Time

	Items []Advisory
}

func readingValue(s telemetry.Sample, m telemetry.Metric) *float64 {
	v, ok := s.Values[m]
	if !ok || s.Faulted[m] || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// ForStation works out the advice for the station.
func (s *Service) ForStation(ctx context.Context, station stations.StationID) (Result, error) {
	now := s.cfg.Clock.Now().UTC()
	res := Result{GeneratedAt: now}
	in := Input{Now: now}

	sample, err := s.cfg.Samples.LatestSample(ctx, station)
	switch {
	case err == nil:
		in.Readings = &Readings{
			At:              sample.ReceivedAt.UTC(),
			TemperatureC:    readingValue(sample, telemetry.MetricTemperatureC),
			HumidityPct:     readingValue(sample, telemetry.MetricHumidityPct),
			SoilMoisturePct: readingValue(sample, telemetry.MetricSoilMoisturePct),
		}
		res.ReadingsAt = in.Readings.At
	case apperr.CodeOf(err) == "reading_not_found":
	default:
		return Result{}, err
	}

	if s.cfg.Forecast != nil {
		fc, err := s.cfg.Forecast.ForStation(ctx, station)
		switch {
		case err == nil:
			in.Forecast = &fc
			res.ForecastAvailable, res.ForecastStale = true, fc.Stale
		case ctx.Err() != nil:
			return Result{}, ctx.Err()
		case apperr.CodeOf(err) == "location_not_found":
			s.cfg.Logger.DebugContext(ctx, "no forecast for the advice: the station has no location", "station", station.String())
		default:
			s.cfg.Logger.WarnContext(ctx, "no forecast for the advice", "station", station.String(), "code", apperr.CodeOf(err))
		}
	}

	res.Items = Evaluate(in, s.cfg.Thresholds)
	return res, nil
}
