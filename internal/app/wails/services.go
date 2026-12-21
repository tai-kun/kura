package wailsapp

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tai-kun/kura/internal/adapter/engine"
	"github.com/tai-kun/kura/internal/adapter/i18n"
	"github.com/tai-kun/kura/internal/adapter/platform"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/resilience"
	"github.com/tai-kun/kura/internal/core/usecase"
)

const (
	snapshotSWRTTL       = 30 * time.Second
	snapshotSWRStaleTTL  = 2 * time.Minute
	immutableCacheTTL    = 24 * time.Hour
	healthSWRTTL         = 5 * time.Minute
	healthSWRStaleTTL    = 15 * time.Minute
	defaultCacheCapacity = 256
)

// Services bundles the 5 Wails v3 services exposed to the React frontend.
type Services struct {
	Profile *ProfileService
	Backup  *BackupService
	Restore *RestoreService
	System  *SystemService
	Update  *UpdateService
}

// ProfileService exposes profile CRUD, dry-run previews, TOML import/export, and existing repo attachment.
type ProfileService struct {
	configStore        port.ConfigStore
	registry           port.DestinationRegistry
	scheduler          port.Scheduler
	backup             *usecase.BackupUseCase
	migration          *usecase.MigrationUseCase
	secrets            port.SecretStore
	engine             port.SnapshotEngine
	binaryPath         string
	dryRunScanFlight   resilience.FlightGroup[*domain.DryRunScanResult]
	dryRunForgetFlight resilience.FlightGroup[domain.ForgetResult]
	onProfileMutated   func(profileID string)
}

// NewProfileService creates a ProfileService.
func NewProfileService(
	configStore port.ConfigStore,
	registry port.DestinationRegistry,
	scheduler port.Scheduler,
	backup *usecase.BackupUseCase,
	migration *usecase.MigrationUseCase,
	secrets port.SecretStore,
	eng port.SnapshotEngine,
	binaryPath string,
) *ProfileService {
	return &ProfileService{
		configStore: configStore,
		registry:    registry,
		scheduler:   scheduler,
		backup:      backup,
		migration:   migration,
		secrets:     secrets,
		engine:      eng,
		binaryPath:  binaryPath,
	}
}

// SetOnProfileMutated registers a callback invoked after profile mutations to invalidate dependent caches.
func (s *ProfileService) SetOnProfileMutated(fn func(profileID string)) {
	s.onProfileMutated = fn
}

