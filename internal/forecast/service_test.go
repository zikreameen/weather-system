package forecast

import (
	"testing"

	"github.com/zikriyonium/TGS/internal/locations"
	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/stations"
)

func TestForStationUsesTheStoredLocation(t *testing.T) {
	st, err := stations.NewStationID(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := locations.NewMemoryStore(st)
	p := &countingProvider{}
	svc, err := NewService(store, p)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ForStation(bg, st); apperr.CodeOf(err) != "location_not_found" {
		t.Fatalf("a station without a location: %v", err)
	}
	if p.callCount() != 0 {
		t.Fatal("the provider must not be asked without a location")
	}

	if _, err := store.Put(bg, st, 25.7649, 84.1549, "admin-1", fcNow); err != nil {
		t.Fatal(err)
	}
	fc, err := svc.ForStation(bg, st)
	if err != nil || fc.Latitude != 25.76 || fc.Longitude != 84.15 {
		t.Fatalf("ForStation() = %+v, %v; the provider must get the rounded position", fc, err)
	}

	p.setErr(apperr.New(apperr.KindUnavailable, "forecast_unavailable", "down"))
	if _, err := svc.ForStation(bg, st); apperr.CodeOf(err) != "forecast_unavailable" {
		t.Fatalf("a provider failure must be passed on: %v", err)
	}
}

func TestNewServiceValidation(t *testing.T) {
	if _, err := NewService(nil, &countingProvider{}); apperr.KindOf(err) != apperr.KindInvalid {
		t.Errorf("no store: %v", err)
	}
	if _, err := NewService(locations.NewMemoryStore(), nil); apperr.KindOf(err) != apperr.KindInvalid {
		t.Errorf("no provider: %v", err)
	}
}
