package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/resilience"
	"github.com/tai-kun/kura/internal/core/scanner"
)

const (
	maxIdempotentEntries         = 256
	progressSinkCapacity         = 64
	progressSendTimeout          = 50 * time.Millisecond
	activeRunFileInterval        = 250 * time.Millisecond
	activeRunsSubdir             = "active-runs"
	reconcileRunningLimit        = 200
	interruptedRunDetailMsg      = "interrupted: previous process terminated unexpectedly before recording completion"
	rateLimitBaseDelay           = 60 * time.Second
	defaultRateLimitMaxRetryTime = 45 * time.Minute
)

//declscope:shared // shared history persistence timeout across usecase workflows
const historyRecordTimeout = 5 * time.Second

// BackupUseCase coordinates backups, dry-runs, auto-unlock, retries, and cancellation.
type BackupUseCase struct {
	configStore  port.ConfigStore
	history      port.HistoryStore
	registry     port.DestinationRegistry
	engine       port.SnapshotEngine
	mirror       port.RepoMirror
	locker       port.ProcessLocker
	inspector    port.ProcessInspector
	notifier     port.Notifier
	translator   port.Translator
	locale       port.LocaleDetector
	events       port.EventSink
	scanner      *scanner.Scanner
	binaryPath   string
	runtimeDir   string
	profileCodec ProfileCodec
	nowFn        func() time.Time
	sleepFn      func(ctx context.Context, d time.Duration) error

	breakers              *resilience.KeyedBreakers
	backupIdem            *resilience.IdempotencyGuard[domain.RunRecord]
	maintIdem             *resilience.IdempotencyGuard[domain.RunRecord]
	maxRetryTime          time.Duration
	rateLimitMaxRetryTime time.Duration

	targetMu      *resilience.OrderedMutex
	activeTargets map[string]struct{}

	runMu      *resilience.OrderedMutex
	activeRuns map[string]*activeRun
	activeWG   sync.WaitGroup
}

type externalActiveRunState struct {
	RunID         string               `json:"runId"`
	ProfileID     string               `json:"profileId"`
	TargetID      string               `json:"targetId"`
	Operation     domain.RunOperation  `json:"operation"`
	TriggerSource domain.TriggerSource `json:"triggerSource"`
	PID           int                  `json:"pid"`
	StartedAt     time.Time            `json:"startedAt"`
	UpdatedAt     time.Time            `json:"updatedAt"`
	Percent       float64              `json:"percent"`
	BytesDone     int64                `json:"bytesDone"`
	BytesTotal    int64                `json:"bytesTotal"`
	CurrentFile   string               `json:"currentFile"`
	SpeedBps      int64                `json:"speedBps"`
}

type activeRun struct {
	cancel   context.CancelFunc
	progress domain.Progress
}

type staleRunReconciler interface {
	MarkRunInterruptedIfRunning(ctx context.Context, rec domain.RunRecord) (bool, error)
}

func profileLockKey(profileID string) string {
	return "profile:" + profileID
}

func targetKeyProfileID(targetKey string) string {
	if profileID, _, ok := strings.Cut(targetKey, ":"); ok && profileID != "" && profileID != "profile" {
		return profileID
	}
	return ""
}

// BackupDeps groups dependencies injected into BackupUseCase.
type BackupDeps struct {
	ConfigStore  port.ConfigStore
	History      port.HistoryStore
	Registry     port.DestinationRegistry
	Engine       port.SnapshotEngine
	Mirror       port.RepoMirror
	Locker       port.ProcessLocker
	Inspector    port.ProcessInspector
	Notifier     port.Notifier
	Translator   port.Translator
	Locale       port.LocaleDetector
	Events       port.EventSink
	Scanner      *scanner.Scanner
	BinaryPath   string
	RuntimeDir   string
	ProfileCodec ProfileCodec
}

// NewBackupUseCase creates a BackupUseCase with injected ports.
func NewBackupUseCase(deps BackupDeps) *BackupUseCase {
	sc := deps.Scanner
	if sc == nil {
		sc = scanner.New()
	}
	bin := deps.BinaryPath
	if bin == "" {
		bin = "kura"
	}
	return &BackupUseCase{
		configStore:           deps.ConfigStore,
		history:               deps.History,
		registry:              deps.Registry,
		engine:                deps.Engine,
		mirror:                deps.Mirror,
		locker:                deps.Locker,
		inspector:             deps.Inspector,
		notifier:              deps.Notifier,
		translator:            deps.Translator,
		locale:                deps.Locale,
		events:                deps.Events,
		scanner:               sc,
		binaryPath:            bin,
		runtimeDir:            strings.TrimSpace(deps.RuntimeDir),
		profileCodec:          deps.ProfileCodec,
		nowFn:                 func() time.Time { return time.Now().UTC() },
		sleepFn:               sleepWithContext,
		breakers:              resilience.NewKeyedBreakers(3, 60*time.Second),
		backupIdem:            resilience.NewIdempotencyGuard[domain.RunRecord](maxIdempotentEntries),
		maintIdem:             resilience.NewIdempotencyGuard[domain.RunRecord](maxIdempotentEntries),
		maxRetryTime:          15 * time.Minute,
		rateLimitMaxRetryTime: defaultRateLimitMaxRetryTime,
		targetMu:              resilience.NewOrderedMutex(resilience.RankTarget, "backup.targets"),
		activeTargets:         make(map[string]struct{}),
		runMu:                 resilience.NewOrderedMutex(resilience.RankRun, "backup.runs"),
		activeRuns:            make(map[string]*activeRun),
	}
}

// OrderedLocks returns all production OrderedMutex locks owned by BackupUseCase in ascending rank order.
func (u *BackupUseCase) OrderedLocks() []*resilience.OrderedMutex {
	return []*resilience.OrderedMutex{
		u.targetMu,
		u.runMu,
		u.backupIdem.OrderedLock(),
		u.maintIdem.OrderedLock(),
		u.breakers.OrderedLock(),
	}
}

// SetBaseContext binds an application lifecycle context to idempotent backup and maintenance executions.
func (u *BackupUseCase) SetBaseContext(ctx context.Context) {
	u.backupIdem.SetBaseContext(ctx)
	u.maintIdem.SetBaseContext(ctx)
}

// ActiveJobCount returns the number of currently executing backup/maintenance runs.
func (u *BackupUseCase) ActiveJobCount() int {
	u.runMu.Lock()
	defer u.runMu.Unlock()
	return len(u.activeRuns)
}

