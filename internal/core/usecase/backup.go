package usecase

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/resilience"
	"github.com/tai-kun/kura/internal/core/scanner"
)

const (
	maxIdempotentEntries = 256
	progressSinkCapacity = 64
	progressSendTimeout  = 50 * time.Millisecond
)

//declscope:shared // shared history persistence timeout across usecase workflows
const historyRecordTimeout = 5 * time.Second

// BackupUseCase coordinates backups, dry-runs, auto-unlock, retries, and cancellation.
type BackupUseCase struct {
	configStore  port.ConfigStore
	history      port.HistoryStore
	registry     port.DestinationRegistry
	engine       port.SnapshotEngine
	locker       port.ProcessLocker
	inspector    port.ProcessInspector
	notifier     port.Notifier
	translator   port.Translator
	locale       port.LocaleDetector
	events       port.EventSink
	scanner      *scanner.Scanner
	binaryPath   string
	profileCodec ProfileCodec
	nowFn        func() time.Time
	sleepFn      func(ctx context.Context, d time.Duration) error

	breakers     *resilience.KeyedBreakers
	backupIdem   *resilience.IdempotencyGuard[domain.RunRecord]
	maintIdem    *resilience.IdempotencyGuard[domain.RunRecord]
	maxRetryTime time.Duration

	targetMu      *resilience.OrderedMutex
	activeTargets map[string]struct{}

	runMu      *resilience.OrderedMutex
	activeRuns map[string]*activeRun
}

type activeRun struct {
	cancel   context.CancelFunc
	progress domain.Progress
}

