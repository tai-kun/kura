//declscope:namespace backup

package usecase

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

//declscope:shared // shared in-memory history store across usecase tests
type memHistoryStore struct {
	mu      sync.Mutex
	runs    []domain.RunRecord
	cursors map[string]string
	cache   *domain.UpdateCacheRecord
}

func (m *memHistoryStore) RecordRun(_ context.Context, rec domain.RunRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs = append(m.runs, rec)
	return nil
}
func (m *memHistoryStore) QueryRuns(context.Context, domain.RunFilter) ([]domain.RunRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.RunRecord(nil), m.runs...), nil
}
func (m *memHistoryStore) DeleteRuns(_ context.Context, ids []string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		target[id] = struct{}{}
	}
	kept := m.runs[:0]
	deleted := 0
	for _, r := range m.runs {
		if _, ok := target[r.ID]; ok {
			deleted++
			continue
		}
		kept = append(kept, r)
	}
	m.runs = kept
	return deleted, nil
}
func (m *memHistoryStore) GetCursor(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cursors[key], nil
}
func (m *memHistoryStore) SetCursor(_ context.Context, key, val string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cursors == nil {
		m.cursors = map[string]string{}
	}
	m.cursors[key] = val
	return nil
}
func (m *memHistoryStore) GetUpdateCache(context.Context) (*domain.UpdateCacheRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cache == nil {
		return nil, nil
	}
	cp := *m.cache
	return &cp, nil
}
func (m *memHistoryStore) SetUpdateCache(_ context.Context, rec domain.UpdateCacheRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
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
	onBackup     func(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error)
}

func (e *mockEngine) Init(context.Context, port.RepoSpec, []string) error {
	idx := e.initCalls
	e.initCalls++
	if idx < len(e.initErrs) && e.initErrs[idx] != nil {
		return e.initErrs[idx]
	}
	return nil
}
func (e *mockEngine) Backup(ctx context.Context, spec port.RepoSpec, req domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error) {
	idx := e.backupCalls
	e.backupCalls++
	if e.onBackup != nil {
		return e.onBackup(ctx, spec, req, onProgress)
	}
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

type detailMockEngine struct {
	mockEngine
	backupFn  func(ctx context.Context, onProgress func(domain.Progress)) (domain.BackupResult, error)
	restoreFn func(ctx context.Context) error
}

func (e *detailMockEngine) Backup(ctx context.Context, spec port.RepoSpec, req domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error) {
	if e.backupFn != nil {
		return e.backupFn(ctx, onProgress)
	}
	return e.mockEngine.Backup(ctx, spec, req, onProgress)
}

func (e *detailMockEngine) Restore(ctx context.Context, spec port.RepoSpec, req domain.RestoreRequest, onProgress func(domain.Progress)) error {
	if e.restoreFn != nil {
		return e.restoreFn(ctx)
	}
	return e.mockEngine.Restore(ctx, spec, req, onProgress)
}

func TestBackupUseCase_RetryBudgetStartsAfterInitialAttempt(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	cfg := makeTestConfig(t.TempDir())
	cfg.Profiles[0].Targets[0].Recovery.RetryMaxAttempts = 3
	attempts := 0
	eng := &detailMockEngine{
		backupFn: func(_ context.Context, _ func(domain.Progress)) (domain.BackupResult, error) {
			attempts++
			if attempts == 1 {
				now = now.Add(30 * time.Minute)
				return domain.BackupResult{}, domain.NewCodedError(domain.ErrCodeEngineTransient, map[string]any{"detail": "rateLimitExceeded"})
			}
			return domain.BackupResult{SnapshotID: "snap-retry-ok"}, nil
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})
	uc.nowFn = func() time.Time { return now }
	uc.maxRetryTime = 15 * time.Minute
	uc.sleepFn = func(context.Context, time.Duration) error { return nil }

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if err != nil || rec.Status != domain.RunStatusSuccess || attempts != 2 {
		t.Fatalf("expected retry after long initial attempt to succeed, got attempts=%d status=%s err=%v", attempts, rec.Status, err)
	}
}

func TestBackupAndRestoreUseCase_RedactsAndPersistsErrorDetails(t *testing.T) {
	// Arrange
	hist := &memHistoryStore{}
	cfg := makeTestConfig(t.TempDir())
	cfg.Profiles[0].Targets[0].Recovery.RetryMaxAttempts = 1
	eng := &detailMockEngine{
		backupFn: func(_ context.Context, _ func(domain.Progress)) (domain.BackupResult, error) {
			return domain.BackupResult{
				DetailLog: `partial log token = {"access_token":"` + "ya29." + `leakInLog"}`,
			}, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{
				"detail": "fatal upload error client_secret=secret123",
			})
		},
		restoreFn: func(_ context.Context) error {
			return domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{
				"detail": "restore failed Bearer ya29.restoreLeak",
			})
		},
	}
	backupUC := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})
	restoreUC := NewRestoreUseCase(&memConfigStore{cfg: cfg}, hist, stubRegistry{provider: stubProvider{}}, eng, nil, "kura", t.TempDir())

	// Act
	bRec, bErr := backupUC.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
	_, rErr := restoreUC.RestoreFiles(context.Background(), "work", "local", "latest", t.TempDir(), nil, false)

	// Assert
	if bErr == nil || rErr == nil {
		t.Fatalf("expected backup and restore errors, got bErr=%v rErr=%v", bErr, rErr)
	}
	if !strings.Contains(bRec.DetailLog, "partial log") || !strings.Contains(bRec.DetailLog, "fatal upload error") {
		t.Fatalf("expected backup DetailLog to preserve both partial log and error detail, got %q", bRec.DetailLog)
	}
	if strings.Contains(bRec.DetailLog, "ya29.leakInLog") || strings.Contains(bRec.DetailLog, "secret123") {
		t.Fatalf("expected backup DetailLog redacted, got %q", bRec.DetailLog)
	}
	if !domain.IsValidJSONL(bRec.DetailLog) {
		t.Fatalf("expected backup DetailLog to be valid JSONL, got %q", bRec.DetailLog)
	}
	lastRestore := hist.runs[len(hist.runs)-1]
	if !strings.Contains(lastRestore.DetailLog, "restore failed") || strings.Contains(lastRestore.DetailLog, "ya29.restoreLeak") {
		t.Fatalf("expected restore DetailLog preserved and redacted, got %q", lastRestore.DetailLog)
	}
	if !domain.IsValidJSONL(lastRestore.DetailLog) {
		t.Fatalf("expected restore DetailLog to be valid JSONL, got %q", lastRestore.DetailLog)
	}
}