// ListActiveProgress returns the latest progress snapshot for all active in-process and live external runs.
func (u *BackupUseCase) ListActiveProgress() []domain.Progress {
	u.runMu.Lock()
	out := make([]domain.Progress, 0, len(u.activeRuns))
	seenTargets := make(map[string]struct{}, len(u.activeRuns))
	for _, ar := range u.activeRuns {
		out = append(out, ar.progress)
		if ar.progress.ProfileID != "" && ar.progress.TargetID != "" {
			seenTargets[ar.progress.ProfileID+":"+ar.progress.TargetID] = struct{}{}
		}
	}
	u.runMu.Unlock()

	out = append(out, u.readLiveExternalRuns(context.Background(), seenTargets)...)
	slices.SortFunc(out, func(a, b domain.Progress) int {
		return strings.Compare(a.RunID, b.RunID)
	})
	return out
}

// WaitActiveRuns waits up to timeout for all active in-process backup/maintenance runs to finish cleanup and persistence.
func (u *BackupUseCase) WaitActiveRuns(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		u.activeWG.Wait()
		close(done)
	}()
	if timeout <= 0 {
		<-done
		return true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// ReconcileStaleRunningRuns marks orphaned running history records as failed without disturbing live in-process or external runs.
func (u *BackupUseCase) ReconcileStaleRunningRuns(ctx context.Context) error {
	if u.history == nil {
		return nil
	}
	running, err := u.history.QueryRuns(ctx, domain.RunFilter{
		Status: domain.RunStatusRunning,
		Limit:  reconcileRunningLimit,
	})
	if err != nil || len(running) == 0 {
		return err
	}

	activeRunIDs, activeInProcessProfiles := u.snapshotActiveInProcessRuns()
	liveExternalRunIDs := make(map[string]struct{})
	for _, p := range u.readLiveExternalRuns(ctx, nil) {
		if p.RunID != "" {
			liveExternalRunIDs[p.RunID] = struct{}{}
		}
	}

	profileExternalLocked := make(map[string]bool)
	keptLatestProfile := make(map[string]bool)
	targetExternalLocked := make(map[string]bool)
	keptLatestTarget := make(map[string]bool)
	casStore, hasCAS := u.history.(staleRunReconciler)
	now := u.nowFn()

	for _, rec := range running {
		if _, liveInProcess := activeRunIDs[rec.ID]; liveInProcess {
			continue
		}
		if _, liveExternal := liveExternalRunIDs[rec.ID]; liveExternal {
			continue
		}
		// If this process holds the profile lock for another active run, rec.ID is definitely an older orphan.
		if _, inProcProfile := activeInProcessProfiles[rec.ProfileID]; !inProcProfile {
			if rec.ProfileID != "" {
				locked, checked := profileExternalLocked[rec.ProfileID]
				if !checked {
					locked = u.isExternalLockHeld(ctx, profileLockKey(rec.ProfileID))
					profileExternalLocked[rec.ProfileID] = locked
				}
				if locked && !keptLatestProfile[rec.ProfileID] {
					keptLatestProfile[rec.ProfileID] = true
					continue
				}
			}
			targetKey := rec.ProfileID + ":" + rec.TargetID
			locked, checked := targetExternalLocked[targetKey]
			if !checked {
				locked = u.isExternalLockHeld(ctx, targetKey)
				targetExternalLocked[targetKey] = locked
			}
			if locked && !keptLatestTarget[targetKey] {
				keptLatestTarget[targetKey] = true
				continue
			}
		}

		// Re-check right before transitioning in case the run registered concurrently.
		if u.isRunActiveInProcess(rec.ID) {
			continue
		}

		finished := now
		if finished.Before(rec.StartedAt) {
			finished = rec.StartedAt
		}
		rec.Status = domain.RunStatusFailed
		rec.FinishedAt = &finished
		if rec.ErrorCode == "" {
			rec.ErrorCode = domain.ErrCodeBackupInterrupted
		}
		appendDetailLogEntry(&rec, domain.JSONLogEntry{
			Time:      finished.UTC().Format(time.RFC3339Nano),
			Level:     domain.LogLevelError,
			Source:    domain.LogSourceKura,
			Event:     "run_interrupted",
			ErrorCode: rec.ErrorCode,
			Msg:       interruptedRunDetailMsg,
		})
		if hasCAS {
			if _, err := casStore.MarkRunInterruptedIfRunning(ctx, rec); err != nil {
				return err
			}
			continue
		}
		if _, alreadyTerminal := u.findTerminalRunRecord(ctx, domain.Progress{
			RunID:     rec.ID,
			ProfileID: rec.ProfileID,
			TargetID:  rec.TargetID,
		}); alreadyTerminal {
			continue
		}
		if err := u.history.RecordRun(ctx, rec); err != nil {
			return err
		}
	}
	return nil
}

// WatchExternalRuns polls shared active-run state files and bridges external CLI/scheduler progress and completion into EventSink.
func (u *BackupUseCase) WatchExternalRuns(ctx context.Context, interval time.Duration) {
	if u.events == nil || u.runtimeDir == "" {
		return
	}
	if interval <= 0 {
		interval = time.Second
	}
	prevExternal := make(map[string]externalRunSnapshot)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	poll := func() {
		u.runMu.Lock()
		localTargets := make(map[string]struct{}, len(u.activeRuns))
		for _, ar := range u.activeRuns {
			if ar.progress.ProfileID != "" && ar.progress.TargetID != "" {
				localTargets[ar.progress.ProfileID+":"+ar.progress.TargetID] = struct{}{}
			}
		}
		u.runMu.Unlock()

		currentList := u.readLiveExternalRunSnapshots(ctx, localTargets)
		current := make(map[string]externalRunSnapshot, len(currentList))
		for _, snap := range currentList {
			p := snap.progress
			current[p.RunID] = snap
			if old, existed := prevExternal[p.RunID]; !existed || old.progress != p {
				u.events.EmitBackupProgress(p)
			}
		}
		for runID, prev := range prevExternal {
			if _, stillRunning := current[runID]; stillRunning {
				continue
			}
			u.emitExternalCompletion(ctx, prev.progress, prev.operation)
		}
		prevExternal = current
	}

	poll()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			poll()
		}
	}
}

func (u *BackupUseCase) emitExternalCompletion(ctx context.Context, prev domain.Progress, operation domain.RunOperation) {
	if u.events == nil {
		return
	}
	if u.history != nil {
		if rec, ok := u.findTerminalRunRecord(ctx, prev); ok {
			u.events.EmitBackupCompleted(rec)
			return
		}
		_ = u.ReconcileStaleRunningRuns(ctx)
		if rec, ok := u.findTerminalRunRecord(ctx, prev); ok {
			u.events.EmitBackupCompleted(rec)
			return
		}
	}
	op := operation
	if op == "" {
		op = domain.RunOpBackup
	}
	now := u.nowFn()
	u.events.EmitBackupCompleted(domain.RunRecord{
		ID:         prev.RunID,
		ProfileID:  prev.ProfileID,
		TargetID:   prev.TargetID,
		Operation:  op,
		Status:     domain.RunStatusFailed,
		StartedAt:  now,
		FinishedAt: &now,
		ErrorCode:  domain.ErrCodeEngineFailed,
	})
}

