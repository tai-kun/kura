//declscope:namespace restore

package usecase

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/engine"
	"github.com/tai-kun/kura/internal/adapter/store"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

type round2ConfigStore struct {
	cfg domain.AppConfig
}

func (m *round2ConfigStore) Load(context.Context) (domain.AppConfig, error) { return m.cfg, nil }
func (m *round2ConfigStore) Save(_ context.Context, cfg domain.AppConfig) error {
	m.cfg = cfg
	return nil
}
func (m *round2ConfigStore) ConfigPath() string { return "" }

type round2HistoryStore struct {
	mu      sync.Mutex
	runs    []domain.RunRecord
	cursors map[string]string
	cache   *domain.UpdateCacheRecord
}

func (m *round2HistoryStore) RecordRun(_ context.Context, rec domain.RunRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs = append(m.runs, rec)
	return nil
}
func (m *round2HistoryStore) QueryRuns(context.Context, domain.RunFilter) ([]domain.RunRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.RunRecord, len(m.runs))
	copy(out, m.runs)
	return out, nil
}
func (m *round2HistoryStore) DeleteRuns(_ context.Context, ids []string) (int, error) {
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
func (m *round2HistoryStore) GetCursor(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cursors[key], nil
}
func (m *round2HistoryStore) SetCursor(_ context.Context, key, val string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cursors == nil {
		m.cursors = map[string]string{}
	}
	m.cursors[key] = val
	return nil
}
func (m *round2HistoryStore) GetUpdateCache(context.Context) (*domain.UpdateCacheRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cache, nil
}
func (m *round2HistoryStore) SetUpdateCache(_ context.Context, rec domain.UpdateCacheRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := rec
	m.cache = &cp
	return nil
}

type round2MockEngine struct {
	backupFn    func(ctx context.Context, spec port.RepoSpec, req domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error)
	forgetFn    func(ctx context.Context, spec port.RepoSpec, req domain.ForgetRequest) (domain.ForgetResult, error)
	pruneFn     func(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error
	checkFn     func(ctx context.Context, spec port.RepoSpec, req domain.CheckRequest) (domain.CheckResult, error)
	snapshotsFn func(ctx context.Context, spec port.RepoSpec, passwordCmd []string, tags []string) ([]domain.SnapshotInfo, error)
	restoreFn   func(ctx context.Context, spec port.RepoSpec, req domain.RestoreRequest, onProgress func(domain.Progress)) error
	mountFn     func(ctx context.Context, spec port.RepoSpec, passwordCmd []string, mountDir string) (func() error, error)
}

func (e *round2MockEngine) Init(context.Context, port.RepoSpec, []string) error { return nil }
func (e *round2MockEngine) Backup(ctx context.Context, spec port.RepoSpec, req domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error) {
	if e.backupFn != nil {
		return e.backupFn(ctx, spec, req, onProgress)
	}
	return domain.BackupResult{SnapshotID: "snap1234", DetailLog: "backup ok"}, nil
}
func (e *round2MockEngine) Snapshots(ctx context.Context, spec port.RepoSpec, passwordCmd []string, tags []string) ([]domain.SnapshotInfo, error) {
	if e.snapshotsFn != nil {
		return e.snapshotsFn(ctx, spec, passwordCmd, tags)
	}
	return nil, nil
}
func (e *round2MockEngine) Forget(ctx context.Context, spec port.RepoSpec, req domain.ForgetRequest) (domain.ForgetResult, error) {
	if e.forgetFn != nil {
		return e.forgetFn(ctx, spec, req)
	}
	return domain.ForgetResult{}, nil
}
func (e *round2MockEngine) Prune(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error {
	if e.pruneFn != nil {
		return e.pruneFn(ctx, spec, passwordCmd)
	}
	return nil
}
func (e *round2MockEngine) Check(ctx context.Context, spec port.RepoSpec, req domain.CheckRequest) (domain.CheckResult, error) {
	if e.checkFn != nil {
		return e.checkFn(ctx, spec, req)
	}
	return domain.CheckResult{}, nil
}
func (e *round2MockEngine) ListLocks(context.Context, port.RepoSpec, []string) ([]domain.LockInfo, error) {
	return nil, nil
}
func (e *round2MockEngine) Unlock(context.Context, port.RepoSpec, []string) error { return nil }
func (e *round2MockEngine) ListFiles(context.Context, port.RepoSpec, []string, string) ([]domain.FileEntry, error) {
	return nil, nil
}
func (e *round2MockEngine) Diff(context.Context, port.RepoSpec, []string, string, string) ([]domain.DiffEntry, error) {
	return nil, nil
}
func (e *round2MockEngine) Restore(ctx context.Context, spec port.RepoSpec, req domain.RestoreRequest, onProgress func(domain.Progress)) error {
	if e.restoreFn != nil {
		return e.restoreFn(ctx, spec, req, onProgress)
	}
	return nil
}
func (e *round2MockEngine) Mount(ctx context.Context, spec port.RepoSpec, passwordCmd []string, mountDir string) (func() error, error) {
	if e.mountFn != nil {
		return e.mountFn(ctx, spec, passwordCmd, mountDir)
	}
	return func() error { return nil }, nil
}

type round2UnmountedChecker struct{}

func (round2UnmountedChecker) VerifyMounted(_ context.Context, mountPoint, _ string) error {
	return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": mountPoint})
}

func newRound2TestConfig(t *testing.T) (domain.AppConfig, string) {
	t.Helper()
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "file.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatalf("write src file: %v", err)
	}
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, filepath.Join(dir, "repo"), "", "")
	p.EmbedConfigInRepo = false
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{p}
	return cfg, dir
}

// Reproduces bug in internal/core/usecase/backup.go (finishRun, line 589):
// When the parent context is canceled during RunBackup, finishRun passes the already-canceled
// ctx to u.history.RecordRun(ctx, rec). SQLiteHistoryStore.RecordRun uses db.ExecContext(ctx, ...),
// which fails with context.Canceled and is silently ignored, leaving the run stuck as "running"
// with finished_at = NULL in SQLite.
func TestBugHuntRound2_BackupUseCase_CanceledContextPersistsCanceledStatusInSQLite(t *testing.T) {
	cfg, dir := newRound2TestConfig(t)
	hist, err := store.NewSQLiteHistoryStore(context.Background(), filepath.Join(dir, "history.db"))
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	t.Cleanup(func() { _ = hist.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	eng := &round2MockEngine{
		backupFn: func(callCtx context.Context, _ port.RepoSpec, _ domain.BackupRequest, _ func(domain.Progress)) (domain.BackupResult, error) {
			cancel()
			<-callCtx.Done()
			return domain.BackupResult{}, domain.WrapCodedError(domain.ErrCodeCanceled, callCtx.Err(), nil)
		},
	}

	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &round2ConfigStore{cfg: cfg},
		History:     hist,
		Registry:    destination.NewRegistry(destination.NewLocalProvider(nil)),
		Engine:      eng,
	})

	rec, runErr := uc.RunBackup(ctx, "work", "local", domain.TriggerManual)
	if runErr == nil || rec.Status != domain.RunStatusCanceled {
		t.Fatalf("expected canceled run result, got status=%s err=%v", rec.Status, runErr)
	}

	rows, qErr := hist.QueryRuns(context.Background(), domain.RunFilter{ProfileID: "work", TargetID: "local", Limit: 10})
	if qErr != nil {
		t.Fatalf("QueryRuns: %v", qErr)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 persisted run record, got %d", len(rows))
	}
	if rows[0].Status != domain.RunStatusCanceled {
		t.Fatalf("expected persisted SQLite status=%q, got %q (finished_at=%v)", domain.RunStatusCanceled, rows[0].Status, rows[0].FinishedAt)
	}
	if rows[0].FinishedAt == nil {
		t.Fatalf("expected persisted FinishedAt to be non-nil for canceled run")
	}
}

// Reproduces bug in internal/core/usecase/maintain.go (RunMaintenance, lines 118 and 146):
// When a prune or check maintenance run is canceled via context cancellation or CancelRun,
// RunMaintenance unconditionally records RunStatusFailed instead of RunStatusCanceled.
func TestBugHuntRound2_Maintenance_CancelMarksCanceledInsteadOfFailed(t *testing.T) {
	for _, mode := range []string{"prune", "check"} {
		t.Run(mode, func(t *testing.T) {
			cfg, _ := newRound2TestConfig(t)
			hist := &round2HistoryStore{}

			ctx, cancel := context.WithCancel(context.Background())
			eng := &round2MockEngine{
				pruneFn: func(callCtx context.Context, _ port.RepoSpec, _ []string) error {
					cancel()
					<-callCtx.Done()
					return domain.WrapCodedError(domain.ErrCodeCanceled, callCtx.Err(), nil)
				},
				checkFn: func(callCtx context.Context, _ port.RepoSpec, _ domain.CheckRequest) (domain.CheckResult, error) {
					cancel()
					<-callCtx.Done()
					return domain.CheckResult{}, domain.WrapCodedError(domain.ErrCodeCanceled, callCtx.Err(), nil)
				},
			}

			uc := NewBackupUseCase(BackupDeps{
				ConfigStore: &round2ConfigStore{cfg: cfg},
				History:     hist,
				Registry:    destination.NewRegistry(destination.NewLocalProvider(nil)),
				Engine:      eng,
			})

			rec, err := uc.RunMaintenance(ctx, "work", "local", mode, domain.TriggerManual)
			if err == nil {
				t.Fatalf("expected cancellation error")
			}
			if rec.Status != domain.RunStatusCanceled {
				t.Fatalf("mode=%s: expected RunStatusCanceled, got %q", mode, rec.Status)
			}
		})
	}
}

// Reproduces bug in internal/core/usecase/backup.go (RunBackup line 325, 341-343 and finishRun line 583):
// After Backup succeeds and sets a non-empty rec.DetailLog, if the subsequent Forget fails,
// finishRun only writes runErr.Error() when rec.DetailLog == "", silently dropping the forget error detail.
func TestBugHuntRound2_BackupUseCase_ForgetErrorPreservedInDetailLog(t *testing.T) {
	cfg, _ := newRound2TestConfig(t)
	hist := &round2HistoryStore{}
	forgetErrMsg := "retention forget failed: repository lock busy on remote"

	eng := &round2MockEngine{
		backupFn: func(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error) {
			return domain.BackupResult{
				SnapshotID: "abcd1234",
				DetailLog:  "snapshot abcd1234 saved",
			}, nil
		},
		forgetFn: func(context.Context, port.RepoSpec, domain.ForgetRequest) (domain.ForgetResult, error) {
			return domain.ForgetResult{}, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": forgetErrMsg})
		},
	}

	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &round2ConfigStore{cfg: cfg},
		History:     hist,
		Registry:    destination.NewRegistry(destination.NewLocalProvider(nil)),
		Engine:      eng,
	})

	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
	if err == nil {
		t.Fatalf("expected forget error")
	}
	if rec.Status != domain.RunStatusWarning {
		t.Fatalf("expected RunStatusWarning, got %q", rec.Status)
	}
	if !strings.Contains(rec.DetailLog, forgetErrMsg) {
		t.Fatalf("expected DetailLog to preserve forget error %q, got %q", forgetErrMsg, rec.DetailLog)
	}
}

