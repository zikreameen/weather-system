package main

import (
	"log/slog"
	"os"

	"github.com/zikriyonium/TGS/internal/forecast"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
)

// newForecastProvider builds the weather provider that TGS_FORECAST_PROVIDER
// names. Only openmeteo exists. TGS_OPENMETEO_API_KEY is the key of a paid
// Open-Meteo subscription (the free service is for non-commercial use only) and
// TGS_OPENMETEO_URL replaces the address, for example to go through a proxy.
// The provider is wrapped in a cache.
func newForecastProvider(name string, logger *slog.Logger) (forecast.Provider, error) {
	if name != "openmeteo" {
		return nil, apperr.New(apperr.KindInvalid, "config_invalid", "TGS_FORECAST_PROVIDER must be openmeteo, or empty to switch the forecast off")
	}
	om, err := forecast.NewOpenMeteo(forecast.OpenMeteoConfig{
		APIKey:  os.Getenv("TGS_OPENMETEO_API_KEY"),
		BaseURL: os.Getenv("TGS_OPENMETEO_URL"),
	}, nil)
	if err != nil {
		return nil, err
	}
	return forecast.NewCache(om, forecast.CacheConfig{Logger: logger})
}
