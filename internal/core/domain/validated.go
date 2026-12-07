package domain

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxScheduleExprLen = 128
	maxIdempotencyLen  = 128
)

var (
	safeIdentifierRe     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	readDataSizeRe       = regexp.MustCompile(`^[1-9][0-9]*[KMGTP]?$`)
	snapshotHexIDRe      = regexp.MustCompile(`^[a-fA-F0-9]{4,64}$`)
	scheduleExprRe       = regexp.MustCompile(`^[a-zA-Z0-9*:,./ -]{1,128}$`)
	passwordKeyringKeyRe = regexp.MustCompile(`^kura:profile:[a-zA-Z0-9._-]+:[a-zA-Z0-9._-]+$`)
	idempotencyKeyRe     = regexp.MustCompile(`^[a-zA-Z0-9._:/-]{1,128}$`)
)

// ProfileID is a parsed, immutable profile identifier guaranteed safe for paths, tags, and timers.
type ProfileID struct {
	value string
}

// ParseProfileID parses and validates a raw profile identifier at the system boundary.
func ParseProfileID(raw string) (ProfileID, error) {
	trimmed := strings.TrimSpace(raw)
	if !safeIdentifierRe.MatchString(trimmed) || strings.Contains(trimmed, "..") {
		return ProfileID{}, InvalidField("profile.id", "must match [a-zA-Z0-9][a-zA-Z0-9._-]{0,63} without '..'")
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
		return TargetID{}, InvalidField("target.id", "must match [a-zA-Z0-9][a-zA-Z0-9._-]{0,63} without '..'")
	}
	return TargetID{value: trimmed}, nil
}

func (id TargetID) String() string { return id.value }

// SnapshotID is a parsed, immutable restic snapshot identifier ("latest" or a 4-64 char hex ID).
type SnapshotID struct {
	value string
}

// ParseSnapshotID parses and validates a snapshot identifier at the system boundary.
func ParseSnapshotID(raw string) (SnapshotID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "latest" && !snapshotHexIDRe.MatchString(trimmed) {
		return SnapshotID{}, InvalidField("snapshot.id", "must be 'latest' or a 4-64 character hexadecimal snapshot ID")
	}
	return SnapshotID{value: trimmed}, nil
}

func (id SnapshotID) String() string { return id.value }

// ScheduleExpr is a parsed, injection-safe OS scheduler expression (may be empty for manual-only targets).
type ScheduleExpr struct {
	value string
}

// ParseScheduleExpr parses and validates a schedule expression for the given config field.
func ParseScheduleExpr(raw string) (ScheduleExpr, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ScheduleExpr{}, nil
	}
	if utf8.RuneCountInString(trimmed) > maxScheduleExprLen {
		return ScheduleExpr{}, InvalidField("schedule", fmt.Sprintf("must not exceed %d characters", maxScheduleExprLen))
	}
	if !scheduleExprRe.MatchString(trimmed) {
		return ScheduleExpr{}, InvalidField("schedule", "contains disallowed characters or control characters")
	}
	if hasOutOfRangeScheduleTime(trimmed) {
		return ScheduleExpr{}, InvalidField("schedule", "contains out-of-range schedule time or day")
	}
	return ScheduleExpr{value: trimmed}, nil
}

func (s ScheduleExpr) String() string { return s.value }
func (s ScheduleExpr) IsEmpty() bool  { return s.value == "" }

// KeyringKey is a parsed keyring key strictly conforming to the kura:profile:<profile>:<target> namespace.
type KeyringKey struct {
	value string
}

// ParseKeyringKey parses and validates a keyring key at the system boundary.
func ParseKeyringKey(raw string) (KeyringKey, error) {
	trimmed := strings.TrimSpace(raw)
	if !passwordKeyringKeyRe.MatchString(trimmed) || strings.Contains(trimmed, "..") {
		return KeyringKey{}, InvalidField("target.password_keyring_key", "must match kura:profile:<profile>:<target>")
	}
	return KeyringKey{value: trimmed}, nil
}

