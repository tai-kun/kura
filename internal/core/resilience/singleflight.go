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
	mu         sync.Mutex
	calls      map[string]*flightCall[T]
	timeout    time.Duration
	hasTimeout bool
	baseCtx    context.Context
}

// SetTimeout configures the execution timeout for coalesced calls. A timeout <= 0 disables the timeout.
func (g *FlightGroup[T]) SetTimeout(timeout time.Duration) {
	g.mu.Lock()
	g.timeout = timeout
	g.hasTimeout = true
	g.mu.Unlock()
}

// SetBaseContext configures an application lifecycle context whose cancellation aborts in-flight calls.
func (g *FlightGroup[T]) SetBaseContext(ctx context.Context) {
	g.mu.Lock()
	g.baseCtx = ctx
	g.mu.Unlock()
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
	timeout := g.timeout
	hasTimeout := g.hasTimeout
	baseCtx := g.baseCtx
	g.mu.Unlock()

	go func() {
		fnCtx, cancel := buildFlightContext(ctx, baseCtx, timeout, hasTimeout)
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

func buildFlightContext(callerCtx, baseCtx context.Context, timeout time.Duration, hasTimeout bool) (context.Context, func()) {
	parent := context.WithoutCancel(callerCtx)
	var (
		fnCtx  context.Context
		cancel context.CancelFunc
	)
	switch {
	case !hasTimeout:
		fnCtx, cancel = context.WithTimeout(parent, defaultFlightTimeout)
	case timeout > 0:
		fnCtx, cancel = context.WithTimeout(parent, timeout)
	default:
		fnCtx, cancel = context.WithCancel(parent)
	}
	if baseCtx == nil {
		return fnCtx, cancel
	}
	stop := context.AfterFunc(baseCtx, cancel)
	return fnCtx, func() {
		stop()
		cancel()
	}
}