// Reproduces bug in internal/core/usecase/backup.go (RunBackupWithKey, lines 154-165):
// The idempotency cache key is not scoped by profileID and targetID, so invoking RunBackupWithKey
// for a different profile with the same idempotencyKey returns the first profile's cached RunRecord
// and silently skips backing up the second profile.
func TestBugHuntRound2_BackupUseCase_IdempotencyKeyScopedPerProfileAndTarget(t *testing.T) {
	dir := t.TempDir()
	src1 := filepath.Join(dir, "src1")
	src2 := filepath.Join(dir, "src2")
	for _, d := range []string{src1, src2} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
		if err := os.WriteFile(filepath.Join(d, "a.txt"), []byte("data"), 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}
	}

	p1 := config.NewLocalFirstProfile("alpha", "Alpha", []string{src1}, filepath.Join(dir, "repo1"), "", "")
	p1.EmbedConfigInRepo = false
	p2 := config.NewLocalFirstProfile("beta", "Beta", []string{src2}, filepath.Join(dir, "repo2"), "", "")
	p2.EmbedConfigInRepo = false
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{p1, p2}

	var calls atomic.Int32
	eng := &round2MockEngine{
		backupFn: func(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error) {
			calls.Add(1)
			return domain.BackupResult{SnapshotID: "snap0001"}, nil
		},
	}

	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &round2ConfigStore{cfg: cfg},
		History:     &round2HistoryStore{},
		Registry:    destination.NewRegistry(destination.NewLocalProvider(nil)),
		Engine:      eng,
	})

	rec1, err1 := uc.RunBackupWithKey(context.Background(), "alpha", "local", domain.TriggerSchedule, "batch-2026-12-07")
	rec2, err2 := uc.RunBackupWithKey(context.Background(), "beta", "local", domain.TriggerSchedule, "batch-2026-12-07")
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: err1=%v err2=%v", err1, err2)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 backup executions for distinct profiles, got %d", calls.Load())
	}
	if rec1.ProfileID != "alpha" || rec2.ProfileID != "beta" {
		t.Fatalf("expected distinct profile records (alpha, beta), got (%q, %q)", rec1.ProfileID, rec2.ProfileID)
	}
}

