package forecast

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
)

const freeBaseURL = "https://api.open-meteo.com"

const customerBaseURL = "https://customer-api.open-meteo.com"

const maxResponseBytes = 4 << 20

const maxHours = 16 * 24

const maxDays = 16

const providerName = "open-meteo"

const timezoneName = "Asia/Kolkata"

const defaultOffsetSeconds = 19800

var hourlyVariables = []string{"temperature_2m", "relative_humidity_2m", "precipitation", "precipitation_probability", "wind_speed_10m"}

var dailyVariables = []string{"temperature_2m_max", "temperature_2m_min", "precipitation_sum", "precipitation_probability_max"}

// HTTPClient sends a request. *http.Client implements it.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// OpenMeteoConfig configures an OpenMeteo provider.
type OpenMeteoConfig struct {
	// APIKey is the key of a paid Open-Meteo subscription. The free service
	// may only be used for non-commercial purposes; commercial use needs a
	// key. With a key the customer host is used by default.
	APIKey string

	// BaseURL overrides the host. Empty selects api.open-meteo.com, or
	// customer-api.open-meteo.com when there is a key. It must use https
	// unless AllowInsecureHTTP is set.
	BaseURL string

	// AllowInsecureHTTP allows an http BaseURL (for tests).
	AllowInsecureHTTP bool

	// Client sends the requests. Nil uses a client that does not follow
	// redirects and gives up after Timeout.
	Client HTTPClient

	// Timeout is the time one request may take. Zero selects 10 seconds.
	Timeout time.Duration

	// Days is how many days to ask for, 1 to 16. Zero selects 7.
	Days int
}

// OpenMeteo is a Provider that uses Open-Meteo.
type OpenMeteo struct {
	cfg  OpenMeteoConfig
	base *url.URL
	clk  clock.Clock
}

var _ Provider = (*OpenMeteo)(nil)

