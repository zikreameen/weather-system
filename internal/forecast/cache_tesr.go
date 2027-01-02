package forecast

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
)

type countingProvider struct {
	mu      sync.Mutex
	calls   int
	err     error
	gate    chan struct{}
	started chan struct{}
}

func (p *countingProvider) Name() string { return "fake" }

func (p *countingProvider) Fetch(ctx context.Context, lat, lon float64) (Forecast, error) {
	p.mu.Lock()
	p.calls++
	n, err, gate, started := p.calls, p.err, p.gate, p.started
	p.mu.Unlock()

	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return Forecast{}, ctx.Err()
		}
	}
	if err != nil {
		return Forecast{}, err
	}
	temp := float64(n)
	return Forecast{
		Latitude: lat, Longitude: lon, Provider: "fake", FetchedAt: fcNow.Add(time.Duration(n) * time.Second),
		Hourly: []Hour{{Time: fcNow, TemperatureC: &temp}},
		Daily:  []Day{{Date: "2026-12-06"}},
	}, nil
}

func (p *countingProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *countingProvider) setErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}

func newCache(t *testing.T, p Provider, mutate func(*CacheConfig)) (*Cache, *clock.Fake) {
	t.Helper()
	clk := clock.NewFake(fcNow)
	cfg := CacheConfig{Clock: clk}
	if mutate != nil {
		mutate(&cfg)
	}
	c, err := NewCache(p, cfg)
	if err != nil {
		t.Fatalf("NewCache() error = %v", err)
	}
	return c, clk
}

func TestCacheServesWithinTheTTL(t *testing.T) {
	p := &countingProvider{}
	c, clk := newCache(t, p, nil)

	for i := 0; i < 3; i++ {
		if _, err := c.Fetch(bg, 25.76, 84.15); err != nil {
			t.Fatal(err)
		}
	}
	if p.callCount() != 1 {
		t.Fatalf("calls = %d, want 1 within the TTL", p.callCount())
	}

	clk.Advance(31 * time.Minute)
	fc, err := c.Fetch(bg, 25.76, 84.15)
	if err != nil || p.callCount() != 2 || fc.Stale {
		t.Fatalf("after the TTL: %+v, %v, calls %d", fc, err, p.callCount())
	}
	if c.Name() != "fake" {
		t.Errorf("Name() = %q", c.Name())
	}
}

func TestPositionsInTheSameSquareShareAForecast(t *testing.T) {
	p := &countingProvider{}
	c, _ := newCache(t, p, nil)

	for _, pos := range [][2]float64{{25.761, 84.151}, {25.764, 84.149}, {25.76, 84.15}} {
		if _, err := c.Fetch(bg, pos[0], pos[1]); err != nil {
			t.Fatal(err)
		}
	}
	if p.callCount() != 1 {
		t.Fatalf("calls = %d, want 1 for positions that round to the same square", p.callCount())
	}
	if _, err := c.Fetch(bg, 25.77, 84.15); err != nil || p.callCount() != 2 {
		t.Fatalf("another square must be fetched: calls %d, %v", p.callCount(), err)
	}
}

func TestAnOlderForecastIsGivenWhenTheProviderFails(t *testing.T) {
	p := &countingProvider{}
	c, clk := newCache(t, p, nil)
	if _, err := c.Fetch(bg, 25.76, 84.15); err != nil {
		t.Fatal(err)
	}

	p.setErr(apperr.New(apperr.KindUnavailable, "forecast_unavailable", "down"))
	clk.Advance(time.Hour)
	fc, err := c.Fetch(bg, 25.76, 84.15)
	if err != nil || !fc.Stale || p.callCount() != 2 || len(fc.Hourly) != 1 {
		t.Fatalf("Fetch() = %+v, %v (calls %d); want the old forecast marked stale", fc, err, p.callCount())
	}

	clk.Advance(7 * time.Hour)
	if _, err := c.Fetch(bg, 25.76, 84.15); apperr.CodeOf(err) != "forecast_unavailable" {
		t.Fatalf("a forecast that is too old must not be given: %v", err)
	}
}

