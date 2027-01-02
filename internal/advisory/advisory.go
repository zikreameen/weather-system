// Package advisory turns the weather forecast and the latest readings of a
// station into short pieces of advice for farmers: frost and heat warnings, a
// hint to irrigate or to wait for rain, good hours to spray, fungal disease
// risk and strong wind.
//
// The rules are plain code with fixed thresholds (see DefaultThresholds, all of
// them PROPOSED and to be reviewed by an agronomist). Nothing is stored: advice
// is worked out every time it is asked for, from the data of that moment.
package advisory

import (
	"time"

	"github.com/zikriyonium/TGS/internal/platform/apperr"
)

// Severity says how much attention an advisory needs.
type Severity string

// SeverityInfo is for good-to-know advice.
const SeverityInfo Severity = "info"

// SeverityWatch means conditions to keep an eye on.
const SeverityWatch Severity = "watch"

// SeverityWarning means action is probably needed.
const SeverityWarning Severity = "warning"

// Rank orders severities: warning above watch above info.
func (s Severity) Rank() int {
	switch s {
	case SeverityWarning:
		return 3
	case SeverityWatch:
		return 2
	case SeverityInfo:
		return 1
	}
	return 0
}

// Window is a period of time.
type Window struct {
	From time.Time
	To   time.Time
}

// Advisory is one piece of advice. Code identifies the kind and stays the same
// when the wording changes, so the app can translate by code.
type Advisory struct {
	Code       string
	Severity   Severity
	Title      string
	Message    string
	ValidFrom  time.Time
	ValidUntil time.Time

	// Evidence holds the numbers the advice is based on.
	Evidence map[string]float64

	// Windows are the hours that are good for something (spraying).
	Windows []Window
}

// Thresholds are the limits the rules use. Temperatures are in degrees
// Celsius, wind in km/h, rain in millimetres, shares in percent.
type Thresholds struct {
	FrostWatchC   float64
	FrostWarningC float64

	HeatWatchC   float64
	HeatWarningC float64

	// RainDelayMM and RainDelayProbabilityPct: this much rain with at least
	// this chance of it makes irrigation and spraying pointless.
	RainDelayMM             float64
	RainDelayProbabilityPct float64

	// SoilDryPct and SoilVeryDryPct: soil moisture below which irrigation is
	// advised (watch) and urgent (warning).
	SoilDryPct     float64
	SoilVeryDryPct float64

	// A good hour for spraying has at most this wind and chance of rain, no
	// rain and a temperature in range; at least SprayMinHours in a row make a
	// window.
	SprayMaxWindKmh            float64
	SprayMaxRainProbabilityPct float64
	SprayMinTempC              float64
	SprayMaxTempC              float64
	SprayMinHours              int

	// Fungal disease is likely when the air is this humid and warm for at least
	// DiseaseMinHours of the next 48 hours.
	DiseaseHumidityPct float64
	DiseaseMinTempC    float64
	DiseaseMaxTempC    float64
	DiseaseMinHours    int

	StrongWindKmh float64

	// MaxReadingAge is how old a reading may be and still be used.
	MaxReadingAge time.Duration
}

// DefaultThresholds returns the proposed thresholds.
func DefaultThresholds() Thresholds {
	return Thresholds{
		FrostWatchC: 4, FrostWarningC: 2,
		HeatWatchC: 40, HeatWarningC: 44,
		RainDelayMM: 5, RainDelayProbabilityPct: 60,
		SoilDryPct: 20, SoilVeryDryPct: 10,
		SprayMaxWindKmh: 15, SprayMaxRainProbabilityPct: 20, SprayMinTempC: 10, SprayMaxTempC: 35, SprayMinHours: 3,
		DiseaseHumidityPct: 85, DiseaseMinTempC: 20, DiseaseMaxTempC: 30, DiseaseMinHours: 12,
		StrongWindKmh: 40,
		MaxReadingAge: 30 * time.Minute,
	}
}

// Validate reports whether the thresholds make sense together.
func (t Thresholds) Validate() error {
	bad := func(msg string) error { return apperr.New(apperr.KindInvalid, "advisory_config_invalid", msg) }
	switch {
	case !(t.FrostWarningC < t.FrostWatchC):
		return bad("the frost warning limit must be below the frost watch limit")
	case !(t.HeatWatchC < t.HeatWarningC):
		return bad("the heat watch limit must be below the heat warning limit")
	case t.RainDelayMM <= 0 || t.RainDelayProbabilityPct < 0 || t.RainDelayProbabilityPct > 100:
		return bad("the rain limits are not valid")
	case !(0 < t.SoilVeryDryPct && t.SoilVeryDryPct < t.SoilDryPct && t.SoilDryPct <= 100):
		return bad("the soil limits must satisfy 0 < very dry < dry <= 100")
	case t.SprayMaxWindKmh <= 0 || t.SprayMaxRainProbabilityPct < 0 || t.SprayMaxRainProbabilityPct > 100 || !(t.SprayMinTempC < t.SprayMaxTempC) || t.SprayMinHours < 1:
		return bad("the spraying limits are not valid")
	case t.DiseaseHumidityPct <= 0 || t.DiseaseHumidityPct > 100 || !(t.DiseaseMinTempC < t.DiseaseMaxTempC) || t.DiseaseMinHours < 1 || t.DiseaseMinHours > 48:
		return bad("the disease limits are not valid")
	case t.StrongWindKmh <= 0:
		return bad("the strong wind limit must be positive")
	case t.MaxReadingAge <= 0:
		return bad("the reading age must be positive")
	}
	return nil
}