func (k KeyringKey) String() string { return k.value }

// MatchesNamespace reports whether the keyring key belongs to the given profile and target IDs.
func (k KeyringKey) MatchesNamespace(profileID, targetID string) bool {
	return k.value == fmt.Sprintf("kura:profile:%s:%s", profileID, targetID)
}

// RcloneRemoteName is a parsed, safe rclone remote identifier.
type RcloneRemoteName struct {
	value string
}

// ParseRcloneRemoteName parses and validates an rclone remote name at the system boundary.
func ParseRcloneRemoteName(raw string) (RcloneRemoteName, error) {
	trimmed := strings.TrimSpace(raw)
	if !safeIdentifierRe.MatchString(trimmed) || strings.Contains(trimmed, "..") {
		return RcloneRemoteName{}, InvalidField("options.rclone_remote", "must match [a-zA-Z0-9][a-zA-Z0-9._-]{0,63} without '..'")
	}
	return RcloneRemoteName{value: trimmed}, nil
}

func (r RcloneRemoteName) String() string { return r.value }

// IdempotencyKey is a parsed, bounded client-supplied idempotency key.
type IdempotencyKey struct {
	value string
}

// ParseIdempotencyKey parses and validates an idempotency key (1-128 safe ASCII characters).
func ParseIdempotencyKey(raw string) (IdempotencyKey, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 0 || len(trimmed) > maxIdempotencyLen || !idempotencyKeyRe.MatchString(trimmed) {
		return IdempotencyKey{}, InvalidField("idempotency_key", "must be 1-128 characters matching [a-zA-Z0-9._:/-]")
	}
	return IdempotencyKey{value: trimmed}, nil
}

func (k IdempotencyKey) String() string { return k.value }

// ValidatedTriggerSource is a parsed backup/maintenance trigger source ("manual" or "schedule").
type ValidatedTriggerSource struct {
	value TriggerSource
}

// ParseTriggerSource parses and validates a trigger source string.
func ParseTriggerSource(raw string) (ValidatedTriggerSource, error) {
	switch TriggerSource(strings.TrimSpace(raw)) {
	case TriggerManual:
		return ValidatedTriggerSource{value: TriggerManual}, nil
	case TriggerSchedule:
		return ValidatedTriggerSource{value: TriggerSchedule}, nil
	default:
		return ValidatedTriggerSource{}, InvalidField("trigger", "must be manual or schedule")
	}
}

func (t ValidatedTriggerSource) Value() TriggerSource { return t.value }
func (t ValidatedTriggerSource) String() string       { return string(t.value) }

// ValidatedMaintenanceMode is a parsed maintenance mode ("prune" or "check").
type ValidatedMaintenanceMode struct {
	value string
}

// ParseMaintenanceMode parses and validates a maintenance mode string.
func ParseMaintenanceMode(raw string) (ValidatedMaintenanceMode, error) {
	switch strings.TrimSpace(raw) {
	case "prune":
		return ValidatedMaintenanceMode{value: "prune"}, nil
	case "check":
		return ValidatedMaintenanceMode{value: "check"}, nil
	default:
		return ValidatedMaintenanceMode{}, InvalidField("mode", "must be prune or check")
	}
}

func (m ValidatedMaintenanceMode) String() string { return m.value }

// Operation maps the validated maintenance mode to its RunOperation constant.
func (m ValidatedMaintenanceMode) Operation() RunOperation {
	if m.value == "prune" {
		return RunOpPrune
	}
	return RunOpCheck
}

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
			return ReadDataSubset{}, InvalidField("maintenance.check_read_data_subset", "percentage must be an integer between 1% and 100%")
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
			return ReadDataSubset{}, InvalidField("maintenance.check_read_data_subset", "fraction must satisfy 1 <= n <= total")
		}
		return ReadDataSubset{raw: trimmed, rotatable: false, totalParts: den}, nil
	}
	if readDataSizeRe.MatchString(trimmed) {
		return ReadDataSubset{raw: trimmed}, nil
	}
	return ReadDataSubset{}, InvalidField("maintenance.check_read_data_subset", "must be empty, percentage (1%-100%), fraction (n/m), or size (e.g. 100M)")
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
		return ValidatedRetention{}, InvalidField("target.retention", "retention counts must be non-negative")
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
		return ValidatedRetention{}, InvalidField("target.retention.group_by", "group_by must be 'none' alone or a unique comma-separated combination of host, paths, tags")
	}
	return ValidatedRetention{cfg: cfg}, nil
}