func TestBackupUseCase_ListActiveProgressTracksLatestProgress(t *testing.T) {
	// Arrange
	started := make(chan struct{})
	release := make(chan struct{})
	eng := &detailMockEngine{
		backupFn: func(_ context.Context, onProgress func(domain.Progress)) (domain.BackupResult, error) {
			onProgress(domain.Progress{Percent: 42.5, BytesDone: 425, BytesTotal: 1000, CurrentFile: "/docs/a.txt"})
			close(started)
			<-release
			return domain.BackupResult{SnapshotID: "snap-active"}, nil
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})

	// Act
	done := make(chan error, 1)
	go func() {
		_, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
		done <- err
	}()
	<-started
	active := uc.ListActiveProgress()
	close(release)
	backupErr := <-done
	after := uc.ListActiveProgress()

	// Assert
	if backupErr != nil {
		t.Fatalf("RunBackup: %v", backupErr)
	}
	if len(active) != 1 || active[0].ProfileID != "work" || active[0].TargetID != "local" || active[0].Percent != 42.5 {
		t.Fatalf("unexpected active progress: %+v", active)
	}
	if len(after) != 0 {
		t.Fatalf("expected no active progress after completion, got %+v", after)
	}
}

func TestIsRunCanceled_SeparatesDeadlineExceeded(t *testing.T) {
	// Arrange
	deadlineCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()

	// Act & Assert
	if isRunCanceled(deadlineCtx, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded not to be treated as user cancellation")
	}
	if !isRunCanceled(canceledCtx, context.Canceled) {
		t.Fatalf("expected context.Canceled to be treated as cancellation")
	}
}

type recordingEventSink struct {
	mu          sync.Mutex
	progress    []domain.Progress
	completed   []domain.RunRecord
	progressCh  chan domain.Progress
	completedCh chan domain.RunRecord
}

func (s *recordingEventSink) EmitBackupProgress(p domain.Progress) {
	s.mu.Lock()
	s.progress = append(s.progress, p)
	s.mu.Unlock()
	if s.progressCh != nil {
		select {
		case s.progressCh <- p:
		default:
		}
	}
}

func (s *recordingEventSink) EmitBackupCompleted(rec domain.RunRecord) {
	s.mu.Lock()
	s.completed = append(s.completed, rec)
	s.mu.Unlock()
	if s.completedCh != nil {
		select {
		case s.completedCh <- rec:
		default:
		}
	}
}

func (s *recordingEventSink) EmitMountChanged([]domain.ActiveMount)    {}
func (s *recordingEventSink) EmitUpdateAvailable(domain.ReleaseInfo)   {}
func (s *recordingEventSink) EmitUpdateProgress(domain.UpdateProgress) {}

type keyedStubLocker struct {
	mu     sync.Mutex
	locked map[string]bool
}

func (l *keyedStubLocker) Acquire(_ context.Context, key string) (func() error, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locked[key] {
		return nil, domain.NewCodedError(domain.ErrCodeProcessLocked, map[string]any{"lock_key": key})
	}
	return func() error { return nil }, nil
}

