package resilience

import (
	"context"
	"strings"
	"sync"
	"time"
)

const (
	defaultSWRMaxEntries    = 256
	defaultSWRFlightTimeout = 5 * time.Minute
)

type swrEntry[T any] struct {
	val       T
	updatedAt time.Time
}

// SWRCache provides bounded stale-while-revalidate caching with Singleflight coalescing and invalidation.
type SWRCache[T any] struct {
	ttl        time.Duration
	staleTTL   time.Duration
	maxEntries int
	nowFn      func() time.Time

	flight FlightGroup[T]
	bgWG   sync.WaitGroup

	mu      *OrderedMutex
	epoch   uint64
	entries map[string]swrEntry[T]
	order   []string
}

// NewSWRCache creates a bounded SWRCache. Values are fresh for ttl and served stale with background
// revalidation for an additional staleTTL window.
func NewSWRCache[T any](ttl, staleTTL time.Duration, maxEntries int) *SWRCache[T] {
	if maxEntries <= 0 {
		maxEntries = defaultSWRMaxEntries
	}
	return &SWRCache[T]{
		ttl:        ttl,
		staleTTL:   staleTTL,
		maxEntries: maxEntries,
		nowFn:      time.Now,
		mu:         NewOrderedMutex(RankCache, "swr.cache"),
		entries:    make(map[string]swrEntry[T]),
	}
}

// OrderedLock returns the OrderedMutex guarding this cache's entries.
func (c *SWRCache[T]) OrderedLock() *OrderedMutex {
	return c.mu
}

// Get returns a fresh cached value, returns a stale value while triggering background revalidation,
// or coalesces concurrent misses via FlightGroup.
func (c *SWRCache[T]) Get(ctx context.Context, key string, fetch func(context.Context) (T, error)) (T, error) {
	now := c.nowFn()
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()

	if ok {
		age := now.Sub(entry.updatedAt)
		if age < c.ttl {
			return entry.val, nil
		}
		if c.staleTTL > 0 && age < c.ttl+c.staleTTL {
			c.revalidateAsync(ctx, key, fetch)
			return entry.val, nil
		}
	}

	return c.fetchAndStore(ctx, key, fetch)
}

func (c *SWRCache[T]) revalidateAsync(ctx context.Context, key string, fetch func(context.Context) (T, error)) {
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultSWRFlightTimeout)
		defer cancel()
		_, _ = c.fetchAndStore(bgCtx, key, fetch)
	}()
}

func (c *SWRCache[T]) fetchAndStore(ctx context.Context, key string, fetch func(context.Context) (T, error)) (T, error) {
	return c.flight.Do(ctx, key, func(callCtx context.Context) (T, error) {
		c.mu.RLock()
		startEpoch := c.epoch
		c.mu.RUnlock()
		val, err := fetch(callCtx)
		if err == nil {
			c.putIfEpoch(key, val, startEpoch)
		}
		return val, err
	})
}

func (c *SWRCache[T]) putIfEpoch(key string, val T, startEpoch uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch != startEpoch {
		return
	}
	if c.entries == nil {
		c.entries = make(map[string]swrEntry[T])
	}
	if _, exists := c.entries[key]; !exists {
		limit := c.maxEntries
		if limit <= 0 {
			limit = defaultSWRMaxEntries
		}
		if len(c.order) >= limit {
			evict := c.order[0]
			c.order = c.order[1:]
			delete(c.entries, evict)
		}
		c.order = append(c.order, key)
	}
	c.entries[key] = swrEntry[T]{
		val:       val,
		updatedAt: c.nowFn(),
	}
}

// Invalidate removes a single cached key.
func (c *SWRCache[T]) Invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	delete(c.entries, key)
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
}

// InvalidatePrefix removes all cached keys starting with prefix.
func (c *SWRCache[T]) InvalidatePrefix(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	kept := c.order[:0]
	for _, k := range c.order {
		if strings.HasPrefix(k, prefix) {
			delete(c.entries, k)
			continue
		}
		kept = append(kept, k)
	}
	c.order = kept
}

// Clear removes all entries from the cache.
func (c *SWRCache[T]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.entries = make(map[string]swrEntry[T])
	c.order = nil
}

// Len returns the number of entries currently stored in the cache.
func (c *SWRCache[T]) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}

// WaitBackground waits for any in-flight asynchronous revalidation goroutines to finish.
func (c *SWRCache[T]) WaitBackground() {
	c.bgWG.Wait()
}
