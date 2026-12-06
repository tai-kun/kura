package wailsapp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	configStore port.ConfigStore
	registry    port.DestinationRegistry
	scheduler   port.Scheduler
	backup      *usecase.BackupUseCase
	migration   *usecase.MigrationUseCase
	secrets     port.SecretStore
	engine      port.SnapshotEngine
	binaryPath  string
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

func (s *ProfileService) ListProfiles(ctx context.Context) ([]domain.Profile, error) {
	cfg, err := s.configStore.Load(ctx)
	if err != nil {
		return nil, err
	}
	return cfg.Profiles, nil
}

func (s *ProfileService) SaveProfile(ctx context.Context, profile domain.Profile, initialPassword string, initRepo bool) (domain.Profile, error) {
	if err := config.ValidateProfile(profile, s.registry); err != nil {
		return domain.Profile{}, err
	}
	if initialPassword != "" {
		pwLen := utf8.RuneCountInString(initialPassword)
		if len(initialPassword) > config.MaxPasswordLength || (initRepo && pwLen < config.MinPasswordLength) {
			return domain.Profile{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "password",
				"reason": "password must be at least 12 characters for new repositories and within maximum length",
			})
		}
	}
	cfg, err := s.configStore.Load(ctx)
	if err != nil {
		return domain.Profile{}, err
	}
	existingProfile := false
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == profile.ID {
			existingProfile = true
			break
		}
	}

	if initialPassword != "" {
		if primary, ok := config.FindPrimaryTarget(profile); ok && primary.PasswordKeyringKey != "" {
			if err := s.secrets.Set(ctx, primary.PasswordKeyringKey, initialPassword); err != nil {
				return domain.Profile{}, err
			}
			rollbackSecret := func() {
				if !existingProfile {
					_ = s.secrets.Delete(ctx, primary.PasswordKeyringKey)
				}
			}
			if initRepo {
				provider, ok := s.registry.Get(primary.Type)
				if !ok {
					rollbackSecret()
					return domain.Profile{}, domain.NewCodedError(domain.ErrCodeProviderNotFound, map[string]any{"type": primary.Type})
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
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == profile.ID {
			cfg.Profiles[i] = profile
			replaced = true
			break
		}
	}
	if !replaced {
		cfg.Profiles = append(cfg.Profiles, profile)
	}
	if err := s.configStore.Save(ctx, cfg); err != nil {
		return domain.Profile{}, err
	}
	if s.scheduler != nil {
		_ = s.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, s.binaryPath))
	}
	return profile, nil
}

func (s *ProfileService) DeleteProfile(ctx context.Context, profileID string) error {
	cfg, err := s.configStore.Load(ctx)
	if err != nil {
		return err
	}
	var removedTargets []domain.TargetConfig
	next := make([]domain.Profile, 0, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		if p.ID != profileID {
			next = append(next, p)
		} else {
			removedTargets = append(removedTargets, p.Targets...)
		}
	}
	cfg.Profiles = next
	if err := s.configStore.Save(ctx, cfg); err != nil {
		return err
	}
	if s.secrets != nil {
		for _, t := range removedTargets {
			if strings.TrimSpace(t.PasswordKeyringKey) != "" {
				_ = s.secrets.Delete(ctx, t.PasswordKeyringKey)
			}
		}
	}
	if s.scheduler != nil {
		_ = s.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, s.binaryPath))
	}
	return nil
}

func (s *ProfileService) DryRunScan(ctx context.Context, profileID, targetID string) (*domain.DryRunScanResult, error) {
	return s.backup.DryRunScan(ctx, profileID, targetID)
}

func (s *ProfileService) DryRunForget(ctx context.Context, profileID, targetID string) (domain.ForgetResult, error) {
	return s.backup.DryRunForget(ctx, profileID, targetID)
}

func (s *ProfileService) ExportProfileTOML(ctx context.Context, profileID string) (string, error) {
	return s.migration.ExportProfileTOML(ctx, profileID)
}

