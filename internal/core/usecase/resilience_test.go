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

func TestBackupUseCase_CircuitBreakerAllowsInRunRetriesAndOpensAcrossRuns(t *testing.T) {
	// Arrange: within a single run, 4 transient errors followed by success should not be blocked by the breaker
	transient := domain.NewCodedError(domain.ErrCodeEngineTransient, map[string]any{"detail": "503"})
	cfg := makeTestConfig(t.TempDir())
	cfg.Profiles[0].Targets[0].Recovery.RetryMaxAttempts = 5
	engRecover := &mockEngine{
		backupErrs: []error{transient, transient, transient, transient, nil},
	}
	ucRecover := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      engRecover,
	})
	ucRecover.sleepFn = func(context.Context, time.Duration) error { return nil }

	// Act
	rec, recoverErr := ucRecover.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if recoverErr != nil || rec.Status != domain.RunStatusSuccess || engRecover.backupCalls != 5 {
		t.Fatalf("expected 5th attempt inside single run to succeed, got status=%s calls=%d err=%v", rec.Status, engRecover.backupCalls, recoverErr)
	}

	// Arrange: 3 consecutive failed runs should open the circuit breaker before the 4th run invokes the engine
	cfgOneAttempt := makeTestConfig(t.TempDir())
	cfgOneAttempt.Profiles[0].Targets[0].Recovery.RetryMaxAttempts = 1
	engFail := &mockEngine{
		backupErrs: []error{transient, transient, transient, nil},
	}
	ucFail := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfgOneAttempt},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      engFail,
	})
	ucFail.sleepFn = func(context.Context, time.Duration) error { return nil }

	// Act
	for range 3 {
		_, _ = ucFail.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
	}
	_, fourthErr := ucFail.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if domain.ErrorCode(fourthErr) != domain.ErrCodeEngineTransient {
		t.Fatalf("expected transient/circuit-open error on 4th run, got %v", fourthErr)
	}
	if engFail.backupCalls != 3 {
		t.Fatalf("expected 4th run short-circuited without invoking engine, got %d calls", engFail.backupCalls)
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