func TestBackupUseCase_InitialProgressEventSharedStateAndExternalWatch(t *testing.T) {
	// Arrange
	runtimeDir := t.TempDir()
	sink := &recordingEventSink{progressCh: make(chan domain.Progress, 8)}
	started := make(chan struct{})
	release := make(chan struct{})
	eng := &detailMockEngine{
		backupFn: func(_ context.Context, onProgress func(domain.Progress)) (domain.BackupResult, error) {
			close(started)
			<-release
			onProgress(domain.Progress{Percent: 100, BytesDone: 100, BytesTotal: 100})
			return domain.BackupResult{SnapshotID: "snap-init"}, nil
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
		Events:      sink,
		RuntimeDir:  runtimeDir,
	})

	// Act
	done := make(chan error, 1)
	go func() {
		_, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
		done <- err
	}()
	<-started

	stateFile := filepath.Join(runtimeDir, activeRunsSubdir, activeRunFileName("work", "local"))
	_, statDuringErr := os.Stat(stateFile)

	// BackpressureSink delivers progress asynchronously on a consumer goroutine;
	// wait deterministically while release is still open so engine cannot emit yet.
	var initialProgress domain.Progress
	var gotInitialEvent bool
	select {
	case initialProgress = <-sink.progressCh:
		gotInitialEvent = true
	case <-time.After(2 * time.Second):
	}

	close(release)
	waited := uc.WaitActiveRuns(2 * time.Second)
	runErr := <-done
	_, statAfterErr := os.Stat(stateFile)

	// Assert
	if runErr != nil || !waited {
		t.Fatalf("expected clean backup and WaitActiveRuns=true, got err=%v waited=%v", runErr, waited)
	}
	if !gotInitialEvent {
		t.Fatalf("expected immediate initial EmitBackupProgress before engine emits progress, timed out")
	}
	if initialProgress.RunID == "" || initialProgress.Percent != 0 {
		t.Fatalf("expected initial progress event with RunID and Percent=0, got %+v", initialProgress)
	}
	if statDuringErr != nil {
		t.Fatalf("expected shared active-run state file while running, got %v", statDuringErr)
	}
	if !os.IsNotExist(statAfterErr) {
		t.Fatalf("expected shared active-run state file removed after completion, got %v", statAfterErr)
	}
}

func TestBackupUseCase_WatchExternalRunsAndCleanupDeadStateFiles(t *testing.T) {
	// Arrange
	runtimeDir := t.TempDir()
	hist := &memHistoryStore{}
	locker := &keyedStubLocker{locked: map[string]bool{"work:local": true}}
	sink := &recordingEventSink{
		progressCh:  make(chan domain.Progress, 16),
		completedCh: make(chan domain.RunRecord, 8),
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      &mockEngine{},
		Locker:      locker,
		Events:      sink,
		RuntimeDir:  runtimeDir,
	})

	now := time.Now().UTC()
	uc.writeActiveRunFile(externalActiveRunState{
		RunID: "ext-live-1", ProfileID: "work", TargetID: "local",
		Operation: domain.RunOpBackup, TriggerSource: domain.TriggerSchedule,
		PID: 99999, StartedAt: now, UpdatedAt: now, Percent: 35,
	})
	uc.writeActiveRunFile(externalActiveRunState{
		RunID: "ext-dead-1", ProfileID: "work", TargetID: "gdrive",
		Operation: domain.RunOpBackup, TriggerSource: domain.TriggerSchedule,
		PID: 88888, StartedAt: now, UpdatedAt: now, Percent: 10,
	})

	// Act: ListActiveProgress includes live external run and deletes dead orphan file
	listed := uc.ListActiveProgress()
	deadPath := filepath.Join(runtimeDir, activeRunsSubdir, activeRunFileName("work", "gdrive"))
	_, deadStatErr := os.Stat(deadPath)

	watchCtx, cancelWatch := context.WithCancel(context.Background())
	watchDone := make(chan struct{})
	go func() {
		uc.WatchExternalRuns(watchCtx, 20*time.Millisecond)
		close(watchDone)
	}()
	select {
	case <-sink.progressCh:
	case <-time.After(2 * time.Second):
		cancelWatch()
		<-watchDone
		t.Fatalf("timed out waiting for WatchExternalRuns to emit progress")
	}

	finished := now.Add(time.Minute)
	_ = hist.RecordRun(context.Background(), domain.RunRecord{
		ID: "ext-live-1", ProfileID: "work", TargetID: "local",
		Operation: domain.RunOpBackup, TriggerSource: domain.TriggerSchedule,
		Status: domain.RunStatusSuccess, StartedAt: now, FinishedAt: &finished,
	})
	locker.mu.Lock()
	delete(locker.locked, "work:local")
	locker.mu.Unlock()
	uc.removeActiveRunFile("work", "local", "ext-live-1")
	select {
	case <-sink.completedCh:
	case <-time.After(2 * time.Second):
		cancelWatch()
		<-watchDone
		t.Fatalf("timed out waiting for WatchExternalRuns to emit completion")
	}
	cancelWatch()
	<-watchDone

	// Assert
	if len(listed) != 1 || listed[0].RunID != "ext-live-1" || listed[0].Percent != 35 || !listed[0].External {
		t.Fatalf("expected only live external run with External=true in ListActiveProgress, got %+v", listed)
	}
	if activeRunFileName("a_b", "c") == activeRunFileName("a", "b_c") {
		t.Fatalf("expected distinct active-run file names for colliding underscore pairs")
	}
	if !os.IsNotExist(deadStatErr) {
		t.Fatalf("expected dead external state file cleaned up, got err=%v", deadStatErr)
	}
	sink.mu.Lock()
	progCount := len(sink.progress)
	compCount := len(sink.completed)
	sink.mu.Unlock()
	if progCount == 0 || compCount == 0 {
		t.Fatalf("expected WatchExternalRuns to emit progress and completion, got progress=%d completed=%d", progCount, compCount)
	}
}

