package forecast

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/zikriyonium/TGS/internal/platform/apperr"
	"github.com/zikriyonium/TGS/internal/platform/clock"
)

// CacheConfig configures a Cache.
type CacheConfig struct {
	// TTL is how long a forecast is used without asking the provider again.
	// Zero selects 30 minutes.
	TTL time.Duration

	// StaleFor is how long after that an old forecast is still given (marked
	// stale) when the provider cannot be reached. Zero selects 6 hours.
	StaleFor time.Duration

	// MaxEntries is the largest number of forecasts kept. Zero selects 5000.
	MaxEntries int

	// Clock supplies the current time. Nil uses the system clock.
	Clock clock.Clock

	// Logger receives warnings. Nil uses slog.Default().
	Logger *slog.Logger
}

type cacheEntry struct {
	fc Forecast
	at time.Time
}

type flight struct {
	done chan struct{}
	fc   Forecast
	err  error
}

// Cache is a Provider that remembers what another Provider answered. A forecast
// is kept per position rounded to two decimals; calls for a position that is
// being fetched wait for that one fetch instead of making their own.
type Cache struct {
	p   Provider
	cfg CacheConfig

	mu      sync.Mutex
	entries map[string]cacheEntry
	flights map[string]*flight
}

var _ Provider = (*Cache)(nil)

// NewCache wraps p.
func NewCache(p Provider, cfg CacheConfig) (*Cache, error) {
	if p == nil {
		return nil, apperr.New(apperr.KindInvalid, "forecast_config_invalid", "a provider is required")
	}
	if cfg.TTL < 0 || cfg.StaleFor < 0 || cfg.MaxEntries < 0 {
		return nil, apperr.New(apperr.KindInvalid, "forecast_config_invalid", "the cache times and size must not be negative")
	}
	if cfg.TTL == 0 {
		cfg.TTL = 30 * time.Minute
	}
	if cfg.StaleFor == 0 {
		cfg.StaleFor = 6 * time.Hour
	}
	if cfg.MaxEntries == 0 {
		cfg.MaxEntries = 5000
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.System{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Cache{p: p, cfg: cfg, entries: make(map[string]cacheEntry), flights: make(map[string]*flight)}, nil
}

// Name implements Provider.
func (c *Cache) Name() string { return c.p.Name() }

func cacheKey(lat, lon float64) string { return fmt.Sprintf("%.2f,%.2f", lat, lon) }

// Fetch implements Provider.
func (c *Cache) Fetch(ctx context.Context, lat, lon float64) (Forecast, error) {
	key := cacheKey(lat, lon)
	now := c.cfg.Clock.Now()

	c.mu.Lock()
	if e, ok := c.entries[key]; ok && now.Sub(e.at) < c.cfg.TTL {
		fc := e.fc.clone()
		c.mu.Unlock()
		return fc, nil
	}
	if f, ok := c.flights[key]; ok {
		c.mu.Unlock()
		return wait(ctx, f)
	}
	f := &flight{done: make(chan struct{})}
	c.flights[key] = f
	c.mu.Unlock()

	// The fetch must not be cancelled because the caller that started it gave
	// up: others may be waiting for it.
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	fc, err := c.p.Fetch(fetchCtx, lat, lon)
	cancel()

	c.mu.Lock()
	delete(c.flights, key)
	switch {
	case err == nil:
		c.store(key, fc, now)
	default:
		if e, ok := c.entries[key]; ok && now.Sub(e.at) < c.cfg.TTL+c.cfg.StaleFor {
			c.cfg.Logger.Warn("the weather service failed; an older forecast is given", "code", apperr.CodeOf(err))
			fc, err = e.fc.clone(), nil
			fc.Stale = true
		}
	}
	f.fc, f.err = fc, err
	close(f.done)
	c.mu.Unlock()

	if err != nil {
		return Forecast{}, err
	}
	return fc.clone(), nil
}

func wait(ctx context.Context, f *flight) (Forecast, error) {
	select {
	case <-f.done:
		if f.err != nil {
			return Forecast{}, f.err
		}
		return f.fc.clone(), nil
	case <-ctx.Done():
		return Forecast{}, ctx.Err()
	}
}

// store keeps a forecast and drops the oldest ones above the limit. The caller
// holds the lock.
func (c *Cache) store(key string, fc Forecast, at time.Time) {
	c.entries[key] = cacheEntry{fc: fc.clone(), at: at}
	for len(c.entries) > c.cfg.MaxEntries {
		oldest, oldestAt := "", time.Time{}
		for k, e := range c.entries {
			if oldest == "" || e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		delete(c.entries, oldest)
	}
}
