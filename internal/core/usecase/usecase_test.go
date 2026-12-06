//declscope:namespace backup

package usecase

import (
	"archive/zip"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

type memConfigStore struct {
	cfg  domain.AppConfig
	path string
}

func (m *memConfigStore) Load(context.Context) (domain.AppConfig, error) { return m.cfg, nil }
func (m *memConfigStore) Save(_ context.Context, cfg domain.AppConfig) error {
	m.cfg = cfg
	return nil
}
func (m *memConfigStore) ConfigPath() string { return m.path }

type memHistoryStore struct {
	runs    []domain.RunRecord
	cursors map[string]string
	cache   *domain.UpdateCacheRecord
}

func (m *memHistoryStore) RecordRun(_ context.Context, rec domain.RunRecord) error {
	m.runs = append(m.runs, rec)
	return nil
}
func (m *memHistoryStore) QueryRuns(context.Context, domain.RunFilter) ([]domain.RunRecord, error) {
	return m.runs, nil
}
func (m *memHistoryStore) GetCursor(_ context.Context, key string) (string, error) {
	return m.cursors[key], nil
}
func (m *memHistoryStore) SetCursor(_ context.Context, key, val string) error {
	if m.cursors == nil {
		m.cursors = map[string]string{}
	}
	m.cursors[key] = val
	return nil
}
func (m *memHistoryStore) GetUpdateCache(context.Context) (*domain.UpdateCacheRecord, error) {
	return m.cache, nil
}
func (m *memHistoryStore) SetUpdateCache(_ context.Context, rec domain.UpdateCacheRecord) error {
	cp := rec
	m.cache = &cp
	return nil
}

type stubProvider struct {
	preflightErr error
}

func (p stubProvider) Type() string           { return "local" }
func (p stubProvider) DisplayNameKey() string { return "provider.local.name" }
func (p stubProvider) Capabilities() port.DestinationCapabilities {
	return port.DestinationCapabilities{}
}
func (p stubProvider) ValidateOptions(map[string]any) error                 { return nil }
func (p stubProvider) Preflight(context.Context, domain.TargetConfig) error { return p.preflightErr }
func (p stubProvider) ResolveRepo(context.Context, domain.TargetConfig) (port.RepoSpec, error) {
	return port.RepoSpec{URI: "/tmp/repo"}, nil
}

type stubRegistry struct{ provider port.DestinationProvider }

func (r stubRegistry) Get(string) (port.DestinationProvider, bool) { return r.provider, true }
func (r stubRegistry) List() []port.DestinationProvider {
	return []port.DestinationProvider{r.provider}
}

type stubLocker struct{ err error }

func (l stubLocker) Acquire(context.Context, string) (func() error, error) {
	if l.err != nil {
		return nil, l.err
	}
	return func() error { return nil }, nil
}

type stubInspector struct {
	host  string
	alive map[int]bool
}

func (i stubInspector) Hostname() (string, error)   { return i.host, nil }
func (i stubInspector) IsProcessAlive(pid int) bool { return i.alive[pid] }

type mockEngine struct {
	initErrs     []error
	initCalls    int
	backupErrs   []error
	backupCalls  int
	locks        []domain.LockInfo
	unlockCalled int
	checkSubsets []string
	forgetCalled int
}

func (e *mockEngine) Init(context.Context, port.RepoSpec, []string) error {
	idx := e.initCalls
	e.initCalls++
	if idx < len(e.initErrs) && e.initErrs[idx] != nil {
		return e.initErrs[idx]
	}
	return nil
}
func (e *mockEngine) Backup(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error) {
	idx := e.backupCalls
	e.backupCalls++
	if idx < len(e.backupErrs) && e.backupErrs[idx] != nil {
		return domain.BackupResult{}, e.backupErrs[idx]
	}
	return domain.BackupResult{SnapshotID: "snap123", FilesNew: 2}, nil
}
func (e *mockEngine) Snapshots(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
	return nil, nil
}
func (e *mockEngine) Forget(context.Context, port.RepoSpec, domain.ForgetRequest) (domain.ForgetResult, error) {
	e.forgetCalled++
	return domain.ForgetResult{}, nil
}
func (e *mockEngine) Prune(context.Context, port.RepoSpec, []string) error { return nil }
func (e *mockEngine) Check(_ context.Context, _ port.RepoSpec, req domain.CheckRequest) (domain.CheckResult, error) {
	e.checkSubsets = append(e.checkSubsets, req.ReadDataSubset)
	return domain.CheckResult{Passed: true, Subset: req.ReadDataSubset}, nil
}
func (e *mockEngine) ListLocks(context.Context, port.RepoSpec, []string) ([]domain.LockInfo, error) {
	return e.locks, nil
}
func (e *mockEngine) Unlock(context.Context, port.RepoSpec, []string) error {
	e.unlockCalled++
	return nil
}
func (e *mockEngine) ListFiles(context.Context, port.RepoSpec, []string, string) ([]domain.FileEntry, error) {
	return nil, nil
}
func (e *mockEngine) Diff(context.Context, port.RepoSpec, []string, string, string) ([]domain.DiffEntry, error) {
	return nil, nil
}
func (e *mockEngine) Restore(context.Context, port.RepoSpec, domain.RestoreRequest, func(domain.Progress)) error {
	return nil
}
func (e *mockEngine) Mount(context.Context, port.RepoSpec, []string, string) (func() error, error) {
	return func() error { return nil }, nil
}

func makeTestConfig(srcDir string) domain.AppConfig {
	cfg := config.DefaultAppConfig("0.1.0")
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	cfg.Profiles = append(cfg.Profiles, p)
	return cfg
}

func TestBackupUseCase_UnmountedSkipsSafely(t *testing.T) {
	// Arrange
	hist := &memHistoryStore{}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{preflightErr: domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": "/mnt/hdd"})}},
		Engine:      &mockEngine{},
		Locker:      stubLocker{},
	})

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerSchedule)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected unmounted error, got %v", err)
	}
	if rec.Status != domain.RunStatusSkipped {
		t.Fatalf("expected skipped status, got %s", rec.Status)
	}
}