func (s *ProfileService) ListProfiles(ctx context.Context) ([]domain.Profile, error) {
	cfg, err := s.configStore.Load(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.Profiles == nil {
		return []domain.Profile{}, nil
	}
	return cfg.Profiles, nil
}

func (s *ProfileService) SaveProfile(ctx context.Context, profile domain.Profile, initialPassword string, initRepo bool) (domain.Profile, error) {
	for i := range profile.Targets {
		profile.Targets[i].Recovery.NormalizeUploadLimit()
	}
	if err := config.ValidateProfile(profile, s.registry); err != nil {
		return domain.Profile{}, err
	}
	if initialPassword != "" {
		pwLen := utf8.RuneCountInString(initialPassword)
		if len(initialPassword) > config.MaxPasswordLength || (initRepo && pwLen < config.MinPasswordLength) {
			return domain.Profile{}, domain.InvalidField("password", "password must be at least 12 characters for new repositories and within maximum length")
		}
	}
	cfg, err := s.configStore.Load(ctx)
	if err != nil {
		return domain.Profile{}, err
	}
	rollbackSecret := func() {}
	if initialPassword != "" {
		if primary, ok := config.FindPrimaryTarget(profile); ok && primary.PasswordKeyringKey != "" {
			keyToRollback := primary.PasswordKeyringKey
			prevSecret, prevErr := s.secrets.Get(ctx, keyToRollback)
			hadPrevSecret := prevErr == nil && prevSecret != ""
			if err := s.secrets.Set(ctx, keyToRollback, initialPassword); err != nil {
				return domain.Profile{}, err
			}
			rollbackSecret = func() {
				rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if hadPrevSecret {
					_ = s.secrets.Set(rbCtx, keyToRollback, prevSecret)
					return
				}
				_ = s.secrets.Delete(rbCtx, keyToRollback)
			}
			if initRepo {
				provider, ok := s.registry.Get(primary.Type)
				if !ok {
					rollbackSecret()
					return domain.Profile{}, domain.ProviderNotFoundError(primary.Type)
				}
				spec, err := provider.ResolveRepo(ctx, primary)
				if err != nil {
					rollbackSecret()
					return domain.Profile{}, err
				}
				initEnv := make(map[string]string, len(spec.Env)+1)
				for k, v := range spec.Env {
					initEnv[k] = v
				}
				initEnv["RESTIC_PASSWORD"] = initialPassword
				spec.Env = initEnv
				if err := s.engine.Init(ctx, spec, nil); err != nil {
					rollbackSecret()
					return domain.Profile{}, err
				}
			}
		}
	}

	replaced := false
	var prevTargets []domain.TargetConfig
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == profile.ID {
			prevTargets = cfg.Profiles[i].Targets
			cfg.Profiles[i] = profile
			replaced = true
			break
		}
	}
	if !replaced {
		cfg.Profiles = append(cfg.Profiles, profile)
	}
	var seededKeys []string
	rollbackAllSecrets := func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		for _, key := range seededKeys {
			_ = s.secrets.Delete(rbCtx, key)
		}
		rollbackSecret()
	}
	if s.secrets != nil {
		seedPassword := initialPassword
		if seedPassword == "" {
			if primary, ok := config.FindPrimaryTarget(profile); ok && primary.PasswordKeyringKey != "" {
				if primarySecret, getErr := s.secrets.Get(ctx, primary.PasswordKeyringKey); getErr == nil && primarySecret != "" {
					seedPassword = primarySecret
				}
			}
		}
		if seedPassword != "" {
			for _, tgt := range profile.Targets {
				if tgt.PasswordKeyringKey == "" {
					continue
				}
				if existing, getErr := s.secrets.Get(ctx, tgt.PasswordKeyringKey); getErr == nil && existing != "" {
					continue
				}
				if setErr := s.secrets.Set(ctx, tgt.PasswordKeyringKey, seedPassword); setErr != nil {
					rollbackAllSecrets()
					return domain.Profile{}, setErr
				}
				seededKeys = append(seededKeys, tgt.PasswordKeyringKey)
			}
		}
	}
	if err := s.configStore.Save(ctx, cfg); err != nil {
		rollbackAllSecrets()
		return domain.Profile{}, err
	}
	if s.secrets != nil && len(prevTargets) > 0 {
		referencedKeys := make(map[string]struct{})
		for _, p := range cfg.Profiles {
			for _, t := range p.Targets {
				if key := strings.TrimSpace(t.PasswordKeyringKey); key != "" {
					referencedKeys[key] = struct{}{}
				}
			}
		}
		deletedKeys := make(map[string]struct{})
		for _, t := range prevTargets {
			key := strings.TrimSpace(t.PasswordKeyringKey)
			if key == "" {
				continue
			}
			if _, stillUsed := referencedKeys[key]; stillUsed {
				continue
			}
			if _, alreadyDeleted := deletedKeys[key]; alreadyDeleted {
				continue
			}
			_ = s.secrets.Delete(ctx, key)
			deletedKeys[key] = struct{}{}
		}
	}
	if s.onProfileMutated != nil {
		s.onProfileMutated(profile.ID)
	}
	if s.scheduler != nil {
		_ = s.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, s.binaryPath))
	}
	return profile, nil
}

