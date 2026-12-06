//declscope:namespace swr

package resilience

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSWRCache_FreshStaleInvalidateAndBoundedEviction(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	cache := NewSWRCache[int](30*time.Second, 2*time.Minute, 4)
	cache.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	var calls atomic.Int32
	fetch := func(context.Context) (int, error) {
		return int(calls.Add(1)), nil
	}

	// Act
	v1, err := cache.Get(context.Background(), "p:t", fetch)
	if err != nil || v1 != 1 {
		t.Fatalf("initial fetch failed: v=%d err=%v", v1, err)
	}
	v2, err := cache.Get(context.Background(), "p:t", fetch)
	if err != nil || v2 != 1 || calls.Load() != 1 {
		t.Fatalf("expected fresh cache hit, v=%d calls=%d err=%v", v2, calls.Load(), err)
	}

	nowMu.Lock()
	now = now.Add(45 * time.Second)
	nowMu.Unlock()
	vStale, err := cache.Get(context.Background(), "p:t", fetch)
	cache.WaitBackground()
	if err != nil || vStale != 1 {
		t.Fatalf("expected stale value 1 immediately, got v=%d err=%v", vStale, err)
	}
	vRefreshed, err := cache.Get(context.Background(), "p:t", fetch)
	if err != nil || vRefreshed != 2 {
		t.Fatalf("expected refreshed value 2 after background SWR, got v=%d err=%v", vRefreshed, err)
	}

	cache.Invalidate("p:t")
	vAfterInv, err := cache.Get(context.Background(), "p:t", fetch)
	if err != nil || vAfterInv != 3 {
		t.Fatalf("expected fetch 3 after Invalidate, got v=%d err=%v", vAfterInv, err)
	}

	for i := range 10 {
		_, _ = cache.Get(context.Background(), fmt.Sprintf("k-%d", i), fetch)
	}

	// Assert
	if cache.Len() > 4 {
		t.Fatalf("expected SWRCache bounded to 4, got %d", cache.Len())
	}
}
