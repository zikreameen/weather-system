package advisory

import (
	"testing"
	"time"

	"github.com/zikriyonium/TGS/internal/forecast"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
)

// now is 15:30 in India.
var now = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

// firstHour is the hour of India that contains now: 15:00 to 16:00 IST.
var firstHour = time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC)

func f64(v float64) *float64 { return &v }

// series makes n hours from firstHour on, with nothing known, and lets set fill
// them in.
func series(n int, set func(i int, h *forecast.Hour)) []forecast.Hour {
	hours := make([]forecast.Hour, n)
	for i := range hours {
		hours[i].Time = firstHour.Add(time.Duration(i) * time.Hour)
		if set != nil {
			set(i, &hours[i])
		}
	}
	return hours
}

func days(mins, maxs [4]*float64) []forecast.Day {
	dates := [4]string{"2026-12-06", "2026-12-07", "2026-12-08", "2026-12-09"}
	out := make([]forecast.Day, 4)
	for i := range out {
		out[i] = forecast.Day{Date: dates[i], TemperatureMinC: mins[i], TemperatureMaxC: maxs[i]}
	}
	return out
}

func eval(in Input) []Advisory {
	in.Now = now
	return Evaluate(in, DefaultThresholds())
}

func find(items []Advisory, code string) *Advisory {
	for i := range items {
		if items[i].Code == code {
			return &items[i]
		}
	}
	return nil
}

func codes(items []Advisory) []string {
	out := make([]string, 0, len(items))
	for _, a := range items {
		out = append(out, a.Code)
	}
	return out
}

func TestNothingIsAdvisedWithoutData(t *testing.T) {
	if got := eval(Input{}); len(got) != 0 {
		t.Fatalf("advice = %v, want none", codes(got))
	}
	if got := eval(Input{Forecast: &forecast.Forecast{}}); len(got) != 0 {
		t.Fatalf("an empty forecast gave %v", codes(got))
	}
}

func TestFrost(t *testing.T) {
	nothing := [4]*float64{}
	tests := []struct {
		name string
		mins [4]*float64
		want Severity
		min  float64
		day  string
	}{
		{"a watch", [4]*float64{f64(5), f64(3), f64(6), nil}, SeverityWatch, 3, "2026-12-07"},
		{"a warning", [4]*float64{f64(5), f64(6), f64(1.5), nil}, SeverityWarning, 1.5, "2026-12-08"},
		{"exactly at the watch limit", [4]*float64{f64(4), nil, nil, nil}, SeverityWatch, 4, "2026-12-06"},
		{"exactly at the warning limit", [4]*float64{f64(2), nil, nil, nil}, SeverityWarning, 2, "2026-12-06"},
		{"the coldest day counts", [4]*float64{f64(3.5), f64(-1), f64(2), nil}, SeverityWarning, -1, "2026-12-07"},
	}
	for _, tt := range tests {
		got := find(eval(Input{Forecast: &forecast.Forecast{Daily: days(tt.mins, nothing)}}), "frost_risk")
		if got == nil || got.Severity != tt.want || got.Evidence["min_temperature_c"] != tt.min {
			t.Errorf("%s: advisory = %+v", tt.name, got)
			continue
		}
		start, _ := dayBounds(tt.day)
		if got.ValidFrom.Before(now) || !got.ValidUntil.Equal(start.AddDate(0, 0, 1)) {
			t.Errorf("%s: valid %v to %v", tt.name, got.ValidFrom, got.ValidUntil)
		}
	}

	for name, mins := range map[string][4]*float64{
		"warm":                   {f64(5), f64(6), f64(7), nil},
		"a cold day after three": {f64(8), f64(8), f64(8), f64(-3)},
		"nothing known":          {nil, nil, nil, nil},
	} {
		if got := find(eval(Input{Forecast: &forecast.Forecast{Daily: days(mins, nothing)}}), "frost_risk"); got != nil {
			t.Errorf("%s: unexpected %+v", name, got)
		}
	}
}

func TestFrostOfADayThatIsOverIsIgnored(t *testing.T) {
	yesterday := forecast.Day{Date: "2026-12-05", TemperatureMinC: f64(-5)}
	if got := find(eval(Input{Forecast: &forecast.Forecast{Daily: []forecast.Day{yesterday}}}), "frost_risk"); got != nil {
		t.Fatalf("yesterday's frost must not be advised: %+v", got)
	}
}

