//declscope:namespace circuitBreaker

package resilience

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestCircuitBreaker_OpensAfterThresholdAndRecoversViaHalfOpen(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	cb := NewCircuitBreaker(3, 30*time.Second)
	cb.nowFn = func() time.Time { return now }
	boom := errors.New("upstream 503")

	// Act: 3 consecutive failures trip the circuit open
	for range 3 {
		_ = cb.Execute(func() error { return boom })
	}
	blockedErr := cb.Execute(func() error { return nil })

	// Advance past cooldown -> half-open probe succeeds -> closed
	now = now.Add(31 * time.Second)
	stateAfterCooldown := cb.State()
	probeErr := cb.Execute(func() error { return nil })

	// Assert
	if !errors.Is(blockedErr, ErrCircuitOpen) {
		t.Fatalf("expected ErrCircuitOpen while open, got %v", blockedErr)
	}
	if stateAfterCooldown != StateHalfOpen {
		t.Fatalf("expected half_open after cooldown, got %s", stateAfterCooldown)
	}
	if probeErr != nil || cb.State() != StateClosed {
		t.Fatalf("expected closed after successful probe, got err=%v state=%s", probeErr, cb.State())
	}
}

func TestOrderedLockManager_DeadlockFreedomUnderOppositeKeyOrders(t *testing.T) {
	// Arrange
	mgr := NewOrderedLockManager()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// Act: concurrent goroutines request the same keys in opposite orders
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			rel, err := mgr.Acquire(ctx, "profile:b", "profile:a")
			if err == nil {
				rel()
			}
		}()
		go func() {
			defer wg.Done()
			rel, err := mgr.Acquire(ctx, "profile:a", "profile:b")
			if err == nil {
				rel()
			}
		}()
	}
	wg.Wait()

	// Assert
	if ctx.Err() != nil {
		t.Fatalf("deadlock detected: %v", ctx.Err())
	}
}

func TestParseDontValidate_DomainValueObjects(t *testing.T) {
	// Arrange & Act
	_, badID := domain.ParseProfileID("../escape")
	goodID, goodIDErr := domain.ParseProfileID("work-main")
	_, badRoot := domain.ParseSafeRestoreDir("/")
	subset, subsetErr := domain.ParseReadDataSubset("10%")
	_, badSubset := domain.ParseReadDataSubset("250%")

	// Assert
	if domain.ErrorCode(badID) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for traversal profile id, got %v", badID)
	}
	if goodIDErr != nil || goodID.String() != "work-main" {
		t.Fatalf("expected valid profile id, got %q err=%v", goodID.String(), goodIDErr)
	}
	if domain.ErrorCode(badRoot) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected root restore path rejection, got %v", badRoot)
	}
	if subsetErr != nil || subset.NextRotation("10/10") != "1/10" {
		t.Fatalf("unexpected subset rotation: err=%v next=%s", subsetErr, subset.NextRotation("10/10"))
	}
	if domain.ErrorCode(badSubset) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid subset rejection, got %v", badSubset)
	}
}

func TestFlightGroup_CoalescesConcurrentRequests(t *testing.T) {
	// Arrange
	var fg FlightGroup[string]
	var execCount atomic.Int32
	gate := make(chan struct{})

	// Act: 15 concurrent callers request the same key
	var wg sync.WaitGroup
	results := make([]string, 15)
	for i := range 15 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			val, err := fg.Do(context.Background(), "health", func(context.Context) (string, error) {
				execCount.Add(1)
				<-gate
				return "ok", nil
			})
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			results[idx] = val
		}(i)
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()

	// Assert
	if execCount.Load() != 1 {
		t.Fatalf("expected request coalescing to invoke fn exactly once, got %d", execCount.Load())
	}
	for i, r := range results {
		if r != "ok" {
			t.Fatalf("caller %d got %q, want ok", i, r)
		}
	}
}

func TestFlightGroup_LeaderCancelDoesNotAbortWaiterAndPanicReturnsError(t *testing.T) {
	// Arrange
	var fg FlightGroup[string]
	started := make(chan struct{})
	release := make(chan struct{})
	leaderCtx, cancelLeader := context.WithCancel(context.Background())

	var wg sync.WaitGroup
	var waiterVal string
	var waiterErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-started
		waiterVal, waiterErr = fg.Do(context.Background(), "shared", func(context.Context) (string, error) {
			return "unexpected", nil
		})
	}()

	// Act
	leaderDone := make(chan error, 1)
	go func() {
		_, err := fg.Do(leaderCtx, "shared", func(fnCtx context.Context) (string, error) {
			close(started)
			<-release
			if fnCtx.Err() != nil {
				return "", fnCtx.Err()
			}
			return "ok-for-waiter", nil
		})
		leaderDone <- err
	}()
	<-started
	time.Sleep(15 * time.Millisecond)
	cancelLeader()
	leaderErr := <-leaderDone
	close(release)
	wg.Wait()

	// Assert
	if !errors.Is(leaderErr, context.Canceled) {
		t.Fatalf("expected leader to see context.Canceled, got %v", leaderErr)
	}
	if waiterErr != nil || waiterVal != "ok-for-waiter" {
		t.Fatalf("expected waiter to succeed despite leader cancel, got val=%q err=%v", waiterVal, waiterErr)
	}

	// Act
	_, panicErr := fg.Do(context.Background(), "panic-key", func(context.Context) (string, error) {
		panic("boom")
	})
	if panicErr == nil {
		t.Fatalf("expected error on singleflight panic, got nil")
	}
}

func TestCircuitBreaker_ExecuteClassifiedDoesNotResetOnNonTransientError(t *testing.T) {
	// Arrange
	cb := NewCircuitBreaker(2, 10*time.Second)
	transient := errors.New("transient")
	permanent := errors.New("permanent")
	isTransient := func(err error) bool { return errors.Is(err, transient) }

	// Act
	_ = cb.ExecuteClassified(func() error { return transient }, isTransient)
	_ = cb.ExecuteClassified(func() error { return permanent }, isTransient)
	_ = cb.ExecuteClassified(func() error { return transient }, isTransient)

	// Assert
	if cb.State() != StateOpen {
		t.Fatalf("expected breaker to open after 2 transient failures across a non-transient error, got %s", cb.State())
	}
}
