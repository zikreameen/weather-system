// Package forecast fetches the weather forecast for a station from a weather
// service. The service sits behind the Provider interface (decision D-010), so
// it can be replaced; Open-Meteo is the first one. Forecasts are cached, so one
// call to the provider serves every station in the same square of about a
// kilometre for half an hour.
package forecast

import (
	"context"
	"slices"
	"time"
)

// Hour is the forecast for one hour. A value the provider did not give, or
// gave outside what is plausible, is nil.
type Hour struct {
	Time                        time.Time
	TemperatureC                *float64
	HumidityPct                 *float64
	PrecipitationMM             *float64
	PrecipitationProbabilityPct *float64
	WindKmh                     *float64
}

// Day is the forecast for one day (a calendar day in India).
type Day struct {
	Date                           string
	TemperatureMaxC                *float64
	TemperatureMinC                *float64
	PrecipitationSumMM             *float64
	PrecipitationProbabilityMaxPct *float64
}

// Forecast is a weather forecast for one position.
type Forecast struct {
	// Latitude and Longitude are the position the forecast was asked for,
	// rounded to two decimals.
	Latitude  float64
	Longitude float64

	// Timezone is the time zone the days are counted in.
	Timezone string

	// Provider names the weather service.
	Provider string

	// FetchedAt is when the provider gave this forecast.
	FetchedAt time.Time

	// Stale is true when the provider could not be reached and an older
	// forecast is given instead.
	Stale bool

	Hourly []Hour
	Daily  []Day
}

func (f Forecast) clone() Forecast {
	f.Hourly = slices.Clone(f.Hourly)
	f.Daily = slices.Clone(f.Daily)
	return f
}

// Provider is a weather service.
type Provider interface {
	// Name identifies the service, for example open-meteo.
	Name() string

	// Fetch returns the forecast for a position. Errors are apperr errors:
	// KindUnavailable (code forecast_unavailable or forecast_rate_limited) when
	// the service cannot be reached or is busy, KindInternal for a refused
	// request or an answer that cannot be used.
	Fetch(ctx context.Context, lat, lon float64) (Forecast, error)
}