func TestHeat(t *testing.T) {
	nothing := [4]*float64{}
	watch := find(eval(Input{Forecast: &forecast.Forecast{Daily: days(nothing, [4]*float64{f64(38), f64(41), nil, nil})}}), "heat_stress")
	if watch == nil || watch.Severity != SeverityWatch || watch.Evidence["max_temperature_c"] != 41 {
		t.Fatalf("watch = %+v", watch)
	}
	warning := find(eval(Input{Forecast: &forecast.Forecast{Daily: days(nothing, [4]*float64{f64(44), nil, nil, nil})}}), "heat_stress")
	if warning == nil || warning.Severity != SeverityWarning {
		t.Fatalf("warning = %+v", warning)
	}
	if got := find(eval(Input{Forecast: &forecast.Forecast{Daily: days(nothing, [4]*float64{f64(39.9), f64(35), nil, nil})}}), "heat_stress"); got != nil {
		t.Fatalf("39.9 is below the limit: %+v", got)
	}
}

func TestRainExpected(t *testing.T) {
	rainy := series(24, func(_ int, h *forecast.Hour) { h.PrecipitationMM, h.PrecipitationProbabilityPct = f64(0.5), f64(70) })
	got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: rainy}}), "rain_expected")
	if got == nil || got.Severity != SeverityInfo || got.Evidence["precipitation_mm_24h"] != 12 || got.Evidence["max_probability_pct"] != 70 {
		t.Fatalf("advisory = %+v", got)
	}
	if !got.ValidFrom.Equal(now) || !got.ValidUntil.Equal(now.Add(24*time.Hour)) {
		t.Errorf("valid %v to %v", got.ValidFrom, got.ValidUntil)
	}

	unlikely := series(24, func(_ int, h *forecast.Hour) { h.PrecipitationMM, h.PrecipitationProbabilityPct = f64(0.5), f64(30) })
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: unlikely}}), "rain_expected"); got != nil {
		t.Errorf("a low chance of rain must not delay anything: %+v", got)
	}
	light := series(24, func(i int, h *forecast.Hour) {
		h.PrecipitationMM, h.PrecipitationProbabilityPct = f64(0.1), f64(90)
	})
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: light}}), "rain_expected"); got != nil {
		t.Errorf("2.4 mm is too little: %+v", got)
	}
	late := series(48, func(i int, h *forecast.Hour) {
		if i >= 30 {
			h.PrecipitationMM, h.PrecipitationProbabilityPct = f64(5), f64(90)
		}
	})
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: late}}), "rain_expected"); got != nil {
		t.Errorf("rain after 24 hours does not count: %+v", got)
	}
}

func soil(v float64, age time.Duration) *Readings {
	return &Readings{At: now.Add(-age), SoilMoisturePct: f64(v)}
}

func TestIrrigation(t *testing.T) {
	dry := find(eval(Input{Readings: soil(15, time.Minute)}), "irrigation_needed")
	if dry == nil || dry.Severity != SeverityWatch || dry.Evidence["soil_moisture_pct"] != 15 {
		t.Fatalf("dry soil = %+v", dry)
	}
	if _, ok := dry.Evidence["precipitation_mm_48h"]; ok {
		t.Error("without a forecast there is no rain figure")
	}

	veryDry := find(eval(Input{Readings: soil(8, time.Minute)}), "irrigation_needed")
	if veryDry == nil || veryDry.Severity != SeverityWarning {
		t.Fatalf("very dry soil = %+v", veryDry)
	}

	for name, r := range map[string]*Readings{
		"moist soil":                soil(25, time.Minute),
		"soil at the limit":         soil(20, time.Minute),
		"a reading too old":         soil(5, time.Hour),
		"a reading from the future": soil(5, -time.Hour),
		"no soil value":             {At: now, TemperatureC: f64(20)},
		"no readings":               nil,
	} {
		if got := find(eval(Input{Readings: r}), "irrigation_needed"); got != nil {
			t.Errorf("%s: unexpected %+v", name, got)
		}
	}
}

func TestIrrigationWaitsForRain(t *testing.T) {
	rainy := series(48, func(i int, h *forecast.Hour) {
		if i < 12 {
			h.PrecipitationMM, h.PrecipitationProbabilityPct = f64(1), f64(80)
		}
	})
	items := eval(Input{Readings: soil(12, time.Minute), Forecast: &forecast.Forecast{Hourly: rainy}})
	if find(items, "irrigation_needed") != nil {
		t.Fatalf("rain is coming, irrigation must not be advised: %v", codes(items))
	}
	wait := find(items, "soil_dry_rain_expected")
	if wait == nil || wait.Severity != SeverityInfo || wait.Evidence["precipitation_mm_48h"] != 12 || wait.Evidence["soil_moisture_pct"] != 12 {
		t.Fatalf("advisory = %+v", wait)
	}

	dryWeather := series(48, func(_ int, h *forecast.Hour) { h.PrecipitationMM, h.PrecipitationProbabilityPct = f64(0), f64(5) })
	got := find(eval(Input{Readings: soil(12, time.Minute), Forecast: &forecast.Forecast{Hourly: dryWeather}}), "irrigation_needed")
	if got == nil || got.Evidence["precipitation_mm_48h"] != 0 {
		t.Fatalf("no rain coming: %+v", got)
	}
}