func TestAFailureWithoutAnOlderForecastIsAnError(t *testing.T) {
	p := &countingProvider{err: apperr.New(apperr.KindUnavailable, "forecast_rate_limited", "busy")}
	c, _ := newCache(t, p, nil)
	if _, err := c.Fetch(bg, 25.76, 84.15); apperr.CodeOf(err) != "forecast_rate_limited" {
		t.Fatalf("err = %v", err)
	}

	p.setErr(nil)
	if fc, err := c.Fetch(bg, 25.76, 84.15); err != nil || fc.Stale {
		t.Fatalf("a failure must not be remembered: %+v, %v", fc, err)
	}
}

func TestConcurrentCallsShareOneFetch(t *testing.T) {
	p := &countingProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	c, _ := newCache(t, p, nil)

	var wg sync.WaitGroup
	results := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Fetch(bg, 25.76, 84.15)
			results <- err
		}()
	}
	<-p.started
	close(p.gate)
	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Fatalf("a waiting call failed: %v", err)
		}
	}
	if p.callCount() != 1 {
		t.Fatalf("calls = %d, want 1: calls for the same square must wait for one fetch", p.callCount())
	}
}

func TestAWaitingCallCanGiveUp(t *testing.T) {
	p := &countingProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	c, _ := newCache(t, p, nil)

	first := make(chan error, 1)
	go func() {
		_, err := c.Fetch(bg, 25.76, 84.15)
		first <- err
	}()
	<-p.started

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Fetch(ctx, 25.76, 84.15); !errors.Is(err, context.Canceled) {
		t.Fatalf("a waiting call with a cancelled context: %v", err)
	}

	close(p.gate)
	if err := <-first; err != nil {
		t.Fatalf("the fetch that was started must go on: %v", err)
	}
}

func TestTheFetchDoesNotDependOnTheFirstCaller(t *testing.T) {
	p := &countingProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	c, _ := newCache(t, p, nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.Fetch(ctx, 25.76, 84.15)
		done <- err
	}()
	<-p.started
	cancel()
	close(p.gate)

	if err := <-done; err != nil {
		t.Fatalf("a caller that gave up must not break the fetch it started: %v", err)
	}
	if _, err := c.Fetch(bg, 25.76, 84.15); err != nil || p.callCount() != 1 {
		t.Fatalf("the result must have been kept: calls %d, %v", p.callCount(), err)
	}
}

func TestResultsAreCopies(t *testing.T) {
	p := &countingProvider{}
	c, _ := newCache(t, p, nil)

	first, _ := c.Fetch(bg, 25.76, 84.15)
	first.Hourly[0].Time = time.Time{}
	first.Daily[0].Date = "changed"

	second, _ := c.Fetch(bg, 25.76, 84.15)
	if second.Hourly[0].Time.IsZero() || second.Daily[0].Date != "2026-12-06" {
		t.Fatalf("changing a result must not change the cache: %+v", second)
	}
}

func TestTheOldestForecastIsDroppedAboveTheLimit(t *testing.T) {
	p := &countingProvider{}
	c, clk := newCache(t, p, func(cfg *CacheConfig) { cfg.MaxEntries = 2 })

	for _, lat := range []float64{25.01, 25.02, 25.03} {
		if _, err := c.Fetch(bg, lat, 84.15); err != nil {
			t.Fatal(err)
		}
		clk.Advance(time.Second)
	}
	if p.callCount() != 3 {
		t.Fatalf("calls = %d", p.callCount())
	}
	if _, err := c.Fetch(bg, 25.03, 84.15); err != nil || p.callCount() != 3 {
		t.Fatalf("the newest must still be cached: calls %d, %v", p.callCount(), err)
	}
	if _, err := c.Fetch(bg, 25.01, 84.15); err != nil || p.callCount() != 4 {
		t.Fatalf("the oldest must have been dropped: calls %d, %v", p.callCount(), err)
	}
}

func TestNewCacheValidation(t *testing.T) {
	if _, err := NewCache(nil, CacheConfig{}); apperr.KindOf(err) != apperr.KindInvalid {
		t.Errorf("no provider: %v", err)
	}
	for _, cfg := range []CacheConfig{{TTL: -time.Second}, {StaleFor: -time.Second}, {MaxEntries: -1}} {
		if _, err := NewCache(&countingProvider{}, cfg); apperr.KindOf(err) != apperr.KindInvalid {
			t.Errorf("config %+v: %v", cfg, err)
		}
	}
}