// NewOpenMeteo creates an OpenMeteo provider. A nil clk uses the system clock.
func NewOpenMeteo(cfg OpenMeteoConfig, clk clock.Clock) (*OpenMeteo, error) {
	invalid := func(msg string) error {
		return apperr.New(apperr.KindInvalid, "forecast_config_invalid", msg)
	}
	if len(cfg.APIKey) > 200 || strings.ContainsAny(cfg.APIKey, "\r\n\x00") {
		return nil, invalid("the API key is not valid")
	}
	if cfg.Timeout < 0 || cfg.Days < 0 || cfg.Days > maxDays {
		return nil, invalid("the timeout must not be negative and the number of days must be 1 to 16")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.Days == 0 {
		cfg.Days = 7
	}

	raw := cfg.BaseURL
	if raw == "" {
		raw = freeBaseURL
		if cfg.APIKey != "" {
			raw = customerBaseURL
		}
	}
	base, err := url.Parse(raw)
	if err != nil || base.Host == "" || (base.Scheme != "https" && !(base.Scheme == "http" && cfg.AllowInsecureHTTP)) {
		return nil, invalid("the base URL must be an https address")
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{
			Timeout:       cfg.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if clk == nil {
		clk = clock.System{}
	}
	return &OpenMeteo{cfg: cfg, base: base, clk: clk}, nil
}

// Name implements Provider.
func (o *OpenMeteo) Name() string { return providerName }

type omHourly struct {
	Time                     []string   `json:"time"`
	Temperature              []*float64 `json:"temperature_2m"`
	Humidity                 []*float64 `json:"relative_humidity_2m"`
	Precipitation            []*float64 `json:"precipitation"`
	PrecipitationProbability []*float64 `json:"precipitation_probability"`
	WindSpeed                []*float64 `json:"wind_speed_10m"`
}

type omDaily struct {
	Time                        []string   `json:"time"`
	TemperatureMax              []*float64 `json:"temperature_2m_max"`
	TemperatureMin              []*float64 `json:"temperature_2m_min"`
	PrecipitationSum            []*float64 `json:"precipitation_sum"`
	PrecipitationProbabilityMax []*float64 `json:"precipitation_probability_max"`
}

type omResponse struct {
	UTCOffsetSeconds *int     `json:"utc_offset_seconds"`
	Timezone         string   `json:"timezone"`
	Hourly           omHourly `json:"hourly"`
	Daily            omDaily  `json:"daily"`
}

func unexpected(msg string) error {
	return apperr.New(apperr.KindInternal, "forecast_unexpected_response", msg)
}

// pick returns the value at index i if it exists and lies between lo and hi.
func pick(values []*float64, i int, lo, hi float64) *float64 {
	if i >= len(values) || values[i] == nil {
		return nil
	}
	v := *values[i]
	if math.IsNaN(v) || math.IsInf(v, 0) || v < lo || v > hi {
		return nil
	}
	return &v
}

func sameLength(n int, series ...[]*float64) bool {
	for _, s := range series {
		if len(s) != 0 && len(s) != n {
			return false
		}
	}
	return true
}

func parseLocalTime(s string, loc *time.Location) (time.Time, bool) {
	if t, err := time.ParseInLocation("2006-01-02T15:04", s, loc); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

// Fetch implements Provider.
func (o *OpenMeteo) Fetch(ctx context.Context, lat, lon float64) (Forecast, error) {
	if math.IsNaN(lat) || math.IsInf(lat, 0) || math.IsNaN(lon) || math.IsInf(lon, 0) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return Forecast{}, apperr.New(apperr.KindInvalid, "forecast_location_invalid", "the coordinates are not valid")
	}
	lat, lon = math.Round(lat*100)/100, math.Round(lon*100)/100

	u := o.base.JoinPath("v1", "forecast")
	q := url.Values{}
	q.Set("latitude", strconv.FormatFloat(lat, 'f', 2, 64))
	q.Set("longitude", strconv.FormatFloat(lon, 'f', 2, 64))
	q.Set("hourly", strings.Join(hourlyVariables, ","))
	q.Set("daily", strings.Join(dailyVariables, ","))
	q.Set("timezone", timezoneName)
	q.Set("forecast_days", strconv.Itoa(o.cfg.Days))
	if o.cfg.APIKey != "" {
		q.Set("apikey", o.cfg.APIKey)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Forecast{}, apperr.New(apperr.KindInternal, "forecast_request_invalid", "the request could not be built")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := o.cfg.Client.Do(req)
	if err != nil {
		// The error of the HTTP client contains the address, with the API key
		// in it. It is not kept.
		if ctx.Err() != nil {
			return Forecast{}, ctx.Err()
		}
		return Forecast{}, apperr.New(apperr.KindUnavailable, "forecast_unavailable", "the weather service cannot be reached")
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusTooManyRequests:
		return Forecast{}, apperr.New(apperr.KindUnavailable, "forecast_rate_limited", "the weather service is busy, try again later")
	case resp.StatusCode >= 500:
		return Forecast{}, apperr.New(apperr.KindUnavailable, "forecast_unavailable", "the weather service is not working at the moment")
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return Forecast{}, apperr.New(apperr.KindInternal, "forecast_credentials_invalid", "the weather service refused the API key")
	default:
		return Forecast{}, apperr.New(apperr.KindInternal, "forecast_rejected", "the weather service refused the request")
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return Forecast{}, apperr.New(apperr.KindUnavailable, "forecast_unavailable", "the answer of the weather service was cut off")
	}
	if len(data) > maxResponseBytes {
		return Forecast{}, unexpected("the answer is too large")
	}

	var r omResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return Forecast{}, unexpected("the answer is not JSON of the expected shape")
	}
	return o.convert(r, lat, lon)
}

func (o *OpenMeteo) convert(r omResponse, lat, lon float64) (Forecast, error) {
	offset := defaultOffsetSeconds
	if r.UTCOffsetSeconds != nil {
		offset = *r.UTCOffsetSeconds
	}
	if offset < -18*3600 || offset > 18*3600 {
		return Forecast{}, unexpected("the time offset is not plausible")
	}
	zone := time.FixedZone("", offset)

	h := r.Hourly
	if len(h.Time) == 0 || len(h.Time) > maxHours ||
		!sameLength(len(h.Time), h.Temperature, h.Humidity, h.Precipitation, h.PrecipitationProbability, h.WindSpeed) {
		return Forecast{}, unexpected("the hourly forecast is missing or its parts differ in length")
	}
	d := r.Daily
	if len(d.Time) == 0 || len(d.Time) > maxDays ||
		!sameLength(len(d.Time), d.TemperatureMax, d.TemperatureMin, d.PrecipitationSum, d.PrecipitationProbabilityMax) {
		return Forecast{}, unexpected("the daily forecast is missing or its parts differ in length")
	}

	out := Forecast{
		Latitude:  lat,
		Longitude: lon,
		Timezone:  r.Timezone,
		Provider:  providerName,
		FetchedAt: o.clk.Now().UTC(),
		Hourly:    make([]Hour, 0, len(h.Time)),
		Daily:     make([]Day, 0, len(d.Time)),
	}
	if out.Timezone == "" || len(out.Timezone) > 64 {
		out.Timezone = timezoneName
	}

	for i, s := range h.Time {
		t, ok := parseLocalTime(s, zone)
		if !ok {
			return Forecast{}, unexpected("an hour has a time that cannot be read")
		}
		out.Hourly = append(out.Hourly, Hour{
			Time:                        t,
			TemperatureC:                pick(h.Temperature, i, -90, 70),
			HumidityPct:                 pick(h.Humidity, i, 0, 100),
			PrecipitationMM:             pick(h.Precipitation, i, 0, 2000),
			PrecipitationProbabilityPct: pick(h.PrecipitationProbability, i, 0, 100),
			WindKmh:                     pick(h.WindSpeed, i, 0, 500),
		})
	}
	for i, s := range d.Time {
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return Forecast{}, unexpected("a day has a date that cannot be read")
		}
		out.Daily = append(out.Daily, Day{
			Date:                           s,
			TemperatureMaxC:                pick(d.TemperatureMax, i, -90, 70),
			TemperatureMinC:                pick(d.TemperatureMin, i, -90, 70),
			PrecipitationSumMM:             pick(d.PrecipitationSum, i, 0, 5000),
			PrecipitationProbabilityMaxPct: pick(d.PrecipitationProbabilityMax, i, 0, 100),
		})
	}
	return out, nil
}
