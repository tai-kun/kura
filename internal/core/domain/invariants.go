package domain

import "strings"

const (
	MaxRetryMaxAttempts       = 100
	MaxRetryInitialDelaySec   = 3600
	MaxAutoUnlockStaleMinutes = 10080
)

// FailureDefaultBehavior defines whether a subsystem defaults to Fail-Closed or Fail-Open on error.
type FailureDefaultBehavior string

const (
	FailureDefaultClosed FailureDefaultBehavior = "fail_closed"
	FailureDefaultOpen   FailureDefaultBehavior = "fail_open"
)

// FailureModeRule documents an authoritative business/security failure-mode contract.
type FailureModeRule struct {
	Subsystem string
	Behavior  FailureDefaultBehavior
	Rationale string
}

// FailureModeMatrix enumerates the mandatory Fail-Closed / Fail-Open defaults across Kura subsystems.
var FailureModeMatrix = []FailureModeRule{
	{
		Subsystem: "mount_guard",
		Behavior:  FailureDefaultClosed,
		Rationale: "Refuse backup/prune if mount_point or marker_file cannot be verified.",
	},
	{
		Subsystem: "release_signature_verification",
		Behavior:  FailureDefaultClosed,
		Rationale: "Refuse self-upgrade if ML-DSA-87 key, signature, or SHA256SUMS verification fails.",
	},
	{
		Subsystem: "auto_unlock_safety",
		Behavior:  FailureDefaultClosed,
		Rationale: "Refuse automatic unlock if host differs, PID is alive, lock is too fresh, or inspector is unavailable.",
	},
	{
		Subsystem: "retention_min_keep_guard",
		Behavior:  FailureDefaultClosed,
		Rationale: "Refuse forget/prune policies that could reduce retained snapshots below min_keep_guard >= 1.",
	},
	{
		Subsystem: "restore_destination_and_diag_path",
		Behavior:  FailureDefaultClosed,
		Rationale: "Refuse relative, root, symlink, or protected-directory output paths.",
	},
	{
		Subsystem: "startup_update_check",
		Behavior:  FailureDefaultOpen,
		Rationale: "Fall back to cached update status when offline or circuit breaker is open during non-forced checks.",
	},
	{
		Subsystem: "desktop_notifications_and_logs",
		Behavior:  FailureDefaultOpen,
		Rationale: "Notification or optional log read failures never abort a completed backup.",
	},
}

// CheckProfileInvariants enforces non-negotiable domain invariants for a Profile.
func CheckProfileInvariants(p Profile) error {
	if _, err := ParseProfileID(p.ID); err != nil {
		return err
	}
	primaryCount := 0
	seenTargets := make(map[string]struct{}, len(p.Targets))
	for _, t := range p.Targets {
		if _, err := ParseTargetID(t.ID); err != nil {
			return err
		}
		if _, dup := seenTargets[t.ID]; dup {
			return InvalidField("profile.targets", "invariant violation: duplicate target id")
		}
		seenTargets[t.ID] = struct{}{}
		if err := checkRecoveryBounds(t.Recovery); err != nil {
			return err
		}
		if t.Primary {
			primaryCount++
			if !t.Enabled {
				return InvalidField("profile.targets", "invariant violation: primary target must be enabled")
			}
			if (t.InheritSelection != nil && *t.InheritSelection) || (t.InheritRetention != nil && *t.InheritRetention) {
				return InvalidField("profile.targets", "invariant violation: primary target cannot inherit selection or retention")
			}
		}
		effectiveMode := t.Mode
		if effectiveMode == "" {
			effectiveMode = TargetModeReadWrite
		}
		if effectiveMode == TargetModeReadWrite && t.Enabled && (t.Primary || !t.EffectiveInheritRetention()) {
			if _, err := ParseRetention(t.Retention, p.ID, t.ID); err != nil {
				return err
			}
		}
	}
	if primaryCount != 1 {
		return InvalidField("profile.targets", "invariant violation: profile must have exactly one primary target")
	}
	return nil
}

