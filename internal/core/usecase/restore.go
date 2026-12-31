package usecase

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/resilience"
)

type trackedMount struct {
	info       domain.ActiveMount
	unmount    func() error
	unmounting bool
}

// RestoreUseCase handles snapshot browsing, diffing, non-destructive restores, and tracked FUSE mounts.
type RestoreUseCase struct {
	configStore port.ConfigStore
	history     port.HistoryStore
	registry    port.DestinationRegistry
	engine      port.SnapshotEngine
	mirror      port.RepoMirror
	events      port.EventSink
	binaryPath  string
	mountRoot   string
	nowFn       func() time.Time
	breakers    *resilience.KeyedBreakers
	restoreIdem *resilience.IdempotencyGuard[string]

	mountSeq atomic.Uint64

	mu     *resilience.OrderedMutex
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
		breakers:    resilience.NewKeyedBreakers(3, 60*time.Second),
		restoreIdem: resilience.NewIdempotencyGuard[string](256),
		mu:          resilience.NewOrderedMutex(resilience.RankMount, "restore.mounts"),
		mounts:      make(map[string]trackedMount),
	}
}

// SetMirror injects the rclone mirror engine used for disaster-recovery pulls from remote mirrors.
func (u *RestoreUseCase) SetMirror(mirror port.RepoMirror) {
	u.mirror = mirror
}

// PullFromMirror downloads the encrypted restic repository from a remote mirror (e.g., gdrive) into a local directory.
func (u *RestoreUseCase) PullFromMirror(ctx context.Context, profileID, targetID, destLocalDir string) (port.MirrorSyncResult, error) {
	if u.mirror == nil {
		return port.MirrorSyncResult{}, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": "rclone mirror engine is not configured"})
	}
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return port.MirrorSyncResult{}, err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return port.MirrorSyncResult{}, err
	}

	var mirrorTarget domain.TargetConfig
	if strings.TrimSpace(targetID) != "" {
		t, resolveErr := config.ResolveTarget(profile, targetID)
		if resolveErr != nil {
			return port.MirrorSyncResult{}, resolveErr
		}
		mirrorTarget = t
	} else {
		found := false
		for _, t := range profile.Targets {
			if t.Type == "gdrive" {
				mirrorTarget = t
				found = true
				break
			}
		}
		if !found {
			return port.MirrorSyncResult{}, domain.NewCodedError(domain.ErrCodeTargetNotFound, map[string]any{"target_id": "gdrive"})
		}
	}

	localDir := strings.TrimSpace(destLocalDir)
	if localDir == "" {
		primary, ok := config.FindPrimaryTarget(profile)
		if !ok {
			return port.MirrorSyncResult{}, domain.InvalidField("dest_dir", "local destination folder is required")
		}
		if rawPath, ok := primary.Options["repo_path"].(string); ok {
			localDir = strings.TrimSpace(rawPath)
		}
		if localDir == "" {
			return port.MirrorSyncResult{}, domain.InvalidField("dest_dir", "local destination folder is required")
		}
	}

	safeDir, err := domain.ParseSafeRestoreDir(localDir)
	if err != nil {
		return port.MirrorSyncResult{}, err
	}
	localDir = safeDir.String()

	provider, ok := u.registry.Get(mirrorTarget.Type)
	if !ok {
		return port.MirrorSyncResult{}, domain.ProviderNotFoundError(mirrorTarget.Type)
	}
	if err := provider.Preflight(ctx, mirrorTarget); err != nil {
		return port.MirrorSyncResult{}, err
	}
	remoteSpec, err := provider.ResolveRepo(ctx, mirrorTarget)
	if err != nil {
		return port.MirrorSyncResult{}, err
	}

	startedAt := u.nowFn()
	rec := domain.RunRecord{
		ID:            fmt.Sprintf("pull-%s-%s-%d", profileID, mirrorTarget.ID, startedAt.UnixNano()),
		ProfileID:     profileID,
		TargetID:      mirrorTarget.ID,
		Operation:     domain.RunOpPull,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusRunning,
		StartedAt:     startedAt,
	}

	var res port.MirrorSyncResult
	err = u.executeWithBreaker(remoteSpec, func() error {
		var pullErr error
		res, pullErr = u.mirror.PullFromRemote(ctx, port.MirrorPullRequest{
			RemoteSpec:     remoteSpec,
			LocalRepoPath:  localDir,
			UploadLimitKiB: mirrorTarget.Recovery.UploadLimitKiB,
		}, nil)
		return pullErr
	})
	finishedAt := u.nowFn()
	rec.FinishedAt = &finishedAt
	applyMirrorSyncResult(&rec, res)
	if res.DetailLog != "" {
		rec.DetailLog = domain.NormalizeJSONL(res.DetailLog, domain.LogSourceRclone, domain.LogLevelInfo, finishedAt)
	}
	if err != nil {
		rec.Status = domain.RunStatusFailed
		rec.ErrorCode = domain.ErrorCode(err)
		if rec.ErrorCode == "" {
			rec.ErrorCode = domain.ErrCodeEngineFailed
		}
		rec.ErrorParams = domain.RedactErrorParams(domain.ErrorParams(err))
		if errMsg := domain.RedactSecrets(formatRunErrorDetail(err)); errMsg != "" && !domain.DetailLogContainsMessage(rec.DetailLog, errMsg) {
			appendDetailLogEntry(&rec, domain.JSONLogEntry{
				Time:      finishedAt.UTC().Format(time.RFC3339Nano),
				Level:     domain.LogLevelError,
				Source:    domain.LogSourceKura,
				Event:     "run_error",
				ErrorCode: rec.ErrorCode,
				Msg:       errMsg,
			})
		}
	} else {
		rec.Status = domain.RunStatusSuccess
	}
	if rec.DetailLog != "" {
		rec.DetailLog = domain.RedactJSONL(rec.DetailLog, domain.RedactSecrets)
	}
	if u.history != nil {
		histCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), historyRecordTimeout)
		_ = u.history.RecordRun(histCtx, rec)
		cancel()
	}
	return res, err
}