// Reproduces bug in internal/core/usecase/restore.go (UnmountAll, lines 349-370):
// UnmountAll clears u.mounts before calling tm.unmount(), so any mount whose unmount fails
// (e.g. EBUSY) is permanently lost from tracking and cannot be listed or unmounted later.
func TestBugHuntRound2_RestoreUseCase_UnmountAllRetainsFailedMounts(t *testing.T) {
	cfg, dir := newRound2TestConfig(t)
	var failFirst atomic.Bool
	failFirst.Store(true)
	var mountIdx atomic.Int32

	eng := &round2MockEngine{
		mountFn: func(context.Context, port.RepoSpec, []string, string) (func() error, error) {
			idx := mountIdx.Add(1)
			if idx == 1 {
				return func() error {
					if failFirst.Load() {
						return errors.New("device or resource busy")
					}
					return nil
				}, nil
			}
			return func() error { return nil }, nil
		},
	}

	uc := NewRestoreUseCase(
		&round2ConfigStore{cfg: cfg},
		&round2HistoryStore{},
		destination.NewRegistry(destination.NewLocalProvider(nil)),
		eng,
		nil,
		"kura",
		filepath.Join(dir, "mounts"),
	)
	var tick atomic.Int64
	uc.nowFn = func() time.Time {
		return time.Unix(1700000000, tick.Add(1000))
	}

	m1, err := uc.MountSnapshot(context.Background(), "work", "local")
	if err != nil {
		t.Fatalf("MountSnapshot #1: %v", err)
	}
	if _, err := uc.MountSnapshot(context.Background(), "work", "local"); err != nil {
		t.Fatalf("MountSnapshot #2: %v", err)
	}

	if err := uc.UnmountAll(); err == nil {
		t.Fatalf("expected UnmountAll to return error from busy mount")
	}

	active := uc.ListActiveMounts()
	if len(active) != 1 || active[0].ID != m1.ID {
		t.Fatalf("expected failed mount %q to remain tracked after UnmountAll, got %+v", m1.ID, active)
	}

	failFirst.Store(false)
	if err := uc.UnmountSnapshot(m1.ID); err != nil {
		t.Fatalf("retry UnmountSnapshot: %v", err)
	}
	if got := uc.ListActiveMounts(); len(got) != 0 {
		t.Fatalf("expected 0 active mounts after retry unmount, got %+v", got)
	}
}