//declscope:shared // shared recovery bounds validator across invariants.go and tests
func checkRecoveryBounds(rec RecoveryConfig) error {
	if rec.AutoUnlockStaleMinutes < 0 ||
		rec.RetryMaxAttempts < 0 ||
		rec.RetryInitialDelaySec < 0 ||
		rec.UploadLimitKiB < 0 ||
		rec.UploadLimitValue < 0 {
		return InvalidField("target.recovery", "recovery numeric values must be non-negative")
	}
	if rec.RetryMaxAttempts > MaxRetryMaxAttempts {
		return InvalidField("target.recovery.retry_max_attempts", "invariant violation: retry_max_attempts must not exceed 100")
	}
	if rec.RetryInitialDelaySec > MaxRetryInitialDelaySec {
		return InvalidField("target.recovery.retry_initial_delay_sec", "invariant violation: retry_initial_delay_sec must not exceed 3600")
	}
	if rec.AutoUnlockStaleMinutes > MaxAutoUnlockStaleMinutes {
		return InvalidField("target.recovery.auto_unlock_stale_minutes", "invariant violation: auto_unlock_stale_minutes must not exceed 10080")
	}
	if !IsValidUploadLimitUnit(rec.UploadLimitUnit) {
		return InvalidField("target.recovery.upload_limit_unit", "invariant violation: upload_limit_unit must be empty or one of kbps, Mbps, KiB, MiB")
	}
	if rec.UploadLimitUnit != "" && exceedsMaxUploadLimit(rec.UploadLimitValue, rec.UploadLimitUnit) {
		return InvalidField("target.recovery.upload_limit_value", "invariant violation: upload_limit_value exceeds maximum upload limit")
	}
	if rec.UploadLimitKiB > MaxUploadLimitKiB {
		return InvalidField("target.recovery.upload_limit_kib", "invariant violation: upload_limit_kib must not exceed 10000000")
	}
	return nil
}

func exceedsMaxUploadLimit(value int, unit UploadLimitUnit) bool {
	if value <= 0 {
		return false
	}
	v := int64(value)
	switch unit {
	case UploadLimitUnitKbps:
		return v > (int64(MaxUploadLimitKiB)*1024)/125
	case UploadLimitUnitMbps:
		return v > (int64(MaxUploadLimitKiB)*1024)/125000
	case UploadLimitUnitKiB:
		return v > int64(MaxUploadLimitKiB)
	case UploadLimitUnitMiB:
		return v > int64(MaxUploadLimitKiB)/1024
	default:
		return false
	}
}

// CheckRunRecordInvariants enforces identity, status, counter, and timestamp invariants on RunRecord.
func CheckRunRecordInvariants(rec RunRecord) error {
	if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.ProfileID) == "" || strings.TrimSpace(rec.TargetID) == "" {
		return InvalidField("run_record", "invariant violation: id, profile_id, and target_id must be non-empty")
	}
	if rec.StartedAt.IsZero() {
		return InvalidField("run_record.started_at", "invariant violation: started_at must be non-zero")
	}
	switch rec.Status {
	case RunStatusRunning:
		if rec.FinishedAt != nil {
			return InvalidField("run_record.finished_at", "invariant violation: running record must have nil finished_at")
		}
	case RunStatusSuccess, RunStatusWarning, RunStatusFailed, RunStatusCanceled, RunStatusSkipped:
		if rec.FinishedAt == nil {
			return InvalidField("run_record.finished_at", "invariant violation: terminal record must have non-nil finished_at")
		}
	default:
		return InvalidField("run_record.status", "invariant violation: invalid run status")
	}
	if rec.FilesNew < 0 || rec.FilesChanged < 0 || rec.FilesUnmodified < 0 ||
		rec.BytesAdded < 0 || rec.BytesProcessed < 0 || rec.SkippedCount < 0 {
		return InvalidField("run_record", "invariant violation: file and byte counters must be non-negative")
	}
	if rec.FinishedAt != nil && rec.FinishedAt.Before(rec.StartedAt) {
		return InvalidField("run_record.finished_at", "invariant violation: finished_at cannot precede started_at")
	}
	return nil
}