func (u *BackupUseCase) findTerminalRunRecord(ctx context.Context, prev domain.Progress) (domain.RunRecord, bool) {
	runs, err := u.history.QueryRuns(ctx, domain.RunFilter{
		ProfileID: prev.ProfileID,
		TargetID:  prev.TargetID,
		Limit:     10,
	})
	if err != nil {
		return domain.RunRecord{}, false
	}
	for _, r := range runs {
		if r.ID == prev.RunID && r.Status != domain.RunStatusRunning {
			return r, true
		}
	}
	return domain.RunRecord{}, false
}

func (u *BackupUseCase) runMirrorSync(
	ctx context.Context,
	runCtx context.Context,
	cfg domain.AppConfig,
	profile domain.Profile,
	mirrorTarget domain.TargetConfig,
	mirrorProvider port.DestinationProvider,
	rec domain.RunRecord,
	progressSink *resilience.BackpressureSink[domain.Progress],
	droppedProgress *atomic.Int64,
	lastFileWrite *time.Time,
) (domain.RunRecord, error) {
	if u.mirror == nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": "rclone mirror engine is not configured"}))
	}
	primaryTarget, ok := config.FindPrimaryTarget(profile)
	if !ok {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, domain.NewCodedError(domain.ErrCodeTargetNotFound, map[string]any{"target_id": "primary"}))
	}
	primaryProvider, ok := u.registry.Get(primaryTarget.Type)
	if !ok {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, domain.ProviderNotFoundError(primaryTarget.Type))
	}
	if err := primaryProvider.Preflight(runCtx, primaryTarget); err != nil {
		status := domain.RunStatusFailed
		if domain.ErrorCode(err) == domain.ErrCodeTargetUnmounted {
			status = domain.RunStatusSkipped
		}
		return u.finishRun(ctx, cfg, rec, status, err)
	}
	if err := mirrorProvider.Preflight(runCtx, mirrorTarget); err != nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, err)
	}

	if u.history != nil {
		_ = u.history.RecordRun(ctx, rec)
	}

	localSpec, err := primaryProvider.ResolveRepo(runCtx, primaryTarget)
	if err != nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, err)
	}
	remoteSpec, err := mirrorProvider.ResolveRepo(runCtx, mirrorTarget)
	if err != nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, err)
	}

	var syncRes port.MirrorSyncResult
	err = u.executeWithRecovery(runCtx, remoteSpec, nil, mirrorTarget.Recovery, func(attemptCtx context.Context) error {
		onProgress := func(p domain.Progress) {
			p.RunID = rec.ID
			p.ProfileID = rec.ProfileID
			p.TargetID = rec.TargetID
			u.updateRunProgress(p)
			now := u.nowFn()
			if p.Percent >= 100 || now.Sub(*lastFileWrite) >= activeRunFileInterval {
				*lastFileWrite = now
				u.writeActiveRunFile(externalActiveRunState{
					RunID:         rec.ID,
					ProfileID:     rec.ProfileID,
					TargetID:      rec.TargetID,
					Operation:     domain.RunOpSync,
					TriggerSource: rec.TriggerSource,
					PID:           os.Getpid(),
					StartedAt:     rec.StartedAt,
					UpdatedAt:     now,
					Percent:       p.Percent,
					BytesDone:     p.BytesDone,
					BytesTotal:    p.BytesTotal,
					CurrentFile:   p.CurrentFile,
					SpeedBps:      p.SpeedBps,
				})
			}
			if progressSink != nil {
				if sendErr := progressSink.Send(attemptCtx, p); sendErr != nil {
					droppedProgress.Add(1)
				}
			}
		}
		var callErr error
		syncRes, callErr = u.mirror.SyncToRemote(attemptCtx, port.MirrorSyncRequest{
			LocalRepoPath:  localSpec.URI,
			RemoteSpec:     remoteSpec,
			UploadLimitKiB: mirrorTarget.Recovery.UploadLimitKiB,
		}, onProgress)
		return callErr
	})
	if err != nil {
		if syncRes.DetailLog != "" {
			appendDetailLogJSONL(&rec, syncRes.DetailLog, domain.LogSourceRclone, domain.LogLevelInfo, u.nowFn())
		}
		if dropped := droppedProgress.Load(); dropped > 0 {
			appendBackpressureDropped(&rec, dropped, u.nowFn())
		}
		status := domain.RunStatusFailed
		if isRunCanceled(runCtx, err) {
			status = domain.RunStatusCanceled
		}
		return u.finishRun(ctx, cfg, rec, status, err)
	}

	applyMirrorSyncResult(&rec, syncRes)
	rec.DetailLog = ""
	if syncRes.DetailLog != "" {
		appendDetailLogJSONL(&rec, syncRes.DetailLog, domain.LogSourceRclone, domain.LogLevelInfo, u.nowFn())
	}
	if dropped := droppedProgress.Load(); dropped > 0 {
		appendBackpressureDropped(&rec, dropped, u.nowFn())
	}
	return u.finishRun(ctx, cfg, rec, domain.RunStatusSuccess, nil)
}

//declscope:shared // shared mirror sync stats mapping across backup and restore workflows
func applyMirrorSyncResult(rec *domain.RunRecord, res port.MirrorSyncResult) {
	filesNew := res.FilesNew
	if filesNew == 0 && res.FilesChanged == 0 && res.FilesTransferred > 0 {
		filesNew = res.FilesTransferred
	}
	rec.FilesNew = filesNew
	rec.FilesChanged = res.FilesChanged
	rec.FilesUnmodified = res.FilesUnmodified
	rec.BytesAdded = res.BytesTransferred
	rec.BytesProcessed = max(res.TotalBytes, res.BytesTransferred)
}

// CancelRun cancels a running backup or maintenance job by runID.
func (u *BackupUseCase) CancelRun(runID string) bool {
	u.runMu.Lock()
	ar, ok := u.activeRuns[runID]
	u.runMu.Unlock()
	if ok {
		ar.cancel()
	}
	return ok
}

func (u *BackupUseCase) trackRun(ctx context.Context, runID, profileID, targetID string) (context.Context, func()) {
	runCtx, cancel := context.WithCancel(ctx)
	u.activeWG.Add(1)
	u.runMu.Lock()
	u.activeRuns[runID] = &activeRun{
		cancel: cancel,
		progress: domain.Progress{
			RunID:     runID,
			ProfileID: profileID,
			TargetID:  targetID,
		},
	}
	u.runMu.Unlock()
	return runCtx, func() {
		cancel()
		u.runMu.Lock()
		delete(u.activeRuns, runID)
		u.runMu.Unlock()
		u.activeWG.Done()
	}
}

func (u *BackupUseCase) snapshotActiveInProcessRuns() (map[string]struct{}, map[string]struct{}) {
	u.runMu.Lock()
	defer u.runMu.Unlock()
	runIDs := make(map[string]struct{}, len(u.activeRuns))
	profiles := make(map[string]struct{}, len(u.activeRuns))
	for id, ar := range u.activeRuns {
		runIDs[id] = struct{}{}
		if ar != nil && ar.progress.ProfileID != "" {
			profiles[ar.progress.ProfileID] = struct{}{}
		}
	}
	return runIDs, profiles
}

