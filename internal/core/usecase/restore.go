package usecase

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

type trackedMount struct {
	info    domain.ActiveMount
	unmount func() error
}

// RestoreUseCase handles snapshot browsing, diffing, non-destructive restores, and tracked FUSE mounts.
type RestoreUseCase struct {
	configStore port.ConfigStore
	history     port.HistoryStore
	registry    port.DestinationRegistry
	engine      port.SnapshotEngine
	events      port.EventSink
	binaryPath  string
	mountRoot   string
	nowFn       func() time.Time

	mu     sync.Mutex
	mounts map[string]trackedMount
}

// NewRestoreUseCase creates a RestoreUseCase.
func NewRestoreUseCase(
	configStore port.ConfigStore,
	history port.HistoryStore,
	registry port.DestinationRegistry,
	engine port.SnapshotEngine,
	events port.EventSink,
	binaryPath string,
	mountRoot string,
) *RestoreUseCase {
	if binaryPath == "" {
		binaryPath = "kura"
	}
	if mountRoot == "" {
		mountRoot = filepath.Join(os.TempDir(), fmt.Sprintf("kura-mounts-%d", os.Getuid()))
	}
	return &RestoreUseCase{
		configStore: configStore,
		history:     history,
		registry:    registry,
		engine:      engine,
		events:      events,
		binaryPath:  binaryPath,
		mountRoot:   mountRoot,
		nowFn:       func() time.Time { return time.Now().UTC() },
		mounts:      make(map[string]trackedMount),
	}
}

func (u *RestoreUseCase) resolveTargetRepo(ctx context.Context, profileID, targetID string) (domain.TargetConfig, port.RepoSpec, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.TargetConfig{}, port.RepoSpec{}, err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return domain.TargetConfig{}, port.RepoSpec{}, err
	}
	target, err := config.ResolveTarget(profile, targetID)
	if err != nil {
		return domain.TargetConfig{}, port.RepoSpec{}, err
	}
	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.TargetConfig{}, port.RepoSpec{}, domain.NewCodedError(domain.ErrCodeProviderNotFound, map[string]any{"type": target.Type})
	}
	spec, err := provider.ResolveRepo(ctx, target)
	return target, spec, err
}

func (u *RestoreUseCase) passwordCmd(key string) []string {
	return []string{u.binaryPath, "password-helper", "--key", key}
}

// ListSnapshots lists snapshots for a profile target.
func (u *RestoreUseCase) ListSnapshots(ctx context.Context, profileID, targetID string) ([]domain.SnapshotInfo, error) {
	target, spec, err := u.resolveTargetRepo(ctx, profileID, targetID)
	if err != nil {
		return nil, err
	}
	return u.engine.Snapshots(ctx, spec, u.passwordCmd(target.PasswordKeyringKey), []string{"profile:" + profileID})
}

// ListFiles lists files inside a snapshot for tree browsing.
func (u *RestoreUseCase) ListFiles(ctx context.Context, profileID, targetID, snapshotID string) ([]domain.FileEntry, error) {
	target, spec, err := u.resolveTargetRepo(ctx, profileID, targetID)
	if err != nil {
		return nil, err
	}
	return u.engine.ListFiles(ctx, spec, u.passwordCmd(target.PasswordKeyringKey), snapshotID)
}

// DiffSnapshots compares two snapshots and returns added, modified, and removed entries.
func (u *RestoreUseCase) DiffSnapshots(ctx context.Context, profileID, targetID, fromID, toID string) ([]domain.DiffEntry, error) {
	target, spec, err := u.resolveTargetRepo(ctx, profileID, targetID)
	if err != nil {
		return nil, err
	}
	return u.engine.Diff(ctx, spec, u.passwordCmd(target.PasswordKeyringKey), fromID, toID)
}

// RestoreFiles restores selected items non-destructively by default (into an atomic 0700 restored_<timestamp>-* dir).
func (u *RestoreUseCase) RestoreFiles(
	ctx context.Context,
	profileID, targetID, snapshotID, destDir string,
	includePaths []string,
	overwrite bool,
) (string, error) {
	target, spec, err := u.resolveTargetRepo(ctx, profileID, targetID)
	if err != nil {
		return "", err
	}

	safeDest, err := domain.ParseSafeRestoreDir(destDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(safeDest.String(), 0o700); err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}

	now := u.nowFn()
	actualDest := safeDest.String()
	if !overwrite {
		prefix := fmt.Sprintf("restored_%s-", now.Format("20060102_150405"))
		created, err := os.MkdirTemp(safeDest.String(), prefix)
		if err != nil {
			return "", domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
		}
		if err := os.Chmod(created, 0o700); err != nil {
			_ = os.Remove(created)
			return "", domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
		}
		actualDest = created
	}

	rec := domain.RunRecord{
		ID:            fmt.Sprintf("restore-%s-%s-%d", profileID, targetID, now.UnixNano()),
		ProfileID:     profileID,
		TargetID:      targetID,
		Operation:     domain.RunOpRestore,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusRunning,
		StartedAt:     now,
		SnapshotID:    snapshotID,
	}

	err = u.engine.Restore(ctx, spec, domain.RestoreRequest{
		PasswordCmd: u.passwordCmd(target.PasswordKeyringKey),
		SnapshotID:  snapshotID,
		TargetDir:   actualDest,
		Include:     includePaths,
		Overwrite:   overwrite,
	}, nil)

	finished := u.nowFn()
	rec.FinishedAt = &finished
	if err != nil {
		rec.Status = domain.RunStatusFailed
		rec.ErrorCode = domain.ErrorCode(err)
		rec.DetailLog = err.Error()
	} else {
		rec.Status = domain.RunStatusSuccess
	}
	if u.history != nil {
		_ = u.history.RecordRun(ctx, rec)
	}
	return actualDest, err
}

