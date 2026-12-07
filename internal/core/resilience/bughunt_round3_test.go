package resilience

import "testing"

func TestRound3_AcquireOrdered_SkipsNilMutexWithoutPanic(t *testing.T) {
	// Arrange
	m1 := NewOrderedMutex(RankConfig, "config")
	m2 := NewOrderedMutex(RankProfile, "profile")

	// Act & Assert
	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		release := AcquireOrdered(m2, nil, m1)
		release()
	}()

	if recovered != nil {
		t.Fatalf("expected AcquireOrdered to skip nil mutexes without panicking, got panic: %v", recovered)
	}
}
