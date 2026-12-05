package domain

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
			return NewCodedError(ErrCodeInvalidConfig, map[string]any{
				"field":  "profile.targets",
				"reason": "invariant violation: duplicate target id",
			})
		}
		seenTargets[t.ID] = struct{}{}
		if t.Primary {
			primaryCount++
		}
		if t.Mode == TargetModeReadWrite && t.Enabled && (t.Primary || !t.EffectiveInheritRetention()) {
			if _, err := ParseRetention(t.Retention, p.ID, t.ID); err != nil {
				return err
			}
		}
	}
	if primaryCount != 1 {
		return NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "profile.targets",
			"reason": "invariant violation: profile must have exactly one primary target",
		})
	}
	return nil
}

// CheckRunRecordInvariants enforces non-negative counters and monotonic timestamps on RunRecord.
func CheckRunRecordInvariants(rec RunRecord) error {
	if rec.FilesNew < 0 || rec.FilesChanged < 0 || rec.FilesUnmodified < 0 ||
		rec.BytesAdded < 0 || rec.BytesProcessed < 0 || rec.SkippedCount < 0 {
		return NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "run_record",
			"reason": "invariant violation: file and byte counters must be non-negative",
		})
	}
	if rec.FinishedAt != nil && rec.FinishedAt.Before(rec.StartedAt) {
		return NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "run_record.finished_at",
			"reason": "invariant violation: finished_at cannot precede started_at",
		})
	}
	return nil
}
