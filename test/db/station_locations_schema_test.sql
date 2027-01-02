-- Schema tests for migrations/0012_station_locations.up.sql
-- Run: psql -v ON_ERROR_STOP=1 -f test/db/station_locations_schema_test.sql

BEGIN;

CREATE FUNCTION pg_temp.expect_fail(stmt text, label text) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
    EXECUTE stmt;
    RAISE EXCEPTION 'expected a constraint failure but the statement succeeded: %', label;
EXCEPTION
    WHEN check_violation OR unique_violation OR foreign_key_violation OR not_null_violation THEN
        NULL;
END;
$$;

INSERT INTO stations (id, code, name, village, district, state, created_at)
VALUES ('018f0000-0000-7000-8000-0000000000b2', 'TANZILLOC01', 'Loc One', 'V', 'D', 'S', '2026-12-01T00:00:00Z');

INSERT INTO station_locations (station_id, latitude, longitude, updated_at, updated_by)
VALUES ('018f0000-0000-7000-8000-0000000000b2', 25.76, 84.15, now(), 'admin-1');

SELECT pg_temp.expect_fail(
    $q$INSERT INTO station_locations (station_id, latitude, longitude, updated_at, updated_by)
       VALUES ('018f0000-0000-7000-8000-0000000000b2', 25.76, 84.15, now(), 'admin-1')$q$,
    'two locations for one station');
SELECT pg_temp.expect_fail($q$UPDATE station_locations SET latitude = 91$q$, 'a latitude above 90');
SELECT pg_temp.expect_fail($q$UPDATE station_locations SET latitude = -91$q$, 'a latitude below -90');
SELECT pg_temp.expect_fail($q$UPDATE station_locations SET longitude = 181$q$, 'a longitude above 180');
SELECT pg_temp.expect_fail($q$UPDATE station_locations SET longitude = -181$q$, 'a longitude below -180');
SELECT pg_temp.expect_fail($q$UPDATE station_locations SET latitude = 'NaN'$q$, 'a latitude that is not a number');
SELECT pg_temp.expect_fail($q$UPDATE station_locations SET updated_by = ''$q$, 'nobody who made the change');
SELECT pg_temp.expect_fail($q$UPDATE station_locations SET latitude = NULL$q$, 'a missing latitude');
SELECT pg_temp.expect_fail(
    $q$INSERT INTO station_locations (station_id, latitude, longitude, updated_at, updated_by)
       VALUES ('018f0000-0000-7000-8000-0000000000ff', 25.76, 84.15, now(), 'admin-1')$q$,
    'a location for an unknown station');

ROLLBACK;

SELECT 'station locations schema tests passed' AS result;
