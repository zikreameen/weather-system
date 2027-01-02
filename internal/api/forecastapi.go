package api

import (
	"log/slog"
	"net/http"

	"github.com/zikriyonium/TGS/internal/authz"
	"github.com/zikriyonium/TGS/internal/forecast"
	"github.com/zikriyonium/TGS/internal/identity"
	"github.com/zikriyonium/TGS/internal/locations"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
	"github.com/zikriyonium/TGS/internal/platform/httpx"
	"github.com/zikriyonium/TGS/internal/stations"
)

const maxLocationBody = 512

// ForecastDeps are the collaborators of ForecastAPI.
type ForecastDeps struct {
	// Reader finds stations. Required.
	Reader Reader

	// Locations keeps where the stations are. Required.
	Locations locations.Store

	// Forecast gives the forecast of a station. Nil switches the forecast
	// endpoint off (404); the location endpoints still work.
	Forecast *forecast.Service

	// Clock supplies the current time. Nil uses the system clock.
	Clock clock.Clock

	// Logger receives audit messages. Nil uses slog.Default().
	Logger *slog.Logger
}

// ForecastAPI serves the weather forecast of a station and the location it is
// made for. Like the other admin endpoints they are not part of the public
// OpenAPI contract (see docs/forecast.md). Routes needs the authentication
// middleware in front of it.
type ForecastAPI struct {
	d ForecastDeps
}

// NewForecastAPI creates a ForecastAPI.
func NewForecastAPI(d ForecastDeps) (*ForecastAPI, error) {
	if d.Reader == nil || d.Locations == nil {
		return nil, apperr.New(apperr.KindInvalid, "api_config_invalid", "a reader and a location store are required")
	}
	if d.Clock == nil {
		d.Clock = clock.System{}
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &ForecastAPI{d: d}, nil
}

// Routes returns the handler of the forecast and location endpoints.
func (f *ForecastAPI) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/stations/{stationId}/forecast", f.getForecast)
	mux.HandleFunc("GET /v1/stations/{stationId}/location", f.getLocation)
	mux.HandleFunc("PUT /v1/stations/{stationId}/location", f.putLocation)
	mux.HandleFunc("DELETE /v1/stations/{stationId}/location", f.deleteLocation)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteError(w, apperr.New(apperr.KindNotFound, "route_not_found", "no such endpoint"))
	})
	return mux
}

func (f *ForecastAPI) fail(w http.ResponseWriter, r *http.Request, err error) {
	if status := httpx.Status(err); status >= 500 && status != http.StatusServiceUnavailable {
		f.d.Logger.ErrorContext(r.Context(), "request failed", "error", err)
	}
	httpx.WriteError(w, err)
}

// authorise resolves the station and checks the permission. A station the
// caller may not see is 404; one they can see but may not change is 403.
func (f *ForecastAPI) authorise(w http.ResponseWriter, r *http.Request, perm authz.Permission) (authz.Principal, stations.Station, bool) {
	p, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpx.WriteError(w, apperr.New(apperr.KindUnauthenticated, "unauthenticated", "authentication required"))
		return authz.Principal{}, stations.Station{}, false
	}
	id, err := stations.ParseStationID(r.PathValue("stationId"))
	if err != nil || !p.Can(authz.PermStationRead, authz.Station(id.String())) {
		httpx.WriteError(w, apperr.New(apperr.KindNotFound, "station_not_found", "station not found"))
		return authz.Principal{}, stations.Station{}, false
	}
	if perm != authz.PermStationRead && !p.Can(perm, authz.Station(id.String())) {
		f.fail(w, r, apperr.New(apperr.KindPermissionDenied, "permission_denied", "you may not do this at this station"))
		return authz.Principal{}, stations.Station{}, false
	}
	st, err := f.d.Reader.GetStation(r.Context(), id)
	if err != nil {
		f.fail(w, r, err)
		return authz.Principal{}, stations.Station{}, false
	}
	return p, st, true
}

