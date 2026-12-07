package resilience

import (
	"context"
	"time"
)

const defaultIdempotencyMaxEntries = 256

// IdempotencyGuard coalesces concurrent calls and caches successful results per idempotency key with bounded eviction.
type IdempotencyGuard[T any] struct {
	flight     FlightGroup[T]
	maxEntries int

	mu      *OrderedMutex
	results map[string]T
	order   []string
}

// NewIdempotencyGuard creates an IdempotencyGuard with a bounded FIFO cache and no artificial flight timeout.
func NewIdempotencyGuard[T any](maxEntries int) *IdempotencyGuard[T] {
	if maxEntries <= 0 {
		maxEntries = defaultIdempotencyMaxEntries
	}
	g := &IdempotencyGuard[T]{
		maxEntries: maxEntries,
		mu:         NewOrderedMutex(RankIdempotency, "idempotency.results"),
		results:    make(map[string]T),
	}
	g.flight.SetTimeout(0)
	return g
}

// SetFlightTimeout overrides the underlying FlightGroup timeout (<= 0 disables timeout).
func (g *IdempotencyGuard[T]) SetFlightTimeout(timeout time.Duration) {
	g.flight.SetTimeout(timeout)
}

// SetBaseContext configures the lifecycle context whose cancellation aborts in-flight idempotent executions.
func (g *IdempotencyGuard[T]) SetBaseContext(ctx context.Context) {
	g.flight.SetBaseContext(ctx)
}

// OrderedLock returns the OrderedMutex guarding this idempotency cache.
func (g *IdempotencyGuard[T]) OrderedLock() *OrderedMutex {
	return g.mu
}

// Do executes fn at most once for a given non-empty key, returning the cached result for subsequent calls.
func (g *IdempotencyGuard[T]) Do(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	if key == "" {
		return fn(ctx)
	}
	if prev, ok := g.get(key); ok {
		return prev, nil
	}

	return g.flight.Do(ctx, key, func(callCtx context.Context) (T, error) {
		if prev, ok := g.get(key); ok {
			return prev, nil
		}
		res, err := fn(callCtx)
		if err == nil {
			g.put(key, res)
		}
		return res, err
	})
}

// Len returns the number of cached idempotent results.
func (g *IdempotencyGuard[T]) Len() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.results)
}

func (g *IdempotencyGuard[T]) get(key string) (T, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	val, ok := g.results[key]
	return val, ok
}

func (g *IdempotencyGuard[T]) put(key string, val T) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.results == nil {
		g.results = make(map[string]T)
	}
	if _, exists := g.results[key]; !exists {
		limit := g.maxEntries
		if limit <= 0 {
			limit = defaultIdempotencyMaxEntries
		}
		if len(g.order) >= limit {
			evict := g.order[0]
			g.order = g.order[1:]
			delete(g.results, evict)
		}
		g.order = append(g.order, key)
	}
	g.results[key] = val
}