// Reproduces bug in internal/core/usecase/restore.go (MountSnapshot, lines 281 and 309-311):
// mountID relies solely on now.UnixNano(). When two mounts occur within the same clock tick
// (common on Windows coarse system clocks), the second mount overwrites u.mounts[mountID],
// leaking the first mount's unmount function and mount directory permanently.
func TestBugHuntRound2_RestoreUseCase_MountSnapshotUniqueIDOnSameTimestamp(t *testing.T) {
	cfg, dir := newRound2TestConfig(t)
	var unmountCalls atomic.Int32

	eng := &round2MockEngine{
		mountFn: func(context.Context, port.RepoSpec, []string, string) (func() error, error) {
			return func() error {
				unmountCalls.Add(1)
				return nil
			}, nil
		},
	}

	uc := NewRestoreUseCase(
		&round2ConfigStore{cfg: cfg},
		&round2HistoryStore{},
		destination.NewRegistry(destination.NewLocalProvider(nil)),
		eng,
		nil,
		"kura",
		filepath.Join(dir, "mounts"),
	)
	fixedNow := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	uc.nowFn = func() time.Time { return fixedNow }

	m1, err := uc.MountSnapshot(context.Background(), "work", "local")
	if err != nil {
		t.Fatalf("MountSnapshot #1: %v", err)
	}
	m2, err := uc.MountSnapshot(context.Background(), "work", "local")
	if err != nil {
		t.Fatalf("MountSnapshot #2: %v", err)
	}
	if m1.ID == m2.ID {
		t.Fatalf("expected distinct mount IDs even on identical timestamp, both got %q", m1.ID)
	}
	if active := uc.ListActiveMounts(); len(active) != 2 {
		t.Fatalf("expected 2 tracked mounts, got %d", len(active))
	}
	if err := uc.UnmountAll(); err != nil {
		t.Fatalf("UnmountAll: %v", err)
	}
	if unmountCalls.Load() != 2 {
		t.Fatalf("expected both mounts to be unmounted, got %d unmount calls", unmountCalls.Load())
	}
}