func (u *BackupUseCase) isRunActiveInProcess(runID string) bool {
	u.runMu.Lock()
	defer u.runMu.Unlock()
	_, ok := u.activeRuns[runID]
	return ok
}

func (u *BackupUseCase) updateRunProgress(p domain.Progress) {
	u.runMu.Lock()
	if ar, ok := u.activeRuns[p.RunID]; ok {
		ar.progress = p
	}
	u.runMu.Unlock()
}

// RunBackupWithKey guarantees idempotency: repeated or concurrent calls with the same idempotencyKey share the recorded result.
func (u *BackupUseCase) RunBackupWithKey(ctx context.Context, profileID, targetID string, trigger domain.TriggerSource, idempotencyKey string) (domain.RunRecord, error) {
	if idempotencyKey == "" {
		return u.RunBackup(ctx, profileID, targetID, trigger)
	}
	key, err := domain.ParseIdempotencyKey(idempotencyKey)
	if err != nil {
		return domain.RunRecord{}, err
	}
	scopedKey := profileID + "\x00" + targetID + "\x00" + key.String()
	return u.backupIdem.Do(ctx, scopedKey, func(callCtx context.Context) (domain.RunRecord, error) {
		return u.RunBackup(callCtx, profileID, targetID, trigger)
	})
}

