-- 0012_station_locations (up)
-- Where a station is, rounded to two decimals (about a kilometre), so that a
-- weather forecast can be fetched for it.

BEGIN;

CREATE TABLE station_locations (
    station_id uuid PRIMARY KEY REFERENCES stations (id),
    latitude   double precision NOT NULL,
    longitude  double precision NOT NULL,
    updated_at timestamptz NOT NULL,
    updated_by text NOT NULL,
    CONSTRAINT station_locations_latitude_valid CHECK (latitude BETWEEN -90 AND 90),
    CONSTRAINT station_locations_longitude_valid CHECK (longitude BETWEEN -180 AND 180),
    CONSTRAINT station_locations_updated_by_valid CHECK (char_length(updated_by) BETWEEN 1 AND 255)
);

COMMENT ON TABLE station_locations IS 'Coordinates of stations, rounded to two decimals. The application keeps them inside India.';

COMMIT;
