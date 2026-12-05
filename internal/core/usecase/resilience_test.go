//declscope:namespace backup

package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func TestBackupUseCase_IdempotencyKeyPreventsDuplicateExecution(t *testing.T) {
	// Arrange
	eng := &mockEngine{}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})

	// Act
	rec1, err1 := uc.RunBackupWithKey(context.Background(), "work", "local", domain.TriggerManual, "idem-key-1")
	rec2, err2 := uc.RunBackupWithKey(context.Background(), "work", "local", domain.TriggerManual, "idem-key-1")

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err1, err2)
	}
	if eng.backupCalls != 1 {
		t.Fatalf("expected exactly 1 backup execution for duplicate idempotency key, got %d", eng.backupCalls)
	}
	if rec1.ID != rec2.ID {
		t.Fatalf("expected identical cached RunRecord, got %s vs %s", rec1.ID, rec2.ID)
	}
}

func TestBackupUseCase_CircuitBreakerOpensAfterThreeTransientFailures(t *testing.T) {
	// Arrange
	transient := domain.NewCodedError(domain.ErrCodeEngineTransient, map[string]any{"detail": "503"})
	eng := &mockEngine{
		backupErrs: []error{transient, transient, transient, nil},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})
	uc.sleepFn = func(context.Context, time.Duration) error { return nil }

	// Act: 4th attempt should be short-circuited by open circuit breaker without invoking engine again
	_, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeEngineTransient {
		t.Fatalf("expected transient/circuit-open error, got %v", err)
	}
	if eng.backupCalls != 3 {
		t.Fatalf("expected circuit breaker to open after 3 failures, got %d calls", eng.backupCalls)
	}
}

type failingReleaseSource struct{}

func (failingReleaseSource) Latest(context.Context) (domain.ReleaseInfo, error) {
	return domain.ReleaseInfo{}, errors.New("network unreachable")
}
func (failingReleaseSource) DownloadVerified(context.Context, domain.ReleaseInfo, string, func(int64, int64)) error {
	return errors.New("network unreachable")
}

func TestUpdateUseCase_GracefulDegradationOfflineFallsBackToCache(t *testing.T) {
	// Arrange
	hist := &memHistoryStore{
		cache: &domain.UpdateCacheRecord{
			LatestVersion: "v0.2.0",
			CheckedAt:     time.Now().UTC().Add(-48 * time.Hour),
		},
	}
	uc := NewUpdateUseCase(
		&memConfigStore{cfg: makeTestConfig(t.TempDir())},
		hist,
		failingReleaseSource{},
		nil,
		nil,
		nil,
		nil,
		"0.1.0",
		"kura",
	)

	// Act: non-forced startup check when offline degrades gracefully to cached release info
	status, err := uc.CheckUpdate(context.Background(), false)

	// Assert
	if err != nil {
		t.Fatalf("expected graceful degradation without error, got %v", err)
	}
	if !status.Available || status.Release == nil || status.Release.Version != "v0.2.0" {
		t.Fatalf("expected cached update status preserved, got %+v", status)
	}
}

var _ port.ReleaseSource = failingReleaseSource{}