func (s *ProfileService) PreviewImportTOML(tomlText string) (domain.ImportPreview, error) {
	return s.migration.PreviewImportTOML(tomlText)
}

func (s *ProfileService) ImportProfileTOML(ctx context.Context, tomlText string, remaps map[string]string) (domain.Profile, error) {
	return s.migration.ImportProfileTOML(ctx, tomlText, remaps)
}

func (s *ProfileService) ConnectExistingRepo(ctx context.Context, profileID, profileName string, target domain.TargetConfig, password string) (domain.Profile, error) {
	return s.migration.ConnectExistingRepo(ctx, profileID, profileName, target, password)
}

// BackupService exposes manual backup execution, cancellation, maintenance, manual unlock, and history queries.
type BackupService struct {
	backup  *usecase.BackupUseCase
	history port.HistoryStore
}

// NewBackupService creates a BackupService.
func NewBackupService(backup *usecase.BackupUseCase, history port.HistoryStore) *BackupService {
	return &BackupService{backup: backup, history: history}
}

func (s *BackupService) RunNow(ctx context.Context, profileID, targetID string) (domain.RunRecord, error) {
	return s.backup.RunBackup(ctx, profileID, targetID, domain.TriggerManual)
}

func (s *BackupService) CancelRun(runID string) bool {
	return s.backup.CancelRun(runID)
}

func (s *BackupService) RunMaintenance(ctx context.Context, profileID, targetID, mode string) (domain.RunRecord, error) {
	return s.backup.RunMaintenance(ctx, profileID, targetID, mode, domain.TriggerManual)
}

func (s *BackupService) UnlockManual(ctx context.Context, profileID, targetID string) error {
	return s.backup.ManualUnlock(ctx, profileID, targetID)
}

func (s *BackupService) ListRuns(ctx context.Context, filter domain.RunFilter) ([]domain.RunRecord, error) {
	return s.history.QueryRuns(ctx, filter)
}

// RestoreService exposes snapshot listing, file browsing, diffing, restore, and FUSE mounting.
type RestoreService struct {
	restore        *usecase.RestoreUseCase
	snapshotFlight resilience.FlightGroup[[]domain.SnapshotInfo]
}

// NewRestoreService creates a RestoreService.
func NewRestoreService(restore *usecase.RestoreUseCase) *RestoreService {
	return &RestoreService{restore: restore}
}

func (s *RestoreService) ListSnapshots(ctx context.Context, profileID, targetID string) ([]domain.SnapshotInfo, error) {
	return s.snapshotFlight.Do(ctx, profileID+":"+targetID, func(callCtx context.Context) ([]domain.SnapshotInfo, error) {
		return s.restore.ListSnapshots(callCtx, profileID, targetID)
	})
}

func (s *RestoreService) ListFiles(ctx context.Context, profileID, targetID, snapshotID string) ([]domain.FileEntry, error) {
	return s.restore.ListFiles(ctx, profileID, targetID, snapshotID)
}

func (s *RestoreService) DiffSnapshots(ctx context.Context, profileID, targetID, fromID, toID string) ([]domain.DiffEntry, error) {
	return s.restore.DiffSnapshots(ctx, profileID, targetID, fromID, toID)
}

func (s *RestoreService) RestoreFiles(ctx context.Context, profileID, targetID, snapshotID, destDir string, includePaths []string, overwrite bool) (string, error) {
	return s.restore.RestoreFiles(ctx, profileID, targetID, snapshotID, destDir, includePaths, overwrite)
}

func (s *RestoreService) MountSnapshot(ctx context.Context, profileID, targetID string) (domain.ActiveMount, error) {
	return s.restore.MountSnapshot(ctx, profileID, targetID)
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
	healthFlight     resilience.FlightGroup[domain.EnvHealth]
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
	}
}

