package domain

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	safeIdentifierRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	readDataSizeRe   = regexp.MustCompile(`^[1-9][0-9]*[KMGTP]?$`)
)

// ProfileID is a parsed, immutable profile identifier guaranteed safe for paths, tags, and timers.
type ProfileID struct {
	value string
}

// ParseProfileID parses and validates a raw profile identifier at the system boundary.
func ParseProfileID(raw string) (ProfileID, error) {
	trimmed := strings.TrimSpace(raw)
	if !safeIdentifierRe.MatchString(trimmed) || strings.Contains(trimmed, "..") {
		return ProfileID{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "profile.id",
			"reason": "must match [a-zA-Z0-9][a-zA-Z0-9._-]{0,63} without '..'",
		})
	}
	return ProfileID{value: trimmed}, nil
}

func (id ProfileID) String() string { return id.value }

// TargetID is a parsed, immutable target identifier guaranteed safe for lock files and scheduler units.
type TargetID struct {
	value string
}

// ParseTargetID parses and validates a raw target identifier at the system boundary.
func ParseTargetID(raw string) (TargetID, error) {
	trimmed := strings.TrimSpace(raw)
	if !safeIdentifierRe.MatchString(trimmed) || strings.Contains(trimmed, "..") {
		return TargetID{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "target.id",
			"reason": "must match [a-zA-Z0-9][a-zA-Z0-9._-]{0,63} without '..'",
		})
	}
	return TargetID{value: trimmed}, nil
}

func (id TargetID) String() string { return id.value }

// ReadDataSubset represents a parsed rotating or static restic --read-data-subset specification.
type ReadDataSubset struct {
	raw        string
	rotatable  bool
	totalParts int
}

// ParseReadDataSubset parses percentage (e.g. "10%"), fraction (e.g. "1/10"), size (e.g. "100M"), or empty subset specs.
func ParseReadDataSubset(raw string) (ReadDataSubset, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ReadDataSubset{}, nil
	}
	if strings.HasSuffix(trimmed, "%") {
		pctStr := strings.TrimSpace(strings.TrimSuffix(trimmed, "%"))
		pct, err := strconv.Atoi(pctStr)
		if err != nil || pct <= 0 || pct > 100 {
			return ReadDataSubset{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
				"field":  "maintenance.check_read_data_subset",
				"reason": "percentage must be an integer between 1% and 100%",
			})
		}
		total := 100 / pct
		if total < 1 {
			total = 1
		}
		return ReadDataSubset{raw: trimmed, rotatable: total > 1, totalParts: total}, nil
	}
	if parts := strings.Split(trimmed, "/"); len(parts) == 2 {
		num, err1 := strconv.Atoi(parts[0])
		den, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || num < 1 || den < 1 || num > den {
			return ReadDataSubset{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
				"field":  "maintenance.check_read_data_subset",
				"reason": "fraction must satisfy 1 <= n <= total",
			})
		}
		return ReadDataSubset{raw: trimmed, rotatable: false, totalParts: den}, nil
	}
	if readDataSizeRe.MatchString(trimmed) {
		return ReadDataSubset{raw: trimmed}, nil
	}
	return ReadDataSubset{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
		"field":  "maintenance.check_read_data_subset",
		"reason": "must be empty, percentage (1%-100%), fraction (n/m), or size (e.g. 100M)",
	})
}

// NextRotation computes the next subset token given the previously persisted cursor.
func (s ReadDataSubset) NextRotation(prevCursor string) string {
	if s.raw == "" {
		return ""
	}
	if !s.rotatable {
		if s.totalParts == 1 && strings.HasSuffix(s.raw, "%") {
			return "1/1"
		}
		return s.raw
	}
	nextIdx := 1
	if parts := strings.Split(strings.TrimSpace(prevCursor), "/"); len(parts) == 2 {
		prevIdx, err1 := strconv.Atoi(parts[0])
		prevTotal, err2 := strconv.Atoi(parts[1])
		if err1 == nil && err2 == nil && prevTotal == s.totalParts && prevIdx >= 1 {
			nextIdx = (prevIdx % s.totalParts) + 1
		}
	}
	return fmt.Sprintf("%d/%d", nextIdx, s.totalParts)
}

func (s ReadDataSubset) IsRotatable() bool { return s.rotatable }
func (s ReadDataSubset) String() string    { return s.raw }

