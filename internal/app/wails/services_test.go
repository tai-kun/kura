package wailsapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/i18n"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/usecase"
)

type memConfig struct {
	cfg     domain.AppConfig
	path    string
	saveErr error
}

func (m *memConfig) Load(context.Context) (domain.AppConfig, error) { return m.cfg, nil }
func (m *memConfig) Save(_ context.Context, cfg domain.AppConfig) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	m.cfg = cfg
	return nil
}
func (m *memConfig) ConfigPath() string { return m.path }

type memSecrets map[string]string

func (m memSecrets) Get(_ context.Context, k string) (string, error) { return m[k], nil }
func (m memSecrets) Set(_ context.Context, k, v string) error        { m[k] = v; return nil }
func (m memSecrets) Delete(_ context.Context, k string) error        { delete(m, k); return nil }

type stubLocale string

func (l stubLocale) Detect(context.Context) string { return string(l) }

func TestProfileService_SaveListDeleteAndRejectInvalid(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.1.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	ctx := context.Background()

	tmpBase := t.TempDir()
	validProfile := config.NewLocalFirstProfile("work", "Work", []string{filepath.Join(tmpBase, "src")}, filepath.Join(tmpBase, "hdd", "repo"), filepath.Join(tmpBase, "hdd"), ".kura-target")
	invalidProfile := domain.Profile{ID: "", Name: "Broken"}

	// Act
	_, invalidErr := svc.SaveProfile(ctx, invalidProfile, "", false)
	_, shortPwErr := svc.SaveProfile(ctx, validProfile, "short", true)
	saved, saveErr := svc.SaveProfile(ctx, validProfile, "top-secret-password-123", false)
	storedAfterSave := secrets["kura:profile:work:local"]
	listed, listErr := svc.ListProfiles(ctx)
	delErr := svc.DeleteProfile(ctx, "work")
	afterDel, _ := svc.ListProfiles(ctx)
	_, stillInKeyring := secrets["kura:profile:work:local"]

	// Assert
	if domain.ErrorCode(invalidErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config error, got %v", invalidErr)
	}
	if domain.ErrorCode(shortPwErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config error for short password, got %v", shortPwErr)
	}
	if saveErr != nil || listErr != nil || delErr != nil {
		t.Fatalf("unexpected errors: save=%v list=%v del=%v", saveErr, listErr, delErr)
	}
	if saved.ID != "work" || len(listed) != 1 || len(afterDel) != 0 {
		t.Fatalf("unexpected profile lifecycle: saved=%s listed=%d afterDel=%d", saved.ID, len(listed), len(afterDel))
	}
	if storedAfterSave != "top-secret-password-123" {
		t.Fatalf("expected initial password stored in keyring")
	}
	if stillInKeyring {
		t.Fatalf("expected keyring secret deleted on DeleteProfile")
	}
}

func TestSystemService_GetTranslationsAutoResolvesLocale(t *testing.T) {
	// Arrange
	tr, err := i18n.NewEmbeddedTranslator()
	if err != nil {
		t.Fatalf("NewEmbeddedTranslator: %v", err)
	}
	svc := NewSystemService(&memConfig{}, nil, nil, nil, nil, tr, stubLocale("ja"), "", "0.1.0")

	// Act
	jaCatalog := svc.GetTranslations(context.Background(), "auto")
	enCatalog := svc.GetTranslations(context.Background(), "en")

	// Assert
	if jaCatalog["nav.dashboard"] != "ホーム" {
		t.Fatalf("expected Japanese auto catalog, got %q", jaCatalog["nav.dashboard"])
	}
	if enCatalog["nav.dashboard"] != "Dashboard" {
		t.Fatalf("expected English catalog, got %q", enCatalog["nav.dashboard"])
	}
}

func TestSystemService_SaveSettingsBlocksBinaryPathModification(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.1.0")}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewSystemService(cfgStore, reg, nil, nil, nil, nil, nil, "", "0.1.0")
	mutated := config.DefaultAppConfig("0.1.0")
	mutated.Binaries.RclonePath = "/tmp/evil-rclone"

	// Act
	err := svc.SaveSettings(context.Background(), mutated)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected SaveSettings to reject binary path change via IPC, got %v", err)
	}
}

