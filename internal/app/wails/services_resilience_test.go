//declscope:namespace services

package wailsapp

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/usecase"
)

type failingSaveConfig struct {
	memConfig
	failSave bool
}

func (f *failingSaveConfig) Save(ctx context.Context, cfg domain.AppConfig) error {
	if f.failSave {
		return errors.New("disk full")
	}
	return f.memConfig.Save(ctx, cfg)
}

type countingEnvChecker struct {
	calls atomic.Int32
}

func (c *countingEnvChecker) Check(_ context.Context, _ domain.AppConfig, ver string) domain.EnvHealth {
	c.calls.Add(1)
	return domain.EnvHealth{Healthy: true, AppVersion: ver, OS: "linux", Arch: "amd64"}
}

type countingEngine struct {
	backupCalls   atomic.Int32
	forgetCalls   atomic.Int32
	pruneCalls    atomic.Int32
	snapCalls     atomic.Int32
	listFileCalls atomic.Int32
	diffCalls     atomic.Int32
	restoreCalls  atomic.Int32
	initErr       error
	delay         time.Duration
}

func (e *countingEngine) Init(context.Context, port.RepoSpec, []string) error { return e.initErr }
func (e *countingEngine) Backup(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error) {
	e.backupCalls.Add(1)
	return domain.BackupResult{SnapshotID: "a1b2c3d4", FilesNew: 1}, nil
}
func (e *countingEngine) Snapshots(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
	if e.delay > 0 {
		time.Sleep(e.delay)
	}
	n := e.snapCalls.Add(1)
	return []domain.SnapshotInfo{{ID: "a1b2c3d4", ShortID: "a1b2c3d4", Size: int64(n)}}, nil
}
func (e *countingEngine) Forget(context.Context, port.RepoSpec, domain.ForgetRequest) (domain.ForgetResult, error) {
	if e.delay > 0 {
		time.Sleep(e.delay)
	}
	e.forgetCalls.Add(1)
	return domain.ForgetResult{}, nil
}
func (e *countingEngine) Prune(context.Context, port.RepoSpec, []string) error {
	e.pruneCalls.Add(1)
	return nil
}
func (e *countingEngine) Check(context.Context, port.RepoSpec, domain.CheckRequest) (domain.CheckResult, error) {
	return domain.CheckResult{Passed: true}, nil
}
func (e *countingEngine) ListLocks(context.Context, port.RepoSpec, []string) ([]domain.LockInfo, error) {
	return nil, nil
}
func (e *countingEngine) Unlock(context.Context, port.RepoSpec, []string) error { return nil }
func (e *countingEngine) ListFiles(context.Context, port.RepoSpec, []string, string) ([]domain.FileEntry, error) {
	if e.delay > 0 {
		time.Sleep(e.delay)
	}
	e.listFileCalls.Add(1)
	return []domain.FileEntry{{Name: "a.txt", Path: "/a.txt", Size: 10}}, nil
}
func (e *countingEngine) Diff(context.Context, port.RepoSpec, []string, string, string) ([]domain.DiffEntry, error) {
	if e.delay > 0 {
		time.Sleep(e.delay)
	}
	e.diffCalls.Add(1)
	return []domain.DiffEntry{{Path: "/a.txt", Modifier: "+"}}, nil
}
func (e *countingEngine) Restore(context.Context, port.RepoSpec, domain.RestoreRequest, func(domain.Progress)) error {
	e.restoreCalls.Add(1)
	return nil
}
func (e *countingEngine) Mount(context.Context, port.RepoSpec, []string, string) (func() error, error) {
	return func() error { return nil }, nil
}