// SetBaseContext binds an application lifecycle context to idempotent restore executions.
func (u *RestoreUseCase) SetBaseContext(ctx context.Context) {
	u.restoreIdem.SetBaseContext(ctx)
}

// OrderedLocks returns all production OrderedMutex locks owned by RestoreUseCase in ascending rank order.
func (u *RestoreUseCase) OrderedLocks() []*resilience.OrderedMutex {
	return []*resilience.OrderedMutex{
		u.restoreIdem.OrderedLock(),
		u.mu,
		u.breakers.OrderedLock(),
	}
}

func (u *RestoreUseCase) executeWithBreaker(spec port.RepoSpec, fn func() error) error {
	breaker := u.breakers.Get(spec.URI)
	err := breaker.ExecuteClassified(fn, func(callErr error) bool {
		return callErr != nil && !errors.Is(callErr, context.Canceled) && domain.ErrorCode(callErr) != domain.ErrCodeCanceled
	})
	if errors.Is(err, resilience.ErrCircuitOpen) {
		return domain.WrapCodedError(domain.ErrCodeCircuitOpen, err, map[string]any{"repo": spec.URI})
	}
	return err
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
		return domain.TargetConfig{}, port.RepoSpec{}, domain.ProviderNotFoundError(target.Type)
	}
	if err := provider.Preflight(ctx, target); err != nil {
		return domain.TargetConfig{}, port.RepoSpec{}, err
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
	var out []domain.SnapshotInfo
	err = u.executeWithBreaker(spec, func() error {
		var callErr error
		out, callErr = u.engine.Snapshots(ctx, spec, u.passwordCmd(target.PasswordKeyringKey), []string{"profile:" + profileID})
		return callErr
	})
	if out == nil {
		out = []domain.SnapshotInfo{}
	}
	return out, err
}