// Reproduces bug in internal/core/usecase/restore.go (RestoreFiles, lines 205-251):
// In non-destructive mode (overwrite == false), RestoreFiles creates a restored_<timestamp>-*
// directory before invoking engine.Restore, but never removes that empty directory when
// engine.Restore fails, leaking empty directories on every failed restore attempt.
func TestBugHuntRound2_RestoreUseCase_RestoreFilesCleansUpDirOnFailure(t *testing.T) {
	cfg, dir := newRound2TestConfig(t)
	destBase := filepath.Join(dir, "restore-dest")

	eng := &round2MockEngine{
		restoreFn: func(context.Context, port.RepoSpec, domain.RestoreRequest, func(domain.Progress)) error {
			return domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": "snapshot corrupted"})
		},
	}

	uc := NewRestoreUseCase(
		&round2ConfigStore{cfg: cfg},
		&round2HistoryStore{},
		destination.NewRegistry(destination.NewLocalProvider(nil)),
		eng,
		nil,
		"kura",
		filepath.Join(dir, "mounts"),
	)

	_, err := uc.RestoreFiles(context.Background(), "work", "local", "latest", destBase, nil, false)
	if err == nil {
		t.Fatalf("expected restore error")
	}

	entries, readErr := os.ReadDir(destBase)
	if readErr != nil {
		t.Fatalf("ReadDir(%s): %v", destBase, readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("expected failed non-destructive restore to clean up created directory, found leaked entries: %v", entries[0].Name())
	}
}

// Reproduces bug in internal/core/usecase/restore.go (resolveTargetRepo, lines 93-112):
// RestoreUseCase never calls provider.Preflight(ctx, target), so read/restore/mount operations
// against an unmounted removable drive bypass the mount guard and invoke SnapshotEngine on
// the unmounted directory instead of returning ErrCodeTargetUnmounted.
func TestBugHuntRound2_RestoreUseCase_PreflightEnforcesMountGuard(t *testing.T) {
	dir := t.TempDir()
	mountPoint := filepath.Join(dir, "usb-drive")
	repoPath := filepath.Join(mountPoint, "kura-repo")
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}

	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, repoPath, mountPoint, ".kura-marker")
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{p}

	var engineCalled atomic.Bool
	eng := &round2MockEngine{
		snapshotsFn: func(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
			engineCalled.Store(true)
			return nil, nil
		},
	}

	uc := NewRestoreUseCase(
		&round2ConfigStore{cfg: cfg},
		&round2HistoryStore{},
		destination.NewRegistry(destination.NewLocalProvider(round2UnmountedChecker{})),
		eng,
		nil,
		"kura",
		filepath.Join(dir, "mounts"),
	)

	_, err := uc.ListSnapshots(context.Background(), "work", "local")
	if domain.ErrorCode(err) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected ErrCodeTargetUnmounted from mount guard preflight, got err=%v (engineCalled=%v)", err, engineCalled.Load())
	}
	if engineCalled.Load() {
		t.Fatalf("SnapshotEngine must not be invoked when target drive is unmounted")
	}
}

