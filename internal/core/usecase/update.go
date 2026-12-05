package usecase

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

// ActiveGuardProvider reports active backup jobs and FUSE mounts that block in-place upgrades.
type ActiveGuardProvider interface {
	ActiveJobCount() int
	ActiveMountCount() int
}

// UpdateUseCase handles 24h-cached update checks, version skipping, guarded verified upgrades, and post-upgrade sync.
type UpdateUseCase struct {
	configStore port.ConfigStore
	history     port.HistoryStore
	source      port.ReleaseSource
	installer   port.AppInstaller
	scheduler   port.Scheduler
	events      port.EventSink
	guards      ActiveGuardProvider
	appVersion  string
	binaryPath  string
	nowFn       func() time.Time
}

// NewUpdateUseCase creates an UpdateUseCase.
func NewUpdateUseCase(
	configStore port.ConfigStore,
	history port.HistoryStore,
	source port.ReleaseSource,
	installer port.AppInstaller,
	scheduler port.Scheduler,
	events port.EventSink,
	guards ActiveGuardProvider,
	appVersion string,
	binaryPath string,
) *UpdateUseCase {
	return &UpdateUseCase{
		configStore: configStore,
		history:     history,
		source:      source,
		installer:   installer,
		scheduler:   scheduler,
		events:      events,
		guards:      guards,
		appVersion:  appVersion,
		binaryPath:  binaryPath,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

// GetStatus returns current update status using the 24h SQLite cache without forcing a network request.
func (u *UpdateUseCase) GetStatus(ctx context.Context) (domain.UpdateStatus, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.UpdateStatus{}, err
	}
	status := domain.UpdateStatus{
		CurrentVersion: u.appVersion,
		CheckEnabled:   cfg.Updates.CheckEnabled,
	}
	if u.installer != nil {
		status.InstallMode = u.installer.Mode()
	}

	if u.history != nil {
		cached, err := u.history.GetUpdateCache(ctx)
		if err == nil && cached != nil {
			checked := cached.CheckedAt
			status.CheckedAt = &checked
			rel := domain.ReleaseInfo{
				Version:      cached.LatestVersion,
				ReleaseURL:   cached.ReleaseURL,
				ReleaseNotes: cached.ReleaseNotes,
				Assets:       cached.Assets,
			}
			status.Release = &rel
			status.Skipped = cfg.Updates.SkippedVersion != "" && normalizeVersion(cfg.Updates.SkippedVersion) == normalizeVersion(cached.LatestVersion)
			status.Available = isNewerVersion(cached.LatestVersion, u.appVersion) && !status.Skipped
		}
	}
	return status, nil
}

// CheckUpdate checks for newer releases (respecting 24h cache unless force == true).
func (u *UpdateUseCase) CheckUpdate(ctx context.Context, force bool) (domain.UpdateStatus, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.UpdateStatus{}, err
	}
	if !force && !cfg.Updates.CheckEnabled {
		return u.GetStatus(ctx)
	}

	ttlHours := cfg.Updates.CheckIntervalHours
	if ttlHours <= 0 {
		ttlHours = 24
	}
	ttl := time.Duration(ttlHours) * time.Hour

	if !force && u.history != nil {
		if cached, err := u.history.GetUpdateCache(ctx); err == nil && cached != nil {
			if u.nowFn().Sub(cached.CheckedAt) < ttl {
				return u.GetStatus(ctx)
			}
		}
	}

	if u.source == nil {
		return u.GetStatus(ctx)
	}

	rel, err := u.source.Latest(ctx)
	if err != nil {
		if !force {
			// Graceful degradation: offline or open circuit breaker falls back to cached status on startup.
			return u.GetStatus(ctx)
		}
		return domain.UpdateStatus{}, err
	}

	now := u.nowFn()
	if u.history != nil {
		_ = u.history.SetUpdateCache(ctx, domain.UpdateCacheRecord{
			LatestVersion: rel.Version,
			ReleaseURL:    rel.ReleaseURL,
			ReleaseNotes:  rel.ReleaseNotes,
			Assets:        rel.Assets,
			CheckedAt:     now,
		})
	}

	status, err := u.GetStatus(ctx)
	if err != nil {
		return domain.UpdateStatus{}, err
	}
	if status.Available && u.events != nil {
		u.events.EmitUpdateAvailable(rel)
	}
	return status, nil
}

// SkipVersion persists a version to ignore in update notifications.
func (u *UpdateUseCase) SkipVersion(ctx context.Context, version string) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	cfg.Updates.SkippedVersion = version
	return u.configStore.Save(ctx, cfg)
}

// DisableChecks turns off automatic startup update checks.
func (u *UpdateUseCase) DisableChecks(ctx context.Context) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	cfg.Updates.CheckEnabled = false
	return u.configStore.Save(ctx, cfg)
}

// ApplyUpgrade enforces active job/mount guards, downloads + verifies the artifact, and applies the upgrade.
func (u *UpdateUseCase) ApplyUpgrade(ctx context.Context) error {
	if u.guards != nil {
		if u.guards.ActiveJobCount() > 0 {
			return domain.NewCodedError(domain.ErrCodeUpgradeBlockedJob, nil)
		}
		if u.guards.ActiveMountCount() > 0 {
			return domain.NewCodedError(domain.ErrCodeUpgradeBlockedMount, nil)
		}
	}

	status, err := u.GetStatus(ctx)
	if err != nil {
		return err
	}
	if status.Release == nil || !isNewerVersion(status.Release.Version, u.appVersion) {
		return domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
	}
	if u.source == nil || u.installer == nil {
		return domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
	}

	tmpDir, err := os.MkdirTemp("", "kura-upgrade-*")
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	dstPath := filepath.Join(tmpDir, "kura-package")

	if err := u.source.DownloadVerified(ctx, *status.Release, dstPath, func(downloaded, total int64) {
		if u.events != nil {
			pct := 0.0
			if total > 0 {
				pct = float64(downloaded) / float64(total) * 100
			}
			u.events.EmitUpdateProgress(domain.UpdateProgress{
				Stage:      "downloading",
				Percent:    pct,
				Downloaded: downloaded,
				Total:      total,
			})
		}
	}); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}

	if u.events != nil {
		u.events.EmitUpdateProgress(domain.UpdateProgress{Stage: "installing", Percent: 100})
	}
	return u.installer.ApplyAndRestart(ctx, dstPath)
}

// RunPostUpgradeHook resynchronizes OS scheduler timers once after an application version change.
func (u *UpdateUseCase) RunPostUpgradeHook(ctx context.Context) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	if normalizeVersion(cfg.General.LastSyncedAppVersion) == normalizeVersion(u.appVersion) {
		return nil
	}
	if u.scheduler != nil {
		if err := u.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, u.binaryPath)); err != nil {
			return err
		}
	}
	cfg.General.LastSyncedAppVersion = u.appVersion
	return u.configStore.Save(ctx, cfg)
}

func normalizeVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

func isNewerVersion(candidate, current string) bool {
	cParts := parseSemver(candidate)
	curParts := parseSemver(current)
	for i := range 3 {
		if cParts[i] != curParts[i] {
			return cParts[i] > curParts[i]
		}
	}
	return false
}

func parseSemver(v string) [3]int {
	v = normalizeVersion(v)
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}
