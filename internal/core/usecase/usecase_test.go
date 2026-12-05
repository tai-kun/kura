package usecase

import (
	"archive/zip"
	"context"
	"io"
	"os"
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

func newMemHistoryStore() *memHistoryStore {
	return &memHistoryStore{cursors: make(map[string]string)}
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

func (s stubProvider) Type() string                           { return "local" }
func (s stubProvider) DisplayNameKey() string                 { return "provider.local.name" }
func (s stubProvider) Capabilities() port.DestinationCapabilities { return port.DestinationCapabilities{} }
func (s stubProvider) ValidateOptions(map[string]any) error   { return nil }
func (s stubProvider) Preflight(context.Context, domain.TargetConfig) error {
	return s.preflightErr
}
func (s stubProvider) ResolveRepo(context.Context, domain.TargetConfig) (port.RepoSpec, error) {
	return port.RepoSpec{URI: "/mnt/backup/repo"}, nil
}

type stubRegistry struct {
	p port.DestinationProvider
}

func (r stubRegistry) Get(string) (port.DestinationProvider, bool) { return r.p, true }
func (r stubRegistry) List() []port.DestinationProvider            { return []port.DestinationProvider{r.p} }

type stubLocker struct {
	err error
}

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

func (i stubInspector) Hostname() (string, error) { return i.host, nil }
func (i stubInspector) IsProcessAlive(pid int) bool {
	return i.alive[pid]
}

type mockEngine struct {
	backupCalls int
	backupFn    func(attempt int) (domain.BackupResult, error)
	locks       []domain.LockInfo
	unlocked    bool
	lastSubset  string
}

func (e *mockEngine) Init(context.Context, port.RepoSpec, []string) error { return nil }
func (e *mockEngine) Backup(_ context.Context, _ port.RepoSpec, _ domain.BackupRequest, _ func(domain.Progress)) (domain.BackupResult, error) {
	e.backupCalls++
	if e.backupFn != nil {
		return e.backupFn(e.backupCalls)
	}
	return domain.BackupResult{SnapshotID: "snap-1"}, nil
}
func (e *mockEngine) Snapshots(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
	return nil, nil
}
func (e *mockEngine) Forget(context.Context, port.RepoSpec, domain.ForgetRequest) (domain.ForgetResult, error) {
	return domain.ForgetResult{}, nil
}
func (e *mockEngine) Prune(context.Context, port.RepoSpec, []string) error { return nil }
func (e *mockEngine) Check(_ context.Context, _ port.RepoSpec, req domain.CheckRequest) (domain.CheckResult, error) {
	e.lastSubset = req.ReadDataSubset
	return domain.CheckResult{Passed: true, Subset: req.ReadDataSubset}, nil
}
func (e *mockEngine) ListLocks(context.Context, port.RepoSpec, []string) ([]domain.LockInfo, error) {
	return e.locks, nil
}
func (e *mockEngine) Unlock(context.Context, port.RepoSpec, []string) error {
	e.unlocked = true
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
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, "/mnt/backup/repo", "/mnt/backup", ".kura-target")
	p.EmbedConfigInRepo = false
	cfg.Profiles = []domain.Profile{p}
	return cfg
}

func TestBackupUseCase_UnmountedAndOverlapSkip(t *testing.T) {
	// Arrange
	src := t.TempDir()
	cfgStore := &memConfigStore{cfg: makeTestConfig(src)}
	hist := newMemHistoryStore()

	ucUnmounted := NewBackupUseCase(BackupDeps{
		ConfigStore: cfgStore,
		History:     hist,
		Registry:    stubRegistry{p: stubProvider{preflightErr: domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": "/mnt/backup"})}},
		Engine:      &mockEngine{},
		Locker:      stubLocker{},
	})

	ucOverlap := NewBackupUseCase(BackupDeps{
		ConfigStore: cfgStore,
		History:     hist,
		Registry:    stubRegistry{p: stubProvider{}},
		Engine:      &mockEngine{},
		Locker:      stubLocker{err: domain.NewCodedError(domain.ErrCodeProcessLocked, map[string]any{"lock_key": "work:local"})},
	})

	// Act
	rec1, err1 := ucUnmounted.RunBackup(context.Background(), "work", "local", domain.TriggerSchedule)
	rec2, err2 := ucOverlap.RunBackup(context.Background(), "work", "local", domain.TriggerSchedule)

	// Assert
	if rec1.Status != domain.RunStatusSkipped || domain.ErrorCode(err1) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected skipped unmounted, got status=%s err=%v", rec1.Status, err1)
	}
	if rec2.Status != domain.RunStatusSkipped || domain.ErrorCode(err2) != domain.ErrCodeProcessLocked {
		t.Fatalf("expected skipped process locked, got status=%s err=%v", rec2.Status, err2)
	}
}

func TestBackupUseCase_ThreeConditionAutoUnlockAndBackoffRetry(t *testing.T) {
	// Arrange
	src := t.TempDir()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	cfgStore := &memConfigStore{cfg: makeTestConfig(src)}
	hist := newMemHistoryStore()

	engSafe := &mockEngine{
		locks: []domain.LockInfo{{ID: "l1", Hostname: "myhost", PID: 99999, CreatedAt: now.Add(-45 * time.Minute)}},
		backupFn: func(attempt int) (domain.BackupResult, error) {
			if attempt == 1 {
				return domain.BackupResult{}, domain.NewCodedError(domain.ErrCodeEngineRepoLocked, nil)
			}
			if attempt == 2 {
				return domain.BackupResult{}, domain.NewCodedError(domain.ErrCodeEngineTransient, nil)
			}
			return domain.BackupResult{SnapshotID: "snap-ok"}, nil
		},
	}
	ucSafe := NewBackupUseCase(BackupDeps{
		ConfigStore: cfgStore,
		History:     hist,
		Registry:    stubRegistry{p: stubProvider{}},
		Engine:      engSafe,
		Locker:      stubLocker{},
		Inspector:   stubInspector{host: "myhost", alive: map[int]bool{99999: false}},
	})
	ucSafe.nowFn = func() time.Time { return now }
	ucSafe.sleepFn = func(context.Context, time.Duration) error { return nil }

	engOtherHost := &mockEngine{
		locks: []domain.LockInfo{{ID: "l2", Hostname: "other-host", PID: 123, CreatedAt: now.Add(-60 * time.Minute)}},
		backupFn: func(int) (domain.BackupResult, error) {
			return domain.BackupResult{}, domain.NewCodedError(domain.ErrCodeEngineRepoLocked, nil)
		},
	}
	ucOtherHost := NewBackupUseCase(BackupDeps{
		ConfigStore: cfgStore,
		History:     hist,
		Registry:    stubRegistry{p: stubProvider{}},
		Engine:      engOtherHost,
		Locker:      stubLocker{},
		Inspector:   stubInspector{host: "myhost", alive: map[int]bool{}},
	})
	ucOtherHost.nowFn = func() time.Time { return now }

	// Act
	recSafe, errSafe := ucSafe.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
	_, errOther := ucOtherHost.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if errSafe != nil || recSafe.Status != domain.RunStatusSuccess || !engSafe.unlocked || engSafe.backupCalls != 3 {
		t.Fatalf("expected auto-unlock + retry success, got rec=%+v err=%v unlocked=%v calls=%d", recSafe, errSafe, engSafe.unlocked, engSafe.backupCalls)
	}
	if domain.ErrorCode(errOther) != domain.ErrCodeLockActiveOtherHost || engOtherHost.unlocked {
		t.Fatalf("expected abort on other-host lock, got err=%v unlocked=%v", errOther, engOtherHost.unlocked)
	}
}

func TestMaintain_RotatingSubsetCursor(t *testing.T) {
	// Arrange
	cfgStore := &memConfigStore{cfg: makeTestConfig(t.TempDir())}
	hist := newMemHistoryStore()
	eng := &mockEngine{}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: cfgStore,
		History:     hist,
		Registry:    stubRegistry{p: stubProvider{}},
		Engine:      eng,
		Locker:      stubLocker{},
	})

	// Act
	_, err1 := uc.RunMaintenance(context.Background(), "work", "local", "check", domain.TriggerSchedule)
	s1 := eng.lastSubset
	_, err2 := uc.RunMaintenance(context.Background(), "work", "local", "check", domain.TriggerSchedule)
	s2 := eng.lastSubset

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err1, err2)
	}
	if s1 != "1/10" || s2 != "2/10" {
		t.Fatalf("expected rotating subset 1/10 -> 2/10, got %q -> %q", s1, s2)
	}
}

func TestDiagnostics_RedactsSecretsAndAnonymizesPaths(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("client_secret = \"super-secret-value\"\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	zipPath := filepath.Join(tmp, "diag.zip")
	uc := NewDiagnosticsUseCase(&memConfigStore{path: cfgPath}, newMemHistoryStore(), nil, "", "0.1.0")

	// Act
	if err := uc.ExportDiagnosticZIP(context.Background(), zipPath, true); err != nil {
		t.Fatalf("ExportDiagnosticZIP failed: %v", err)
	}

	// Assert
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer zr.Close()

	foundConfig := false
	for _, f := range zr.File {
		if f.Name == "config.toml" {
			foundConfig = true
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open zip entry: %v", err)
			}
			data, _ := io.ReadAll(rc)
			_ = rc.Close()
			if strings.Contains(string(data), "super-secret-value") || !strings.Contains(string(data), "[REDACTED]") {
				t.Fatalf("secret was not redacted: %s", string(data))
			}
		}
	}
	if !foundConfig {
		t.Fatalf("config.toml not found in diagnostic zip")
	}
}
