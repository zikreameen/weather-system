package advisory

import (
	"fmt"
	"slices"
	"time"

	"github.com/zikriyonium/TGS/internal/forecast"
)

var ist = time.FixedZone("IST", 19800)

// Readings are the newest readings of a station. A value is nil when the
// station did not report it or its sensor is faulted.
type Readings struct {
	At              time.Time
	TemperatureC    *float64
	HumidityPct     *float64
	SoilMoisturePct *float64
}

// Input is what the rules look at. Forecast is nil when there is none, Readings
// when the station has not reported.
type Input struct {
	Now      time.Time
	Forecast *forecast.Forecast
	Readings *Readings
}

// hoursBetween returns the forecast hours that are not over yet at now and that
// start within span, oldest first.
func hoursBetween(fc *forecast.Forecast, now time.Time, span time.Duration) []forecast.Hour {
	var out []forecast.Hour
	end := now.Add(span)
	for _, h := range fc.Hourly {
		if h.Time.Add(time.Hour).After(now) && h.Time.Before(end) {
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b forecast.Hour) int { return a.Time.Compare(b.Time) })
	return out
}

// daysAhead returns the forecast of today (in India) and the following days, n
// days in all.
func daysAhead(fc *forecast.Forecast, now time.Time, n int) []forecast.Day {
	local := now.In(ist)
	first := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, ist)
	var out []forecast.Day
	for _, d := range fc.Daily {
		t, err := time.ParseInLocation("2006-01-02", d.Date, ist)
		if err != nil || t.Before(first) || !t.Before(first.AddDate(0, 0, n)) {
			continue
		}
		out = append(out, d)
	}
	return out
}

func dayBounds(date string) (time.Time, time.Time) {
	start, err := time.ParseInLocation("2006-01-02", date, ist)
	if err != nil {
		return time.Time{}, time.Time{}
	}
	return start.UTC(), start.AddDate(0, 0, 1).UTC()
}

func notBefore(t, floor time.Time) time.Time {
	if t.Before(floor) {
		return floor
	}
	return t
}

func rainBetween(fc *forecast.Forecast, now time.Time, span time.Duration) (sumMM, maxProbPct float64) {
	for _, h := range hoursBetween(fc, now, span) {
		if h.PrecipitationMM != nil {
			sumMM += *h.PrecipitationMM
		}
		if h.PrecipitationProbabilityPct != nil && *h.PrecipitationProbabilityPct > maxProbPct {
			maxProbPct = *h.PrecipitationProbabilityPct
		}
	}
	return sumMM, maxProbPct
}

func frost(fc *forecast.Forecast, now time.Time, th Thresholds) []Advisory {
	var lowest float64
	var date string
	found := false
	for _, d := range daysAhead(fc, now, 3) {
		if d.TemperatureMinC != nil && (!found || *d.TemperatureMinC < lowest) {
			lowest, date, found = *d.TemperatureMinC, d.Date, true
		}
	}
	if !found || lowest > th.FrostWatchC {
		return nil
	}
	severity := SeverityWatch
	if lowest <= th.FrostWarningC {
		severity = SeverityWarning
	}
	from, until := dayBounds(date)
	return []Advisory{{
		Code: "frost_risk", Severity: severity, Title: "Frost risk",
		Message: fmt.Sprintf("A minimum temperature of about %.1f °C is expected on %s. Protect frost-sensitive crops: a light irrigation in the evening and covering seedlings help.", lowest, date),
		ValidFrom: notBefore(from, now), ValidUntil: until,
		Evidence: map[string]float64{"min_temperature_c": lowest},
	}}
}

