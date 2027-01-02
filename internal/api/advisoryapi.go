package api

import (
	"log/slog"
	"net/http"

	"github.com/zikriyonium/TGS/internal/advisory"
	"github.com/zikriyonium/TGS/internal/authz"
	"github.com/zikriyonium/TGS/internal/identity"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/httpx"
	"github.com/zikriyonium/TGS/internal/stations"
)

// AdvisoryAPI serves the advice for a station: GET
// /v1/stations/{stationId}/advisories. Like the other admin endpoints it is not
// part of the public OpenAPI contract (see docs/advisory.md). Routes needs the
// authentication middleware in front of it.
type AdvisoryAPI struct {
	svc    *advisory.Service
	reader Reader
	log    *slog.Logger
}

// NewAdvisoryAPI creates an AdvisoryAPI. A nil logger uses slog.Default().
func NewAdvisoryAPI(svc *advisory.Service, reader Reader, logger *slog.Logger) (*AdvisoryAPI, error) {
	if svc == nil || reader == nil {
		return nil, apperr.New(apperr.KindInvalid, "api_config_invalid", "the advisory service and a reader are required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &AdvisoryAPI{svc: svc, reader: reader, log: logger}, nil
}

// Routes returns the handler of the advisory endpoint.
func (a *AdvisoryAPI) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/stations/{stationId}/advisories", a.list)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteError(w, apperr.New(apperr.KindNotFound, "route_not_found", "no such endpoint"))
	})
	return mux
}

func (a *AdvisoryAPI) fail(w http.ResponseWriter, r *http.Request, err error) {
	if status := httpx.Status(err); status >= 500 && status != http.StatusServiceUnavailable {
		a.log.ErrorContext(r.Context(), "request failed", "error", err)
	}
	httpx.WriteError(w, err)
}

func advisoryJSON(a advisory.Advisory) map[string]any {
	evidence := make(map[string]any, len(a.Evidence))
	for k, v := range a.Evidence {
		evidence[k] = v
	}
	windows := make([]any, 0, len(a.Windows))
	for _, w := range a.Windows {
		windows = append(windows, map[string]any{"from": formatTime(w.From), "to": formatTime(w.To)})
	}
	return map[string]any{
		"code":        a.Code,
		"severity":    string(a.Severity),
		"title":       a.Title,
		"message":     a.Message,
		"valid_from":  formatTime(a.ValidFrom),
		"valid_until": formatTime(a.ValidUntil),
		"evidence":    evidence,
		"windows":     windows,
	}
}

func (a *AdvisoryAPI) list(w http.ResponseWriter, r *http.Request) {
	p, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpx.WriteError(w, apperr.New(apperr.KindUnauthenticated, "unauthenticated", "authentication required"))
		return
	}
	id, err := stations.ParseStationID(r.PathValue("stationId"))
	if err != nil || !p.Can(authz.PermStationRead, authz.Station(id.String())) {
		httpx.WriteError(w, apperr.New(apperr.KindNotFound, "station_not_found", "station not found"))
		return
	}
	if !p.Can(authz.PermAdvisoryRead, authz.Station(id.String())) {
		a.fail(w, r, apperr.New(apperr.KindPermissionDenied, "permission_denied", "you may not read the advice of this station"))
		return
	}
	st, err := a.reader.GetStation(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}

	res, err := a.svc.ForStation(r.Context(), st.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	items := make([]any, 0, len(res.Items))
	for _, item := range res.Items {
		items = append(items, advisoryJSON(item))
	}

	out := map[string]any{
		"station_id":         st.ID.String(),
		"generated_at":       formatTime(res.GeneratedAt),
		"forecast_available": res.ForecastAvailable,
		"forecast_stale":     res.ForecastStale,
		"readings_at":        nil,
		"items":              items,
	}
	if !res.ReadingsAt.IsZero() {
		out["readings_at"] = formatTime(res.ReadingsAt)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