// RunBackup executes a full backup + lightweight forget cycle for a profile target.
func (u *BackupUseCase) RunBackup(ctx context.Context, profileID, targetID string, trigger domain.TriggerSource) (finalRec domain.RunRecord, finalErr error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.RunRecord{}, err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	if !profile.Enabled {
		return domain.RunRecord{}, domain.NewCodedError(domain.ErrCodeProfileDisabled, map[string]any{"profile_id": profileID})
	}
	target, err := config.ResolveTarget(profile, targetID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	if err := config.EnsureWritable(target); err != nil {
		return domain.RunRecord{}, err
	}
	if !target.Enabled {
		return domain.RunRecord{}, domain.NewCodedError(domain.ErrCodeTargetDisabled, map[string]any{"target_id": targetID})
	}

	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.RunRecord{}, domain.ProviderNotFoundError(target.Type)
	}

	isMirror := target.Type == "gdrive"
	op := domain.RunOpBackup
	if isMirror {
		op = domain.RunOpSync
	}

	startedAt := u.nowFn()
	runID := fmt.Sprintf("%s-%s-%d", profileID, targetID, startedAt.UnixNano())
	rec := domain.RunRecord{
		ID:            runID,
		ProfileID:     profileID,
		TargetID:      targetID,
		Operation:     op,
		TriggerSource: trigger,
		Status:        domain.RunStatusRunning,
		StartedAt:     startedAt,
	}

	// Serialize all repo writes and mirror syncs within the same profile.
	repoLockKey := profileLockKey(profileID)
	if !u.acquireInProcessTarget(repoLockKey) {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusSkipped, domain.NewCodedError(domain.ErrCodeProcessLocked, map[string]any{"lock_key": repoLockKey}))
	}
	defer u.releaseInProcessTarget(repoLockKey)

	runCtx, untrack := u.trackRun(ctx, runID, profileID, targetID)
	defer untrack()

	if u.locker != nil {
		release, lockErr := u.locker.Acquire(runCtx, repoLockKey)
		if lockErr != nil {
			return u.finishRun(ctx, cfg, rec, domain.RunStatusSkipped, lockErr)
		}
		defer func() { _ = release() }()
	}

	var progressSink *resilience.BackpressureSink[domain.Progress]
	var droppedProgress atomic.Int64
	if u.events != nil {
		progressSink = resilience.NewBackpressureSink(progressSinkCapacity, progressSendTimeout, u.events.EmitBackupProgress)
		defer progressSink.Close()
	}

	initialProgress := domain.Progress{
		RunID:     runID,
		ProfileID: profileID,
		TargetID:  targetID,
	}
	u.updateRunProgress(initialProgress)
	if progressSink != nil {
		if sendErr := progressSink.Send(runCtx, initialProgress); sendErr != nil {
			droppedProgress.Add(1)
		}
	}
	lastFileWrite := u.nowFn()
	u.writeActiveRunFile(externalActiveRunState{
		RunID:         runID,
		ProfileID:     profileID,
		TargetID:      targetID,
		Operation:     op,
		TriggerSource: trigger,
		PID:           os.Getpid(),
		StartedAt:     startedAt,
		UpdatedAt:     lastFileWrite,
	})
	defer u.removeActiveRunFile(profileID, targetID, runID)
	defer func() {
		if r := recover(); r != nil {
			panicErr := domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{
				"detail": domain.RedactSecrets(fmt.Sprintf("internal panic: %v", r)),
			})
			finalRec, finalErr = u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, panicErr)
		}
	}()

	if isMirror {
		return u.runMirrorSync(ctx, runCtx, cfg, profile, target, provider, rec, progressSink, &droppedProgress, &lastFileWrite)
	}

	if err := provider.Preflight(runCtx, target); err != nil {
		status := domain.RunStatusFailed
		if domain.ErrorCode(err) == domain.ErrCodeTargetUnmounted {
			status = domain.RunStatusSkipped
		}
		return u.finishRun(ctx, cfg, rec, status, err)
	}

	if u.history != nil {
		_ = u.history.RecordRun(ctx, rec)
	}

	spec, err := provider.ResolveRepo(runCtx, target)
	if err != nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, err)
	}

	scanRes, err := u.scanner.Scan(runCtx, target.Selection)
	if err != nil {
		status := domain.RunStatusFailed
		if errors.Is(err, context.Canceled) {
			status = domain.RunStatusCanceled
			err = domain.WrapCodedError(domain.ErrCodeCanceled, err, nil)
		}
		return u.finishRun(ctx, cfg, rec, status, err)
	}

	files := append([]string(nil), scanRes.IncludedFiles...)
	rec.SkippedCount = int64(len(scanRes.SkippedPaths))
	appendScannerSkippedLogs(&rec, scanRes, u.nowFn())

	if profile.EmbedConfigInRepo {
		embeddedPath, cleanup, embedErr := writeEmbeddedProfileSnapshot(profile, u.profileCodec)
		if embedErr == nil {
			defer cleanup()
			files = append(files, embeddedPath)
		} else {
			appendDetailLogEntry(&rec, domain.JSONLogEntry{
				Time:   u.nowFn().UTC().Format(time.RFC3339Nano),
				Level:  domain.LogLevelWarn,
				Source: domain.LogSourceKura,
				Event:  "embed_config_failed",
				Msg:    fmt.Sprintf("failed to write embedded profile snapshot: %v", embedErr),
			})
		}
	}

	passwordCmd := u.passwordCommand(target.PasswordKeyringKey)
	tags := []string{"profile:" + profile.ID}

	var backupRes domain.BackupResult
	initedOnce := false
	err = u.executeWithRecovery(runCtx, spec, passwordCmd, target.Recovery, func(attemptCtx context.Context) error {
		req := domain.BackupRequest{
			PasswordCmd:    passwordCmd,
			Files:          files,
			Tags:           tags,
			UploadLimitKiB: target.Recovery.UploadLimitKiB,
		}
		onProgress := func(p domain.Progress) {
			p.RunID = runID
			p.ProfileID = profileID
			p.TargetID = targetID
			u.updateRunProgress(p)
			now := u.nowFn()
			if p.Percent >= 100 || now.Sub(lastFileWrite) >= activeRunFileInterval {
				lastFileWrite = now
				u.writeActiveRunFile(externalActiveRunState{
					RunID:         runID,
					ProfileID:     profileID,
					TargetID:      targetID,
					Operation:     domain.RunOpBackup,
					TriggerSource: trigger,
					PID:           os.Getpid(),
					StartedAt:     startedAt,
					UpdatedAt:     now,
					Percent:       p.Percent,
					BytesDone:     p.BytesDone,
					BytesTotal:    p.BytesTotal,
					CurrentFile:   p.CurrentFile,
					SpeedBps:      p.SpeedBps,
				})
			}
			if progressSink != nil {
				if sendErr := progressSink.Send(attemptCtx, p); sendErr != nil {
					droppedProgress.Add(1)
				}
			}
		}
		var callErr error
		backupRes, callErr = u.engine.Backup(attemptCtx, spec, req, onProgress)
		if domain.ErrorCode(callErr) == domain.ErrCodeEngineRepoNotFound && !initedOnce {
			if initErr := u.engine.Init(attemptCtx, spec, passwordCmd); initErr != nil {
				if !isRetryableCode(domain.ErrorCode(initErr)) {
					initedOnce = true
				}
				return initErr
			}
			initedOnce = true
			backupRes, callErr = u.engine.Backup(attemptCtx, spec, req, onProgress)
		}
		return callErr
	})
	if err != nil {
		if backupRes.DetailLog != "" {
			appendDetailLogJSONL(&rec, backupRes.DetailLog, domain.LogSourceRestic, domain.LogLevelError, u.nowFn())
		}
		if dropped := droppedProgress.Load(); dropped > 0 {
			appendBackpressureDropped(&rec, dropped, u.nowFn())
		}
		status := domain.RunStatusFailed
		if isRunCanceled(runCtx, err) {
			status = domain.RunStatusCanceled
		}
		return u.finishRun(ctx, cfg, rec, status, err)
	}

	rec.SnapshotID = backupRes.SnapshotID
	rec.FilesNew = backupRes.FilesNew
	rec.FilesChanged = backupRes.FilesChanged
	rec.FilesUnmodified = backupRes.FilesUnmodified
	rec.BytesAdded = backupRes.BytesAdded
	rec.BytesProcessed = backupRes.BytesProcessed
	rec.SkippedCount += backupRes.SkippedCount
	if backupRes.DetailLog != "" {
		appendDetailLogJSONL(&rec, backupRes.DetailLog, domain.LogSourceRestic, domain.LogLevelError, u.nowFn())
	}
	if dropped := droppedProgress.Load(); dropped > 0 {
		appendBackpressureDropped(&rec, dropped, u.nowFn())
	}

	var forgetRes domain.ForgetResult
	forgetErr := u.executeWithRecovery(runCtx, spec, passwordCmd, target.Recovery, func(attemptCtx context.Context) error {
		var callErr error
		forgetRes, callErr = u.engine.Forget(attemptCtx, spec, domain.ForgetRequest{
			PasswordCmd: passwordCmd,
			Tags:        tags,
			Retention:   target.Retention,
			DryRun:      false,
		})
		return callErr
	})
	if forgetErr != nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusWarning, forgetErr)
	}

	finalStatus := domain.RunStatusSuccess
	if forgetRes.GuardTriggered {
		finalStatus = domain.RunStatusWarning
		rec.ErrorCode = domain.ErrCodeMinKeepGuard
		appendDetailLogEntry(&rec, domain.JSONLogEntry{
			Time:      u.nowFn().UTC().Format(time.RFC3339Nano),
			Level:     domain.LogLevelWarn,
			Source:    domain.LogSourceKura,
			Event:     "min_keep_guard",
			ErrorCode: domain.ErrCodeMinKeepGuard,
			Msg:       "min_keep_guard triggered: retention forget skipped to preserve minimum snapshots",
		})
	}
	if rec.SkippedCount > 0 {
		finalStatus = domain.RunStatusWarning
		if rec.ErrorCode == "" {
			rec.ErrorCode = domain.ErrCodeBackupPartialSkipped
			rec.ErrorParams = map[string]any{"count": rec.SkippedCount}
		}
		if rec.DetailLog == "" {
			appendDetailLogEntry(&rec, domain.JSONLogEntry{
				Time:      u.nowFn().UTC().Format(time.RFC3339Nano),
				Level:     domain.LogLevelWarn,
				Source:    domain.LogSourceKura,
				Event:     "partial_backup_skipped",
				ErrorCode: domain.ErrCodeBackupPartialSkipped,
				Msg:       fmt.Sprintf("%d file(s) or folder(s) were skipped because they could not be read", rec.SkippedCount),
				Attrs:     map[string]any{"skipped_count": rec.SkippedCount},
			})
		}
	}
	return u.finishRun(ctx, cfg, rec, finalStatus, nil)
}

func isRunCanceled(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return false
	}
	return domain.ErrorCode(err) == domain.ErrCodeCanceled ||
		errors.Is(err, context.Canceled) ||
		errors.Is(ctx.Err(), context.Canceled)
}

//declscope:shared // shared error detail formatter across backup.go and restore.go
func formatRunErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	detail := domain.ErrorDetail(err)
	if code := domain.ErrorCode(err); code != "" {
		if detail != "" {
			return fmt.Sprintf("%s: %s", code, detail)
		}
		return code
	}
	return detail
}

func appendDetailLog(rec *domain.RunRecord, line string) {
	if line == "" {
		return
	}
	if rec.DetailLog == "" {
		rec.DetailLog = line
		return
	}
	rec.DetailLog += "\n" + line
}

//declscope:shared // shared structured detail log helper across backup, maintain, and restore workflows
func appendDetailLogEntry(rec *domain.RunRecord, entry domain.JSONLogEntry) {
	appendDetailLog(rec, domain.FormatJSONLogEntry(entry))
}

func appendDetailLogJSONL(rec *domain.RunRecord, raw, defaultSource, defaultLevel string, fallbackTime time.Time) {
	appendDetailLog(rec, domain.NormalizeJSONL(raw, defaultSource, defaultLevel, fallbackTime))
}

