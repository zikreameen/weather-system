# Weather forecast

A station has a location, and the app can ask for the weather forecast of that
location. These endpoints are not part of the public OpenAPI contract yet.

## Location

A platform admin or the station admin of the station sets where the station is.
Coordinates are rounded to **two decimals (about a kilometre)** when they are
stored; the exact position of a field is not kept. They must lie inside India
(latitude 6 to 38, longitude 68 to 98), so a latitude and longitude that were
swapped by mistake are refused.

- `GET /v1/stations/{stationId}/location` returns `{ "station_id", "latitude", "longitude", "updated_at" }`; `404 location_not_found` when there is none. Anyone who can see the station may call it.
- `PUT /v1/stations/{stationId}/location` with `{ "latitude": 25.76, "longitude": 84.15 }` sets it (station admin; a farmer gets `403`).
- `DELETE /v1/stations/{stationId}/location` removes it.

## Forecast

`GET /v1/stations/{stationId}/forecast` (anyone who may read the station's advice: farmers, station admins, platform admins) returns

    {
      "station_id", "latitude", "longitude", "timezone": "Asia/Kolkata",
      "provider": "open-meteo", "fetched_at", "stale": false,
      "hourly": [{ "time", "temperature_c", "humidity_pct", "precipitation_mm", "precipitation_probability_pct", "wind_kmh" }],
      "daily":  [{ "date", "temperature_max_c", "temperature_min_c", "precipitation_sum_mm", "precipitation_probability_max_pct" }]
    }

for the next 7 days. A value that the weather service did not give, or gave
outside what is plausible, is `null`. `stale` is true when the weather service
could not be reached and an older forecast (at most 6 hours past its time) is
given. Errors: `404 location_not_found` (set the location first),
`503 forecast_unavailable` or `forecast_rate_limited` (try again later).

The forecast endpoint exists only when `TGS_FORECAST_PROVIDER=openmeteo` is set.
By default it is **off**, so nothing is sent to a weather service.

## The weather service (decision D-010, PROPOSED)

The provider sits behind the `forecast.Provider` interface. The first one is
**Open-Meteo**. Its free service may be used for **non-commercial purposes only**
and has daily limits; commercial use needs a paid subscription and its key
(`TGS_OPENMETEO_API_KEY`, which switches to the customer address). Decide this
before the service is used for anything that is paid for, or choose another
provider (IMD or a commercial one) by writing another implementation of
`Provider`.

What is sent: only the position rounded to two decimals, never a station name,
station ID or anything about a person. Forecasts are cached per square of about
a kilometre for 30 minutes, so many stations close to each other cost one call.
The API key is never written to an error or a log.

## Not yet

Advice for farmers from the forecast and the readings (irrigation, frost, spray
windows), the 15-day forecast the mock-ups show (the free service gives up to
16 days; the app currently gets 7), and wind and PM2.5 readings of the stations.
