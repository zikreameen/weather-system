package locations

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/stations"
)

var bg = context.Background()

var now = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

func newStation(t *testing.T) stations.StationID {
	t.Helper()
	id, err := stations.NewStationID(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRound(t *testing.T) {
	tests := map[float64]float64{25.7649: 25.76, 25.765: 25.77, 84.1: 84.1, 6: 6, 84.154: 84.15, -1.005: -1}
	for in, want := range tests {
		if got := Round(in); got != want {
			t.Errorf("Round(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestValidateCoordinates(t *testing.T) {
	good := [][2]float64{{25.76, 84.15}, {6, 68}, {38, 98}, {28.6, 77.2}, {8.08, 77.55}}
	for _, c := range good {
		if err := ValidateCoordinates(c[0], c[1]); err != nil {
			t.Errorf("ValidateCoordinates(%v, %v) = %v, want nil", c[0], c[1], err)
		}
	}

	bad := [][2]float64{
		{84.15, 25.76}, // latitude and longitude swapped
		{5.99, 80}, {38.01, 80}, {20, 67.99}, {20, 98.01},
		{0, 0}, {-33.9, 151.2}, {51.5, -0.12},
		{math.NaN(), 80}, {20, math.NaN()}, {math.Inf(1), 80}, {20, math.Inf(-1)},
	}
	for _, c := range bad {
		err := ValidateCoordinates(c[0], c[1])
		if apperr.CodeOf(err) != "location_invalid" || apperr.KindOf(err) != apperr.KindInvalid {
			t.Errorf("ValidateCoordinates(%v, %v) = %v, want invalid/location_invalid", c[0], c[1], err)
		}
	}
}

func TestCheckPut(t *testing.T) {
	lat, lon, err := CheckPut(25.7649, 84.1549, "admin-1", now)
	if err != nil || lat != 25.76 || lon != 84.15 {
		t.Fatalf("CheckPut() = %v, %v, %v", lat, lon, err)
	}
	for name, args := range map[string]struct {
		lat, lon float64
		by       string
		at       time.Time
	}{
		"nobody":    {25, 84, "", now},
		"long name": {25, 84, string(make([]byte, 256)), now},
		"no time":   {25, 84, "a", time.Time{}},
		"outside":   {0, 0, "a", now},
	} {
		if _, _, err := CheckPut(args.lat, args.lon, args.by, args.at); apperr.CodeOf(err) != "location_invalid" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestMemoryStore(t *testing.T) {
	st := newStation(t)
	m := NewMemoryStore(st)

	if _, err := m.Get(bg, st); apperr.CodeOf(err) != "location_not_found" || apperr.KindOf(err) != apperr.KindNotFound {
		t.Fatalf("Get() of a station without a location: %v", err)
	}

	loc, err := m.Put(bg, st, 25.7649, 84.1549, "admin-1", now)
	if err != nil || loc.Latitude != 25.76 || loc.Longitude != 84.15 || loc.Station != st || loc.UpdatedBy != "admin-1" || !loc.UpdatedAt.Equal(now) {
		t.Fatalf("Put() = %+v, %v; the coordinates must be rounded", loc, err)
	}
	if got, err := m.Get(bg, st); err != nil || got != loc {
		t.Fatalf("Get() = %+v, %v", got, err)
	}

	replaced, err := m.Put(bg, st, 26.5, 85.5, "admin-2", now.Add(time.Hour))
	if err != nil || replaced.Latitude != 26.5 || replaced.UpdatedBy != "admin-2" {
		t.Fatalf("replacing = %+v, %v", replaced, err)
	}

	if _, err := m.Put(bg, st, 0, 0, "admin-1", now); apperr.CodeOf(err) != "location_invalid" {
		t.Errorf("a location outside India: %v", err)
	}
	if got, _ := m.Get(bg, st); got.Latitude != 26.5 {
		t.Errorf("a refused change must not change anything: %+v", got)
	}
	if _, err := m.Put(bg, newStation(t), 25, 84, "admin-1", now); apperr.CodeOf(err) != "station_not_found" {
		t.Errorf("an unknown station: %v", err)
	}

	if err := m.Delete(bg, st); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(bg, st); err != nil {
		t.Fatalf("deleting twice must not fail: %v", err)
	}
	if _, err := m.Get(bg, st); apperr.CodeOf(err) != "location_not_found" {
		t.Errorf("after a delete: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Get(ctx, st); !errors.Is(err, context.Canceled) {
		t.Errorf("Get() with a cancelled context: %v", err)
	}
}