func appendScannerSkippedLogs(rec *domain.RunRecord, scanRes *domain.DryRunScanResult, ts time.Time) {
	if scanRes == nil || (len(scanRes.SkippedDetails) == 0 && len(scanRes.SkippedPaths) == 0) {
		return
	}
	const (
		scanLogHeadBytes = 64 * 1024
		scanLogTailBytes = 64 * 1024
	)
	buf := domain.NewJSONLogBuffer(scanLogHeadBytes, scanLogTailBytes)
	formattedTime := ts.UTC().Format(time.RFC3339Nano)
	if len(scanRes.SkippedDetails) > 0 {
		for _, detail := range scanRes.SkippedDetails {
			msg := detail.Reason
			if msg == "" {
				msg = "path could not be read during scan"
			}
			buf.WriteEntry(domain.JSONLogEntry{
				Time:   formattedTime,
				Level:  domain.LogLevelWarn,
				Source: domain.LogSourceKura,
				Event:  "scan_skipped",
				Item:   detail.Path,
				Msg:    msg,
			})
		}
	} else {
		for _, path := range scanRes.SkippedPaths {
			buf.WriteEntry(domain.JSONLogEntry{
				Time:   formattedTime,
				Level:  domain.LogLevelWarn,
				Source: domain.LogSourceKura,
				Event:  "scan_skipped",
				Item:   path,
				Msg:    "path could not be read during scan",
			})
		}
	}
	appendDetailLog(rec, buf.String())
}

func appendBackpressureDropped(rec *domain.RunRecord, dropped int64, ts time.Time) {
	appendDetailLogEntry(rec, domain.JSONLogEntry{
		Time:   ts.UTC().Format(time.RFC3339Nano),
		Level:  domain.LogLevelWarn,
		Source: domain.LogSourceKura,
		Event:  "backpressure_dropped",
		Msg:    fmt.Sprintf("backpressure: dropped %d progress events", dropped),
		Attrs:  map[string]any{"dropped": dropped},
	})
}

// DryRunScan evaluates file selection rules for a target without invoking restic.
func (u *BackupUseCase) DryRunScan(ctx context.Context, profileID, targetID string) (*domain.DryRunScanResult, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return nil, err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return nil, err
	}
	target, err := config.ResolveTarget(profile, targetID)
	if err != nil {
		return nil, err
	}
	return u.scanner.Scan(ctx, target.Selection)
}

// DryRunForget previews which snapshots would be kept or removed under the target's retention policy.
func (u *BackupUseCase) DryRunForget(ctx context.Context, profileID, targetID string) (domain.ForgetResult, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.ForgetResult{}, err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return domain.ForgetResult{}, err
	}
	target, err := config.ResolveTarget(profile, targetID)
	if err != nil {
		return domain.ForgetResult{}, err
	}
	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.ForgetResult{}, domain.ProviderNotFoundError(target.Type)
	}
	spec, err := provider.ResolveRepo(ctx, target)
	if err != nil {
		return domain.ForgetResult{}, err
	}
	return u.engine.Forget(ctx, spec, domain.ForgetRequest{
		PasswordCmd: u.passwordCommand(target.PasswordKeyringKey),
		Tags:        []string{"profile:" + profile.ID},
		Retention:   target.Retention,
		DryRun:      true,
	})
}

// ManualUnlock performs a user-confirmed restic unlock (never using --remove-all).
func (u *BackupUseCase) ManualUnlock(ctx context.Context, profileID, targetID string) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return err
	}
	target, err := config.ResolveTarget(profile, targetID)
	if err != nil {
		return err
	}
	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.ProviderNotFoundError(target.Type)
	}
	spec, err := provider.ResolveRepo(ctx, target)
	if err != nil {
		return err
	}

	now := u.nowFn()
	rec := domain.RunRecord{
		ID:            fmt.Sprintf("unlock-%s-%s-%d", profileID, targetID, now.UnixNano()),
		ProfileID:     profileID,
		TargetID:      targetID,
		Operation:     domain.RunOpUnlock,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusRunning,
		StartedAt:     now,
	}

	err = u.engine.Unlock(ctx, spec, u.passwordCommand(target.PasswordKeyringKey))
	status := domain.RunStatusSuccess
	if err != nil {
		status = domain.RunStatusFailed
	}
	_, _ = u.finishRun(ctx, cfg, rec, status, err)
	return err
}

func isRetryableCode(code string) bool {
	return code == domain.ErrCodeEngineTransient || code == domain.ErrCodeRateLimited
}

func (u *BackupUseCase) executeWithRecovery(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
	recCfg domain.RecoveryConfig,
	fn func(context.Context) error,
) error {
	breaker := u.breakers.Get(spec.URI)
	err := breaker.ExecuteClassified(
		func() error {
			return u.executeAttemptsWithRecovery(ctx, spec, passwordCmd, recCfg, fn)
		},
		func(callErr error) bool { return isRetryableCode(domain.ErrorCode(callErr)) },
	)
	if errors.Is(err, resilience.ErrCircuitOpen) {
		return domain.WrapCodedError(domain.ErrCodeEngineTransient, err, map[string]any{"detail": "circuit breaker open for target"})
	}
	return err
}

func (u *BackupUseCase) executeAttemptsWithRecovery(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
	recCfg domain.RecoveryConfig,
	fn func(context.Context) error,
) error {
	maxAttempts := recCfg.RetryMaxAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if maxAttempts > domain.MaxRetryMaxAttempts {
		maxAttempts = domain.MaxRetryMaxAttempts
	}
	baseDelay := time.Duration(recCfg.RetryInitialDelaySec) * time.Second
	if baseDelay <= 0 {
		baseDelay = 5 * time.Second
	}

	var (
		retryStart    time.Time
		retryDeadline time.Time
		lastErrCode   string
	)
	unlockedOnce := false
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return domain.WrapCodedError(domain.ErrCodeEngineTransient, err, map[string]any{"detail": err.Error()})
			}
			return domain.WrapCodedError(domain.ErrCodeCanceled, err, nil)
		}
		if attempt >= 1 && !retryDeadline.IsZero() && u.nowFn().After(retryDeadline) {
			budgetCode := domain.ErrCodeEngineTransient
			if lastErrCode == domain.ErrCodeRateLimited {
				budgetCode = domain.ErrCodeRateLimited
			}
			return domain.NewCodedError(budgetCode, map[string]any{"detail": "retry liveness budget exceeded"})
		}
		err := fn(ctx)
		if err == nil {
			return nil
		}

		code := domain.ErrorCode(err)
		if code == domain.ErrCodeEngineRepoLocked && !unlockedOnce {
			unlockedOnce = true
			if unlockErr := u.trySafeAutoUnlock(ctx, spec, passwordCmd, recCfg.AutoUnlockStaleMinutes); unlockErr != nil {
				return unlockErr
			}
			attempt--
			continue
		}

		if !isRetryableCode(code) || attempt == maxAttempts-1 {
			return err
		}
		lastErrCode = code
		now := u.nowFn()
		if retryStart.IsZero() {
			retryStart = now
		}
		budget := u.maxRetryTime
		if code == domain.ErrCodeRateLimited && u.rateLimitMaxRetryTime > budget {
			budget = u.rateLimitMaxRetryTime
		}
		if budget > 0 {
			if candidate := retryStart.Add(budget); candidate.After(retryDeadline) {
				retryDeadline = candidate
			}
		}

		effectiveBase := baseDelay
		if code == domain.ErrCodeRateLimited && effectiveBase < rateLimitBaseDelay {
			effectiveBase = rateLimitBaseDelay
		}
		backoff := computeBackoff(effectiveBase, attempt)
		if sleepErr := u.sleepFn(ctx, backoff); sleepErr != nil {
			if errors.Is(sleepErr, context.DeadlineExceeded) {
				return domain.WrapCodedError(domain.ErrCodeEngineTransient, sleepErr, map[string]any{"detail": sleepErr.Error()})
			}
			return domain.WrapCodedError(domain.ErrCodeCanceled, sleepErr, nil)
		}
	}
	return nil
}