// ValidatedRetention guarantees min_keep_guard >= 1 and non-negative GFS counts totaling >= min_keep_guard.
type ValidatedRetention struct {
	cfg RetentionConfig
}

// ParseRetention validates retention invariants and wraps them in a ValidatedRetention value object.
func ParseRetention(cfg RetentionConfig, profileID, targetID string) (ValidatedRetention, error) {
	if cfg.MinKeepGuard < 1 {
		return ValidatedRetention{}, NewCodedError(ErrCodeMinKeepGuard, map[string]any{
			"profile_id": profileID,
			"target_id":  targetID,
		})
	}
	if cfg.KeepLast < 0 || cfg.KeepDaily < 0 || cfg.KeepWeekly < 0 || cfg.KeepMonthly < 0 {
		return ValidatedRetention{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "target.retention",
			"reason": "retention counts must be non-negative",
		})
	}
	if cfg.KeepLast+cfg.KeepDaily+cfg.KeepWeekly+cfg.KeepMonthly < cfg.MinKeepGuard {
		return ValidatedRetention{}, NewCodedError(ErrCodeMinKeepGuard, map[string]any{
			"profile_id": profileID,
			"target_id":  targetID,
		})
	}
	if strings.TrimSpace(cfg.GroupBy) == "" {
		cfg.GroupBy = "tags"
	} else if !isValidRetentionGroupBy(cfg.GroupBy) {
		return ValidatedRetention{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "target.retention.group_by",
			"reason": "group_by must be a comma-separated combination of host, paths, tags, or none",
		})
	}
	return ValidatedRetention{cfg: cfg}, nil
}

func isValidRetentionGroupBy(raw string) bool {
	parts := strings.Split(raw, ",")
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		switch strings.TrimSpace(p) {
		case "host", "paths", "tags", "none":
		default:
			return false
		}
	}
	return true
}

func (r ValidatedRetention) Config() RetentionConfig { return r.cfg }

// SafePath is a cleaned filesystem path verified to be absolute, non-root, and non-symlink.
type SafePath struct {
	value string
}

// ParseSafeRestoreDir parses a restore destination path, requiring an absolute non-root, non-symlink directory.
func ParseSafeRestoreDir(raw string) (SafePath, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || hasPathControlChar(trimmed) {
		return SafePath{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "restore.target_dir",
			"reason": "destination directory must be a non-empty valid path",
		})
	}
	expanded, err := expandLeadingTilde(trimmed)
	if err != nil {
		return SafePath{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "restore.target_dir",
			"reason": "failed to resolve home directory for destination path",
		})
	}
	trimmed = expanded
	if !filepath.IsAbs(trimmed) {
		return SafePath{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "restore.target_dir",
			"reason": "destination directory must be an absolute path",
		})
	}
	cleaned := filepath.Clean(trimmed)
	if isRootPath(cleaned) {
		return SafePath{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "restore.target_dir",
			"reason": "refusing to restore directly into filesystem root directory",
		})
	}
	if info, err := os.Lstat(cleaned); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return SafePath{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "restore.target_dir",
			"reason": "destination directory must not be a symbolic link",
		})
	}
	resolved := resolveExistingPathPrefix(cleaned)
	if isRootPath(resolved) {
		return SafePath{}, NewCodedError(ErrCodeInvalidConfig, map[string]any{
			"field":  "restore.target_dir",
			"reason": "resolved destination directory must not be filesystem root",
		})
	}
	return SafePath{value: resolved}, nil
}

func hasPathControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isRootPath(p string) bool {
	cleaned := filepath.Clean(p)
	if cleaned == string(filepath.Separator) || cleaned == "." || cleaned == ".." {
		return true
	}
	vol := filepath.VolumeName(cleaned)
	if vol != "" && (cleaned == vol || cleaned == vol+string(filepath.Separator)) {
		return true
	}
	return filepath.Dir(cleaned) == cleaned
}

func resolveExistingPathPrefix(cleaned string) string {
	cur := cleaned
	suffix := make([]string, 0)
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

func (p SafePath) String() string { return p.value }

// ExpandHomePath expands a leading "~", "~/", or "~\" to the current user's home directory.
func ExpandHomePath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("resolve user home dir: %w", err)
		}
		if trimmed == "~" {
			return home, nil
		}
		return filepath.Join(home, trimmed[2:]), nil
	}
	return trimmed, nil
}

func expandLeadingTilde(p string) (string, error) {
	return ExpandHomePath(p)
}