func heat(fc *forecast.Forecast, now time.Time, th Thresholds) []Advisory {
	var highest float64
	var date string
	found := false
	for _, d := range daysAhead(fc, now, 3) {
		if d.TemperatureMaxC != nil && (!found || *d.TemperatureMaxC > highest) {
			highest, date, found = *d.TemperatureMaxC, d.Date, true
		}
	}
	if !found || highest < th.HeatWatchC {
		return nil
	}
	severity := SeverityWatch
	if highest >= th.HeatWarningC {
		severity = SeverityWarning
	}
	from, until := dayBounds(date)
	return []Advisory{{
		Code: "heat_stress", Severity: severity, Title: "Heat stress",
		Message: fmt.Sprintf("A maximum temperature of about %.1f °C is expected on %s. Irrigate in the early morning or evening and avoid field work in the afternoon.", highest, date),
		ValidFrom: notBefore(from, now), ValidUntil: until,
		Evidence: map[string]float64{"max_temperature_c": highest},
	}}
}

func rainExpected(fc *forecast.Forecast, now time.Time, th Thresholds) []Advisory {
	sum, prob := rainBetween(fc, now, 24*time.Hour)
	if sum < th.RainDelayMM || prob < th.RainDelayProbabilityPct {
		return nil
	}
	return []Advisory{{
		Code: "rain_expected", Severity: SeverityInfo, Title: "Rain expected",
		Message: fmt.Sprintf("About %.0f mm of rain is expected in the next 24 hours. Delay irrigation, spraying and fertiliser.", sum),
		ValidFrom: now, ValidUntil: now.Add(24 * time.Hour),
		Evidence: map[string]float64{"precipitation_mm_24h": sum, "max_probability_pct": prob},
	}}
}

func irrigation(in Input, th Thresholds) []Advisory {
	r := in.Readings
	if r == nil || r.SoilMoisturePct == nil || in.Now.Sub(r.At) > th.MaxReadingAge || r.At.After(in.Now.Add(5*time.Minute)) {
		return nil
	}
	soil := *r.SoilMoisturePct
	if soil >= th.SoilDryPct {
		return nil
	}
	evidence := map[string]float64{"soil_moisture_pct": soil}

	if in.Forecast != nil {
		sum, prob := rainBetween(in.Forecast, in.Now, 48*time.Hour)
		evidence["precipitation_mm_48h"] = sum
		if sum >= th.RainDelayMM && prob >= th.RainDelayProbabilityPct {
			return []Advisory{{
				Code: "soil_dry_rain_expected", Severity: SeverityInfo, Title: "Soil is dry, rain is expected",
				Message: fmt.Sprintf("Soil moisture is %.0f%%, but about %.0f mm of rain is expected in the next 48 hours. Wait before irrigating.", soil, sum),
				ValidFrom: in.Now, ValidUntil: in.Now.Add(48 * time.Hour), Evidence: evidence,
			}}
		}
	}

	severity := SeverityWatch
	if soil < th.SoilVeryDryPct {
		severity = SeverityWarning
	}
	return []Advisory{{
		Code: "irrigation_needed", Severity: severity, Title: "Irrigation needed",
		Message: fmt.Sprintf("Soil moisture is %.0f%%, which is dry. Irrigate in the next day.", soil),
		ValidFrom: in.Now, ValidUntil: in.Now.Add(24 * time.Hour), Evidence: evidence,
	}}
}

func goodForSpraying(h forecast.Hour, th Thresholds) bool {
	if h.WindKmh == nil || h.PrecipitationMM == nil || h.PrecipitationProbabilityPct == nil || h.TemperatureC == nil {
		return false
	}
	return *h.WindKmh <= th.SprayMaxWindKmh &&
		*h.PrecipitationMM <= 0.1 &&
		*h.PrecipitationProbabilityPct <= th.SprayMaxRainProbabilityPct &&
		*h.TemperatureC >= th.SprayMinTempC && *h.TemperatureC <= th.SprayMaxTempC
}

