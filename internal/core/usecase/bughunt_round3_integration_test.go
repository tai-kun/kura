package usecase_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/usecase"
)

type round3ConfigStore struct {
	cfg domain.AppConfig
}

func (s *round3ConfigStore) Load(context.Context) (domain.AppConfig, error) { return s.cfg, nil }
func (s *round3ConfigStore) Save(_ context.Context, cfg domain.AppConfig) error {
	s.cfg = cfg
	return nil
}
func (s *round3ConfigStore) ConfigPath() string { return "" }

type round3MockEngine struct {
	backupFn  func(ctx context.Context, spec port.RepoSpec, req domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error)
	pruneFn   func(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error
	checkFn   func(ctx context.Context, spec port.RepoSpec, req domain.CheckRequest) (domain.CheckResult, error)
	restoreFn func(ctx context.Context, spec port.RepoSpec, req domain.RestoreRequest, onProgress func(domain.Progress)) error
}

func (e *round3MockEngine) Init(context.Context, port.RepoSpec, []string) error { return nil }
func (e *round3MockEngine) Backup(ctx context.Context, spec port.RepoSpec, req domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error) {
	if e.backupFn != nil {
		return e.backupFn(ctx, spec, req, onProgress)
	}
	return domain.BackupResult{SnapshotID: "snap1234"}, nil
}
func (e *round3MockEngine) Snapshots(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
	return nil, nil
}
func (e *round3MockEngine) Forget(context.Context, port.RepoSpec, domain.ForgetRequest) (domain.ForgetResult, error) {
	return domain.ForgetResult{}, nil
}
func (e *round3MockEngine) Prune(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error {
	if e.pruneFn != nil {
		return e.pruneFn(ctx, spec, passwordCmd)
	}
	return nil
}
func (e *round3MockEngine) Check(ctx context.Context, spec port.RepoSpec, req domain.CheckRequest) (domain.CheckResult, error) {
	if e.checkFn != nil {
		return e.checkFn(ctx, spec, req)
	}
	return domain.CheckResult{Passed: true, Subset: req.ReadDataSubset}, nil
}
func (e *round3MockEngine) ListLocks(context.Context, port.RepoSpec, []string) ([]domain.LockInfo, error) {
	return nil, nil
}
func (e *round3MockEngine) Unlock(context.Context, port.RepoSpec, []string) error { return nil }
func (e *round3MockEngine) ListFiles(context.Context, port.RepoSpec, []string, string) ([]domain.FileEntry, error) {
	return nil, nil
}
func (e *round3MockEngine) Diff(context.Context, port.RepoSpec, []string, string, string) ([]domain.DiffEntry, error) {
	return nil, nil
}
func (e *round3MockEngine) Restore(ctx context.Context, spec port.RepoSpec, req domain.RestoreRequest, onProgress func(domain.Progress)) error {
	if e.restoreFn != nil {
		return e.restoreFn(ctx, spec, req, onProgress)
	}
	return nil
}
func (e *round3MockEngine) Mount(context.Context, port.RepoSpec, []string, string) (func() error, error) {
	return func() error { return nil }, nil
}

func TestRound3_RunMaintenanceWithKey_ScopesKeyByProfileTargetAndMode(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	srcA := filepath.Join(tmp, "src-a")
	srcB := filepath.Join(tmp, "src-b")
	if err := os.MkdirAll(srcA, 0o700); err != nil {
		t.Fatalf("mkdir srcA: %v", err)
	}
	if err := os.MkdirAll(srcB, 0o700); err != nil {
		t.Fatalf("mkdir srcB: %v", err)
	}

	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{
		config.NewLocalFirstProfile("prof-a", "Profile A", []string{srcA}, filepath.Join(tmp, "repo-a"), "", ""),
		config.NewLocalFirstProfile("prof-b", "Profile B", []string{srcB}, filepath.Join(tmp, "repo-b"), "", ""),
	}

	var checkCalls atomic.Int32
	var pruneCalls atomic.Int32
	eng := &round3MockEngine{
		checkFn: func(context.Context, port.RepoSpec, domain.CheckRequest) (domain.CheckResult, error) {
			checkCalls.Add(1)
			return domain.CheckResult{Passed: true}, nil
		},
		pruneFn: func(context.Context, port.RepoSpec, []string) error {
			pruneCalls.Add(1)
			return nil
		},
	}

	uc := usecase.NewBackupUseCase(usecase.BackupDeps{
		ConfigStore: &round3ConfigStore{cfg: cfg},
		Registry:    destination.NewRegistry(destination.NewLocalProvider(nil)),
		Engine:      eng,
	})

	const sharedKey = "maint-key-2026-12-07"

	// Act
	recCheckA, err := uc.RunMaintenanceWithKey(context.Background(), "prof-a", "local", "check", domain.TriggerManual, sharedKey)
	if err != nil {
		t.Fatalf("first check failed: %v", err)
	}
	recPruneA, err := uc.RunMaintenanceWithKey(context.Background(), "prof-a", "local", "prune", domain.TriggerManual, sharedKey)
	if err != nil {
		t.Fatalf("prune with same key failed: %v", err)
	}
	recCheckB, err := uc.RunMaintenanceWithKey(context.Background(), "prof-b", "local", "check", domain.TriggerManual, sharedKey)
	if err != nil {
		t.Fatalf("second profile check with same key failed: %v", err)
	}

	// Assert
	if recCheckA.Operation != domain.RunOpCheck || recCheckA.ProfileID != "prof-a" {
		t.Fatalf("unexpected first check record: %+v", recCheckA)
	}
	if recPruneA.Operation != domain.RunOpPrune || pruneCalls.Load() != 1 {
		t.Fatalf("expected prune mode with same idempotency key to execute independently, got op=%s pruneCalls=%d", recPruneA.Operation, pruneCalls.Load())
	}
	if recCheckB.ProfileID != "prof-b" || checkCalls.Load() != 2 {
		t.Fatalf("expected different profile with same idempotency key to execute independently, got profile=%s checkCalls=%d", recCheckB.ProfileID, checkCalls.Load())
	}
}

func TestRound3_RestoreFilesWithKey_ScopesKeyByRestoreParameters(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	srcA := filepath.Join(tmp, "src-a")
	srcB := filepath.Join(tmp, "src-b")
	destA := filepath.Join(tmp, "dest-a")
	destB := filepath.Join(tmp, "dest-b")
	for _, dir := range []string{srcA, srcB, destA, destB} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{
		config.NewLocalFirstProfile("prof-a", "Profile A", []string{srcA}, filepath.Join(tmp, "repo-a"), "", ""),
		config.NewLocalFirstProfile("prof-b", "Profile B", []string{srcB}, filepath.Join(tmp, "repo-b"), "", ""),
	}

	var restoreCalls atomic.Int32
	eng := &round3MockEngine{
		restoreFn: func(context.Context, port.RepoSpec, domain.RestoreRequest, func(domain.Progress)) error {
			restoreCalls.Add(1)
			return nil
		},
	}

	uc := usecase.NewRestoreUseCase(
		&round3ConfigStore{cfg: cfg},
		nil,
		destination.NewRegistry(destination.NewLocalProvider(nil)),
		eng,
		nil,
		"kura",
		filepath.Join(tmp, "mounts"),
	)

	const sharedKey = "restore-key-2026-12-07"

	// Act
	outA, err := uc.RestoreFilesWithKey(context.Background(), "prof-a", "local", "aaaa1111", destA, nil, false, sharedKey)
	if err != nil {
		t.Fatalf("first restore failed: %v", err)
	}
	outB, err := uc.RestoreFilesWithKey(context.Background(), "prof-b", "local", "bbbb2222", destB, nil, false, sharedKey)
	if err != nil {
		t.Fatalf("second restore failed: %v", err)
	}

	// Assert
	resolvedDestB, err := filepath.EvalSymlinks(destB)
	if err != nil {
		resolvedDestB = destB
	}
	if restoreCalls.Load() != 2 {
		t.Fatalf("expected distinct restore parameters with same idempotency key to execute twice, got %d calls (outA=%q outB=%q)", restoreCalls.Load(), outA, outB)
	}
	if !strings.HasPrefix(outB, resolvedDestB+string(filepath.Separator)) && outB != resolvedDestB {
		t.Fatalf("expected second restore path inside %q, got %q", resolvedDestB, outB)
	}
}

func TestRound3_RunBackup_CanceledContextClassifiesGenericEngineErrorAsCanceled(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "file.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{
		config.NewLocalFirstProfile("prof-cancel", "Cancel Profile", []string{srcDir}, filepath.Join(tmp, "repo"), "", ""),
	}

	ctx, cancel := context.WithCancel(context.Background())
	eng := &round3MockEngine{
		backupFn: func(attemptCtx context.Context, _ port.RepoSpec, _ domain.BackupRequest, _ func(domain.Progress)) (domain.BackupResult, error) {
			cancel()
			<-attemptCtx.Done()
			// Simulate restic subprocess exiting with non-zero code after SIGKILL without wrapping context.Canceled.
			return domain.BackupResult{}, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": "signal: killed"})
		},
	}

	uc := usecase.NewBackupUseCase(usecase.BackupDeps{
		ConfigStore: &round3ConfigStore{cfg: cfg},
		Registry:    destination.NewRegistry(destination.NewLocalProvider(nil)),
		Engine:      eng,
	})

	// Act
	rec, err := uc.RunBackup(ctx, "prof-cancel", "local", domain.TriggerManual)

	// Assert
	if err == nil {
		t.Fatalf("expected error on canceled backup")
	}
	if rec.Status != domain.RunStatusCanceled {
		t.Fatalf("expected canceled backup to record RunStatusCanceled even when engine returns generic error, got %q (err=%v)", rec.Status, err)
	}
}