func TestSystemService_ExportDiagnosticZipRejectsUnsafePaths(t *testing.T) {
	// Arrange
	cfgDir := t.TempDir()
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.1.0"), path: filepath.Join(cfgDir, "config.toml")}
	svc := NewSystemService(cfgStore, nil, nil, nil, nil, nil, nil, "", "0.1.0")

	// Act
	errNonZip := svc.ExportDiagnosticZip(context.Background(), "/tmp/bashrc", true)
	errRelative := svc.ExportDiagnosticZip(context.Background(), "diag.zip", true)
	errInCfgDir := svc.ExportDiagnosticZip(context.Background(), filepath.Join(cfgDir, "diag.zip"), true)

	// Assert
	if domain.ErrorCode(errNonZip) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for non-.zip path, got %v", errNonZip)
	}
	if domain.ErrorCode(errRelative) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for relative path, got %v", errRelative)
	}
	if domain.ErrorCode(errInCfgDir) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for path inside config dir, got %v", errInCfgDir)
	}
}

func TestSystemService_SaveSettingsPreservesProfilesAndProtectsDataDir(t *testing.T) {
	// Arrange
	baseCfg := config.DefaultAppConfig("0.1.0")
	tmpBase := t.TempDir()
	baseCfg.Profiles = []domain.Profile{
		config.NewLocalFirstProfile("work", "Work", []string{filepath.Join(tmpBase, "src")}, filepath.Join(tmpBase, "hdd", "repo"), filepath.Join(tmpBase, "hdd"), ".kura-target"),
	}
	cfgDir := t.TempDir()
	dataDir := t.TempDir()
	cfgStore := &memConfig{cfg: baseCfg, path: filepath.Join(cfgDir, "config.toml")}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewSystemService(cfgStore, reg, nil, nil, nil, nil, nil, "", "0.1.0")
	svc.SetDataDir(dataDir)

	mutated := baseCfg
	mutated.Profiles = nil
	mutated.General.Language = "ja"

	// Act
	saveErr := svc.SaveSettings(context.Background(), mutated)
	dataDirErr := svc.ExportDiagnosticZip(context.Background(), filepath.Join(dataDir, "diag.zip"), true)
	resolvedTilde, tildeErr := validateDiagnosticZipPath("~/kura-diag.zip", cfgStore.path, dataDir)

	// Assert
	if saveErr != nil {
		t.Fatalf("SaveSettings failed: %v", saveErr)
	}
	if len(cfgStore.cfg.Profiles) != 1 || cfgStore.cfg.Profiles[0].ID != "work" {
		t.Fatalf("expected SaveSettings to preserve existing profiles, got %+v", cfgStore.cfg.Profiles)
	}
	if domain.ErrorCode(dataDirErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for diagnostic output in dataDir, got %v", dataDirErr)
	}
	if tildeErr != nil || !filepath.IsAbs(resolvedTilde) {
		t.Fatalf("expected ~/kura-diag.zip to expand to absolute path, got %q err=%v", resolvedTilde, tildeErr)
	}
}

func TestNormalizeRunOutcome_DoesNotFailRPCOnWarningOrSkipped(t *testing.T) {
	// Arrange
	warnRec := domain.RunRecord{
		Status:      domain.RunStatusWarning,
		ErrorCode:   domain.ErrCodeLockTooFresh,
		ErrorParams: map[string]any{"age_minutes": 4, "threshold_minutes": 30},
	}
	warnErr := domain.NewCodedError(domain.ErrCodeLockTooFresh, warnRec.ErrorParams)
	failRec := domain.RunRecord{Status: domain.RunStatusFailed, ErrorCode: domain.ErrCodeEngineFailed}
	failErr := domain.NewCodedError(domain.ErrCodeEngineFailed, nil)

	// Act
	gotWarnRec, gotWarnErr := normalizeRunOutcome(warnRec, warnErr)
	gotFailRec, gotFailErr := normalizeRunOutcome(failRec, failErr)

	// Assert
	if gotWarnErr != nil {
		t.Fatalf("expected warning run to resolve without RPC error, got %v", gotWarnErr)
	}
	if gotWarnRec.Status != domain.RunStatusWarning || gotWarnRec.ErrorCode != domain.ErrCodeLockTooFresh {
		t.Fatalf("expected warning metadata preserved, got %+v", gotWarnRec)
	}
	if gotFailErr == nil || gotFailRec.Status != domain.RunStatusFailed {
		t.Fatalf("expected failed run to still return error, got rec=%+v err=%v", gotFailRec, gotFailErr)
	}
}