// ListFiles lists files inside a snapshot for tree browsing.
func (u *RestoreUseCase) ListFiles(ctx context.Context, profileID, targetID, snapshotID string) ([]domain.FileEntry, error) {
	target, spec, err := u.resolveTargetRepo(ctx, profileID, targetID)
	if err != nil {
		return nil, err
	}
	var out []domain.FileEntry
	err = u.executeWithBreaker(spec, func() error {
		var callErr error
		out, callErr = u.engine.ListFiles(ctx, spec, u.passwordCmd(target.PasswordKeyringKey), snapshotID)
		return callErr
	})
	if out == nil {
		out = []domain.FileEntry{}
	}
	return out, err
}

// DiffSnapshots compares two snapshots and returns added, modified, and removed entries.
func (u *RestoreUseCase) DiffSnapshots(ctx context.Context, profileID, targetID, fromID, toID string) ([]domain.DiffEntry, error) {
	target, spec, err := u.resolveTargetRepo(ctx, profileID, targetID)
	if err != nil {
		return nil, err
	}
	var out []domain.DiffEntry
	err = u.executeWithBreaker(spec, func() error {
		var callErr error
		out, callErr = u.engine.Diff(ctx, spec, u.passwordCmd(target.PasswordKeyringKey), fromID, toID)
		return callErr
	})
	if out == nil {
		out = []domain.DiffEntry{}
	}
	return out, err
}