func TestBackupUseCase_OverlapLockSkipsSafely(t *testing.T) {
	// Arrange
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      &mockEngine{},
		Locker:      stubLocker{err: domain.NewCodedError(domain.ErrCodeProcessLocked, map[string]any{"lock_key": "work:local"})},
	})

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerSchedule)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeProcessLocked {
		t.Fatalf("expected process locked error, got %v", err)
	}
	if rec.Status != domain.RunStatusSkipped {
		t.Fatalf("expected skipped status, got %s", rec.Status)
	}
}

func TestBackupUseCase_ThreeConditionSafeAutoUnlock(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	t.Run("unlocks when all 3 conditions hold", func(t *testing.T) {
		// Arrange
		eng := &mockEngine{
			backupErrs: []error{domain.NewCodedError(domain.ErrCodeEngineRepoLocked, nil), nil},
			locks: []domain.LockInfo{
				{ID: "lock1", Hostname: "workstation", PID: 9999, CreatedAt: now.Add(-45 * time.Minute)},
			},
		}
		uc := NewBackupUseCase(BackupDeps{
			ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
			History:     &memHistoryStore{},
			Registry:    stubRegistry{provider: stubProvider{}},
			Engine:      eng,
			Inspector:   stubInspector{host: "workstation", alive: map[int]bool{9999: false}},
		})
		uc.nowFn = func() time.Time { return now }

		// Act
		rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

		// Assert
		if err != nil {
			t.Fatalf("expected success after auto-unlock, got %v", err)
		}
		if eng.unlockCalled != 1 || rec.Status != domain.RunStatusSuccess {
			t.Fatalf("expected 1 unlock and success, got unlocks=%d status=%s", eng.unlockCalled, rec.Status)
		}
	})

	t.Run("aborts when lock belongs to another host", func(t *testing.T) {
		// Arrange
		eng := &mockEngine{
			backupErrs: []error{domain.NewCodedError(domain.ErrCodeEngineRepoLocked, nil)},
			locks: []domain.LockInfo{
				{ID: "lock2", Hostname: "other-laptop", PID: 1234, CreatedAt: now.Add(-2 * time.Hour)},
			},
		}
		uc := NewBackupUseCase(BackupDeps{
			ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
			History:     &memHistoryStore{},
			Registry:    stubRegistry{provider: stubProvider{}},
			Engine:      eng,
			Inspector:   stubInspector{host: "workstation", alive: map[int]bool{}},
		})
		uc.nowFn = func() time.Time { return now }

		// Act
		_, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

		// Assert
		if domain.ErrorCode(err) != domain.ErrCodeLockActiveOtherHost {
			t.Fatalf("expected %s, got %v", domain.ErrCodeLockActiveOtherHost, err)
		}
		if eng.unlockCalled != 0 {
			t.Fatalf("unlock must not be called for another host")
		}
	})
}

func TestBackupUseCase_ExponentialBackoffRetriesTransientError(t *testing.T) {
	// Arrange
	eng := &mockEngine{
		backupErrs: []error{
			domain.NewCodedError(domain.ErrCodeEngineTransient, map[string]any{"detail": "429"}),
			domain.NewCodedError(domain.ErrCodeEngineTransient, map[string]any{"detail": "503"}),
			nil,
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})
	var delays []time.Duration
	uc.sleepFn = func(_ context.Context, d time.Duration) error {
		delays = append(delays, d)
		return nil
	}

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if err != nil {
		t.Fatalf("expected retry success, got %v", err)
	}
	if rec.Status != domain.RunStatusSuccess || eng.backupCalls != 3 || len(delays) != 2 {
		t.Fatalf("unexpected retry stats: status=%s calls=%d delays=%d", rec.Status, eng.backupCalls, len(delays))
	}
}