func (s *ProfileService) DeleteProfile(ctx context.Context, profileID string) error {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return err
	}
	cfg, err := s.configStore.Load(ctx)
	if err != nil {
		return err
	}
	var removedTargets []domain.TargetConfig
	next := make([]domain.Profile, 0, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		if p.ID != pID.String() {
			next = append(next, p)
		} else {
			removedTargets = append(removedTargets, p.Targets...)
		}
	}
	cfg.Profiles = next
	if err := s.configStore.Save(ctx, cfg); err != nil {
		return err
	}
	if s.onProfileMutated != nil {
		s.onProfileMutated(pID.String())
	}
	if s.secrets != nil && len(removedTargets) > 0 {
		referencedKeys := make(map[string]struct{})
		for _, p := range cfg.Profiles {
			for _, t := range p.Targets {
				if key := strings.TrimSpace(t.PasswordKeyringKey); key != "" {
					referencedKeys[key] = struct{}{}
				}
			}
		}
		deletedKeys := make(map[string]struct{})
		for _, t := range removedTargets {
			key := strings.TrimSpace(t.PasswordKeyringKey)
			if key == "" {
				continue
			}
			if _, stillUsed := referencedKeys[key]; stillUsed {
				continue
			}
			if _, alreadyDeleted := deletedKeys[key]; alreadyDeleted {
				continue
			}
			_ = s.secrets.Delete(ctx, key)
			deletedKeys[key] = struct{}{}
		}
	}
	if s.scheduler != nil {
		_ = s.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, s.binaryPath))
	}
	return nil
}

func (s *ProfileService) DryRunScan(ctx context.Context, profileID, targetID string) (*domain.DryRunScanResult, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return nil, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return nil, err
	}
	key := pID.String() + ":" + tID.String()
	return s.dryRunScanFlight.Do(ctx, key, func(callCtx context.Context) (*domain.DryRunScanResult, error) {
		return s.backup.DryRunScan(callCtx, pID.String(), tID.String())
	})
}

func (s *ProfileService) DryRunForget(ctx context.Context, profileID, targetID string) (domain.ForgetResult, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.ForgetResult{}, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return domain.ForgetResult{}, err
	}
	key := pID.String() + ":" + tID.String()
	return s.dryRunForgetFlight.Do(ctx, key, func(callCtx context.Context) (domain.ForgetResult, error) {
		return s.backup.DryRunForget(callCtx, pID.String(), tID.String())
	})
}

func (s *ProfileService) ExportProfileTOML(ctx context.Context, profileID string) (string, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return "", err
	}
	return s.migration.ExportProfileTOML(ctx, pID.String())
}

func (s *ProfileService) PreviewImportTOML(tomlText string) (domain.ImportPreview, error) {
	return s.migration.PreviewImportTOML(tomlText)
}

func (s *ProfileService) ImportProfileTOML(ctx context.Context, tomlText string, remaps map[string]string) (domain.Profile, error) {
	profile, err := s.migration.ImportProfileTOML(ctx, tomlText, remaps)
	if err != nil {
		return domain.Profile{}, err
	}
	if s.onProfileMutated != nil {
		s.onProfileMutated(profile.ID)
	}
	return profile, nil
}

func (s *ProfileService) ConnectExistingRepo(ctx context.Context, profileID, profileName string, target domain.TargetConfig, password string) (domain.Profile, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.Profile{}, err
	}
	profile, err := s.migration.ConnectExistingRepo(ctx, pID.String(), profileName, target, password)
	if err != nil {
		return domain.Profile{}, err
	}
	if s.onProfileMutated != nil {
		s.onProfileMutated(pID.String())
	}
	return profile, nil
}

// BackupService exposes manual backup execution, cancellation, maintenance, manual unlock, and history queries.
type BackupService struct {
	backup             *usecase.BackupUseCase
	history            port.HistoryStore
	appCtxMu           sync.RWMutex
	appCtx             context.Context
	onSnapshotsChanged func(profileID, targetID string)
}

// NewBackupService creates a BackupService.
func NewBackupService(backup *usecase.BackupUseCase, history port.HistoryStore) *BackupService {
	return &BackupService{backup: backup, history: history}
}

// SetAppContext injects the application lifecycle context so long-running jobs are not aborted by short-lived RPC contexts.
func (s *BackupService) SetAppContext(ctx context.Context) {
	s.appCtxMu.Lock()
	s.appCtx = ctx
	s.appCtxMu.Unlock()
	if s.backup != nil {
		s.backup.SetBaseContext(ctx)
	}
}