func (u *BackupUseCase) trySafeAutoUnlock(ctx context.Context, spec port.RepoSpec, passwordCmd []string, staleMinutes int) error {
	if staleMinutes <= 0 {
		staleMinutes = 30
	}
	if u.inspector == nil {
		return domain.NewCodedError(domain.ErrCodeEngineRepoLocked, nil)
	}

	localHost, err := u.inspector.Hostname()
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeEngineRepoLocked, err, nil)
	}

	locks, err := u.engine.ListLocks(ctx, spec, passwordCmd)
	if err != nil {
		return err
	}
	if len(locks) == 0 {
		return nil
	}

	threshold := time.Duration(staleMinutes) * time.Minute
	now := u.nowFn()
	for _, lock := range locks {
		if lock.Hostname != localHost {
			return domain.NewCodedError(domain.ErrCodeLockActiveOtherHost, map[string]any{
				"hostname": lock.Hostname,
			})
		}
		if u.inspector.IsProcessAlive(lock.PID) {
			return domain.NewCodedError(domain.ErrCodeLockActiveSameHost, map[string]any{
				"hostname": lock.Hostname,
				"pid":      lock.PID,
			})
		}
		age := now.Sub(lock.CreatedAt)
		if age < threshold {
			return domain.NewCodedError(domain.ErrCodeLockTooFresh, map[string]any{
				"age_minutes":       int(age.Minutes()),
				"threshold_minutes": staleMinutes,
			})
		}
	}

	return u.engine.Unlock(ctx, spec, passwordCmd)
}

func (u *BackupUseCase) finishRun(
	ctx context.Context,
	cfg domain.AppConfig,
	rec domain.RunRecord,
	status domain.RunStatus,
	runErr error,
) (domain.RunRecord, error) {
	finished := u.nowFn()
	rec.Status = status
	rec.FinishedAt = &finished
	if runErr != nil {
		rec.ErrorCode = domain.ErrorCode(runErr)
		if rec.ErrorCode == "" {
			rec.ErrorCode = domain.ErrCodeEngineFailed
		}
		rec.ErrorParams = domain.RedactErrorParams(domain.ErrorParams(runErr))
		if errMsg := domain.RedactSecrets(formatRunErrorDetail(runErr)); errMsg != "" && !domain.DetailLogContainsMessage(rec.DetailLog, errMsg) {
			level := domain.LogLevelError
			if status == domain.RunStatusSkipped || status == domain.RunStatusWarning || status == domain.RunStatusCanceled {
				level = domain.LogLevelWarn
			}
			appendDetailLogEntry(&rec, domain.JSONLogEntry{
				Time:      finished.UTC().Format(time.RFC3339Nano),
				Level:     level,
				Source:    domain.LogSourceKura,
				Event:     "run_error",
				ErrorCode: rec.ErrorCode,
				Msg:       errMsg,
			})
		}
	}
	if rec.DetailLog != "" {
		rec.DetailLog = domain.RedactJSONL(rec.DetailLog, domain.RedactSecrets)
	}

	if u.history != nil {
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), historyRecordTimeout)
		defer cancel()
		_ = u.history.RecordRun(recordCtx, rec)
	}
	if u.events != nil {
		u.events.EmitBackupCompleted(rec)
	}
	u.sendNotification(ctx, cfg, rec, runErr)
	return rec, runErr
}

func (u *BackupUseCase) sendNotification(ctx context.Context, cfg domain.AppConfig, rec domain.RunRecord, runErr error) {
	if u.notifier == nil || u.translator == nil {
		return
	}
	lang := u.resolveLanguage(ctx, cfg)
	params := map[string]any{
		"profile": rec.ProfileID,
		"target":  rec.TargetID,
	}
	if rec.ErrorCode != "" {
		params["detail"] = u.translator.T(lang, rec.ErrorCode, rec.ErrorParams)
	} else if runErr != nil {
		params["detail"] = runErr.Error()
	}

	switch rec.Status {
	case domain.RunStatusSuccess:
		if cfg.Notifications.OnSuccess {
			_ = u.notifier.Notify(ctx, domain.NotifyLevelInfo,
				u.translator.T(lang, "notify.backup.success.title", nil),
				u.translator.T(lang, "notify.backup.success.body", params),
			)
		}
	case domain.RunStatusWarning, domain.RunStatusSkipped:
		if cfg.Notifications.OnWarning {
			_ = u.notifier.Notify(ctx, domain.NotifyLevelWarning,
				u.translator.T(lang, "notify.backup.warning.title", nil),
				u.translator.T(lang, "notify.backup.warning.body", params),
			)
		}
	case domain.RunStatusFailed:
		if cfg.Notifications.OnFailure {
			_ = u.notifier.Notify(ctx, domain.NotifyLevelError,
				u.translator.T(lang, "notify.backup.failed.title", nil),
				u.translator.T(lang, "notify.backup.failed.body", params),
			)
		}
	}
}

func (u *BackupUseCase) resolveLanguage(ctx context.Context, cfg domain.AppConfig) string {
	if cfg.General.Language != "" && cfg.General.Language != "auto" {
		return cfg.General.Language
	}
	if u.locale != nil {
		if detected := u.locale.Detect(ctx); detected != "" {
			return detected
		}
	}
	return "en"
}

func (u *BackupUseCase) passwordCommand(keyringKey string) []string {
	return []string{u.binaryPath, "password-helper", "--key", keyringKey}
}