func TestBackupUseCase_ReconcileStaleRunningRunsRespectsLiveLocks(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	hist := &memHistoryStore{
		runs: []domain.RunRecord{
			{ID: "live-latest", ProfileID: "work", TargetID: "local", Operation: domain.RunOpBackup, TriggerSource: domain.TriggerSchedule, Status: domain.RunStatusRunning, StartedAt: now.Add(-2 * time.Minute)},
			{ID: "live-older-orphan", ProfileID: "work", TargetID: "local", Operation: domain.RunOpBackup, TriggerSource: domain.TriggerSchedule, Status: domain.RunStatusRunning, StartedAt: now.Add(-2 * time.Hour)},
			{ID: "dead-orphan", ProfileID: "work", TargetID: "gdrive", Operation: domain.RunOpBackup, TriggerSource: domain.TriggerManual, Status: domain.RunStatusRunning, StartedAt: now.Add(-1 * time.Hour)},
		},
	}
	locker := &keyedStubLocker{locked: map[string]bool{"work:local": true}}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: makeTestConfig(t.TempDir())},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      &mockEngine{},
		Locker:      locker,
	})
	uc.nowFn = func() time.Time { return now }

	// Act
	if err := uc.ReconcileStaleRunningRuns(context.Background()); err != nil {
		t.Fatalf("ReconcileStaleRunningRuns: %v", err)
	}

	// Assert
	updated := make(map[string]domain.RunRecord)
	for _, r := range hist.runs {
		updated[r.ID] = r
	}
	if updated["live-latest"].Status != domain.RunStatusRunning {
		t.Fatalf("expected latest running record on locked target preserved, got %s", updated["live-latest"].Status)
	}
	if updated["live-older-orphan"].Status != domain.RunStatusFailed || updated["live-older-orphan"].FinishedAt == nil {
		t.Fatalf("expected older duplicate running record reconciled to failed, got %+v", updated["live-older-orphan"])
	}
	if updated["dead-orphan"].Status != domain.RunStatusFailed || !strings.Contains(updated["dead-orphan"].DetailLog, "interrupted:") {
		t.Fatalf("expected unlocked orphan running record reconciled to failed with detail, got %+v", updated["dead-orphan"])
	}
}

func TestBackupUseCase_ExternalLivenessPrefersInspectorAndIgnoresNonLockErrors(t *testing.T) {
	// Arrange
	ioErrLocker := stubLocker{err: domain.IOError(nil, "permission denied")}
	ucWithInspector := NewBackupUseCase(BackupDeps{
		Locker:    ioErrLocker,
		Inspector: stubInspector{host: "h", alive: map[int]bool{4242: true, 4343: false}},
	})
	ucNoInspector := NewBackupUseCase(BackupDeps{
		Locker: ioErrLocker,
	})

	// Act & Assert
	if !ucWithInspector.isExternalStateAlive(context.Background(), "work:local", 4242) {
		t.Fatalf("expected inspector alive PID to report external state alive without acquiring lock")
	}
	if ucWithInspector.isExternalStateAlive(context.Background(), "work:local", 4343) {
		t.Fatalf("expected inspector dead PID to report external state dead")
	}
	if ucNoInspector.isExternalStateAlive(context.Background(), "work:local", 0) {
		t.Fatalf("expected non-lock Acquire IO error not to be treated as active lock")
	}
	if ucNoInspector.isTargetCurrentlyRunning(context.Background(), "work:local") {
		t.Fatalf("expected non-lock Acquire IO error not to block orphan reconciliation")
	}
}