func (s *BackupService) runContext(rpcCtx context.Context) context.Context {
	s.appCtxMu.RLock()
	ctx := s.appCtx
	s.appCtxMu.RUnlock()
	if ctx != nil {
		return ctx
	}
	return rpcCtx
}

// SetOnSnapshotsChanged registers a callback invoked after backup or maintenance mutations.
func (s *BackupService) SetOnSnapshotsChanged(fn func(profileID, targetID string)) {
	s.onSnapshotsChanged = fn
}

func normalizeRunOutcome(rec domain.RunRecord, err error) (domain.RunRecord, error) {
	if err != nil && (rec.Status == domain.RunStatusWarning || rec.Status == domain.RunStatusSkipped) {
		return rec, nil
	}
	return rec, err
}

func (s *BackupService) RunNow(ctx context.Context, profileID, targetID string) (domain.RunRecord, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	rec, err := s.backup.RunBackup(s.runContext(ctx), pID.String(), tID.String(), domain.TriggerManual)
	if s.onSnapshotsChanged != nil {
		s.onSnapshotsChanged(pID.String(), tID.String())
	}
	return normalizeRunOutcome(rec, err)
}

// RunNowWithKey triggers a manual backup with client-supplied idempotency key deduplication.
func (s *BackupService) RunNowWithKey(ctx context.Context, profileID, targetID, idempotencyKey string) (domain.RunRecord, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	rec, err := s.backup.RunBackupWithKey(s.runContext(ctx), pID.String(), tID.String(), domain.TriggerManual, idempotencyKey)
	if s.onSnapshotsChanged != nil {
		s.onSnapshotsChanged(pID.String(), tID.String())
	}
	return normalizeRunOutcome(rec, err)
}

func (s *BackupService) CancelRun(runID string) bool {
	return s.backup.CancelRun(runID)
}

func (s *BackupService) RunMaintenance(ctx context.Context, profileID, targetID, mode string) (domain.RunRecord, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	parsedMode, err := domain.ParseMaintenanceMode(mode)
	if err != nil {
		return domain.RunRecord{}, err
	}
	rec, err := s.backup.RunMaintenance(s.runContext(ctx), pID.String(), tID.String(), parsedMode.String(), domain.TriggerManual)
	if s.onSnapshotsChanged != nil {
		s.onSnapshotsChanged(pID.String(), tID.String())
	}
	return normalizeRunOutcome(rec, err)
}

// RunMaintenanceWithKey executes a maintenance job with client-supplied idempotency key deduplication.
func (s *BackupService) RunMaintenanceWithKey(ctx context.Context, profileID, targetID, mode, idempotencyKey string) (domain.RunRecord, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	parsedMode, err := domain.ParseMaintenanceMode(mode)
	if err != nil {
		return domain.RunRecord{}, err
	}
	rec, err := s.backup.RunMaintenanceWithKey(s.runContext(ctx), pID.String(), tID.String(), parsedMode.String(), domain.TriggerManual, idempotencyKey)
	if s.onSnapshotsChanged != nil {
		s.onSnapshotsChanged(pID.String(), tID.String())
	}
	return normalizeRunOutcome(rec, err)
}

func (s *BackupService) UnlockManual(ctx context.Context, profileID, targetID string) error {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return err
	}
	return s.backup.ManualUnlock(s.runContext(ctx), pID.String(), tID.String())
}

func (s *BackupService) ListRuns(ctx context.Context, filter domain.RunFilter) ([]domain.RunRecord, error) {
	runs, err := s.history.QueryRuns(ctx, filter)
	if err != nil || s.backup == nil {
		return runs, err
	}
	hasRunning := false
	for _, r := range runs {
		if r.Status == domain.RunStatusRunning {
			hasRunning = true
			break
		}
	}
	if !hasRunning {
		return runs, nil
	}
	if recErr := s.backup.ReconcileStaleRunningRuns(ctx); recErr != nil {
		return runs, nil //nolint:nilerr // best-effort orphan reconciliation must not fail history listing
	}
	return s.history.QueryRuns(ctx, filter)
}

