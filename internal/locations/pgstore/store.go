// Package pgstore is the PostgreSQL implementation of locations.Store.
package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zikriyonium/TGS/internal/locations"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/postgres"
	"github.com/zikriyonium/TGS/internal/stations"
)

// Store keeps locations in PostgreSQL.
type Store struct {
	pool *pgxpool.Pool
}

var _ locations.Store = (*Store)(nil)

// New creates a Store on pool.
func New(pool *pgxpool.Pool) (*Store, error) {
	if pool == nil {
		return nil, apperr.New(apperr.KindInvalid, "store_config_invalid", "database pool must not be nil")
	}
	return &Store{pool: pool}, nil
}

// Get implements locations.Store.
func (s *Store) Get(ctx context.Context, station stations.StationID) (locations.Location, error) {
	loc := locations.Location{Station: station}
	var updated time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT latitude, longitude, updated_at, updated_by
		FROM station_locations WHERE station_id = $1::text::uuid`, station.String()).
		Scan(&loc.Latitude, &loc.Longitude, &updated, &loc.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return locations.Location{}, locations.NotFound()
	}
	if err != nil {
		return locations.Location{}, postgres.MapError(err)
	}
	loc.UpdatedAt = updated.UTC()
	return loc, nil
}

// Put implements locations.Store.
func (s *Store) Put(ctx context.Context, station stations.StationID, lat, lon float64, by string, at time.Time) (locations.Location, error) {
	rlat, rlon, err := locations.CheckPut(lat, lon, by, at)
	if err != nil {
		return locations.Location{}, err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO station_locations (station_id, latitude, longitude, updated_at, updated_by)
		VALUES ($1::text::uuid, $2, $3, $4, $5)
		ON CONFLICT (station_id) DO UPDATE SET
			latitude = EXCLUDED.latitude, longitude = EXCLUDED.longitude,
			updated_at = EXCLUDED.updated_at, updated_by = EXCLUDED.updated_by`,
		station.String(), rlat, rlon, at.UTC(), by)
	if err != nil {
		if postgres.SQLState(err) == "23503" {
			return locations.Location{}, apperr.Wrap(apperr.KindNotFound, "station_not_found", "station not found", err)
		}
		return locations.Location{}, postgres.MapError(err)
	}
	return locations.Location{Station: station, Latitude: rlat, Longitude: rlon, UpdatedAt: at.UTC(), UpdatedBy: by}, nil
}

// Delete implements locations.Store.
func (s *Store) Delete(ctx context.Context, station stations.StationID) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM station_locations WHERE station_id = $1::text::uuid`, station.String()); err != nil {
		return postgres.MapError(err)
	}
	return nil
}