// RestoreFilesWithKey guarantees idempotency for restore operations sharing the same non-empty key.
func (u *RestoreUseCase) RestoreFilesWithKey(
	ctx context.Context,
	profileID, targetID, snapshotID, destDir string,
	includePaths []string,
	overwrite bool,
	idempotencyKey string,
) (string, error) {
	if idempotencyKey == "" {
		return u.RestoreFiles(ctx, profileID, targetID, snapshotID, destDir, includePaths, overwrite)
	}
	key, err := domain.ParseIdempotencyKey(idempotencyKey)
	if err != nil {
		return "", err
	}
	sortedIncludes := slices.Clone(includePaths)
	slices.Sort(sortedIncludes)
	scopedKey := strings.Join([]string{
		profileID,
		targetID,
		snapshotID,
		destDir,
		strconv.FormatBool(overwrite),
		strings.Join(sortedIncludes, "\x01"),
		key.String(),
	}, "\x00")
	return u.restoreIdem.Do(ctx, scopedKey, func(callCtx context.Context) (string, error) {
		return u.RestoreFiles(callCtx, profileID, targetID, snapshotID, destDir, includePaths, overwrite)
	})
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
		return "", domain.IOError(err, err.Error())
	}

	now := u.nowFn()
	actualDest := safeDest.String()
	createdDest := ""
	if !overwrite {
		prefix := fmt.Sprintf("restored_%s-", now.Format("20060102_150405"))
		created, err := os.MkdirTemp(safeDest.String(), prefix)
		if err != nil {
			return "", domain.IOError(err, err.Error())
		}
		if err := os.Chmod(created, 0o700); err != nil {
			_ = os.Remove(created)
			return "", domain.IOError(err, err.Error())
		}
		actualDest = created
		createdDest = created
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

	err = u.executeWithBreaker(spec, func() error {
		return u.engine.Restore(ctx, spec, domain.RestoreRequest{
			PasswordCmd: u.passwordCmd(target.PasswordKeyringKey),
			SnapshotID:  snapshotID,
			TargetDir:   actualDest,
			Include:     includePaths,
			Overwrite:   overwrite,
		}, nil)
	})

	finished := u.nowFn()
	rec.FinishedAt = &finished
	if err != nil {
		if createdDest != "" {
			_ = os.RemoveAll(createdDest)
		}
		rec.Status = domain.RunStatusFailed
		rec.ErrorCode = domain.ErrorCode(err)
		if rec.ErrorCode == "" {
			rec.ErrorCode = domain.ErrCodeEngineFailed
		}
		rec.ErrorParams = domain.RedactErrorParams(domain.ErrorParams(err))
		if errMsg := domain.RedactSecrets(formatRunErrorDetail(err)); errMsg != "" {
			appendDetailLogEntry(&rec, domain.JSONLogEntry{
				Time:      finished.UTC().Format(time.RFC3339Nano),
				Level:     domain.LogLevelError,
				Source:    domain.LogSourceKura,
				Event:     "run_error",
				ErrorCode: rec.ErrorCode,
				Msg:       errMsg,
			})
			rec.DetailLog = domain.RedactJSONL(rec.DetailLog, domain.RedactSecrets)
		}
	} else {
		rec.Status = domain.RunStatusSuccess
	}
	if u.history != nil {
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), historyRecordTimeout)
		defer cancel()
		_ = u.history.RecordRun(recordCtx, rec)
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
		return domain.ActiveMount{}, domain.IOError(err, err.Error())
	}
	rootInfo, lerr := os.Lstat(u.mountRoot)
	if lerr != nil || rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return domain.ActiveMount{}, domain.IOError(nil, "mount root is not a secure directory")
	}
	if oerr := verifyMountRootOwnership(rootInfo); oerr != nil {
		return domain.ActiveMount{}, domain.IOError(oerr, oerr.Error())
	}

	now := u.nowFn()
	seq := u.mountSeq.Add(1)
	mountID := fmt.Sprintf("mount-%s-%s-%d-%d", pID.String(), tID.String(), now.UnixNano(), seq)
	mountDir, err := os.MkdirTemp(u.mountRoot, "mount-*")
	if err != nil {
		return domain.ActiveMount{}, domain.IOError(err, err.Error())
	}
	if err := os.Chmod(mountDir, 0o700); err != nil {
		_ = os.Remove(mountDir)
		return domain.ActiveMount{}, domain.IOError(err, err.Error())
	}

	var unmountFn func() error
	err = u.executeWithBreaker(spec, func() error {
		var callErr error
		unmountFn, callErr = u.engine.Mount(ctx, spec, u.passwordCmd(target.PasswordKeyringKey), mountDir)
		return callErr
	})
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
	if !ok || tm.unmounting {
		u.mu.Unlock()
		return nil
	}
	tm.unmounting = true
	u.mounts[mountID] = tm
	u.mu.Unlock()

	if err := tm.unmount(); err != nil {
		u.mu.Lock()
		if cur, exists := u.mounts[mountID]; exists {
			cur.unmounting = false
			u.mounts[mountID] = cur
		}
		u.mu.Unlock()
		return err
	}
	u.mu.Lock()
	_, existed := u.mounts[mountID]
	delete(u.mounts, mountID)
	u.mu.Unlock()
	if existed {
		_ = os.Remove(tm.info.MountDir)
		u.emitMounts()
	}
	return nil
}

// UnmountAll forcibly unmounts all active FUSE mounts (used on shutdown and SIGINT/SIGTERM).
func (u *RestoreUseCase) UnmountAll() error {
	u.mu.Lock()
	all := make([]trackedMount, 0, len(u.mounts))
	for id, tm := range u.mounts {
		if tm.unmounting {
			continue
		}
		tm.unmounting = true
		u.mounts[id] = tm
		all = append(all, tm)
	}
	u.mu.Unlock()

	var firstErr error
	for _, tm := range all {
		if err := tm.unmount(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			u.mu.Lock()
			if cur, exists := u.mounts[tm.info.ID]; exists {
				cur.unmounting = false
				u.mounts[tm.info.ID] = cur
			}
			u.mu.Unlock()
			continue
		}
		u.mu.Lock()
		delete(u.mounts, tm.info.ID)
		u.mu.Unlock()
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