// ListActiveProgress returns the latest progress snapshot for all currently running backup jobs.
func (s *BackupService) ListActiveProgress() []domain.Progress {
	if s.backup == nil {
		return []domain.Progress{}
	}
	return s.backup.ListActiveProgress()
}

// DeleteRuns deletes historical run records by ID while excluding currently active runs.
func (s *BackupService) DeleteRuns(ctx context.Context, ids []string) (int, error) {
	if s.history == nil || len(ids) == 0 {
		return 0, nil
	}
	var activeIDs map[string]struct{}
	if s.backup != nil {
		active := s.backup.ListActiveProgress()
		if len(active) > 0 {
			activeIDs = make(map[string]struct{}, len(active))
			for _, p := range active {
				if p.RunID != "" {
					activeIDs[p.RunID] = struct{}{}
				}
			}
		}
	}
	filtered := make([]string, 0, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, isActive := activeIDs[trimmed]; isActive {
			continue
		}
		filtered = append(filtered, trimmed)
	}
	if len(filtered) == 0 {
		return 0, nil
	}
	return s.history.DeleteRuns(ctx, filtered)
}

// RestoreService exposes snapshot listing, file browsing, diffing, restore, and FUSE mounting.
type RestoreService struct {
	restore       *usecase.RestoreUseCase
	appCtxMu      sync.RWMutex
	appCtx        context.Context
	snapshotCache *resilience.SWRCache[[]domain.SnapshotInfo]
	filesCache    *resilience.SWRCache[[]domain.FileEntry]
	diffCache     *resilience.SWRCache[[]domain.DiffEntry]
}

// NewRestoreService creates a RestoreService.
func NewRestoreService(restore *usecase.RestoreUseCase) *RestoreService {
	return &RestoreService{
		restore:       restore,
		snapshotCache: resilience.NewSWRCache[[]domain.SnapshotInfo](snapshotSWRTTL, snapshotSWRStaleTTL, defaultCacheCapacity),
		filesCache:    resilience.NewSWRCache[[]domain.FileEntry](immutableCacheTTL, 0, defaultCacheCapacity),
		diffCache:     resilience.NewSWRCache[[]domain.DiffEntry](immutableCacheTTL, 0, defaultCacheCapacity),
	}
}

// SetAppContext injects the application lifecycle context so long-running restores are not aborted by short-lived RPC contexts.
func (s *RestoreService) SetAppContext(ctx context.Context) {
	s.appCtxMu.Lock()
	s.appCtx = ctx
	s.appCtxMu.Unlock()
	if s.restore != nil {
		s.restore.SetBaseContext(ctx)
	}
}

func (s *RestoreService) runContext(rpcCtx context.Context) context.Context {
	s.appCtxMu.RLock()
	ctx := s.appCtx
	s.appCtxMu.RUnlock()
	if ctx != nil {
		return ctx
	}
	return rpcCtx
}

// InvalidateSnapshots invalidates cached snapshot listings for a profile target (or entire profile when targetID is empty).
func (s *RestoreService) InvalidateSnapshots(profileID, targetID string) {
	prefix := profileID + ":"
	if targetID != "" {
		prefix = profileID + ":" + targetID + ":"
	}
	if s.snapshotCache != nil {
		if targetID == "" {
			s.snapshotCache.InvalidatePrefix(profileID + ":")
		} else {
			s.snapshotCache.Invalidate(profileID + ":" + targetID)
		}
	}
	if s.filesCache != nil {
		s.filesCache.InvalidatePrefix(prefix)
	}
	if s.diffCache != nil {
		s.diffCache.InvalidatePrefix(prefix)
	}
}

func (s *RestoreService) ListSnapshots(ctx context.Context, profileID, targetID string) ([]domain.SnapshotInfo, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return nil, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return nil, err
	}
	key := pID.String() + ":" + tID.String()
	if s.snapshotCache == nil {
		return s.restore.ListSnapshots(ctx, pID.String(), tID.String())
	}
	return s.snapshotCache.Get(ctx, key, func(callCtx context.Context) ([]domain.SnapshotInfo, error) {
		return s.restore.ListSnapshots(callCtx, pID.String(), tID.String())
	})
}