func TestSprayWindows(t *testing.T) {
	hours := series(10, func(i int, h *forecast.Hour) {
		h.WindKmh, h.PrecipitationMM, h.PrecipitationProbabilityPct, h.TemperatureC = f64(10), f64(0), f64(10), f64(25)
		if i == 4 {
			h.WindKmh = f64(30)
		}
	})
	got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: hours}}), "spray_window")
	if got == nil || got.Severity != SeverityInfo || len(got.Windows) != 2 {
		t.Fatalf("advisory = %+v", got)
	}
	first, second := got.Windows[0], got.Windows[1]
	if !first.From.Equal(now) || !first.To.Equal(firstHour.Add(4*time.Hour)) {
		t.Errorf("first window = %v to %v; it starts now, not at the beginning of the hour that began already", first.From, first.To)
	}
	if !second.From.Equal(firstHour.Add(5*time.Hour)) || !second.To.Equal(firstHour.Add(10*time.Hour)) {
		t.Errorf("second window = %v to %v", second.From, second.To)
	}
	if !got.ValidFrom.Equal(first.From) || !got.ValidUntil.Equal(second.To) || got.Evidence["windows"] != 2 {
		t.Errorf("valid %v to %v, evidence %v", got.ValidFrom, got.ValidUntil, got.Evidence)
	}
}

func TestSprayNeedsEnoughGoodHoursInARow(t *testing.T) {
	good := func(h *forecast.Hour) {
		h.WindKmh, h.PrecipitationMM, h.PrecipitationProbabilityPct, h.TemperatureC = f64(10), f64(0), f64(10), f64(25)
	}

	tooShort := series(10, func(i int, h *forecast.Hour) {
		if i == 0 || i == 1 || i == 5 || i == 6 {
			good(h)
		}
	})
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: tooShort}}), "spray_window"); got != nil {
		t.Errorf("two good hours in a row are not enough: %+v", got)
	}

	missing := series(6, func(_ int, h *forecast.Hour) {
		good(h)
		h.WindKmh = nil
	})
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: missing}}), "spray_window"); got != nil {
		t.Errorf("an hour with an unknown value is not a good hour: %+v", got)
	}

	for name, mutate := range map[string]func(h *forecast.Hour){
		"wind":        func(h *forecast.Hour) { h.WindKmh = f64(16) },
		"rain":        func(h *forecast.Hour) { h.PrecipitationMM = f64(0.5) },
		"rain chance": func(h *forecast.Hour) { h.PrecipitationProbabilityPct = f64(21) },
		"cold":        func(h *forecast.Hour) { h.TemperatureC = f64(9) },
		"hot":         func(h *forecast.Hour) { h.TemperatureC = f64(36) },
	} {
		hours := series(6, func(_ int, h *forecast.Hour) {
			good(h)
			mutate(h)
		})
		if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: hours}}), "spray_window"); got != nil {
			t.Errorf("%s: unexpected %+v", name, got)
		}
	}

	atTheLimit := series(4, func(_ int, h *forecast.Hour) {
		h.WindKmh, h.PrecipitationMM, h.PrecipitationProbabilityPct, h.TemperatureC = f64(15), f64(0.1), f64(20), f64(10)
	})
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: atTheLimit}}), "spray_window"); got == nil {
		t.Error("values exactly at the limits are still good")
	}
}

func TestAtMostThreeSprayWindows(t *testing.T) {
	hours := series(30, func(i int, h *forecast.Hour) {
		if i%4 != 3 {
			h.WindKmh, h.PrecipitationMM, h.PrecipitationProbabilityPct, h.TemperatureC = f64(5), f64(0), f64(0), f64(20)
		}
	})
	got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: hours}}), "spray_window")
	if got == nil || len(got.Windows) != 3 {
		t.Fatalf("advisory = %+v", got)
	}
}

func TestFungalDiseaseRisk(t *testing.T) {
	humid := func(n int) []forecast.Hour {
		return series(48, func(i int, h *forecast.Hour) {
			if i < n {
				h.HumidityPct, h.TemperatureC = f64(90), f64(25)
			}
		})
	}
	got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: humid(12)}}), "fungal_disease_risk")
	if got == nil || got.Severity != SeverityWatch || got.Evidence["humid_hours_48h"] != 12 {
		t.Fatalf("advisory = %+v", got)
	}
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: humid(11)}}), "fungal_disease_risk"); got != nil {
		t.Errorf("11 hours are not enough: %+v", got)
	}

	cold := series(48, func(_ int, h *forecast.Hour) { h.HumidityPct, h.TemperatureC = f64(95), f64(12) })
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: cold}}), "fungal_disease_risk"); got != nil {
		t.Errorf("cold and humid is not the risky weather: %+v", got)
	}
}