func computeBackoff(base time.Duration, attempt int) time.Duration {
	const (
		maxBackoff       = 5 * time.Minute
		maxBackoffExp    = 20
		defaultBaseDelay = time.Second
	)
	if base <= 0 {
		base = defaultBaseDelay
	}
	if base > maxBackoff {
		base = maxBackoff
	}
	if attempt < 0 {
		attempt = 0
	}
	if attempt > maxBackoffExp {
		attempt = maxBackoffExp
	}
	scaled := float64(base) * math.Pow(2, float64(attempt))
	d := maxBackoff
	if !math.IsInf(scaled, 0) && !math.IsNaN(scaled) && scaled < float64(maxBackoff) {
		d = time.Duration(scaled)
	}
	if d <= 0 || d > maxBackoff {
		d = maxBackoff
	}
	jitter := time.Duration(rand.Float64() * float64(d) * 0.25) //nolint:gosec // non-cryptographic retry backoff jitter
	return d + jitter
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func writeEmbeddedProfileSnapshot(profile domain.Profile, codec ProfileCodec) (string, func(), error) {
	pID, err := domain.ParseProfileID(profile.ID)
	if err != nil {
		return "", func() {}, err
	}
	dir, err := os.MkdirTemp("", "kura-profile-meta-*")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }

	metaPath := filepath.Join(dir, fmt.Sprintf(".kura-profile-%s.toml", pID.String()))
	var data []byte
	if codec != nil {
		data, err = codec.MarshalProfile(profile)
		if err != nil {
			cleanup()
			return "", func() {}, err
		}
	} else {
		data = []byte(fmt.Sprintf("id = %q\nname = %q\nembed_config_in_repo = true\n", pID.String(), profile.Name))
	}
	if err := os.WriteFile(metaPath, data, 0o600); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return metaPath, cleanup, nil
}

func (u *BackupUseCase) acquireInProcessTarget(key string) bool {
	u.targetMu.Lock()
	defer u.targetMu.Unlock()
	if _, exists := u.activeTargets[key]; exists {
		return false
	}
	u.activeTargets[key] = struct{}{}
	return true
}

func (u *BackupUseCase) releaseInProcessTarget(key string) {
	u.targetMu.Lock()
	defer u.targetMu.Unlock()
	delete(u.activeTargets, key)
}

func (u *BackupUseCase) isTargetActiveInProcess(key string) bool {
	u.targetMu.Lock()
	defer u.targetMu.Unlock()
	_, exists := u.activeTargets[key]
	return exists
}

func (u *BackupUseCase) isExternalLockHeld(ctx context.Context, lockKey string) bool {
	if u.locker == nil || lockKey == "" {
		return false
	}
	release, err := u.locker.Acquire(ctx, lockKey)
	if err != nil {
		return domain.ErrorCode(err) == domain.ErrCodeProcessLocked
	}
	if release != nil {
		_ = release()
	}
	return false
}

func (u *BackupUseCase) isTargetCurrentlyRunning(ctx context.Context, targetKey string) bool {
	if u.isTargetActiveInProcess(targetKey) {
		return true
	}
	if profileID := targetKeyProfileID(targetKey); profileID != "" {
		pKey := profileLockKey(profileID)
		if u.isTargetActiveInProcess(pKey) || u.isExternalLockHeld(ctx, pKey) {
			return true
		}
	}
	return u.isExternalLockHeld(ctx, targetKey)
}

func (u *BackupUseCase) activeRunsDir() string {
	if u.runtimeDir == "" {
		return ""
	}
	return filepath.Join(u.runtimeDir, activeRunsSubdir)
}

func activeRunFileName(profileID, targetID string) string {
	sum := sha256.Sum256([]byte(profileID + "\x00" + targetID))
	suffix := "-" + hex.EncodeToString(sum[:4]) + ".json"
	var b strings.Builder
	raw := profileID + "_" + targetID
	b.Grow(len(raw) + len(suffix))
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	b.WriteString(suffix)
	return b.String()
}

func (u *BackupUseCase) writeActiveRunFile(state externalActiveRunState) {
	dir := u.activeRunsDir()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".active-*.json.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	dstPath := filepath.Join(dir, activeRunFileName(state.ProfileID, state.TargetID))
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func (u *BackupUseCase) removeActiveRunFile(profileID, targetID, runID string) {
	dir := u.activeRunsDir()
	if dir == "" {
		return
	}
	path := filepath.Join(dir, activeRunFileName(profileID, targetID))
	raw, err := os.ReadFile(path) //nolint:gosec // app-managed active-run state file in 0700 runtime dir
	if err != nil {
		return
	}
	var state externalActiveRunState
	if json.Unmarshal(raw, &state) == nil && state.RunID != "" && state.RunID != runID {
		return
	}
	_ = os.Remove(path)
}

type externalRunSnapshot struct {
	progress  domain.Progress
	operation domain.RunOperation
}

func (u *BackupUseCase) readLiveExternalRuns(ctx context.Context, skipTargets map[string]struct{}) []domain.Progress {
	snapshots := u.readLiveExternalRunSnapshots(ctx, skipTargets)
	if len(snapshots) == 0 {
		return nil
	}
	out := make([]domain.Progress, len(snapshots))
	for i, s := range snapshots {
		out[i] = s.progress
	}
	return out
}

func (u *BackupUseCase) readLiveExternalRunSnapshots(ctx context.Context, skipTargets map[string]struct{}) []externalRunSnapshot {
	dir := u.activeRunsDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []externalRunSnapshot
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		fullPath := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(fullPath) //nolint:gosec // app-managed active-run state file in 0700 runtime dir
		if err != nil {
			continue
		}
		var state externalActiveRunState
		if err := json.Unmarshal(raw, &state); err != nil || state.RunID == "" || state.ProfileID == "" || state.TargetID == "" {
			_ = os.Remove(fullPath)
			continue
		}
		targetKey := state.ProfileID + ":" + state.TargetID
		if _, skip := skipTargets[targetKey]; skip {
			continue
		}
		if !u.isExternalStateAlive(ctx, targetKey, state.PID) {
			_ = os.Remove(fullPath)
			continue
		}
		out = append(out, externalRunSnapshot{
			progress: domain.Progress{
				RunID:       state.RunID,
				ProfileID:   state.ProfileID,
				TargetID:    state.TargetID,
				Percent:     state.Percent,
				BytesDone:   state.BytesDone,
				BytesTotal:  state.BytesTotal,
				CurrentFile: state.CurrentFile,
				SpeedBps:    state.SpeedBps,
				External:    true,
			},
			operation: state.Operation,
		})
	}
	return out
}

func (u *BackupUseCase) isExternalStateAlive(ctx context.Context, targetKey string, pid int) bool {
	if pid > 0 && u.inspector != nil {
		return u.inspector.IsProcessAlive(pid)
	}
	if profileID := targetKeyProfileID(targetKey); profileID != "" {
		if u.isExternalLockHeld(ctx, profileLockKey(profileID)) {
			return true
		}
	}
	return u.isExternalLockHeld(ctx, targetKey)
}