func TestProfileService_SaveProfileRollsBackSecretWhenConfigSaveFails(t *testing.T) {
	// Arrange
	cfgStore := &failingSaveConfig{
		memConfig: memConfig{cfg: config.DefaultAppConfig("0.1.0")},
		failSave:  true,
	}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	p := config.NewLocalFirstProfile("newprof", "New", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", "")

	// Act
	_, err := svc.SaveProfile(context.Background(), p, "super-secret-password-123", false)
	_, leaked := secrets["kura:profile:newprof:local"]
	invalidDelErr := svc.DeleteProfile(context.Background(), "../bad")

	// Assert
	if err == nil {
		t.Fatalf("expected SaveProfile to fail when configStore.Save fails")
	}
	if leaked {
		t.Fatalf("expected newly stored secret to be rolled back when configStore.Save fails")
	}
	if domain.ErrorCode(invalidDelErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected DeleteProfile to reject invalid ProfileID, got %v", invalidDelErr)
	}
}

func TestProfileService_SaveProfileRestoresPreviousSecretOnFailure(t *testing.T) {
	// Arrange
	p := config.NewLocalFirstProfile("existing", "Existing", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", "")
	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{p}
	cfgStore := &failingSaveConfig{
		memConfig: memConfig{cfg: cfg},
		failSave:  true,
	}
	secrets := memSecrets{
		"kura:profile:existing:local": "old-secret-password-123",
	}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	eng := &countingEngine{initErr: errors.New("init failed")}
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, eng, "kura")

	// Act
	_, saveErr := svc.SaveProfile(context.Background(), p, "new-secret-password-456", false)
	afterSaveFail := secrets["kura:profile:existing:local"]

	cfgStore.failSave = false
	_, initErr := svc.SaveProfile(context.Background(), p, "new-secret-password-789", true)
	afterInitFail := secrets["kura:profile:existing:local"]

	// Assert
	if saveErr == nil {
		t.Fatalf("expected SaveProfile to fail when configStore.Save fails")
	}
	if afterSaveFail != "old-secret-password-123" {
		t.Fatalf("expected previous secret restored after config save failure, got %q", afterSaveFail)
	}
	if initErr == nil {
		t.Fatalf("expected SaveProfile to fail when engine.Init fails")
	}
	if afterInitFail != "old-secret-password-123" {
		t.Fatalf("expected previous secret restored after initRepo failure, got %q", afterInitFail)
	}
}

func TestServices_SWRCachingSingleflightInvalidationAndIdempotency(t *testing.T) {
	// Arrange
	srcDir := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "repo")
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, repoDir, "", "")
	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{p}
	cfgStore := &memConfig{cfg: cfg}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	eng := &countingEngine{delay: 10 * time.Millisecond}
	envChecker := &countingEnvChecker{}

	backupUC := usecase.NewBackupUseCase(usecase.BackupDeps{
		ConfigStore: cfgStore,
		Registry:    reg,
		Engine:      eng,
	})
	restoreUC := usecase.NewRestoreUseCase(cfgStore, nil, reg, eng, nil, "kura", t.TempDir())

	profileSvc := NewProfileService(cfgStore, reg, nil, backupUC, nil, memSecrets{}, eng, "kura")
	backupSvc := NewBackupService(backupUC, nil)
	restoreSvc := NewRestoreService(restoreUC)
	sysSvc := NewSystemService(cfgStore, reg, envChecker, nil, nil, nil, nil, "", "0.1.0")
	backupSvc.SetOnSnapshotsChanged(restoreSvc.InvalidateSnapshots)

	ctx := context.Background()

	// Act
	if _, err := restoreSvc.ListSnapshots(ctx, "work", "local"); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreSvc.ListSnapshots(ctx, "work", "local"); err != nil {
		t.Fatal(err)
	}
	snapCallsCached := eng.snapCalls.Load()

	if _, err := backupSvc.RunNowWithKey(ctx, "work", "local", "wails-b1"); err != nil {
		t.Fatal(err)
	}
	if _, err := backupSvc.RunNowWithKey(ctx, "work", "local", "wails-b1"); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreSvc.ListSnapshots(ctx, "work", "local"); err != nil {
		t.Fatal(err)
	}
	snapCallsAfterMutation := eng.snapCalls.Load()

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = restoreSvc.ListFiles(ctx, "work", "local", "a1b2c3d4")
		}()
		go func() {
			defer wg.Done()
			_, _ = restoreSvc.DiffSnapshots(ctx, "work", "local", "a1b2c3d4", "e5f60718")
		}()
	}
	wg.Wait()

	_, _ = sysSvc.HealthCheck(ctx)
	_, _ = sysSvc.HealthCheck(ctx)
	healthCallsCached := envChecker.calls.Load()
	_ = sysSvc.SaveSettings(ctx, cfg)
	_, _ = sysSvc.HealthCheck(ctx)
	healthCallsAfterSave := envChecker.calls.Load()

	eng.forgetCalls.Store(0)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = profileSvc.DryRunForget(ctx, "work", "local")
		}()
	}
	wg.Wait()
	dryRunForgetCalls := eng.forgetCalls.Load()

	dest := filepath.Join(t.TempDir(), "restore-out")
	d1, err1 := restoreSvc.RestoreFilesWithKey(ctx, "work", "local", "a1b2c3d4", dest, nil, false, "wails-r1")
	d2, err2 := restoreSvc.RestoreFilesWithKey(ctx, "work", "local", "a1b2c3d4", dest, nil, false, "wails-r1")

	// Assert
	if snapCallsCached != 1 {
		t.Fatalf("expected ListSnapshots SWR hit (1 call), got %d", snapCallsCached)
	}
	if snapCallsAfterMutation != 2 {
		t.Fatalf("expected ListSnapshots invalidation after backup (2 calls), got %d", snapCallsAfterMutation)
	}
	if eng.backupCalls.Load() != 1 {
		t.Fatalf("expected RunNowWithKey idempotency (1 call), got %d", eng.backupCalls.Load())
	}
	if eng.listFileCalls.Load() != 1 || eng.diffCalls.Load() != 1 {
		t.Fatalf("expected immutable ListFiles/DiffSnapshots cache+singleflight (1/1), got %d/%d", eng.listFileCalls.Load(), eng.diffCalls.Load())
	}
	if healthCallsCached != 1 || healthCallsAfterSave != 2 {
		t.Fatalf("expected HealthCheck SWR (1) and SaveSettings invalidation (2), got %d/%d", healthCallsCached, healthCallsAfterSave)
	}
	if dryRunForgetCalls != 1 {
		t.Fatalf("expected DryRunForget Singleflight coalescing (1 call), got %d", dryRunForgetCalls)
	}
	if err1 != nil || err2 != nil || d1 != d2 || eng.restoreCalls.Load() != 1 {
		t.Fatalf("expected RestoreFilesWithKey idempotency, calls=%d d1=%q d2=%q err=%v/%v", eng.restoreCalls.Load(), d1, d2, err1, err2)
	}
}