func TestBackupUseCase_RateLimitedBackoffAndPerRunCircuitBreaker(t *testing.T) {
	// Arrange: rate-limited errors retry with >= 60s quota-window base backoff and recover on 3rd attempt
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	cfg := makeTestConfig(t.TempDir())
	cfg.Profiles[0].Targets[0].Recovery.RetryMaxAttempts = 5
	cfg.Profiles[0].Targets[0].Recovery.RetryInitialDelaySec = 10
	rateErr := domain.NewCodedError(domain.ErrCodeRateLimited, map[string]any{"detail": "rateLimitExceeded"})
	engRecover := &mockEngine{
		backupErrs: []error{rateErr, rateErr, nil},
	}
	var sleeps []time.Duration
	ucRecover := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      engRecover,
	})
	ucRecover.nowFn = func() time.Time { return now }
	ucRecover.sleepFn = func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		now = now.Add(d)
		return nil
	}

	// Act
	rec, err := ucRecover.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if err != nil || rec.Status != domain.RunStatusSuccess || engRecover.backupCalls != 3 {
		t.Fatalf("expected recovery after 2 rate-limit retries, got status=%s calls=%d err=%v", rec.Status, engRecover.backupCalls, err)
	}
	if len(sleeps) != 2 || sleeps[0] < 60*time.Second || sleeps[0] > 75*time.Second || sleeps[1] < 120*time.Second || sleeps[1] > 150*time.Second {
		t.Fatalf("expected quota-window backoffs [60..75s, 120..150s], got %v", sleeps)
	}

	// Arrange: exhausting retries returns ErrCodeRateLimited and records 1 breaker failure per run (opens after 3 runs)
	cfgExhaust := makeTestConfig(t.TempDir())
	cfgExhaust.Profiles[0].Targets[0].Recovery.RetryMaxAttempts = 2
	engFail := &mockEngine{
		backupErrs: []error{rateErr, rateErr, rateErr, rateErr, rateErr, rateErr, nil},
	}
	ucFail := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfgExhaust},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      engFail,
	})
	ucFail.sleepFn = func(context.Context, time.Duration) error { return nil }

	// Act
	var lastErr error
	for range 3 {
		_, lastErr = ucFail.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
	}
	_, fourthErr := ucFail.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if domain.ErrorCode(lastErr) != domain.ErrCodeRateLimited {
		t.Fatalf("expected ErrCodeRateLimited after retry exhaustion, got %v", lastErr)
	}
	if engFail.backupCalls != 6 {
		t.Fatalf("expected 3 runs x 2 attempts = 6 engine calls before 4th run short-circuits, got %d", engFail.backupCalls)
	}
	if domain.ErrorCode(fourthErr) != domain.ErrCodeEngineTransient {
		t.Fatalf("expected circuit breaker open error on 4th run, got %v", fourthErr)
	}
}

func TestBackupUseCase_NonRetryableGDriveErrorsFailFastWithoutTrippingBreaker(t *testing.T) {
	// Arrange
	nonRetryableCodes := []string{
		domain.ErrCodeGDriveAuthFailed,
		domain.ErrCodeGDriveDailyLimit,
		domain.ErrCodeGDriveStorageFull,
		domain.ErrCodeGDriveItemLimit,
		domain.ErrCodeGDrivePermission,
		domain.ErrCodeGDriveNotFound,
		domain.ErrCodeGDriveBadRequest,
	}

	// Act & Assert
	for _, code := range nonRetryableCodes {
		t.Run(code, func(t *testing.T) {
			cfg := makeTestConfig(t.TempDir())
			cfg.Profiles[0].Targets[0].Recovery.RetryMaxAttempts = 5
			cfg.Profiles[0].Targets[0].Recovery.RetryInitialDelaySec = 10
			targetErr := domain.NewCodedError(code, map[string]any{"detail": "gdrive error"})
			eng := &mockEngine{
				backupErrs: []error{targetErr, targetErr, targetErr, targetErr},
			}
			sleepCount := 0
			uc := NewBackupUseCase(BackupDeps{
				ConfigStore: &memConfigStore{cfg: cfg},
				History:     &memHistoryStore{},
				Registry:    stubRegistry{provider: stubProvider{}},
				Engine:      eng,
			})
			uc.sleepFn = func(context.Context, time.Duration) error {
				sleepCount++
				return nil
			}

			for run := range 4 {
				rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
				if domain.ErrorCode(err) != code {
					t.Fatalf("run %d: expected %s (no circuit open), got %v", run+1, code, err)
				}
				if rec.ErrorCode != code {
					t.Fatalf("run %d: expected run record error code %s, got %q", run+1, code, rec.ErrorCode)
				}
			}
			if eng.backupCalls != 4 {
				t.Fatalf("expected 1 attempt per run (4 total, no retries), got %d", eng.backupCalls)
			}
			if sleepCount != 0 {
				t.Fatalf("expected 0 retry sleeps for non-retryable %s, got %d", code, sleepCount)
			}
		})
	}
}