func spray(fc *forecast.Forecast, now time.Time, th Thresholds) []Advisory {
	const maxWindows = 3
	var windows []Window
	var run []forecast.Hour

	flush := func() {
		if len(run) >= th.SprayMinHours && len(windows) < maxWindows {
			from := notBefore(run[0].Time, now)
			windows = append(windows, Window{From: from, To: run[len(run)-1].Time.Add(time.Hour)})
		}
		run = nil
	}
	for _, h := range hoursBetween(fc, now, 48*time.Hour) {
		if !goodForSpraying(h, th) {
			flush()
			continue
		}
		if len(run) > 0 && !run[len(run)-1].Time.Add(time.Hour).Equal(h.Time) {
			flush()
		}
		run = append(run, h)
	}
	flush()

	if len(windows) == 0 {
		return nil
	}
	best := windows[0]
	return []Advisory{{
		Code: "spray_window", Severity: SeverityInfo, Title: "Good time to spray",
		Message: "Calm and dry hours are coming up in the next 48 hours: a good time to spray. Spray early in the morning or in the evening.",
		ValidFrom: best.From, ValidUntil: windows[len(windows)-1].To,
		Evidence: map[string]float64{"windows": float64(len(windows)), "first_window_hours": best.To.Sub(best.From).Hours()},
		Windows:  windows,
	}}
}

func disease(fc *forecast.Forecast, now time.Time, th Thresholds) []Advisory {
	count := 0
	for _, h := range hoursBetween(fc, now, 48*time.Hour) {
		if h.HumidityPct != nil && h.TemperatureC != nil &&
			*h.HumidityPct >= th.DiseaseHumidityPct && *h.TemperatureC >= th.DiseaseMinTempC && *h.TemperatureC <= th.DiseaseMaxTempC {
			count++
		}
	}
	if count < th.DiseaseMinHours {
		return nil
	}
	return []Advisory{{
		Code: "fungal_disease_risk", Severity: SeverityWatch, Title: "Fungal disease risk",
		Message: fmt.Sprintf("Humid and warm weather is expected for about %d hours in the next 48 hours. Check the crop for leaf spots and mildew.", count),
		ValidFrom: now, ValidUntil: now.Add(48 * time.Hour),
		Evidence: map[string]float64{"humid_hours_48h": float64(count)},
	}}
}

func strongWind(fc *forecast.Forecast, now time.Time, th Thresholds) []Advisory {
	var highest float64
	for _, h := range hoursBetween(fc, now, 24*time.Hour) {
		if h.WindKmh != nil && *h.WindKmh > highest {
			highest = *h.WindKmh
		}
	}
	if highest < th.StrongWindKmh {
		return nil
	}
	return []Advisory{{
		Code: "strong_wind", Severity: SeverityWatch, Title: "Strong wind",
		Message: fmt.Sprintf("Wind of up to %.0f km/h is expected in the next 24 hours. Support tall crops and do not spray.", highest),
		ValidFrom: now, ValidUntil: now.Add(24 * time.Hour),
		Evidence: map[string]float64{"max_wind_kmh": highest},
	}}
}

// Evaluate applies the rules and returns the advice, the most serious first
// and, within a severity, in order of code.
func Evaluate(in Input, th Thresholds) []Advisory {
	now := in.Now.UTC()
	in.Now = now

	var out []Advisory
	if fc := in.Forecast; fc != nil {
		out = append(out, frost(fc, now, th)...)
		out = append(out, heat(fc, now, th)...)
		out = append(out, rainExpected(fc, now, th)...)
		out = append(out, spray(fc, now, th)...)
		out = append(out, disease(fc, now, th)...)
		out = append(out, strongWind(fc, now, th)...)
	}
	out = append(out, irrigation(in, th)...)

	slices.SortStableFunc(out, func(a, b Advisory) int {
		if a.Severity.Rank() != b.Severity.Rank() {
			return b.Severity.Rank() - a.Severity.Rank()
		}
		switch {
		case a.Code < b.Code:
			return -1
		case a.Code > b.Code:
			return 1
		}
		return 0
	})
	return out
}