func TestProfileService_SaveProfileSeedsSecondaryTargetPassword(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.3.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	ctx := context.Background()

	tmpBase := t.TempDir()
	profile := config.NewLocalFirstProfile("work", "Work", []string{filepath.Join(tmpBase, "src")}, filepath.Join(tmpBase, "hdd", "repo"), filepath.Join(tmpBase, "hdd"), ".kura-target")
	if _, err := svc.SaveProfile(ctx, profile, "top-secret-password-123", false); err != nil {
		t.Fatalf("initial SaveProfile: %v", err)
	}

	secondary := profile.Targets[0]
	secondary.ID = "local-2"
	secondary.Primary = false
	secondary.PasswordKeyringKey = "kura:profile:work:local-2"
	secondary.Options = map[string]any{"repo_path": filepath.Join(tmpBase, "hdd", "repo-2")}
	profile.Targets = append(profile.Targets, secondary)

	// Act
	if _, err := svc.SaveProfile(ctx, profile, "", false); err != nil {
		t.Fatalf("secondary SaveProfile: %v", err)
	}

	// Assert
	if secrets["kura:profile:work:local-2"] != "top-secret-password-123" {
		t.Fatalf("expected secondary target password seeded from primary, got %q", secrets["kura:profile:work:local-2"])
	}
}

func TestProfileService_SaveProfileRollsBackSeededSecondaryPasswordOnSaveError(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.3.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	ctx := context.Background()

	tmpBase := t.TempDir()
	profile := config.NewLocalFirstProfile("work", "Work", []string{filepath.Join(tmpBase, "src")}, filepath.Join(tmpBase, "hdd", "repo"), filepath.Join(tmpBase, "hdd"), ".kura-target")
	if _, err := svc.SaveProfile(ctx, profile, "top-secret-password-123", false); err != nil {
		t.Fatalf("initial SaveProfile: %v", err)
	}

	secondary := profile.Targets[0]
	secondary.ID = "local-2"
	secondary.Primary = false
	secondary.PasswordKeyringKey = "kura:profile:work:local-2"
	secondary.Options = map[string]any{"repo_path": filepath.Join(tmpBase, "hdd", "repo-2")}
	profile.Targets = append(profile.Targets, secondary)
	cfgStore.saveErr = errors.New("disk full")

	// Act
	_, err := svc.SaveProfile(ctx, profile, "", false)

	// Assert
	if err == nil {
		t.Fatal("expected SaveProfile to fail when configStore.Save fails")
	}
	if _, exists := secrets["kura:profile:work:local-2"]; exists {
		t.Fatalf("expected seeded secondary secret to be rolled back on save error")
	}
	if secrets["kura:profile:work:local"] != "top-secret-password-123" {
		t.Fatalf("expected primary secret to remain intact")
	}
}

type blockingBackupEngine struct {
	started chan struct{}
	release chan struct{}
}

func (e *blockingBackupEngine) Init(context.Context, port.RepoSpec, []string) error { return nil }
func (e *blockingBackupEngine) Backup(ctx context.Context, _ port.RepoSpec, _ domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error) {
	onProgress(domain.Progress{Percent: 55, BytesDone: 550, BytesTotal: 1000})
	close(e.started)
	select {
	case <-e.release:
		return domain.BackupResult{SnapshotID: "snap-ok"}, nil
	case <-ctx.Done():
		return domain.BackupResult{}, domain.WrapCodedError(domain.ErrCodeCanceled, ctx.Err(), nil)
	}
}
func (e *blockingBackupEngine) Snapshots(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
	return nil, nil
}
func (e *blockingBackupEngine) Forget(context.Context, port.RepoSpec, domain.ForgetRequest) (domain.ForgetResult, error) {
	return domain.ForgetResult{}, nil
}
func (e *blockingBackupEngine) Prune(context.Context, port.RepoSpec, []string) error { return nil }
func (e *blockingBackupEngine) Check(context.Context, port.RepoSpec, domain.CheckRequest) (domain.CheckResult, error) {
	return domain.CheckResult{Passed: true}, nil
}
func (e *blockingBackupEngine) ListLocks(context.Context, port.RepoSpec, []string) ([]domain.LockInfo, error) {
	return nil, nil
}
func (e *blockingBackupEngine) Unlock(context.Context, port.RepoSpec, []string) error { return nil }
func (e *blockingBackupEngine) ListFiles(context.Context, port.RepoSpec, []string, string) ([]domain.FileEntry, error) {
	return nil, nil
}
func (e *blockingBackupEngine) Diff(context.Context, port.RepoSpec, []string, string, string) ([]domain.DiffEntry, error) {
	return nil, nil
}
func (e *blockingBackupEngine) Restore(context.Context, port.RepoSpec, domain.RestoreRequest, func(domain.Progress)) error {
	return nil
}
func (e *blockingBackupEngine) Mount(context.Context, port.RepoSpec, []string, string) (func() error, error) {
	return func() error { return nil }, nil
}

