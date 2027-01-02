# Advice for farmers

`GET /v1/stations/{stationId}/advisories` gives short pieces of advice for a
station, worked out at that moment from the weather forecast and the newest
readings of the station. Nothing is stored. It is for anyone who may read the
station's advice (farmers, station admins, platform admins) and is not part of the
public OpenAPI contract yet.

    {
      "station_id", "generated_at",
      "forecast_available": true, "forecast_stale": false,
      "readings_at": "2026-12-06T09:59:00Z",
      "items": [{
        "code": "frost_risk", "severity": "warning",
        "title": "Frost risk", "message": "...",
        "valid_from", "valid_until",
        "evidence": { "min_temperature_c": 1 },
        "windows": [{ "from", "to" }]
      }]
    }

`items` are ordered with the most serious first (`warning`, `watch`, `info`) and,
within a severity, by `code`. The app should show its own translation by `code`;
`title` and `message` are in English for now. When there is no forecast (the
station has no location, forecasts are switched off, or the weather service
failed) `forecast_available` is false and only the advice that needs no forecast
is given. `readings_at` is null when the station has not reported.

## The rules (all thresholds are PROPOSED, to be checked by an agronomist)

| Code | Severity | When |
|---|---|---|
| `frost_risk` | watch / warning | the lowest forecast minimum of today and the next 2 days is at most 4 °C / at most 2 °C |
| `heat_stress` | watch / warning | the highest forecast maximum of those days is at least 40 °C / at least 44 °C |
| `rain_expected` | info | at least 5 mm in the next 24 hours, with at least 60 % chance in some hour |
| `irrigation_needed` | watch / warning | soil moisture below 20 % / below 10 % (reading at most 30 minutes old), and no significant rain in the next 48 hours |
| `soil_dry_rain_expected` | info | soil moisture below 20 % but at least 5 mm of rain is expected in 48 hours: wait |
| `spray_window` | info | at least 3 hours in a row in the next 48 hours with wind up to 15 km/h, no rain, at most 20 % chance of rain and 10 to 35 °C; the first 3 such windows are listed in `windows` |
| `fungal_disease_risk` | watch | at least 12 of the next 48 hours with humidity of 85 % or more and 20 to 30 °C |
| `strong_wind` | watch | wind of 40 km/h or more in the next 24 hours |

Days are counted in India time. Hours that are already over are left out. A
reading from a faulted sensor, or an hour for which a value is unknown, is never
used (an hour with an unknown value is not a good hour for spraying).

## Not yet

Advice that depends on the crop and the growth stage (it needs the minimal
field data of decision D-009: crop, sowing date, area), per-station thresholds,
Hindi and other languages, and advice as push notifications. The rules are
general-purpose and no replacement for an agronomist.