// MountSnapshot mounts a repository via FUSE and tracks it for clean shutdown unmount.
func (u *RestoreUseCase) MountSnapshot(ctx context.Context, profileID, targetID string) (domain.ActiveMount, error) {
	pID, err := domain.ParseProfileID(profileID)
	if err != nil {
		return domain.ActiveMount{}, err
	}
	tID, err := domain.ParseTargetID(targetID)
	if err != nil {
		return domain.ActiveMount{}, err
	}
	target, spec, err := u.resolveTargetRepo(ctx, pID.String(), tID.String())
	if err != nil {
		return domain.ActiveMount{}, err
	}

	if err := os.MkdirAll(u.mountRoot, 0o700); err != nil {
		return domain.ActiveMount{}, domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	rootInfo, lerr := os.Lstat(u.mountRoot)
	if lerr != nil || rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return domain.ActiveMount{}, domain.NewCodedError(domain.ErrCodeIO, map[string]any{"detail": "mount root is not a secure directory"})
	}
	if oerr := verifyMountRootOwnership(rootInfo); oerr != nil {
		return domain.ActiveMount{}, domain.WrapCodedError(domain.ErrCodeIO, oerr, map[string]any{"detail": oerr.Error()})
	}

	now := u.nowFn()
	mountID := fmt.Sprintf("mount-%s-%s-%d", pID.String(), tID.String(), now.UnixNano())
	mountDir, err := os.MkdirTemp(u.mountRoot, "mount-*")
	if err != nil {
		return domain.ActiveMount{}, domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	if err := os.Chmod(mountDir, 0o700); err != nil {
		_ = os.Remove(mountDir)
		return domain.ActiveMount{}, domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}

	unmountFn, err := u.engine.Mount(ctx, spec, u.passwordCmd(target.PasswordKeyringKey), mountDir)
	if err != nil {
		_ = os.Remove(mountDir)
		return domain.ActiveMount{}, err
	}

	info := domain.ActiveMount{
		ID:        mountID,
		ProfileID: pID.String(),
		TargetID:  tID.String(),
		MountDir:  mountDir,
		MountedAt: now,
	}
	u.mu.Lock()
	u.mounts[mountID] = trackedMount{info: info, unmount: unmountFn}
	u.mu.Unlock()
	u.emitMounts()
	return info, nil
}

// UnmountSnapshot unmounts a single tracked FUSE mount by ID.
func (u *RestoreUseCase) UnmountSnapshot(mountID string) error {
	u.mu.Lock()
	tm, ok := u.mounts[mountID]
	if ok {
		delete(u.mounts, mountID)
	}
	u.mu.Unlock()
	if !ok {
		return nil
	}
	err := tm.unmount()
	if err == nil {
		_ = os.Remove(tm.info.MountDir)
	}
	u.emitMounts()
	return err
}

// UnmountAll forcibly unmounts all active FUSE mounts (used on shutdown and SIGINT/SIGTERM).
func (u *RestoreUseCase) UnmountAll() error {
	u.mu.Lock()
	all := make([]trackedMount, 0, len(u.mounts))
	for _, tm := range u.mounts {
		all = append(all, tm)
	}
	u.mounts = make(map[string]trackedMount)
	u.mu.Unlock()

	var firstErr error
	for _, tm := range all {
		if err := tm.unmount(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		_ = os.Remove(tm.info.MountDir)
	}
	u.emitMounts()
	return firstErr
}

// ListActiveMounts returns all currently mounted FUSE snapshots.
func (u *RestoreUseCase) ListActiveMounts() []domain.ActiveMount {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]domain.ActiveMount, 0, len(u.mounts))
	for _, tm := range u.mounts {
		out = append(out, tm.info)
	}
	slices.SortFunc(out, func(a, b domain.ActiveMount) int {
		if a.MountedAt.Before(b.MountedAt) {
			return -1
		}
		if a.MountedAt.After(b.MountedAt) {
			return 1
		}
		return 0
	})
	return out
}

func (u *RestoreUseCase) emitMounts() {
	if u.events != nil {
		u.events.EmitMountChanged(u.ListActiveMounts())
	}
}