func (s *RestoreService) ListFiles(ctx context.Context, profileID, targetID, snapshotID string) ([]domain.FileEntry, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return nil, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return nil, err
	}
	sID, err := domain.ParseSnapshotID(snapshotID)
	if err != nil {
		return nil, err
	}
	if s.filesCache == nil || sID.String() == "latest" {
		return s.restore.ListFiles(ctx, pID.String(), tID.String(), sID.String())
	}
	key := pID.String() + ":" + tID.String() + ":" + sID.String()
	return s.filesCache.Get(ctx, key, func(callCtx context.Context) ([]domain.FileEntry, error) {
		return s.restore.ListFiles(callCtx, pID.String(), tID.String(), sID.String())
	})
}

func (s *RestoreService) DiffSnapshots(ctx context.Context, profileID, targetID, fromID, toID string) ([]domain.DiffEntry, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return nil, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return nil, err
	}
	fID, err := domain.ParseSnapshotID(fromID)
	if err != nil {
		return nil, err
	}
	toSnapID, err := domain.ParseSnapshotID(toID)
	if err != nil {
		return nil, err
	}
	if s.diffCache == nil || fID.String() == "latest" || toSnapID.String() == "latest" {
		return s.restore.DiffSnapshots(ctx, pID.String(), tID.String(), fID.String(), toSnapID.String())
	}
	key := pID.String() + ":" + tID.String() + ":" + fID.String() + ".." + toSnapID.String()
	return s.diffCache.Get(ctx, key, func(callCtx context.Context) ([]domain.DiffEntry, error) {
		return s.restore.DiffSnapshots(callCtx, pID.String(), tID.String(), fID.String(), toSnapID.String())
	})
}

func (s *RestoreService) RestoreFiles(ctx context.Context, profileID, targetID, snapshotID, destDir string, includePaths []string, overwrite bool) (string, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return "", err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return "", err
	}
	sID, err := domain.ParseSnapshotID(snapshotID)
	if err != nil {
		return "", err
	}
	return s.restore.RestoreFiles(s.runContext(ctx), pID.String(), tID.String(), sID.String(), destDir, includePaths, overwrite)
}

// RestoreFilesWithKey executes a restore operation with client-supplied idempotency key deduplication.
func (s *RestoreService) RestoreFilesWithKey(ctx context.Context, profileID, targetID, snapshotID, destDir string, includePaths []string, overwrite bool, idempotencyKey string) (string, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return "", err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return "", err
	}
	sID, err := domain.ParseSnapshotID(snapshotID)
	if err != nil {
		return "", err
	}
	return s.restore.RestoreFilesWithKey(s.runContext(ctx), pID.String(), tID.String(), sID.String(), destDir, includePaths, overwrite, idempotencyKey)
}

func (s *RestoreService) MountSnapshot(ctx context.Context, profileID, targetID string) (domain.ActiveMount, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.ActiveMount{}, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return domain.ActiveMount{}, err
	}
	return s.restore.MountSnapshot(ctx, pID.String(), tID.String())
}

func (s *RestoreService) UnmountSnapshot(mountID string) error {
	return s.restore.UnmountSnapshot(mountID)
}

func (s *RestoreService) UnmountAll() error {
	return s.restore.UnmountAll()
}

func (s *RestoreService) ListActiveMounts() []domain.ActiveMount {
	return s.restore.ListActiveMounts()
}

// PullFromMirror pulls the encrypted restic repository from a remote mirror (e.g. gdrive) into a local folder.
func (s *RestoreService) PullFromMirror(ctx context.Context, profileID, targetID, destDir string) (port.MirrorSyncResult, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return port.MirrorSyncResult{}, err
	}
	if strings.TrimSpace(targetID) != "" {
		tID, parseErr := domain.ParseTargetID(targetID)
		if parseErr != nil {
			return port.MirrorSyncResult{}, parseErr
		}
		targetID = tID.String()
	}
	return s.restore.PullFromMirror(s.runContext(ctx), pID.String(), targetID, destDir)
}

