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

	// Act
	for range 3 {
		_ = cb.Execute(func() error { return boom })
	}
	blockedErr := cb.Execute(func() error { return nil })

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

func TestProductionOrderedMutex_StrictRankHierarchyAndDeadlockFreedom(t *testing.T) {
	// Arrange
	idem := NewIdempotencyGuard[int](16)
	cache := NewSWRCache[int](time.Minute, time.Minute, 16)
	kb := NewKeyedBreakers(3, time.Minute)
	cb := kb.Get("repo-a")

	locks := []*OrderedMutex{
		idem.OrderedLock(),
		cache.OrderedLock(),
		kb.OrderedLock(),
		cb.OrderedLock(),
	}

	// Act
	scope := NewLockScope()
	releases := make([]func(), 0, len(locks))
	for _, l := range locks {
		rel, err := scope.Acquire(l)
		if err != nil {
			t.Fatalf("expected ascending production lock acquisition for %s(rank=%d), got %v", l.Name(), l.Rank(), err)
		}
		releases = append(releases, rel)
	}
	_, invErr := scope.Acquire(idem.OrderedLock())
	for i := len(releases) - 1; i >= 0; i-- {
		releases[i]()
	}

	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 50 {
				var rel func()
				if id%2 == 0 {
					rel = AcquireOrdered(locks[3], locks[2], locks[1], locks[0])
				} else {
					rel = AcquireOrdered(locks[0], locks[1], locks[2], locks[3])
				}
				rel()
			}
		}(g)
	}
	wg.Wait()

	// Assert
	if !errors.Is(invErr, ErrLockOrderViolation) {
		t.Fatalf("expected ErrLockOrderViolation when acquiring lower rank lock, got %v", invErr)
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

	// Act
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

func TestFlightGroup_ConfigurableTimeoutAndBaseContextCancellation(t *testing.T) {
	t.Run("unlimited timeout omits deadline", func(t *testing.T) {
		// Arrange
		var fg FlightGroup[bool]
		fg.SetTimeout(0)

		// Act
		hasDeadline, err := fg.Do(context.Background(), "unlimited", func(fnCtx context.Context) (bool, error) {
			_, ok := fnCtx.Deadline()
			return ok, nil
		})

		// Assert
		if err != nil || hasDeadline {
			t.Fatalf("expected no deadline for unlimited FlightGroup, got hasDeadline=%v err=%v", hasDeadline, err)
		}
	})

	t.Run("custom positive timeout enforces deadline", func(t *testing.T) {
		// Arrange
		var fg FlightGroup[string]
		fg.SetTimeout(30 * time.Millisecond)

		// Act
		_, err := fg.Do(context.Background(), "short", func(fnCtx context.Context) (string, error) {
			<-fnCtx.Done()
			return "", fnCtx.Err()
		})

		// Assert
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
	})

	t.Run("baseCtx cancellation aborts in-flight execution", func(t *testing.T) {
		// Arrange
		baseCtx, cancelBase := context.WithCancel(context.Background())
		idem := NewIdempotencyGuard[string](8)
		idem.SetBaseContext(baseCtx)
		started := make(chan struct{})

		// Act
		errCh := make(chan error, 1)
		go func() {
			_, err := idem.Do(context.Background(), "long-job", func(fnCtx context.Context) (string, error) {
				if _, hasDeadline := fnCtx.Deadline(); hasDeadline {
					return "", errors.New("unexpected deadline on IdempotencyGuard")
				}
				close(started)
				<-fnCtx.Done()
				return "", fnCtx.Err()
			})
			errCh <- err
		}()
		<-started
		cancelBase()
		err := <-errCh

		// Assert
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled on baseCtx cancel, got %v", err)
		}
	})
}