func (s *SystemService) HealthCheck(ctx context.Context) (domain.EnvHealth, error) {
	return s.healthFlight.Do(ctx, "health", func(callCtx context.Context) (domain.EnvHealth, error) {
		cfg, err := s.configStore.Load(callCtx)
		if err != nil {
			return domain.EnvHealth{}, err
		}
		return s.envChecker.Check(callCtx, cfg, s.appVersion), nil
	})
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
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "binaries",
			"reason": "modifying executable binary paths via IPC is not permitted",
		})
	}
	cfg.Binaries = current.Binaries
	cfg.Profiles = current.Profiles
	if err := config.ValidateConfig(cfg, s.registry); err != nil {
		return err
	}
	return s.configStore.Save(ctx, cfg)
}

func (s *SystemService) GetRecoverySheet(ctx context.Context, profileID, targetID string) (domain.RecoverySheet, error) {
	return s.migration.BuildRecoverySheet(ctx, profileID, targetID)
}

func (s *SystemService) ExportDiagnosticZip(ctx context.Context, outPath string, anonymizePaths bool) error {
	resolvedOut, err := validateDiagnosticZipPath(outPath, s.configStore.ConfigPath(), s.dataDir)
	if err != nil {
		return err
	}
	return s.diagnostics.ExportDiagnosticZIP(ctx, resolvedOut, anonymizePaths)
}

func validateDiagnosticZipPath(rawPath, configPath, dataDir string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "out_path",
			"reason": "diagnostic output path must be an absolute .zip path",
		})
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "out_path",
				"reason": "diagnostic output path contains control characters",
			})
		}
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "out_path",
				"reason": "failed to resolve home directory",
			})
		}
		if trimmed == "~" {
			trimmed = home
		} else {
			trimmed = filepath.Join(home, trimmed[2:])
		}
	}
	if !filepath.IsAbs(trimmed) {
		return "", domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "out_path",
			"reason": "diagnostic output path must be an absolute .zip path",
		})
	}
	cleaned := filepath.Clean(trimmed)
	if !strings.EqualFold(filepath.Ext(cleaned), ".zip") {
		return "", domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "out_path",
			"reason": "diagnostic output file must have .zip extension",
		})
	}
	if info, err := os.Lstat(cleaned); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", domain.NewCodedError(domain.ErrCodeIO, map[string]any{
			"detail": "refusing to overwrite symbolic link",
		})
	}
	resolvedOut := resolveDiagPathPrefix(cleaned)
	for _, protected := range []string{dirIfNonEmpty(configPath), dataDir} {
		if protected == "" {
			continue
		}
		resolvedProtected := resolveDiagPathPrefix(protected)
		if isWithinDir(resolvedProtected, resolvedOut) {
			return "", domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "out_path",
				"reason": "refusing to write diagnostic archive inside application config or data directory",
			})
		}
	}
	return resolvedOut, nil
}

func dirIfNonEmpty(filePath string) string {
	if strings.TrimSpace(filePath) == "" {
		return ""
	}
	return filepath.Dir(filePath)
}

func resolveDiagPathPrefix(p string) string {
	cleaned := filepath.Clean(p)
	cur := cleaned
	suffix := make([]string, 0)
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

func isWithinDir(dir, candidate string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		dir = strings.ToLower(dir)
		candidate = strings.ToLower(candidate)
	}
	rel, err := filepath.Rel(dir, candidate)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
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

func (s *SystemService) StartGDriveOAuth(ctx context.Context, remoteName, clientID, clientSecret string) error {
	cfg, err := s.configStore.Load(ctx)
	if err != nil {
		return err
	}
	token, err := engine.StartGDriveOAuth(ctx, cfg.Binaries.RclonePath, s.rcloneConfigPath, clientID, clientSecret)
	if err != nil {
		return err
	}
	if strings.TrimSpace(remoteName) == "" {
		remoteName = "kura-gdrive"
	}
	return engine.WriteGDriveRemote(s.rcloneConfigPath, remoteName, token, clientID, clientSecret)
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
