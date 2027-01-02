// Package locations keeps where a station is, so that a weather forecast can
// be fetched for it. Coordinates are rounded to two decimals (about a
// kilometre) when they are stored: a forecast does not need more, and the
// exact position of a field is not kept.
package locations

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/stations"
)

// The box around India that every station must be in. A latitude and a
// longitude that were swapped by mistake fall outside it.
const MinLatitude = 6.0

// MaxLatitude is the northernmost latitude of the box.
const MaxLatitude = 38.0

// MinLongitude is the westernmost longitude of the box.
const MinLongitude = 68.0

// MaxLongitude is the easternmost longitude of the box.
const MaxLongitude = 98.0

// Location is where a station is.
type Location struct {
	Station   stations.StationID
	Latitude  float64
	Longitude float64
	UpdatedAt time.Time
	UpdatedBy string
}

// NotFound is the error for a station that has no location yet.
func NotFound() error {
	return apperr.New(apperr.KindNotFound, "location_not_found", "this station has no location yet")
}

func invalid(msg string) error {
	return apperr.New(apperr.KindInvalid, "location_invalid", msg)
}

// Round rounds a coordinate to two decimals.
func Round(v float64) float64 { return math.Round(v*100) / 100 }

// ValidateCoordinates checks that a position is a pair of numbers inside the
// box around India.
func ValidateCoordinates(lat, lon float64) error {
	if math.IsNaN(lat) || math.IsInf(lat, 0) || math.IsNaN(lon) || math.IsInf(lon, 0) {
		return invalid("latitude and longitude must be numbers")
	}
	if lat < MinLatitude || lat > MaxLatitude || lon < MinLongitude || lon > MaxLongitude {
		return invalid("the location must be in India: latitude 6 to 38 and longitude 68 to 98 (check that they are not swapped)")
	}
	return nil
}

// Store keeps the locations of stations.
//
// Put validates the coordinates, rounds them to two decimals and replaces the
// location of the station; it returns KindNotFound with code station_not_found
// for a station that does not exist. Delete succeeds when there is nothing to
// delete.
type Store interface {
	Get(ctx context.Context, station stations.StationID) (Location, error)
	Put(ctx context.Context, station stations.StationID, lat, lon float64, by string, at time.Time) (Location, error)
	Delete(ctx context.Context, station stations.StationID) error
}

func checkPut(lat, lon float64, by string, at time.Time) error {
	if err := ValidateCoordinates(lat, lon); err != nil {
		return err
	}
	if by == "" || len(by) > 255 {
		return invalid("the person making the change must be identified")
	}
	if at.IsZero() {
		return invalid("the change needs a time")
	}
	return nil
}

// CheckPut validates what a Store needs for Put and returns the rounded
// coordinates.
func CheckPut(lat, lon float64, by string, at time.Time) (float64, float64, error) {
	if err := checkPut(lat, lon, by, at); err != nil {
		return 0, 0, err
	}
	return Round(lat), Round(lon), nil
}

// MemoryStore is an in-memory Store for tests and local development.
type MemoryStore struct {
	mu    sync.Mutex
	known map[stations.StationID]bool
	rows  map[stations.StationID]Location
}

var _ Store = (*MemoryStore)(nil)

// NewMemoryStore creates an empty store. If known stations are given, a
// location for any other station is refused (as the database does with its
// foreign key).
func NewMemoryStore(known ...stations.StationID) *MemoryStore {
	m := &MemoryStore{known: make(map[stations.StationID]bool), rows: make(map[stations.StationID]Location)}
	for _, id := range known {
		m.known[id] = true
	}
	return m
}

// Get implements Store.
func (m *MemoryStore) Get(ctx context.Context, station stations.StationID) (Location, error) {
	if err := ctx.Err(); err != nil {
		return Location{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	loc, ok := m.rows[station]
	if !ok {
		return Location{}, NotFound()
	}
	return loc, nil
}

// Put implements Store.
func (m *MemoryStore) Put(ctx context.Context, station stations.StationID, lat, lon float64, by string, at time.Time) (Location, error) {
	if err := ctx.Err(); err != nil {
		return Location{}, err
	}
	rlat, rlon, err := CheckPut(lat, lon, by, at)
	if err != nil {
		return Location{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.known) > 0 && !m.known[station] {
		return Location{}, apperr.New(apperr.KindNotFound, "station_not_found", "station not found")
	}
	loc := Location{Station: station, Latitude: rlat, Longitude: rlon, UpdatedAt: at.UTC(), UpdatedBy: by}
	m.rows[station] = loc
	return loc, nil
}

// Delete implements Store.
func (m *MemoryStore) Delete(ctx context.Context, station stations.StationID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, station)
	return nil
}