func TestStrongWind(t *testing.T) {
	hours := series(30, func(i int, h *forecast.Hour) {
		h.WindKmh = f64(10)
		if i == 5 {
			h.WindKmh = f64(45)
		}
		if i == 28 {
			h.WindKmh = f64(90)
		}
	})
	got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: hours}}), "strong_wind")
	if got == nil || got.Severity != SeverityWatch || got.Evidence["max_wind_kmh"] != 45 {
		t.Fatalf("advisory = %+v; only the next 24 hours count", got)
	}
	calm := series(24, func(_ int, h *forecast.Hour) { h.WindKmh = f64(39) })
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: calm}}), "strong_wind"); got != nil {
		t.Errorf("39 km/h is below the limit: %+v", got)
	}
}

func TestHoursThatAreOverAreLeftOut(t *testing.T) {
	hours := []forecast.Hour{
		{Time: firstHour.Add(-3 * time.Hour), WindKmh: f64(80)},
		{Time: firstHour.Add(-1 * time.Hour), WindKmh: f64(80)},
		{Time: firstHour, WindKmh: f64(10)},
	}
	if got := find(eval(Input{Forecast: &forecast.Forecast{Hourly: hours}}), "strong_wind"); got != nil {
		t.Fatalf("a storm that is over must not be advised: %+v", got)
	}
}

func TestTheMostSeriousAdviceComesFirst(t *testing.T) {
	hours := series(48, func(i int, h *forecast.Hour) {
		h.WindKmh, h.PrecipitationMM, h.PrecipitationProbabilityPct, h.TemperatureC, h.HumidityPct = f64(50), f64(0), f64(10), f64(25), f64(90)
	})
	items := eval(Input{
		Readings: soil(5, time.Minute),
		Forecast: &forecast.Forecast{Hourly: hours, Daily: days([4]*float64{f64(1), nil, nil, nil}, [4]*float64{f64(45), nil, nil, nil})},
	})

	got := codes(items)
	want := []string{"frost_risk", "heat_stress", "irrigation_needed", "fungal_disease_risk", "strong_wind"}
	if len(got) != len(want) {
		t.Fatalf("advice = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("advice = %v, want %v (warnings first, then watches, each by code)", got, want)
		}
	}
}

func TestThresholdsValidation(t *testing.T) {
	if err := DefaultThresholds().Validate(); err != nil {
		t.Fatalf("the defaults must be valid: %v", err)
	}
	bad := map[string]func(th *Thresholds){
		"frost limits reversed":       func(th *Thresholds) { th.FrostWarningC = 5 },
		"heat limits reversed":        func(th *Thresholds) { th.HeatWatchC = 50 },
		"no rain limit":               func(th *Thresholds) { th.RainDelayMM = 0 },
		"a probability above 100":     func(th *Thresholds) { th.RainDelayProbabilityPct = 101 },
		"soil limits reversed":        func(th *Thresholds) { th.SoilVeryDryPct = 30 },
		"soil limit above 100":        func(th *Thresholds) { th.SoilDryPct = 120 },
		"no spray wind":               func(th *Thresholds) { th.SprayMaxWindKmh = 0 },
		"spray temperatures reversed": func(th *Thresholds) { th.SprayMinTempC = 40 },
		"no spray hours":              func(th *Thresholds) { th.SprayMinHours = 0 },
		"disease humidity 0":          func(th *Thresholds) { th.DiseaseHumidityPct = 0 },
		"disease hours above 48":      func(th *Thresholds) { th.DiseaseMinHours = 49 },
		"no strong wind limit":        func(th *Thresholds) { th.StrongWindKmh = 0 },
		"no reading age":              func(th *Thresholds) { th.MaxReadingAge = 0 },
	}
	for name, mutate := range bad {
		th := DefaultThresholds()
		mutate(&th)
		if err := th.Validate(); apperr.CodeOf(err) != "advisory_config_invalid" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestSeverityRank(t *testing.T) {
	if !(SeverityWarning.Rank() > SeverityWatch.Rank() && SeverityWatch.Rank() > SeverityInfo.Rank() && SeverityInfo.Rank() > Severity("x").Rank()) {
		t.Fatal("severities must be ordered warning, watch, info")
	}
}