func TestBackupService_AppContextSurvivesRPCCancelAndExposesActiveProgress(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{
		config.NewLocalFirstProfile("work", "Work", []string{tmp}, filepath.Join(tmp, "repo"), "", ""),
	}
	cfgStore := &memConfig{cfg: cfg}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	eng := &blockingBackupEngine{started: make(chan struct{}), release: make(chan struct{})}
	backupUC := usecase.NewBackupUseCase(usecase.BackupDeps{
		ConfigStore: cfgStore,
		Registry:    reg,
		Engine:      eng,
	})
	svc := NewBackupService(backupUC, nil)
	appCtx, cancelApp := context.WithCancel(context.Background())
	defer cancelApp()
	svc.SetAppContext(appCtx)

	rpcCtx, cancelRPC := context.WithCancel(context.Background())

	// Act
	done := make(chan error, 1)
	go func() {
		_, err := svc.RunNowWithKey(rpcCtx, "work", "local", "idem-rpc-survive")
		done <- err
	}()
	<-eng.started
	cancelRPC()
	active := svc.ListActiveProgress()
	close(eng.release)
	runErr := <-done

	// Assert
	if runErr != nil {
		t.Fatalf("expected backup to survive short-lived RPC ctx cancel when appCtx is active, got %v", runErr)
	}
	if len(active) != 1 || active[0].ProfileID != "work" || active[0].Percent != 55 {
		t.Fatalf("expected active progress snapshot from BackupService, got %+v", active)
	}
}

func TestProfileService_SaveProfileNormalizesAndValidatesUploadLimit(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.3.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	tmpBase := t.TempDir()

	profile := config.NewLocalFirstProfile("work", "Work", []string{filepath.Join(tmpBase, "src")}, filepath.Join(tmpBase, "hdd", "repo"), filepath.Join(tmpBase, "hdd"), ".kura-target")
	profile.Targets[0].Recovery.UploadLimitValue = 10
	profile.Targets[0].Recovery.UploadLimitUnit = domain.UploadLimitUnitMbps
	profile.Targets[0].Recovery.UploadLimitKiB = 0

	// Act
	saved, err := svc.SaveProfile(context.Background(), profile, "top-secret-password-123", false)

	// Assert
	if err != nil {
		t.Fatalf("SaveProfile with 10 Mbps failed: %v", err)
	}
	if saved.Targets[0].Recovery.UploadLimitKiB != 1220 {
		t.Fatalf("expected UploadLimitKiB synced to 1220, got %d", saved.Targets[0].Recovery.UploadLimitKiB)
	}

	// Arrange: excessive UploadLimitValue must fail validation instead of silently clamping
	profile.Targets[0].Recovery.UploadLimitValue = 100_000
	profile.Targets[0].Recovery.UploadLimitUnit = domain.UploadLimitUnitMiB

	// Act
	_, excessiveErr := svc.SaveProfile(context.Background(), profile, "", false)

	// Assert
	if domain.ErrorCode(excessiveErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for excessive UploadLimitValue, got %v", excessiveErr)
	}
}

type memHistoryForSvc struct {
	runs []domain.RunRecord
}

func (m *memHistoryForSvc) RecordRun(_ context.Context, rec domain.RunRecord) error {
	for i := range m.runs {
		if m.runs[i].ID == rec.ID {
			m.runs[i] = rec
			return nil
		}
	}
	m.runs = append(m.runs, rec)
	return nil
}