func isValidRetentionGroupBy(raw string) bool {
	parts := strings.Split(raw, ",")
	if len(parts) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		switch tok {
		case "none":
			if len(parts) != 1 {
				return false
			}
		case "host", "paths", "tags":
		default:
			return false
		}
		if _, dup := seen[tok]; dup {
			return false
		}
		seen[tok] = struct{}{}
	}
	return len(seen) > 0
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
		return SafePath{}, InvalidField("restore.target_dir", "destination directory must be a non-empty valid path")
	}
	expanded, err := expandLeadingTilde(trimmed)
	if err != nil {
		return SafePath{}, InvalidField("restore.target_dir", "failed to resolve home directory for destination path")
	}
	trimmed = expanded
	if !filepath.IsAbs(trimmed) {
		return SafePath{}, InvalidField("restore.target_dir", "destination directory must be an absolute path")
	}
	cleaned := filepath.Clean(trimmed)
	if isRootPath(cleaned) {
		return SafePath{}, InvalidField("restore.target_dir", "refusing to restore directly into filesystem root directory")
	}
	if info, err := os.Lstat(cleaned); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return SafePath{}, InvalidField("restore.target_dir", "destination directory must not be a symbolic link")
	}
	resolved := resolveExistingPathPrefix(cleaned)
	if isRootPath(resolved) {
		return SafePath{}, InvalidField("restore.target_dir", "resolved destination directory must not be filesystem root")
	}
	return SafePath{value: resolved}, nil
}

// ParseSafeDiagnosticZipPath parses a diagnostic ZIP output path and rejects symlinks, non-.zip extensions,
// and locations inside any protected application directory.
func ParseSafeDiagnosticZipPath(raw string, protectedDirs ...string) (SafePath, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return SafePath{}, InvalidField("out_path", "diagnostic output path must be an absolute .zip path")
	}
	if hasPathControlChar(trimmed) {
		return SafePath{}, InvalidField("out_path", "diagnostic output path contains control characters")
	}
	expanded, err := expandLeadingTilde(trimmed)
	if err != nil {
		return SafePath{}, InvalidField("out_path", "failed to resolve home directory")
	}
	trimmed = expanded
	if !filepath.IsAbs(trimmed) {
		return SafePath{}, InvalidField("out_path", "diagnostic output path must be an absolute .zip path")
	}
	cleaned := filepath.Clean(trimmed)
	if !strings.EqualFold(filepath.Ext(cleaned), ".zip") {
		return SafePath{}, InvalidField("out_path", "diagnostic output file must have .zip extension")
	}
	if info, err := os.Lstat(cleaned); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return SafePath{}, IOError(nil, "refusing to overwrite symbolic link")
	}
	resolvedOut := resolveExistingPathPrefix(cleaned)
	for _, protected := range protectedDirs {
		if strings.TrimSpace(protected) == "" {
			continue
		}
		resolvedProtected := resolveExistingPathPrefix(protected)
		if isPathWithinDir(resolvedProtected, resolvedOut) {
			return SafePath{}, InvalidField("out_path", "refusing to write diagnostic archive inside application config or data directory")
		}
	}
	return SafePath{value: resolvedOut}, nil
}

func isPathWithinDir(dir, candidate string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		dir = strings.ToLower(dir)
		candidate = strings.ToLower(candidate)
	}
	rel, err := filepath.Rel(dir, candidate)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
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