func TestBackupUseCase_SerializesLocalBackupAndGDriveMirrorSyncWithinProfile(t *testing.T) {
	cfg := makeTestConfig(t.TempDir())
	gdrive := cfg.Profiles[0].Targets[0]
	gdrive.ID = "gdrive"
	gdrive.Type = "gdrive"
	gdrive.Primary = false
	gdrive.Options = map[string]any{"rclone_remote": "kura-gdrive", "repo_subpath": "work"}
	cfg.Profiles[0].Targets = append(cfg.Profiles[0].Targets, gdrive)

	started := make(chan struct{})
	release := make(chan struct{})
	eng := &detailMockEngine{
		backupFn: func(_ context.Context, _ func(domain.Progress)) (domain.BackupResult, error) {
			close(started)
			<-release
			return domain.BackupResult{SnapshotID: "snap-1"}, nil
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})

	done := make(chan domain.RunRecord, 1)
	go func() {
		rec, _ := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
		done <- rec
	}()
	<-started

	syncRec, syncErr := uc.RunBackup(context.Background(), "work", "gdrive", domain.TriggerManual)
	if syncRec.Status != domain.RunStatusSkipped || domain.ErrorCode(syncErr) != domain.ErrCodeProcessLocked {
		t.Fatalf("expected gdrive sync to skip with process locked while local backup runs, got status=%s err=%v", syncRec.Status, syncErr)
	}
	close(release)
	localRec := <-done
	if localRec.Status != domain.RunStatusSuccess {
		t.Fatalf("expected local backup to succeed, got %s", localRec.Status)
	}
}

func TestBackupUseCase_ReconcileDoesNotInterruptLiveProfileLockedLocalBackup(t *testing.T) {
	// Arrange: a real local backup runs (acquiring profile:<id> lock) while an older orphan exists
	dir := t.TempDir()
	cfg := makeTestConfig(dir)
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	hist := &memHistoryStore{
		runs: []domain.RunRecord{
			{
				ID:            "stale-orphan-before-backup",
				ProfileID:     "work",
				TargetID:      "local",
				Operation:     domain.RunOpBackup,
				TriggerSource: domain.TriggerManual,
				Status:        domain.RunStatusRunning,
				StartedAt:     now.Add(-2 * time.Hour),
			},
		},
	}
	started := make(chan struct{})
	releaseBackup := make(chan struct{})
	eng := &mockEngine{
		onBackup: func(ctx context.Context, _ port.RepoSpec, _ domain.BackupRequest, _ func(domain.Progress)) (domain.BackupResult, error) {
			close(started)
			<-releaseBackup
			return domain.BackupResult{
				SnapshotID:      "snap-live-123",
				FilesNew:        4,
				FilesChanged:    2,
				FilesUnmodified: 10,
				BytesAdded:      4096,
				BytesProcessed:  8192,
			}, nil
		},
	}
	locker := &keyedStubLocker{locked: make(map[string]bool)}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
		Locker:      locker,
		RuntimeDir:  t.TempDir(),
	})
	uc.nowFn = func() time.Time { return now }

	// Act: start local backup in background, then call ReconcileStaleRunningRuns while it is running
	type result struct {
		rec domain.RunRecord
		err error
	}
	done := make(chan result, 1)
	go func() {
		rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
		done <- result{rec: rec, err: err}
	}()

	<-started
	if err := uc.ReconcileStaleRunningRuns(context.Background()); err != nil {
		t.Fatalf("ReconcileStaleRunningRuns during live backup: %v", err)
	}

	// Assert: while live backup is running, its record must remain running, while older orphan is reconciled
	hist.mu.Lock()
	byID := make(map[string]domain.RunRecord, len(hist.runs))
	for _, r := range hist.runs {
		byID[r.ID] = r
	}
	hist.mu.Unlock()

	if byID["stale-orphan-before-backup"].Status != domain.RunStatusFailed {
		t.Fatalf("expected older orphan to be reconciled to failed, got %+v", byID["stale-orphan-before-backup"])
	}
	if byID["stale-orphan-before-backup"].ErrorCode != domain.ErrCodeBackupInterrupted {
		t.Fatalf("expected older orphan ErrorCode=%s, got %q", domain.ErrCodeBackupInterrupted, byID["stale-orphan-before-backup"].ErrorCode)
	}
	foundLiveRunning := false
	for id, r := range byID {
		if id == "stale-orphan-before-backup" {
			continue
		}
		if r.Status != domain.RunStatusRunning {
			t.Fatalf("live in-progress backup %s was falsely marked %s (detail=%q)", id, r.Status, r.DetailLog)
		}
		foundLiveRunning = true
	}
	if !foundLiveRunning {
		t.Fatalf("expected live backup running record in history, got %+v", byID)
	}

	close(releaseBackup)
	res := <-done
	if res.err != nil {
		t.Fatalf("RunBackup failed: %v", res.err)
	}
	if res.rec.Status != domain.RunStatusSuccess || res.rec.SnapshotID != "snap-live-123" {
		t.Fatalf("expected live backup to complete as success, got %+v", res.rec)
	}
}