func (m *memHistoryForSvc) QueryRuns(_ context.Context, filter domain.RunFilter) ([]domain.RunRecord, error) {
	var out []domain.RunRecord
	for _, r := range m.runs {
		if filter.Status != "" && r.Status != filter.Status {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}
func (m *memHistoryForSvc) DeleteRuns(_ context.Context, ids []string) (int, error) {
	target := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		target[id] = struct{}{}
	}
	kept := make([]domain.RunRecord, 0, len(m.runs))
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
func (m *memHistoryForSvc) GetCursor(context.Context, string) (string, error) { return "", nil }
func (m *memHistoryForSvc) SetCursor(context.Context, string, string) error   { return nil }
func (m *memHistoryForSvc) GetUpdateCache(context.Context) (*domain.UpdateCacheRecord, error) {
	return nil, nil
}
func (m *memHistoryForSvc) SetUpdateCache(context.Context, domain.UpdateCacheRecord) error {
	return nil
}

func TestBackupService_ListRunsReconcilesOrphanedRunningRecords(t *testing.T) {
	// Arrange
	hist := &memHistoryForSvc{
		runs: []domain.RunRecord{
			{
				ID:            "stale-run-1",
				ProfileID:     "work",
				TargetID:      "local",
				Operation:     domain.RunOpBackup,
				TriggerSource: domain.TriggerManual,
				Status:        domain.RunStatusRunning,
				StartedAt:     time.Now().UTC().Add(-10 * time.Minute),
			},
		},
	}
	backupUC := usecase.NewBackupUseCase(usecase.BackupDeps{
		History: hist,
	})
	svc := NewBackupService(backupUC, hist)

	// Act
	runs, err := svc.ListRuns(context.Background(), domain.RunFilter{Limit: 10})

	// Assert
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListRuns: len=%d err=%v", len(runs), err)
	}
	if runs[0].Status != domain.RunStatusFailed || runs[0].FinishedAt == nil {
		t.Fatalf("expected orphaned running record reconciled on ListRuns, got %+v", runs[0])
	}
}

type svcStubInspector struct {
	alivePID int
}

func (s svcStubInspector) Hostname() (string, error) { return "test-host", nil }
func (s svcStubInspector) IsProcessAlive(pid int) bool {
	return pid == s.alivePID
}

func TestBackupService_DeleteRunsAndActiveProtection(t *testing.T) {
	// Arrange
	runtimeDir := t.TempDir()
	activeDir := filepath.Join(runtimeDir, "active-runs")
	if err := os.MkdirAll(activeDir, 0o700); err != nil {
		t.Fatalf("mkdir active-runs: %v", err)
	}
	activeState := `{"runId":"run-active","profileId":"work","targetId":"local","operation":"backup","triggerSource":"manual","pid":4242}`
	if err := os.WriteFile(filepath.Join(activeDir, "work-local.json"), []byte(activeState), 0o600); err != nil {
		t.Fatalf("write active run state: %v", err)
	}
	now := time.Now().UTC()
	hist := &memHistoryForSvc{
		runs: []domain.RunRecord{
			{ID: "run-active", ProfileID: "work", TargetID: "local", Operation: domain.RunOpBackup, TriggerSource: domain.TriggerManual, Status: domain.RunStatusRunning, StartedAt: now},
			{ID: "run-done-1", ProfileID: "work", TargetID: "local", Operation: domain.RunOpBackup, TriggerSource: domain.TriggerManual, Status: domain.RunStatusSuccess, StartedAt: now.Add(-2 * time.Minute), FinishedAt: &now},
			{ID: "run-done-2", ProfileID: "work", TargetID: "local", Operation: domain.RunOpBackup, TriggerSource: domain.TriggerManual, Status: domain.RunStatusFailed, StartedAt: now.Add(-1 * time.Minute), FinishedAt: &now},
		},
	}
	backupUC := usecase.NewBackupUseCase(usecase.BackupDeps{
		History:    hist,
		RuntimeDir: runtimeDir,
		Inspector:  svcStubInspector{alivePID: 4242},
	})
	svc := NewBackupService(backupUC, hist)
	nilHistSvc := NewBackupService(backupUC, nil)

	// Act
	nilCount, nilErr := nilHistSvc.DeleteRuns(context.Background(), []string{"run-done-1"})
	activeOnlyCount, activeOnlyErr := svc.DeleteRuns(context.Background(), []string{"run-active", "  "})
	mixedCount, mixedErr := svc.DeleteRuns(context.Background(), []string{"run-active", "run-done-1", "run-missing"})
	remaining, listErr := hist.QueryRuns(context.Background(), domain.RunFilter{Limit: 10})

	// Assert
	if nilErr != nil || nilCount != 0 {
		t.Fatalf("expected nil history guard to return (0, nil), got (%d, %v)", nilCount, nilErr)
	}
	if activeOnlyErr != nil || activeOnlyCount != 0 {
		t.Fatalf("expected active-only deletion to return (0, nil), got (%d, %v)", activeOnlyCount, activeOnlyErr)
	}
	if mixedErr != nil || mixedCount != 1 {
		t.Fatalf("expected mixed deletion to delete only 1 inactive run, got (%d, %v)", mixedCount, mixedErr)
	}
	if listErr != nil || len(remaining) != 2 {
		t.Fatalf("expected 2 remaining runs (active + run-done-2), got %+v err=%v", remaining, listErr)
	}
	if remaining[0].ID != "run-active" || remaining[1].ID != "run-done-2" {
		t.Fatalf("expected run-active and run-done-2 preserved, got %+v", remaining)
	}
}