// SystemService exposes environment diagnostics, settings, recovery sheet, diagnostic ZIP, i18n, and GDrive OAuth.
type SystemService struct {
	configStore      port.ConfigStore
	registry         port.DestinationRegistry
	envChecker       port.EnvChecker
	migration        *usecase.MigrationUseCase
	diagnostics      *usecase.DiagnosticsUseCase
	translator       *i18n.JSONTranslator
	locale           port.LocaleDetector
	rcloneConfigPath string
	dataDir          string
	appVersion       string
	healthCache      *resilience.SWRCache[domain.EnvHealth]
	oauthMu          sync.Mutex
	oauthCancel      context.CancelFunc
	oauthDone        chan struct{}
}

// SetDataDir configures the application data directory protected from diagnostic archive overwrites.
func (s *SystemService) SetDataDir(dir string) {
	s.dataDir = strings.TrimSpace(dir)
}

// NewSystemService creates a SystemService.
func NewSystemService(
	configStore port.ConfigStore,
	registry port.DestinationRegistry,
	envChecker port.EnvChecker,
	migration *usecase.MigrationUseCase,
	diagnostics *usecase.DiagnosticsUseCase,
	translator *i18n.JSONTranslator,
	locale port.LocaleDetector,
	rcloneConfigPath string,
	appVersion string,
) *SystemService {
	return &SystemService{
		configStore:      configStore,
		registry:         registry,
		envChecker:       envChecker,
		migration:        migration,
		diagnostics:      diagnostics,
		translator:       translator,
		locale:           locale,
		rcloneConfigPath: rcloneConfigPath,
		appVersion:       appVersion,
		healthCache:      resilience.NewSWRCache[domain.EnvHealth](healthSWRTTL, healthSWRStaleTTL, 4),
	}
}

func (s *SystemService) HealthCheck(ctx context.Context) (domain.EnvHealth, error) {
	fetch := func(callCtx context.Context) (domain.EnvHealth, error) {
		cfg, err := s.configStore.Load(callCtx)
		if err != nil {
			return domain.EnvHealth{}, err
		}
		return s.envChecker.Check(callCtx, cfg, s.appVersion), nil
	}
	if s.healthCache == nil {
		return fetch(ctx)
	}
	return s.healthCache.Get(ctx, "health", fetch)
}

func (s *SystemService) GetSettings(ctx context.Context) (domain.AppConfig, error) {
	return s.configStore.Load(ctx)
}

func (s *SystemService) SaveSettings(ctx context.Context, cfg domain.AppConfig) error {
	current, err := s.configStore.Load(ctx)
	if err != nil {
		return err
	}
	if (cfg.Binaries.ResticPath != "" && cfg.Binaries.ResticPath != current.Binaries.ResticPath) ||
		(cfg.Binaries.RclonePath != "" && cfg.Binaries.RclonePath != current.Binaries.RclonePath) {
		return domain.InvalidField("binaries", "modifying executable binary paths via IPC is not permitted")
	}
	cfg.Binaries = current.Binaries
	cfg.Profiles = current.Profiles
	if err := config.ValidateConfig(cfg, s.registry); err != nil {
		return err
	}
	if err := s.configStore.Save(ctx, cfg); err != nil {
		return err
	}
	if s.healthCache != nil {
		s.healthCache.Invalidate("health")
	}
	return nil
}

func (s *SystemService) GetRecoverySheet(ctx context.Context, profileID, targetID string) (domain.RecoverySheet, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.RecoverySheet{}, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return domain.RecoverySheet{}, err
	}
	return s.migration.BuildRecoverySheet(ctx, pID.String(), tID.String())
}

