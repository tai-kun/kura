//declscope:namespace circuitBreaker

package resilience

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFlightGroupRecoversFromPanicWithoutDeadlock(t *testing.T) {
	// Arrange
	var fg FlightGroup[string]

	// Act
	func() {
		defer func() { _ = recover() }()
		_, _ = fg.Do(context.Background(), "key", func(context.Context) (string, error) {
			panic("boom")
		})
	}()

	got, err := fg.Do(context.Background(), "key", func(context.Context) (string, error) {
		return "recovered", nil
	})

	// Assert
	if err != nil {
		t.Fatalf("expected subsequent call to succeed, got err: %v", err)
	}
	if got != "recovered" {
		t.Fatalf("expected %q, got %q", "recovered", got)
	}
}

func TestCircuitBreakerReleasesHalfOpenProbeOnPanic(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	cb := NewCircuitBreaker(1, 10*time.Second)
	cb.nowFn = func() time.Time { return now }
	_ = cb.Execute(func() error { return errors.New("initial fail") })
	now = now.Add(15 * time.Second)

	// Act: panic during half-open probe must not leave halfOpenInFlight stuck true
	func() {
		defer func() { _ = recover() }()
		_ = cb.Execute(func() error { panic("probe crash") })
	}()

	now = now.Add(15 * time.Second)
	err := cb.Execute(func() error { return nil })

	// Assert
	if err != nil {
		t.Fatalf("expected breaker to allow new probe after panic cooldown, got %v", err)
	}
	if cb.State() != StateClosed {
		t.Fatalf("expected StateClosed after recovery probe, got %v", cb.State())
	}
}
