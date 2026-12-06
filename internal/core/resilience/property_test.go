//declscope:namespace circuitBreaker

package resilience

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProperty_FlightGroup_LeaderCancelAndPanicResilience(t *testing.T) {
	// Arrange
	var fg FlightGroup[int]
	panicCount, cancelCount, successCount := 0, 0, 0

	// Act
	for i := range 300 {
		key := fmt.Sprintf("key-%d", i%17)
		switch i % 3 {
		case 0:
			_, err := fg.Do(context.Background(), key, func(context.Context) (int, error) {
				panic("simulated panic")
			})
			if err == nil {
				t.Fatalf("expected panic to be converted to error")
			}
			panicCount++
		case 1:
			leaderCtx, cancel := context.WithCancel(context.Background())
			started := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(1)
			var followerVal int
			var followerErr error
			go func() {
				defer wg.Done()
				<-started
				followerVal, followerErr = fg.Do(context.Background(), key, func(context.Context) (int, error) {
					return 99, nil
				})
			}()
			_, leaderErr := fg.Do(leaderCtx, key, func(context.Context) (int, error) {
				close(started)
				cancel()
				time.Sleep(time.Millisecond)
				return 42, nil
			})
			wg.Wait()
			if !errors.Is(leaderErr, context.Canceled) {
				t.Fatalf("expected leader context.Canceled, got %v", leaderErr)
			}
			if followerErr != nil || (followerVal != 42 && followerVal != 99) {
				t.Fatalf("follower failed after leader cancel: val=%d err=%v", followerVal, followerErr)
			}
			cancelCount++
		default:
			v, err := fg.Do(context.Background(), key, func(context.Context) (int, error) {
				return i, nil
			})
			if err != nil || v != i {
				t.Fatalf("unexpected success path: val=%d err=%v", v, err)
			}
			successCount++
		}
	}

	// Assert
	if panicCount == 0 || cancelCount == 0 || successCount == 0 {
		t.Fatalf("vacuous FlightGroup PBT: panic=%d cancel=%d success=%d", panicCount, cancelCount, successCount)
	}
}

func TestProperty_CircuitBreaker_HalfOpenPanicReleasesProbe(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	cb := NewCircuitBreaker(2, 10*time.Second)
	cb.nowFn = func() time.Time { return now }
	boom := errors.New("boom")
	recoveredCount := 0

	// Act
	for range 300 {
		_ = cb.Execute(func() error { return boom })
		_ = cb.Execute(func() error { return boom })
		if cb.State() != StateOpen {
			t.Fatalf("expected StateOpen")
		}
		now = now.Add(11 * time.Second)
		if cb.State() != StateHalfOpen {
			t.Fatalf("expected StateHalfOpen after cooldown")
		}
		func() {
			defer func() { _ = recover() }()
			_ = cb.Execute(func() error { panic("half-open panic") })
		}()
		if cb.State() != StateOpen {
			t.Fatalf("expected StateOpen after half-open panic")
		}
		now = now.Add(11 * time.Second)
		if err := cb.Execute(func() error { return nil }); err != nil {
			t.Fatalf("expected half-open probe to succeed after panic release, got %v", err)
		}
		if cb.State() != StateClosed {
			t.Fatalf("expected StateClosed after recovery")
		}
		recoveredCount++
	}

	// Assert
	if recoveredCount != 300 {
		t.Fatalf("expected 300 recovery cycles, got %d", recoveredCount)
	}
}