func TestBackupUseCase_RunBackupRecoversPanicGracefully(t *testing.T) {
	dir := t.TempDir()
	cfg := makeTestConfig(dir)
	hist := &memHistoryStore{}
	eng := &mockEngine{
		onBackup: func(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error) {
			panic("unexpected simulated crash")
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})

	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
	if err == nil {
		t.Fatalf("expected error from recovered panic, got nil")
	}
	if rec.Status != domain.RunStatusFailed || rec.FinishedAt == nil {
		t.Fatalf("expected panic to be recorded as failed with finishedAt, got %+v", rec)
	}
	if !strings.Contains(rec.DetailLog, "internal panic") || !domain.IsValidJSONL(rec.DetailLog) {
		t.Fatalf("expected valid JSONL panic detail in DetailLog, got %q", rec.DetailLog)
	}
}

func TestExportDiagnosticZIP_ValidJSONAndJSONLWithSecrets(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	logsDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	logContent := strings.Join([]string{
		`{"time":"2026-12-10T00:00:00Z","level":"error","source":"kura","msg":"auth failed token=secretTokenXYZ client_secret=secretClientABC"}`,
		`plain legacy line with password=testpass1111`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logsDir, "kura.jsonl"), []byte(logContent), 0o600); err != nil {
		t.Fatalf("write kura.jsonl: %v", err)
	}

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cfgStore := &memConfigStore{cfg: domain.AppConfig{Version: 1}}
	hist := &memHistoryStore{
		runs: []domain.RunRecord{
			{
				ID:            "run-1",
				ProfileID:     "p1",
				TargetID:      "t1",
				Operation:     domain.RunOpBackup,
				TriggerSource: domain.TriggerManual,
				Status:        domain.RunStatusFailed,
				StartedAt:     now,
				FinishedAt:    &now,
				ErrorCode:     domain.ErrCodeEngineFailed,
				ErrorParams:   map[string]any{"detail": "token=paramSecret777 client_secret=paramClient888"},
				DetailLog:     `{"time":"2026-12-10T12:00:00Z","level":"error","source":"restic","msg":"failed token=detailSecret555 client_secret=detailClient666"}`,
			},
		},
	}
	diagUC := NewDiagnosticsUseCase(cfgStore, hist, nil, logsDir, "0.1.0")
	zipPath := filepath.Join(dir, "diag.zip")

	// Act
	if err := diagUC.ExportDiagnosticZIP(context.Background(), zipPath, true); err != nil {
		t.Fatalf("ExportDiagnosticZIP: %v", err)
	}

	// Assert
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer func() { _ = zr.Close() }()

	readEntry := func(name string) string {
		t.Helper()
		for _, f := range zr.File {
			if f.Name == name {
				rc, err := f.Open()
				if err != nil {
					t.Fatalf("open %s: %v", name, err)
				}
				data, err := io.ReadAll(rc)
				_ = rc.Close()
				if err != nil {
					t.Fatalf("read %s: %v", name, err)
				}
				return string(data)
			}
		}
		t.Fatalf("missing zip entry %s", name)
		return ""
	}

	recentRuns := readEntry("recent_runs.json")
	if !json.Valid([]byte(recentRuns)) {
		t.Fatalf("recent_runs.json is not valid JSON:\n%s", recentRuns)
	}
	var parsedRuns []domain.RunRecord
	if err := json.Unmarshal([]byte(recentRuns), &parsedRuns); err != nil {
		t.Fatalf("unmarshal recent_runs.json: %v", err)
	}
	if len(parsedRuns) != 1 || !domain.IsValidJSONL(parsedRuns[0].DetailLog) {
		t.Fatalf("expected valid JSONL DetailLog in recent_runs.json, got %+v", parsedRuns)
	}
	for _, leaked := range []string{"paramSecret777", "paramClient888", "detailSecret555", "detailClient666"} {
		if strings.Contains(recentRuns, leaked) {
			t.Fatalf("expected %q redacted in recent_runs.json", leaked)
		}
	}

	kuraLog := readEntry("logs/kura.jsonl")
	if !domain.IsValidJSONL(kuraLog) {
		t.Fatalf("logs/kura.jsonl is not valid JSONL:\n%s", kuraLog)
	}
	for _, leaked := range []string{"secretTokenXYZ", "secretClientABC", "testpass1111"} {
		if strings.Contains(kuraLog, leaked) {
			t.Fatalf("expected %q redacted in logs/kura.jsonl", leaked)
		}
	}
}

type stubNotifier struct {
	mu      sync.Mutex
	entries []struct {
		level domain.NotifyLevel
		title string
		body  string
	}
}

func (n *stubNotifier) Notify(_ context.Context, level domain.NotifyLevel, title, body string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.entries = append(n.entries, struct {
		level domain.NotifyLevel
		title string
		body  string
	}{level: level, title: title, body: body})
	return nil
}

type stubTranslator struct{}

