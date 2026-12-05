package resilience

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const defaultFlightTimeout = 5 * time.Minute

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

	go func() {
		fnCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultFlightTimeout)
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				call.err = fmt.Errorf("singleflight panic: %v", r)
			}
			g.mu.Lock()
			delete(g.calls, key)
			g.mu.Unlock()
			close(call.done)
		}()
		call.val, call.err = fn(fnCtx)
	}()

	select {
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case <-call.done:
		return call.val, call.err
	}
}
