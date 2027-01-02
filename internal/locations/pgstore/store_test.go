package pgstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/postgres"
	"github.com/zikriyonium/TGS/internal/stations"
	stationspg "github.com/zikriyonium/TGS/internal/stations/pgstore"
)

var bg = context.Background()

var base = time.Date(2031, 2, 1, 10, 0, 0, 0, time.UTC)

func newStore(t *testing.T) (*Store, stations.StationID) {
	t.Helper()
	url := os.Getenv("TGS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TGS_TEST_DATABASE_URL is not set; skipping database tests")
	}
	pool, err := postgres.Connect(bg, postgres.Options{URL: url})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(pool.Close)
	store, err := New(pool)
	if err != nil {
		t.Fatal(err)
	}

	repo, err := stationspg.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	id, err := stations.NewStationID(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	suffix := strings.ToUpper(hex.EncodeToString(raw))
	err = repo.Create(bg, stations.Station{
		ID: id, Code: stations.StationCode("TANZILLO" + suffix), Name: "LO" + suffix,
		Village: "V", District: "Ballia", State: "Uttar Pradesh", CreatedAt: base.Add(-24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("creating a station: %v", err)
	}
	return store, id
}

func TestLocationsAgainstPostgres(t *testing.T) {
	store, st := newStore(t)

	if _, err := store.Get(bg, st); apperr.CodeOf(err) != "location_not_found" {
		t.Fatalf("Get() of a station without a location: %v", err)
	}

	loc, err := store.Put(bg, st, 25.7649, 84.1549, "admin-1", base)
	if err != nil || loc.Latitude != 25.76 || loc.Longitude != 84.15 {
		t.Fatalf("Put() = %+v, %v", loc, err)
	}
	got, err := store.Get(bg, st)
	if err != nil || got.Latitude != 25.76 || got.Longitude != 84.15 || got.UpdatedBy != "admin-1" || !got.UpdatedAt.Equal(base) || got.Station != st {
		t.Fatalf("Get() = %+v, %v", got, err)
	}

	if _, err := store.Put(bg, st, 26.5, 85.5, "admin-2", base.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get(bg, st); got.Latitude != 26.5 || got.UpdatedBy != "admin-2" {
		t.Fatalf("a second Put must replace the location: %+v", got)
	}

	if _, err := store.Put(bg, st, 0, 0, "admin-1", base); apperr.CodeOf(err) != "location_invalid" {
		t.Errorf("a location outside India: %v", err)
	}
	unknown, _ := stations.NewStationID(nil, nil)
	if _, err := store.Put(bg, unknown, 25, 84, "admin-1", base); apperr.CodeOf(err) != "station_not_found" || apperr.KindOf(err) != apperr.KindNotFound {
		t.Errorf("an unknown station: %v", err)
	}

	if err := store.Delete(bg, st); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(bg, st); err != nil {
		t.Fatalf("deleting twice must not fail: %v", err)
	}
	if _, err := store.Get(bg, st); apperr.CodeOf(err) != "location_not_found" {
		t.Errorf("after a delete: %v", err)
	}
}

func TestNewRejectsANilPool(t *testing.T) {
	if _, err := New(nil); apperr.KindOf(err) != apperr.KindInvalid {
		t.Errorf("New(nil) error = %v", err)
	}
}
