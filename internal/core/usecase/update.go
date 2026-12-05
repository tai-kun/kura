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

// UpdateUseCase manages non-intrusive update checks (24h SQLite cache), verified downloads, and safe self-upgrades.
type UpdateUseCase struct {
	configStore    port.ConfigStore
	history        port.HistoryStore
	releaseSource  port.ReleaseSource
	installer      port.AppInstaller
	scheduler      port.Scheduler
	events         port.EventSink
	activeJobsFn   func() int
	activeMountsFn func() int
	currentVersion string
	binaryPath     string
	nowFn          func() time.Time
}

// UpdateDeps groups dependencies injected into UpdateUseCase.
type UpdateDeps struct {
	ConfigStore    port.ConfigStore
	History        port.HistoryStore
	ReleaseSource  port.ReleaseSource
	Installer      port.AppInstaller
	Scheduler      port.Scheduler
	Events         port.EventSink
	ActiveJobsFn   func() int
	ActiveMountsFn func() int
	CurrentVersion string
	BinaryPath     string
}

// NewUpdateUseCase creates an UpdateUseCase.
func NewUpdateUseCase(deps UpdateDeps) *UpdateUseCase {
	return &UpdateUseCase{
		configStore:    deps.ConfigStore,
		history:        deps.History,
		releaseSource:  deps.ReleaseSource,
		installer:      deps.Installer,
		scheduler:      deps.Scheduler,
		events:         deps.Events,
		activeJobsFn:   deps.ActiveJobsFn,
		activeMountsFn: deps.ActiveMountsFn,
		currentVersion: deps.CurrentVersion,
		binaryPath:     deps.BinaryPath,
		nowFn:          func() time.Time { return time.Now().UTC() },
	}
}

// CheckUpdate checks for a newer release using the SQLite 24-hour TTL cache unless force is true.
func (u *UpdateUseCase) CheckUpdate(ctx context.Context, force bool) (domain.UpdateStatus, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.UpdateStatus{}, err
	}

	status := domain.UpdateStatus{
		CurrentVersion: u.currentVersion,
		CheckEnabled:   cfg.Updates.CheckEnabled,
	}
	if u.installer != nil {
		status.InstallMode = u.installer.Mode()
	}
	if !cfg.Updates.CheckEnabled && !force {
		return status, nil
	}

	ttl := time.Duration(cfg.Updates.CheckIntervalHours) * time.Hour
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}

	var rel *domain.ReleaseInfo
	if !force && u.history != nil {
		if cached, err := u.history.GetUpdateCache(ctx); err == nil && cached != nil {
			if u.nowFn().Sub(cached.CheckedAt) < ttl {
				rel = &domain.ReleaseInfo{
					Version:      cached.LatestVersion,
					ReleaseURL:   cached.ReleaseURL,
					ReleaseNotes: cached.ReleaseNotes,
					Assets:       cached.Assets,
				}
				checkedAt := cached.CheckedAt
				status.CheckedAt = &checkedAt
			}
		}
	}

	if rel == nil && u.releaseSource != nil {
		fetched, err := u.releaseSource.Latest(ctx)
		if err != nil {
			return status, err
		}
		now := u.nowFn()
		rel = &fetched
		status.CheckedAt = &now
		if u.history != nil {
			_ = u.history.SetUpdateCache(ctx, domain.UpdateCacheRecord{
				LatestVersion: fetched.Version,
				ReleaseURL:    fetched.ReleaseURL,
				ReleaseNotes:  fetched.ReleaseNotes,
				Assets:        fetched.Assets,
				CheckedAt:     now,
			})
		}
	}

	if rel != nil {
		status.Release = rel
		isNewer := compareSemver(rel.Version, u.currentVersion) > 0
		isSkipped := cfg.Updates.SkippedVersion != "" && normalizeVersion(cfg.Updates.SkippedVersion) == normalizeVersion(rel.Version)
		status.Skipped = isSkipped
		status.Available = isNewer && !isSkipped
		if status.Available && u.events != nil {
			u.events.EmitUpdateAvailable(*rel)
		}
	}

	return status, nil
}

// SkipVersion records a release version to suppress status-bar badges for it.
func (u *UpdateUseCase) SkipVersion(ctx context.Context, version string) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	cfg.Updates.SkippedVersion = version
	return u.configStore.Save(ctx, cfg)
}

// DisableUpdateChecks permanently disables background GUI startup update checks.
func (u *UpdateUseCase) DisableUpdateChecks(ctx context.Context) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	cfg.Updates.CheckEnabled = false
	return u.configStore.Save(ctx, cfg)
}

// ApplyUpgrade verifies active job/mount guards, downloads a dual-verified artifact, and applies it.
func (u *UpdateUseCase) ApplyUpgrade(ctx context.Context) error {
	if u.activeJobsFn != nil && u.activeJobsFn() > 0 {
		return domain.NewCodedError(domain.ErrCodeUpgradeBlockedJob, nil)
	}
	if u.activeMountsFn != nil && u.activeMountsFn() > 0 {
		return domain.NewCodedError(domain.ErrCodeUpgradeBlockedMount, nil)
	}

	status, err := u.CheckUpdate(ctx, false)
	if err != nil {
		return err
	}
	if status.Release == nil || compareSemver(status.Release.Version, u.currentVersion) <= 0 {
		return domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
	}

	tmpDir, err := os.MkdirTemp("", "kura-upgrade-*")
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	dstPath := filepath.Join(tmpDir, "package.bin")

	if u.events != nil {
		u.events.EmitUpdateProgress(domain.UpdateProgress{Stage: "downloading", Percent: 0})
	}
	err = u.releaseSource.DownloadVerified(ctx, *status.Release, dstPath, func(downloaded, total int64) {
		if u.events != nil {
			var pct float64
			if total > 0 {
				pct = float64(downloaded) / float64(total)
			}
			u.events.EmitUpdateProgress(domain.UpdateProgress{
				Stage:      "downloading",
				Percent:    pct,
				Downloaded: downloaded,
				Total:      total,
			})
		}
	})
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}

	if u.events != nil {
		u.events.EmitUpdateProgress(domain.UpdateProgress{Stage: "installing", Percent: 1})
	}
	return u.installer.ApplyAndRestart(ctx, dstPath)
}

// RunPostUpgradeHook synchronizes OS scheduler entries on first launch after an app version change.
func (u *UpdateUseCase) RunPostUpgradeHook(ctx context.Context) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	if cfg.General.LastSyncedAppVersion == u.currentVersion {
		return nil
	}
	if u.scheduler != nil {
		if err := u.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, u.binaryPath)); err != nil {
			return err
		}
	}
	cfg.General.LastSyncedAppVersion = u.currentVersion
	return u.configStore.Save(ctx, cfg)
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	if idx := strings.IndexAny(v, "-+"); idx > 0 {
		v = v[:idx]
	}
	return v
}

func compareSemver(a, b string) int {
	pa := strings.Split(normalizeVersion(a), ".")
	pb := strings.Split(normalizeVersion(b), ".")
	maxLen := max(len(pa), len(pb))
	for i := range maxLen {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va > vb {
			return 1
		}
		if va < vb {
			return -1
		}
	}
	return 0
}