func TestKeyedBreakers_RWMutexAndEvictsEvenWhenAllOpen(t *testing.T) {
	// Arrange
	kb := NewKeyedBreakers(1, time.Hour)
	kb.maxKeys = 16
	boom := errors.New("network down")

	// Act
	for i := range 64 {
		cb := kb.Get(fmt.Sprintf("repo-%d", i))
		_ = cb.Execute(func() error { return boom })
		if kb.Len() > kb.maxKeys {
			t.Fatalf("KeyedBreakers exceeded maxKeys=%d: len=%d", kb.maxKeys, kb.Len())
		}
	}

	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 50 {
				_ = kb.Get(fmt.Sprintf("repo-%d", (id+j)%20))
			}
		}(g)
	}
	wg.Wait()

	// Assert
	if kb.Len() > kb.maxKeys {
		t.Fatalf("KeyedBreakers exceeded maxKeys=%d after concurrent access: len=%d", kb.maxKeys, kb.Len())
	}
}

func TestIdempotencyGuard_CoalescesAndBoundsMemory(t *testing.T) {
	// Arrange
	guard := NewIdempotencyGuard[int](8)
	var calls atomic.Int32

	// Act
	var wg sync.WaitGroup
	results := make([]int, 12)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			val, err := guard.Do(context.Background(), "same-key", func(context.Context) (int, error) {
				time.Sleep(5 * time.Millisecond)
				return int(calls.Add(1)), nil
			})
			if err != nil {
				t.Errorf("unexpected err: %v", err)
			}
			results[idx] = val
		}(i)
	}
	wg.Wait()

	for i := range 32 {
		_, err := guard.Do(context.Background(), fmt.Sprintf("k-%d", i), func(context.Context) (int, error) {
			return i, nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
	}

	// Assert
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 execution for same-key, got %d", calls.Load())
	}
	for i, v := range results {
		if v != 1 {
			t.Fatalf("caller %d got %d, want 1", i, v)
		}
	}
	if guard.Len() != 8 {
		t.Fatalf("expected bounded cache length 8, got %d", guard.Len())
	}
}

func TestBackpressureSink_SlowConsumerBoundsBufferAndSignalsTimeout(t *testing.T) {
	// Arrange
	gate := make(chan struct{})
	sink := NewBackpressureSink(2, 15*time.Millisecond, func(int) {
		<-gate
	})

	// Act
	var timeouts int
	for i := range 10 {
		if err := sink.Send(context.Background(), i); errors.Is(err, ErrBackpressureTimeout) {
			timeouts++
		}
	}
	close(gate)
	sink.Close()

	// Assert
	if timeouts == 0 || sink.Dropped() == 0 {
		t.Fatalf("expected backpressure timeouts for slow consumer, got timeouts=%d dropped=%d", timeouts, sink.Dropped())
	}
	if sink.Delivered() == 0 {
		t.Fatalf("expected buffered items to be delivered after unblock")
	}
}

func TestLockOrder_DetectsInversionAndGuaranteesConcurrentDeadlockFreedom(t *testing.T) {
	// Arrange
	mConfig := NewOrderedMutex(RankConfig, "config")
	mProfile := NewOrderedMutex(RankProfile, "profile")
	mTarget := NewOrderedMutex(RankTarget, "target")
	mRun := NewOrderedMutex(RankRun, "run")

	// Act
	scope := NewLockScope()
	relTarget, err := scope.Acquire(mTarget)
	if err != nil {
		t.Fatalf("unexpected err acquiring mTarget: %v", err)
	}
	_, invErr := scope.Acquire(mConfig)
	relTarget()

	if !errors.Is(invErr, ErrLockOrderViolation) {
		t.Fatalf("expected ErrLockOrderViolation for reverse acquisition, got %v", invErr)
	}

	var counter int
	var wg sync.WaitGroup
	orders := [][]*OrderedMutex{
		{mRun, mConfig, mTarget, mProfile},
		{mConfig, mProfile, mTarget, mRun},
		{mTarget, mRun, mConfig},
		{mProfile, mConfig, mRun},
	}
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 50 {
				release := AcquireOrdered(orders[id%len(orders)]...)
				counter++
				release()
			}
		}(g)
	}
	wg.Wait()

	// Assert
	if counter != 16*50 {
		t.Fatalf("expected counter=%d, got %d", 16*50, counter)
	}
}