func optFloat(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func forecastJSON(station stations.StationID, fc forecast.Forecast) map[string]any {
	hourly := make([]any, 0, len(fc.Hourly))
	for _, h := range fc.Hourly {
		hourly = append(hourly, map[string]any{
			"time":                          formatTime(h.Time),
			"temperature_c":                 optFloat(h.TemperatureC),
			"humidity_pct":                  optFloat(h.HumidityPct),
			"precipitation_mm":              optFloat(h.PrecipitationMM),
			"precipitation_probability_pct": optFloat(h.PrecipitationProbabilityPct),
			"wind_kmh":                      optFloat(h.WindKmh),
		})
	}
	daily := make([]any, 0, len(fc.Daily))
	for _, d := range fc.Daily {
		daily = append(daily, map[string]any{
			"date":                              d.Date,
			"temperature_max_c":                 optFloat(d.TemperatureMaxC),
			"temperature_min_c":                 optFloat(d.TemperatureMinC),
			"precipitation_sum_mm":              optFloat(d.PrecipitationSumMM),
			"precipitation_probability_max_pct": optFloat(d.PrecipitationProbabilityMaxPct),
		})
	}
	return map[string]any{
		"station_id": station.String(),
		"latitude":   fc.Latitude,
		"longitude":  fc.Longitude,
		"timezone":   fc.Timezone,
		"provider":   fc.Provider,
		"fetched_at": formatTime(fc.FetchedAt),
		"stale":      fc.Stale,
		"hourly":     hourly,
		"daily":      daily,
	}
}

func locationJSON(l locations.Location) map[string]any {
	return map[string]any{
		"station_id": l.Station.String(),
		"latitude":   l.Latitude,
		"longitude":  l.Longitude,
		"updated_at": formatTime(l.UpdatedAt),
	}
}

func (f *ForecastAPI) getForecast(w http.ResponseWriter, r *http.Request) {
	_, st, ok := f.authorise(w, r, authz.PermAdvisoryRead)
	if !ok {
		return
	}
	if f.d.Forecast == nil {
		httpx.WriteError(w, apperr.New(apperr.KindNotFound, "route_not_found", "no such endpoint"))
		return
	}
	fc, err := f.d.Forecast.ForStation(r.Context(), st.ID)
	if err != nil {
		f.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, forecastJSON(st.ID, fc))
}

func (f *ForecastAPI) getLocation(w http.ResponseWriter, r *http.Request) {
	_, st, ok := f.authorise(w, r, authz.PermStationRead)
	if !ok {
		return
	}
	loc, err := f.d.Locations.Get(r.Context(), st.ID)
	if err != nil {
		f.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, locationJSON(loc))
}

func (f *ForecastAPI) putLocation(w http.ResponseWriter, r *http.Request) {
	p, st, ok := f.authorise(w, r, authz.PermConfigWrite)
	if !ok {
		return
	}
	var req struct {
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
	}
	if err := httpx.DecodeJSON(w, r, &req, maxLocationBody); err != nil {
		f.fail(w, r, err)
		return
	}
	if req.Latitude == nil || req.Longitude == nil {
		f.fail(w, r, apperr.New(apperr.KindInvalid, "location_invalid", "give both latitude and longitude"))
		return
	}

	loc, err := f.d.Locations.Put(r.Context(), st.ID, *req.Latitude, *req.Longitude, p.ID, f.d.Clock.Now().UTC())
	if err != nil {
		f.fail(w, r, err)
		return
	}
	f.d.Logger.InfoContext(r.Context(), "audit", "action", "station_location_changed", "actor", p.ID, "station", st.ID.String())
	httpx.WriteJSON(w, http.StatusOK, locationJSON(loc))
}

func (f *ForecastAPI) deleteLocation(w http.ResponseWriter, r *http.Request) {
	p, st, ok := f.authorise(w, r, authz.PermConfigWrite)
	if !ok {
		return
	}
	if err := f.d.Locations.Delete(r.Context(), st.ID); err != nil {
		f.fail(w, r, err)
		return
	}
	f.d.Logger.InfoContext(r.Context(), "audit", "action", "station_location_removed", "actor", p.ID, "station", st.ID.String())
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
