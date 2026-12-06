package resilience

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// ErrBackpressureTimeout is returned when a bounded BackpressureSink cannot accept an item within its timeout.
var ErrBackpressureTimeout = errors.New("backpressure sink send timed out")

// ErrSinkClosed is returned when sending to a closed BackpressureSink.
var ErrSinkClosed = errors.New("backpressure sink is closed")

const defaultBackpressureCapacity = 64

// BackpressureSink bounds in-flight event buffering and applies blocking or timeout backpressure to producers.
type BackpressureSink[T any] struct {
	ch          chan T
	sendTimeout time.Duration

	mu        sync.RWMutex
	closed    bool
	closeOnce sync.Once
	wg        sync.WaitGroup

	delivered atomic.Int64
	dropped   atomic.Int64
}

// NewBackpressureSink creates a bounded sink that dispatches items sequentially to consumer.
func NewBackpressureSink[T any](capacity int, sendTimeout time.Duration, consumer func(T)) *BackpressureSink[T] {
	if capacity <= 0 {
		capacity = defaultBackpressureCapacity
	}
	s := &BackpressureSink[T]{
		ch:          make(chan T, capacity),
		sendTimeout: sendTimeout,
	}
	if consumer != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			for item := range s.ch {
				consumer(item)
				s.delivered.Add(1)
			}
		}()
	}
	return s
}

// Send pushes item into the bounded buffer, blocking until space is available, ctx cancels, or sendTimeout elapses.
func (s *BackpressureSink[T]) Send(ctx context.Context, item T) error {
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return ErrSinkClosed
	}
	defer s.mu.RUnlock()

	if s.sendTimeout <= 0 {
		select {
		case s.ch <- item:
			return nil
		case <-ctx.Done():
			s.dropped.Add(1)
			return ctx.Err()
		}
	}

	select {
	case s.ch <- item:
		return nil
	default:
	}

	timer := time.NewTimer(s.sendTimeout)
	defer timer.Stop()
	select {
	case s.ch <- item:
		return nil
	case <-ctx.Done():
		s.dropped.Add(1)
		return ctx.Err()
	case <-timer.C:
		s.dropped.Add(1)
		return ErrBackpressureTimeout
	}
}

// Close stops accepting new items and waits for the consumer goroutine to drain buffered items.
func (s *BackpressureSink[T]) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.ch)
		s.mu.Unlock()
	})
	s.wg.Wait()
}

// Delivered returns the total number of items processed by the consumer.
func (s *BackpressureSink[T]) Delivered() int64 { return s.delivered.Load() }

// Dropped returns the total number of items rejected due to timeout or cancellation.
func (s *BackpressureSink[T]) Dropped() int64 { return s.dropped.Load() }

// Cap returns the bounded buffer capacity.
func (s *BackpressureSink[T]) Cap() int { return cap(s.ch) }