func (stubTranslator) T(_ string, key string, params map[string]any) string {
	if key == "notify.backup.warning.body" {
		if detail, ok := params["detail"].(string); ok {
			return "warning: " + detail
		}
		return "warning: {detail}"
	}
	if key == domain.ErrCodeBackupPartialSkipped {
		return "partial skipped"
	}
	return key
}

func (stubTranslator) AvailableLanguages() []string { return []string{"en"} }

func TestBackupUseCase_LocalWarningRecordsScannerSkippedDetailsAndNotification(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	cfg := makeTestConfig(dir)
	cfg.Notifications.OnWarning = true
	missingPath := filepath.Join(dir, "missing-source-dir")
	cfg.Profiles[0].Targets[0].Selection.Paths = append(cfg.Profiles[0].Targets[0].Selection.Paths, missingPath)
	hist := &memHistoryStore{}
	notifier := &stubNotifier{}
	eng := &mockEngine{
		onBackup: func(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error) {
			return domain.BackupResult{
				SnapshotID: "snap-scan-warn",
				FilesNew:   1,
				DetailLog:  `{"time":"2026-12-20T10:00:00Z","level":"warn","source":"restic","event":"backup_error","item":"/data/locked.txt","msg":"permission denied"}`,
			}, nil
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
		Notifier:    notifier,
		Translator:  stubTranslator{},
	})

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if err != nil {
		t.Fatalf("RunBackup failed: %v", err)
	}
	if rec.Status != domain.RunStatusWarning {
		t.Fatalf("expected RunStatusWarning, got %q", rec.Status)
	}
	if rec.SkippedCount != 1 {
		t.Fatalf("expected SkippedCount=1, got %d", rec.SkippedCount)
	}
	if rec.ErrorCode != domain.ErrCodeBackupPartialSkipped {
		t.Fatalf("expected ErrorCode=%q, got %q", domain.ErrCodeBackupPartialSkipped, rec.ErrorCode)
	}
	if rec.ErrorParams["count"] != int64(1) {
		t.Fatalf("expected ErrorParams[count]=1, got %+v", rec.ErrorParams)
	}
	if !domain.IsUnifiedJSONL(rec.DetailLog) {
		t.Fatalf("expected valid unified JSONL DetailLog, got %q", rec.DetailLog)
	}
	var foundScanSkipped, foundBackupError bool
	for line := range strings.SplitSeq(rec.DetailLog, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry struct {
			Event string `json:"event"`
			Item  string `json:"item"`
			Msg   string `json:"msg"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("failed to unmarshal DetailLog line %q: %v", line, err)
		}
		if entry.Event == "scan_skipped" && entry.Item == missingPath && entry.Msg != "" {
			foundScanSkipped = true
		}
		if entry.Event == "backup_error" {
			foundBackupError = true
		}
	}
	if !foundScanSkipped {
		t.Fatalf("expected scanner skipped entry for %q in DetailLog, got %q", missingPath, rec.DetailLog)
	}
	if !foundBackupError {
		t.Fatalf("expected engine DetailLog preserved alongside scanner logs, got %q", rec.DetailLog)
	}
	if len(notifier.entries) != 1 || notifier.entries[0].level != domain.NotifyLevelWarning {
		t.Fatalf("expected 1 warning notification, got %+v", notifier.entries)
	}
	if strings.Contains(notifier.entries[0].body, "{detail}") {
		t.Fatalf("expected notification body to resolve {detail}, got %q", notifier.entries[0].body)
	}
}

func TestBackupUseCase_LocalWarningPopulatesFallbackDetailLogWhenEngineOmitsDetail(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	cfg := makeTestConfig(dir)
	hist := &memHistoryStore{}
	eng := &mockEngine{
		onBackup: func(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error) {
			return domain.BackupResult{
				SnapshotID:   "snap-engine-warn",
				FilesNew:     1,
				SkippedCount: 2,
				DetailLog:    "",
			}, nil
		},
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     hist,
		Registry:    stubRegistry{provider: stubProvider{}},
		Engine:      eng,
	})

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if err != nil {
		t.Fatalf("RunBackup failed: %v", err)
	}
	if rec.Status != domain.RunStatusWarning {
		t.Fatalf("expected RunStatusWarning, got %q", rec.Status)
	}
	if rec.ErrorCode != domain.ErrCodeBackupPartialSkipped {
		t.Fatalf("expected ErrorCode=%q, got %q", domain.ErrCodeBackupPartialSkipped, rec.ErrorCode)
	}
	if rec.ErrorParams["count"] != int64(2) {
		t.Fatalf("expected ErrorParams[count]=2, got %+v", rec.ErrorParams)
	}
	if !domain.IsUnifiedJSONL(rec.DetailLog) {
		t.Fatalf("expected valid unified JSONL fallback DetailLog, got %q", rec.DetailLog)
	}
	if !strings.Contains(rec.DetailLog, `"event":"partial_backup_skipped"`) {
		t.Fatalf("expected partial_backup_skipped fallback entry in DetailLog, got %q", rec.DetailLog)
	}
}
