package resilience

import (
	"context"
	"sync"
)

type flightCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

// FlightGroup coalesces concurrent in-flight requests with the same key into a single execution.
type FlightGroup[T any] struct {
	mu    sync.Mutex
	calls map[string]*flightCall[T]
}

// Do executes fn once for concurrent callers sharing key, returning the shared result to all waiters.
func (g *FlightGroup[T]) Do(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*flightCall[T])
	}
	if existing, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		case <-existing.done:
			return existing.val, existing.err
		}
	}

	call := &flightCall[T]{done: make(chan struct{})}
	g.calls[key] = call
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(call.done)
	}()

	call.val, call.err = fn(ctx)
	return call.val, call.err
}