// BackupDeps groups dependencies injected into BackupUseCase.
type BackupDeps struct {
	ConfigStore  port.ConfigStore
	History      port.HistoryStore
	Registry     port.DestinationRegistry
	Engine       port.SnapshotEngine
	Locker       port.ProcessLocker
	Inspector    port.ProcessInspector
	Notifier     port.Notifier
	Translator   port.Translator
	Locale       port.LocaleDetector
	Events       port.EventSink
	Scanner      *scanner.Scanner
	BinaryPath   string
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
		configStore:   deps.ConfigStore,
		history:       deps.History,
		registry:      deps.Registry,
		engine:        deps.Engine,
		locker:        deps.Locker,
		inspector:     deps.Inspector,
		notifier:      deps.Notifier,
		translator:    deps.Translator,
		locale:        deps.Locale,
		events:        deps.Events,
		scanner:       sc,
		binaryPath:    bin,
		profileCodec:  deps.ProfileCodec,
		nowFn:         func() time.Time { return time.Now().UTC() },
		sleepFn:       sleepWithContext,
		breakers:      resilience.NewKeyedBreakers(3, 60*time.Second),
		backupIdem:    resilience.NewIdempotencyGuard[domain.RunRecord](maxIdempotentEntries),
		maintIdem:     resilience.NewIdempotencyGuard[domain.RunRecord](maxIdempotentEntries),
		maxRetryTime:  15 * time.Minute,
		targetMu:      resilience.NewOrderedMutex(resilience.RankTarget, "backup.targets"),
		activeTargets: make(map[string]struct{}),
		runMu:         resilience.NewOrderedMutex(resilience.RankRun, "backup.runs"),
		activeRuns:    make(map[string]*activeRun),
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

// ListActiveProgress returns the latest progress snapshot for each currently active run.
func (u *BackupUseCase) ListActiveProgress() []domain.Progress {
	u.runMu.Lock()
	defer u.runMu.Unlock()
	out := make([]domain.Progress, 0, len(u.activeRuns))
	for _, ar := range u.activeRuns {
		out = append(out, ar.progress)
	}
	slices.SortFunc(out, func(a, b domain.Progress) int {
		return strings.Compare(a.RunID, b.RunID)
	})
	return out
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

func (u *BackupUseCase) trackRun(ctx context.Context, runID string) (context.Context, func()) {
	runCtx, cancel := context.WithCancel(ctx)
	u.runMu.Lock()
	u.activeRuns[runID] = &activeRun{
		cancel:   cancel,
		progress: domain.Progress{RunID: runID},
	}
	u.runMu.Unlock()
	return runCtx, func() {
		cancel()
		u.runMu.Lock()
		delete(u.activeRuns, runID)
		u.runMu.Unlock()
	}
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
func (u *BackupUseCase) RunBackup(ctx context.Context, profileID, targetID string, trigger domain.TriggerSource) (domain.RunRecord, error) {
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

	startedAt := u.nowFn()
	runID := fmt.Sprintf("%s-%s-%d", profileID, targetID, startedAt.UnixNano())
	rec := domain.RunRecord{
		ID:            runID,
		ProfileID:     profileID,
		TargetID:      targetID,
		Operation:     domain.RunOpBackup,
		TriggerSource: trigger,
		Status:        domain.RunStatusRunning,
		StartedAt:     startedAt,
	}

	targetKey := fmt.Sprintf("%s:%s", profileID, targetID)
	if !u.acquireInProcessTarget(targetKey) {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusSkipped, domain.NewCodedError(domain.ErrCodeProcessLocked, map[string]any{"lock_key": targetKey}))
	}
	defer u.releaseInProcessTarget(targetKey)

	runCtx, untrack := u.trackRun(ctx, runID)
	defer untrack()
	u.updateRunProgress(domain.Progress{
		RunID:     runID,
		ProfileID: profileID,
		TargetID:  targetID,
	})

	if u.locker != nil {
		lockKey := fmt.Sprintf("%s:%s", profileID, targetID)
		release, lockErr := u.locker.Acquire(runCtx, lockKey)
		if lockErr != nil {
			return u.finishRun(ctx, cfg, rec, domain.RunStatusSkipped, lockErr)
		}
		defer func() { _ = release() }()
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

	if profile.EmbedConfigInRepo {
		if embeddedPath, cleanup, embedErr := writeEmbeddedProfileSnapshot(profile, u.profileCodec); embedErr == nil {
			defer cleanup()
			files = append(files, embeddedPath)
		}
	}

	passwordCmd := u.passwordCommand(target.PasswordKeyringKey)
	tags := []string{"profile:" + profile.ID}

	var progressSink *resilience.BackpressureSink[domain.Progress]
	var droppedProgress atomic.Int64
	if u.events != nil {
		progressSink = resilience.NewBackpressureSink(progressSinkCapacity, progressSendTimeout, u.events.EmitBackupProgress)
		defer progressSink.Close()
	}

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
				if domain.ErrorCode(initErr) != domain.ErrCodeEngineTransient {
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
			appendDetailLog(&rec, domain.RedactSecrets(backupRes.DetailLog))
		}
		if dropped := droppedProgress.Load(); dropped > 0 {
			appendDetailLog(&rec, fmt.Sprintf("backpressure: dropped %d progress events", dropped))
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
	rec.DetailLog = domain.RedactSecrets(backupRes.DetailLog)
	if dropped := droppedProgress.Load(); dropped > 0 {
		appendDetailLog(&rec, fmt.Sprintf("backpressure: dropped %d progress events", dropped))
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
		appendDetailLog(&rec, "min_keep_guard triggered: retention forget skipped to preserve minimum snapshots")
	}
	if rec.SkippedCount > 0 {
		finalStatus = domain.RunStatusWarning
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

func appendDetailLog(rec *domain.RunRecord, msg string) {
	if msg == "" {
		return
	}
	if rec.DetailLog == "" {
		rec.DetailLog = msg
		return
	}
	rec.DetailLog += "\n" + msg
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
		func(callErr error) bool { return domain.ErrorCode(callErr) == domain.ErrCodeEngineTransient },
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

	var retryDeadline time.Time
	unlockedOnce := false
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return domain.WrapCodedError(domain.ErrCodeEngineTransient, err, map[string]any{"detail": err.Error()})
			}
			return domain.WrapCodedError(domain.ErrCodeCanceled, err, nil)
		}
		if attempt >= 1 && u.maxRetryTime > 0 && !retryDeadline.IsZero() && u.nowFn().After(retryDeadline) {
			return domain.NewCodedError(domain.ErrCodeEngineTransient, map[string]any{"detail": "retry liveness budget exceeded"})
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

		if code != domain.ErrCodeEngineTransient || attempt == maxAttempts-1 {
			return err
		}
		if retryDeadline.IsZero() && u.maxRetryTime > 0 {
			retryDeadline = u.nowFn().Add(u.maxRetryTime)
		}

		backoff := computeBackoff(baseDelay, attempt)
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
		if errMsg := domain.RedactSecrets(formatRunErrorDetail(runErr)); errMsg != "" && !strings.Contains(rec.DetailLog, errMsg) {
			appendDetailLog(&rec, errMsg)
		}
	}
	if rec.DetailLog != "" {
		rec.DetailLog = domain.RedactSecrets(rec.DetailLog)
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
	if runErr != nil {
		params["detail"] = u.translator.T(lang, rec.ErrorCode, rec.ErrorParams)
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