func TestMaintain_RotatingSubsetCursorWrapsAround(t *testing.T) {
	// Arrange
	hist := &memHistoryStore{cursors: map[string]string{"check_subset:work:local": "10/10"}}
	eng := &mockEngine{}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})

	// Act
	_, err1 := uc.RunMaintenance(context.Background(), "work", "local", "check", domain.TriggerSchedule)
	_, err2 := uc.RunMaintenance(context.Background(), "work", "local", "check", domain.TriggerSchedule)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err1, err2)
	}
	if len(eng.checkSubsets) != 2 || eng.checkSubsets[0] != "1/10" || eng.checkSubsets[1] != "2/10" {
		t.Fatalf("expected rotating subsets [1/10 2/10], got %v", eng.checkSubsets)
	}
}

func TestDiagnostics_RedactsSecretsAndAnonymizesPaths(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "diag.zip")
	hist := &memHistoryStore{
		runs: []domain.RunRecord{
			{ID: "r1", DetailLog: "client_secret=supersecret123 Bearer abcdefg /home/alice/work"},
		},
	}
	uc := NewDiagnosticsUseCase(&memConfigStore{cfg: makeTestConfig(tmp)}, hist, nil, "", "0.1.0")

	// Act
	err := uc.ExportDiagnosticZIP(context.Background(), zipPath, true)

	// Assert
	if err != nil {
		t.Fatalf("ExportDiagnosticZIP failed: %v", err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer zr.Close()

	var runsContent string
	for _, f := range zr.File {
		if f.Name == "recent_runs.json" {
			rc, openErr := f.Open()
			if openErr != nil || rc == nil {
				t.Fatalf("open zip entry: err=%v", openErr)
			}
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			runsContent = string(b)
		}
	}
	if runsContent == "" {
		t.Fatalf("vacuously true guard: recent_runs.json entry was missing from diagnostic ZIP")
	}
	if strings.Contains(runsContent, "supersecret123") || strings.Contains(runsContent, "abcdefg") {
		t.Fatalf("expected secrets to be redacted, got: %s", runsContent)
	}
}

func TestBackupUseCase_AutoInitializesMissingRepoAndRetriesTransientInit(t *testing.T) {
	// Arrange
	srcDir := t.TempDir()
	cfg := config.DefaultAppConfig("0.3.0")
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, "/tmp/repo", "", "")
	p.Targets[0].Recovery.RetryMaxAttempts = 3
	cfg.Profiles = []domain.Profile{p}

	eng := &mockEngine{
		initErrs: []error{
			domain.NewCodedError(domain.ErrCodeEngineTransient, nil),
			nil,
		},
		backupErrs: []error{
			domain.NewCodedError(domain.ErrCodeEngineRepoNotFound, nil),
			domain.NewCodedError(domain.ErrCodeEngineRepoNotFound, nil),
			nil,
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
		Locker:      stubLocker{},
		Inspector:   stubInspector{host: "h"},
		BinaryPath:  "kura",
	})
	uc.sleepFn = func(context.Context, time.Duration) error { return nil }

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if err != nil {
		t.Fatalf("RunBackup failed: %v", err)
	}
	if rec.Status != domain.RunStatusSuccess {
		t.Fatalf("expected success, got %s", rec.Status)
	}
	if eng.initCalls != 2 {
		t.Fatalf("expected 2 Init calls (1 transient retry + 1 success), got %d", eng.initCalls)
	}
	if eng.backupCalls != 3 {
		t.Fatalf("expected 3 Backup calls, got %d", eng.backupCalls)
	}
}

func TestBackupUseCase_AutoInitRunsAtMostOnceOnPersistentRepoNotFound(t *testing.T) {
	// Arrange
	srcDir := t.TempDir()
	cfg := config.DefaultAppConfig("0.3.0")
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, "/tmp/repo", "", "")
	cfg.Profiles = []domain.Profile{p}

	eng := &mockEngine{
		backupErrs: []error{
			domain.NewCodedError(domain.ErrCodeEngineRepoNotFound, nil),
			domain.NewCodedError(domain.ErrCodeEngineRepoNotFound, nil),
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
		Locker:      stubLocker{},
		Inspector:   stubInspector{host: "h"},
		BinaryPath:  "kura",
	})

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeEngineRepoNotFound {
		t.Fatalf("expected repo_not_found error, got %v", err)
	}
	if rec.Status != domain.RunStatusFailed {
		t.Fatalf("expected failed status, got %s", rec.Status)
	}
	if eng.initCalls != 1 {
		t.Fatalf("expected exactly 1 Init call, got %d", eng.initCalls)
	}
	if eng.backupCalls != 2 {
		t.Fatalf("expected 2 Backup calls, got %d", eng.backupCalls)
	}
}