// Reproduces bug in internal/adapter/engine/rclone.go (WriteGDriveRemote, lines 100-110):
// WriteGDriveRemote scans existing rclone.conf using bufio.NewScanner with the default 64KiB
// token limit and never checks sc.Err(). When an existing section contains a line > 64KiB,
// the scanner stops early with ErrTooLong and WriteGDriveRemote silently truncates and destroys
// subsequent remotes in rclone.conf while returning nil.
func TestBugHuntRound2_Rclone_WriteGDriveRemotePreservesLargeExistingLines(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "rclone.conf")

	hugeValue := strings.Repeat("a", 70*1024)
	initial := "[other-remote]\ntype = drive\ncomment = " + hugeValue + "\ntoken = {\"access_token\":\"keep-me\"}\n\n" +
		"[survivor-remote]\ntype = drive\ntoken = {\"access_token\":\"must-not-vanish\"}\n"
	if err := os.WriteFile(confPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("write initial rclone.conf: %v", err)
	}

	err := engine.WriteGDriveRemote(confPath, "kura-gdrive", `{"access_token":"new-tok"}`, "", "")
	if err != nil {
		raw, rErr := os.ReadFile(confPath) //nolint:gosec // test temp file
		if rErr != nil {
			t.Fatalf("read rclone.conf after error: %v", rErr)
		}
		if !strings.Contains(string(raw), "[survivor-remote]") {
			t.Fatalf("rclone.conf lost [survivor-remote] on error")
		}
		return
	}

	raw, rErr := os.ReadFile(confPath) //nolint:gosec // test temp file
	if rErr != nil {
		t.Fatalf("read updated rclone.conf: %v", rErr)
	}
	content := string(raw)
	if !strings.Contains(content, "[survivor-remote]") || !strings.Contains(content, "must-not-vanish") {
		t.Fatalf("WriteGDriveRemote silently truncated existing rclone.conf and dropped [survivor-remote]")
	}
}

// Reproduces bug in internal/adapter/engine/health.go (checkBinary, lines 103-110):
// When a configured restic/rclone binary exits with a non-zero status and produces no stdout/stderr,
// checkBinary sets BinaryStatus.Error to strings.TrimSpace(string(out)), leaving Error empty ("")
// instead of falling back to err.Error().
func TestBugHuntRound2_EnvChecker_SilentBinaryFailureReportsNonEmptyError(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(srcPath, []byte("package main\nimport \"os\"\nfunc main() { os.Exit(1) }\n"), 0o600); err != nil {
		t.Fatalf("write helper main.go: %v", err)
	}
	binPath := filepath.Join(dir, "silent-fail")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", binPath, srcPath) //nolint:gosec // compiles tiny test helper in temp dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build silent-fail helper: %v (%s)", err, string(out))
	}

	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Binaries.ResticPath = binPath
	cfg.Binaries.RclonePath = binPath

	checker := engine.NewDefaultEnvChecker(filepath.Join(dir, "rclone.conf"))
	health := checker.Check(context.Background(), cfg, "0.3.0")

	if health.Restic.Available {
		t.Fatalf("expected silent-fail restic binary to be unavailable")
	}
	if strings.TrimSpace(health.Restic.Error) == "" {
		t.Fatalf("expected non-empty BinaryStatus.Error when binary exits non-zero silently, got empty string")
	}
}
