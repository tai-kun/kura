//declscope:namespace backup

package usecase

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
)

// RunMaintenance executes decoupled prune or rotating-subset check operations.
func (u *BackupUseCase) RunMaintenance(ctx context.Context, profileID, targetID, mode string, trigger domain.TriggerSource) (domain.RunRecord, error) {
	var op domain.RunOperation
	switch mode {
	case "prune":
		op = domain.RunOpPrune
	case "check":
		op = domain.RunOpCheck
	default:
		return domain.RunRecord{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "mode",
			"reason": "must be prune or check",
		})
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.RunRecord{}, err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	target, err := config.ResolveTarget(profile, targetID)
	if err != nil {
		return domain.RunRecord{}, err
	}
	if op == domain.RunOpPrune {
		if err := config.EnsureWritable(target); err != nil {
			return domain.RunRecord{}, err
		}
	}

	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.RunRecord{}, domain.NewCodedError(domain.ErrCodeProviderNotFound, map[string]any{"type": target.Type})
	}

	startedAt := u.nowFn()
	runID := fmt.Sprintf("%s-%s-%s-%d", mode, profileID, targetID, startedAt.UnixNano())
	rec := domain.RunRecord{
		ID:            runID,
		ProfileID:     profileID,
		TargetID:      targetID,
		Operation:     op,
		TriggerSource: trigger,
		Status:        domain.RunStatusRunning,
		StartedAt:     startedAt,
	}

	runCtx, untrack := u.trackRun(ctx, runID)
	defer untrack()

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
			return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, err)
		}
		return u.finishRun(ctx, cfg, rec, domain.RunStatusSuccess, nil)
	}

	cursorKey := fmt.Sprintf("check_subset:%s:%s", profileID, targetID)
	var prevCursor string
	if u.history != nil {
		prevCursor, _ = u.history.GetCursor(runCtx, cursorKey)
	}
	nextSubset := nextRotatingSubset(target.Maintenance.CheckReadDataSubset, prevCursor)

	var checkRes domain.CheckResult
	err = u.executeWithRecovery(runCtx, spec, passwordCmd, target.Recovery, func(attemptCtx context.Context) error {
		var callErr error
		checkRes, callErr = u.engine.Check(attemptCtx, spec, domain.CheckRequest{
			PasswordCmd:    passwordCmd,
			ReadDataSubset: nextSubset,
		})
		return callErr
	})
	rec.DetailLog = checkRes.DetailLog
	if err != nil {
		return u.finishRun(ctx, cfg, rec, domain.RunStatusFailed, err)
	}

	if u.history != nil && strings.Contains(nextSubset, "/") {
		_ = u.history.SetCursor(ctx, cursorKey, nextSubset)
	}
	return u.finishRun(ctx, cfg, rec, domain.RunStatusSuccess, nil)
}

func nextRotatingSubset(configured, prevCursor string) string {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return ""
	}
	if !strings.HasSuffix(configured, "%") {
		return configured
	}

	pctStr := strings.TrimSuffix(configured, "%")
	pct, err := strconv.Atoi(strings.TrimSpace(pctStr))
	if err != nil || pct <= 0 || pct > 100 {
		return configured
	}
	total := 100 / pct
	if total <= 1 {
		return "1/1"
	}

	nextIdx := 1
	if parts := strings.Split(prevCursor, "/"); len(parts) == 2 {
		prevIdx, err1 := strconv.Atoi(parts[0])
		prevTotal, err2 := strconv.Atoi(parts[1])
		if err1 == nil && err2 == nil && prevTotal == total && prevIdx >= 1 {
			nextIdx = (prevIdx % total) + 1
		}
	}
	return fmt.Sprintf("%d/%d", nextIdx, total)
}
