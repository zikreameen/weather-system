package forecast

import (
	"context"

	"github.com/zikriyonium/TGS/internal/locations"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/stations"
)

// Service gives the forecast of a station: it reads the location of the station
// and asks the provider.
type Service struct {
	locations locations.Store
	provider  Provider
}

// NewService creates a Service.
func NewService(l locations.Store, p Provider) (*Service, error) {
	if l == nil || p == nil {
		return nil, apperr.New(apperr.KindInvalid, "forecast_config_invalid", "a location store and a provider are required")
	}
	return &Service{locations: l, provider: p}, nil
}

// ForStation returns the forecast for the location of the station. It returns
// the error of locations.NotFound for a station that has no location.
func (s *Service) ForStation(ctx context.Context, station stations.StationID) (Forecast, error) {
	loc, err := s.locations.Get(ctx, station)
	if err != nil {
		return Forecast{}, err
	}
	return s.provider.Fetch(ctx, loc.Latitude, loc.Longitude)
}