func (s *SystemService) ExportDiagnosticZip(ctx context.Context, outPath string, anonymizePaths bool) error {
	resolvedOut, err := validateDiagnosticZipPath(outPath, s.configStore.ConfigPath(), s.dataDir)
	if err != nil {
		return err
	}
	return s.diagnostics.ExportDiagnosticZIP(ctx, resolvedOut, anonymizePaths)
}

func validateDiagnosticZipPath(rawPath, configPath, dataDir string) (string, error) {
	safePath, err := domain.ParseSafeDiagnosticZipPath(rawPath, dirIfNonEmpty(configPath), dataDir)
	if err != nil {
		return "", err
	}
	return safePath.String(), nil
}

func dirIfNonEmpty(filePath string) string {
	if strings.TrimSpace(filePath) == "" {
		return ""
	}
	return filepath.Dir(filePath)
}

func (s *SystemService) GetPresetFolders(_ context.Context) []domain.PresetFolder {
	return platform.ResolvePresetFolders()
}

func (s *SystemService) GetTranslations(ctx context.Context, lang string) map[string]string {
	if strings.TrimSpace(lang) == "" || lang == "auto" {
		if s.locale != nil {
			lang = s.locale.Detect(ctx)
		}
	}
	return s.translator.Catalog(lang)
}

func (s *SystemService) ListGDriveRemotes(_ context.Context) ([]string, error) {
	return engine.ListGDriveRemotes(s.rcloneConfigPath)
}

const gdriveOAuthTimeout = 5 * time.Minute

func (s *SystemService) StartGDriveOAuth(ctx context.Context, remoteName, clientID, clientSecret string) error {
	cfg, err := s.configStore.Load(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(remoteName) == "" {
		remoteName = "kura-gdrive"
	}
	parsedRemote, err := domain.ParseRcloneRemoteName(remoteName)
	if err != nil {
		return err
	}

	var (
		oauthCtx context.Context
		cancel   context.CancelFunc
		done     chan struct{}
	)
	for {
		s.oauthMu.Lock()
		if s.oauthDone == nil {
			oauthCtx, cancel = context.WithTimeout(ctx, gdriveOAuthTimeout)
			done = make(chan struct{})
			s.oauthCancel = cancel
			s.oauthDone = done
			s.oauthMu.Unlock()
			break
		}
		prevCancel := s.oauthCancel
		prevDone := s.oauthDone
		s.oauthMu.Unlock()
		if prevCancel != nil {
			prevCancel()
		}
		select {
		case <-prevDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer func() {
		cancel()
		s.oauthMu.Lock()
		if s.oauthDone == done {
			s.oauthCancel = nil
			s.oauthDone = nil
		}
		s.oauthMu.Unlock()
		close(done)
	}()

	token, err := engine.StartGDriveOAuth(oauthCtx, cfg.Binaries.RclonePath, s.rcloneConfigPath, clientID, clientSecret)
	if err != nil {
		return err
	}
	if err := engine.WriteGDriveRemote(s.rcloneConfigPath, parsedRemote.String(), token, clientID, clientSecret); err != nil {
		return err
	}
	if s.healthCache != nil {
		s.healthCache.Invalidate("health")
	}
	return nil
}

// UpdateService exposes update status, manual check, version skipping, and verified self-upgrade.
type UpdateService struct {
	update *usecase.UpdateUseCase
}

// NewUpdateService creates an UpdateService.
func NewUpdateService(update *usecase.UpdateUseCase) *UpdateService {
	return &UpdateService{update: update}
}

func (s *UpdateService) GetUpdateStatus(ctx context.Context) (domain.UpdateStatus, error) {
	return s.update.GetStatus(ctx)
}

func (s *UpdateService) CheckNow(ctx context.Context) (domain.UpdateStatus, error) {
	return s.update.CheckUpdate(ctx, true)
}

func (s *UpdateService) SkipVersion(ctx context.Context, version string) error {
	return s.update.SkipVersion(ctx, version)
}

func (s *UpdateService) DisableChecks(ctx context.Context) error {
	return s.update.DisableChecks(ctx)
}

func (s *UpdateService) ApplyUpgrade(ctx context.Context) error {
	return s.update.ApplyUpgrade(ctx)
}
