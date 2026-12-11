//declscope:namespace backup

package usecase

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
)

type cursorAdvancer interface {
	AdvanceCursor(ctx context.Context, key string, computeNext func(prev string) string) (string, error)
}

// RunMaintenanceWithKey guarantees idempotency for maintenance runs sharing the same non-empty key.
func (u *BackupUseCase) RunMaintenanceWithKey(ctx context.Context, profileID, targetID, mode string, trigger domain.TriggerSource, idempotencyKey string) (domain.RunRecord, error) {
	if idempotencyKey == "" {
		return u.RunMaintenance(ctx, profileID, targetID, mode, trigger)
	}
	key, err := domain.ParseIdempotencyKey(idempotencyKey)
	if err != nil {
		return domain.RunRecord{}, err
	}
	scopedKey := profileID + "\x00" + targetID + "\x00" + mode + "\x00" + key.String()
	return u.maintIdem.Do(ctx, scopedKey, func(callCtx context.Context) (domain.RunRecord, error) {
		return u.RunMaintenance(callCtx, profileID, targetID, mode, trigger)
	})
}

// RunMaintenance executes decoupled prune or rotating-subset check operations.
func (u *BackupUseCase) RunMaintenance(ctx context.Context, profileID, targetID, mode string, trigger domain.TriggerSource) (domain.RunRecord, error) {
	parsedMode, err := domain.ParseMaintenanceMode(mode)
	if err != nil {
		return domain.RunRecord{}, err
	}
	op := parsedMode.Operation()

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
	if !target.Enabled {
		return domain.RunRecord{}, domain.NewCodedError(domain.ErrCodeTargetDisabled, map[string]any{"target_id": targetID})
	}
	if op == domain.RunOpPrune {
		if err := config.EnsureWritable(target); err != nil {
			return domain.RunRecord{}, err
		}
	}

	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.RunRecord{}, domain.ProviderNotFoundError(target.Type)
	}

	startedAt := u.nowFn()
	runID := fmt.Sprintf("%s-%s-%s-%d", parsedMode.String(), profileID, targetID, startedAt.UnixNano())
	rec := domain.RunRecord{
		ID:            runID,
		ProfileID:     profileID,
		TargetID:      targetID,
		Operation:     op,
		TriggerSource: trigger,
		Status:        domain.RunStatusRunning,
		StartedAt:     startedAt,
	}

	if target.Type == "gdrive" {
		appendDetailLogEntry(&rec, domain.JSONLogEntry{
			Time:   u.nowFn().UTC().Format(time.RFC3339Nano),
			Level:  domain.LogLevelInfo,
			Source: domain.LogSourceKura,
			Event:  "maintenance_skipped",
			Msg:    "mirror target relies on primary local repository maintenance; skipping separate remote prune/check",
		})
		return u.finishRun(ctx, cfg, rec, domain.RunStatusSkipped, nil)
	}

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

	if err := provider.Preflight(runCtx, target); err != nil {
		status := domain.RunStatusFailed
		if domain.ErrorCode(err) == domain.ErrCodeTargetUnmounted {
			status = domain.RunStatusSkipped
		}
		return u.finishRun(ctx, cfg, rec, status, err)
	}

	spec, err := provider.ResolveRepo(runCtx, target)
	if err != nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, err)
	}

	passwordCmd := u.passwordCommand(target.PasswordKeyringKey)

	if op == domain.RunOpPrune {
		err = u.executeWithRecovery(runCtx, spec, passwordCmd, target.Recovery, func(attemptCtx context.Context) error {
			return u.engine.Prune(attemptCtx, spec, passwordCmd)
		})
		if err != nil {
			status := domain.RunStatusFailed
			if isRunCanceled(runCtx, err) {
				status = domain.RunStatusCanceled
			}
			return u.finishRun(ctx, cfg, rec, status, err)
		}
		return u.finishRun(ctx, cfg, rec, domain.RunStatusSuccess, nil)
	}

	subset, err := domain.ParseReadDataSubset(target.Maintenance.CheckReadDataSubset)
	if err != nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, err)
	}

	cursorKey := fmt.Sprintf("check_subset:%s:%s", profileID, targetID)
	var prevCursor string
	if u.history != nil {
		prevCursor, _ = u.history.GetCursor(runCtx, cursorKey)
	}
	nextSubset := subset.NextRotation(prevCursor)

	var checkRes domain.CheckResult
	err = u.executeWithRecovery(runCtx, spec, passwordCmd, target.Recovery, func(attemptCtx context.Context) error {
		var callErr error
		checkRes, callErr = u.engine.Check(attemptCtx, spec, domain.CheckRequest{
			PasswordCmd:    passwordCmd,
			ReadDataSubset: nextSubset,
		})
		return callErr
	})
	if checkRes.DetailLog != "" {
		appendDetailLogJSONL(&rec, checkRes.DetailLog, domain.LogSourceRestic, domain.LogLevelInfo, u.nowFn())
	}
	if err != nil {
		status := domain.RunStatusFailed
		if isRunCanceled(runCtx, err) {
			status = domain.RunStatusCanceled
		}
		return u.finishRun(ctx, cfg, rec, status, err)
	}

	if u.history != nil && strings.Contains(nextSubset, "/") {
		if adv, ok := u.history.(cursorAdvancer); ok {
			_, _ = adv.AdvanceCursor(ctx, cursorKey, subset.NextRotation)
		} else {
			_ = u.history.SetCursor(ctx, cursorKey, nextSubset)
		}
	}
	return u.finishRun(ctx, cfg, rec, domain.RunStatusSuccess, nil)
}
