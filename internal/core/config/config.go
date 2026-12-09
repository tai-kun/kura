package config

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func boolPtr(v bool) *bool { return &v }

const (
	MaxProfiles          = 100
	MaxProfileNameLen    = 120
	MaxPathLength        = 1024
	MaxPatternLength     = 512
	MaxScheduleLength    = 128
	MaxSelectionPaths    = 200
	MaxExcludePatterns   = 500
	MaxIncludePatterns   = 200
	MaxTargetsPerProfile = 20
	MaxPasswordLength    = 16384
	MinPasswordLength    = 12

	DefaultGDriveUploadLimitValue = 10
	DefaultGDriveUploadLimitUnit  = domain.UploadLimitUnitMbps
	DefaultGDriveUploadLimitKiB   = 1220
)

// ValidatePasswordKeyringKey verifies that a keyring key strictly follows Kura's namespace format.
func ValidatePasswordKeyringKey(key string) error {
	_, err := domain.ParseKeyringKey(key)
	return err
}

func validateScheduleExpr(field, raw string) error {
	if _, err := domain.ParseScheduleExpr(raw); err != nil {
		return domain.InvalidField(field, "invalid schedule expression")
	}
	return nil
}

func validateBinaryPath(field, raw, defaultName string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == defaultName {
		return nil
	}
	if utf8.RuneCountInString(trimmed) > MaxPathLength {
		return domain.InvalidField(field, fmt.Sprintf("must not exceed %d characters", MaxPathLength))
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return domain.InvalidField(field, "must not contain control characters")
		}
	}
	if !filepath.IsAbs(trimmed) {
		return domain.InvalidField(field, "custom binary path must be absolute")
	}
	return nil
}

// DefaultAppConfig returns a baseline AppConfig with safe local-first defaults.
func DefaultAppConfig(appVersion string) domain.AppConfig {
	return domain.AppConfig{
		Version: domain.CurrentConfigVersion,
		General: domain.GeneralConfig{
			Language:             "auto",
			LastSyncedAppVersion: appVersion,
		},
		Updates: domain.UpdatesConfig{
			CheckEnabled:       true,
			CheckIntervalHours: 24,
		},
		Binaries: domain.BinariesConfig{
			ResticPath: "restic",
			RclonePath: "rclone",
		},
		Notifications: domain.NotificationsConfig{
			OnSuccess: false,
			OnWarning: true,
			OnFailure: true,
		},
		Profiles: []domain.Profile{},
	}
}

// DefaultLocalRetention returns the recommended GFS retention preset for local targets.
func DefaultLocalRetention() domain.RetentionConfig {
	return domain.RetentionConfig{
		GroupBy:      "tags",
		KeepLast:     5,
		KeepDaily:    14,
		KeepWeekly:   8,
		KeepMonthly:  12,
		MinKeepGuard: 1,
	}
}

// DefaultGDriveRetention returns the recommended GFS retention preset for Google Drive targets.
func DefaultGDriveRetention() domain.RetentionConfig {
	return domain.RetentionConfig{
		GroupBy:      "tags",
		KeepLast:     3,
		KeepDaily:    7,
		KeepWeekly:   4,
		KeepMonthly:  6,
		MinKeepGuard: 1,
	}
}

// NewLocalFirstProfile creates a new profile with only the primary local target enabled.
func NewLocalFirstProfile(id, name string, paths []string, repoPath, mountPoint, markerFile string) domain.Profile {
	return domain.Profile{
		ID:                id,
		Name:              name,
		Enabled:           true,
		EmbedConfigInRepo: true,
		Targets: []domain.TargetConfig{
			{
				ID:                 "local",
				Type:               "local",
				Primary:            true,
				Mode:               domain.TargetModeReadWrite,
				Enabled:            true,
				Schedule:           "hourly",
				PasswordKeyringKey: fmt.Sprintf("kura:profile:%s:local", id),
				Options: map[string]any{
					"repo_path":   repoPath,
					"mount_point": mountPoint,
					"marker_file": markerFile,
				},
				Selection: domain.SelectionConfig{
					Paths:              slices.Clone(paths),
					RespectGitignore:   true,
					IncludeGitDir:      true,
					UseGlobalGitignore: false,
					Include:            []string{"**/.env", "**/.env.local"},
					Exclude:            []string{"**/node_modules/", "**/*.tmp", "**/target/"},
				},
				Retention: DefaultLocalRetention(),
				Maintenance: domain.MaintenanceConfig{
					PruneSchedule:       "Sun *-*-* 03:00:00",
					CheckSchedule:       "*-*-01 04:00:00",
					CheckReadDataSubset: "10%",
				},
				Recovery: domain.RecoveryConfig{
					AutoUnlockStaleMinutes: 30,
					RetryMaxAttempts:       4,
					RetryInitialDelaySec:   5,
					UploadLimitKiB:         0,
				},
			},
		},
	}
}

// NewGDriveProfile creates a Google Drive-only profile without requiring a local target.
func NewGDriveProfile(id, name string, paths []string, rcloneRemote, repoSubpath string) domain.Profile {
	if strings.TrimSpace(rcloneRemote) == "" {
		rcloneRemote = "kura-gdrive"
	}
	if strings.TrimSpace(repoSubpath) == "" {
		repoSubpath = "KuraBackups/" + id
	}
	return domain.Profile{
		ID:                id,
		Name:              name,
		Enabled:           true,
		EmbedConfigInRepo: true,
		Targets: []domain.TargetConfig{
			{
				ID:                 "gdrive",
				Type:               "gdrive",
				Primary:            true,
				Mode:               domain.TargetModeReadWrite,
				Enabled:            true,
				Schedule:           "daily",
				PasswordKeyringKey: fmt.Sprintf("kura:profile:%s:gdrive", id),
				Options: map[string]any{
					"rclone_remote":            rcloneRemote,
					"repo_subpath":             repoSubpath,
					"custom_client_id_enabled": false,
				},
				Selection: domain.SelectionConfig{
					Paths:              append([]string(nil), paths...),
					RespectGitignore:   true,
					IncludeGitDir:      true,
					UseGlobalGitignore: false,
					Include:            []string{"**/.env", "**/.env.local"},
					Exclude:            []string{"**/node_modules/", "**/*.tmp", "**/target/"},
				},
				Retention: domain.RetentionConfig{
					GroupBy:      "tags",
					KeepLast:     5,
					KeepDaily:    14,
					KeepWeekly:   8,
					KeepMonthly:  12,
					MinKeepGuard: 1,
				},
				Maintenance: domain.MaintenanceConfig{
					PruneSchedule:       "Sun *-*-* 04:00:00",
					CheckSchedule:       "*-*-15 04:30:00",
					CheckReadDataSubset: "5%",
				},
				Recovery: domain.RecoveryConfig{
					AutoUnlockStaleMinutes: 30,
					RetryMaxAttempts:       5,
					RetryInitialDelaySec:   10,
					UploadLimitKiB:         DefaultGDriveUploadLimitKiB,
					UploadLimitValue:       DefaultGDriveUploadLimitValue,
					UploadLimitUnit:        DefaultGDriveUploadLimitUnit,
				},
			},
		},
	}
}

// NewOptionalGDriveTarget returns a disabled Google Drive target inheriting local settings by default.
func NewOptionalGDriveTarget(profileID, rcloneRemote, repoSubpath string) domain.TargetConfig {
	return domain.TargetConfig{
		ID:                 "gdrive",
		Type:               "gdrive",
		Primary:            false,
		Mode:               domain.TargetModeReadWrite,
		Enabled:            false,
		Schedule:           "daily",
		PasswordKeyringKey: fmt.Sprintf("kura:profile:%s:gdrive", profileID),
		InheritSelection:   boolPtr(true),
		InheritRetention:   boolPtr(true),
		Options: map[string]any{
			"rclone_remote":            rcloneRemote,
			"repo_subpath":             repoSubpath,
			"custom_client_id_enabled": false,
		},
		Retention: DefaultGDriveRetention(),
		Maintenance: domain.MaintenanceConfig{
			PruneSchedule:       "Sun *-*-* 04:00:00",
			CheckSchedule:       "*-*-15 04:30:00",
			CheckReadDataSubset: "5%",
		},
		Recovery: domain.RecoveryConfig{
			AutoUnlockStaleMinutes: 30,
			RetryMaxAttempts:       5,
			RetryInitialDelaySec:   10,
			UploadLimitKiB:         DefaultGDriveUploadLimitKiB,
			UploadLimitValue:       DefaultGDriveUploadLimitValue,
			UploadLimitUnit:        DefaultGDriveUploadLimitUnit,
		},
	}
}

// FindProfile locates a profile by ID.
func FindProfile(cfg domain.AppConfig, profileID string) (domain.Profile, error) {
	for _, p := range cfg.Profiles {
		if p.ID == profileID {
			return p, nil
		}
	}
	return domain.Profile{}, domain.NewCodedError(domain.ErrCodeProfileNotFound, map[string]any{
		"profile_id": profileID,
	})
}

// FindPrimaryTarget returns the primary target within a profile.
func FindPrimaryTarget(profile domain.Profile) (domain.TargetConfig, bool) {
	for _, t := range profile.Targets {
		if t.Primary {
			return t, true
		}
	}
	return domain.TargetConfig{}, false
}

// ResolveTarget resolves a target by ID, dynamically applying primary selection/retention inheritance.
func ResolveTarget(profile domain.Profile, targetID string) (domain.TargetConfig, error) {
	var found *domain.TargetConfig
	for i := range profile.Targets {
		if profile.Targets[i].ID == targetID {
			found = &profile.Targets[i]
			break
		}
	}
	if found == nil {
		return domain.TargetConfig{}, domain.NewCodedError(domain.ErrCodeTargetNotFound, map[string]any{
			"profile_id": profile.ID,
			"target_id":  targetID,
		})
	}

	resolved := cloneTarget(*found)
	if !resolved.Primary {
		if primary, ok := FindPrimaryTarget(profile); ok {
			if resolved.EffectiveInheritSelection() {
				resolved.Selection = cloneSelection(primary.Selection)
			}
			if resolved.EffectiveInheritRetention() {
				resolved.Retention = primary.Retention
			}
		}
	}

	if resolved.Retention.GroupBy == "" {
		resolved.Retention.GroupBy = "tags"
	}
	if resolved.Mode == "" {
		resolved.Mode = domain.TargetModeReadWrite
	}
	resolved.Recovery.NormalizeUploadLimit()

	return resolved, nil
}

// DetachInheritance disables inheritance flags on an optional target and snapshots the primary values into it.
func DetachInheritance(profile *domain.Profile, targetID string, detachSelection, detachRetention bool) error {
	primary, hasPrimary := FindPrimaryTarget(*profile)
	for i := range profile.Targets {
		if profile.Targets[i].ID != targetID {
			continue
		}
		if profile.Targets[i].Primary {
			return nil
		}
		if detachSelection {
			if hasPrimary && profile.Targets[i].EffectiveInheritSelection() {
				profile.Targets[i].Selection = cloneSelection(primary.Selection)
			}
			profile.Targets[i].InheritSelection = boolPtr(false)
		}
		if detachRetention {
			if hasPrimary && profile.Targets[i].EffectiveInheritRetention() {
				profile.Targets[i].Retention = primary.Retention
			}
			profile.Targets[i].InheritRetention = boolPtr(false)
		}
		return nil
	}
	return domain.NewCodedError(domain.ErrCodeTargetNotFound, map[string]any{
		"profile_id": profile.ID,
		"target_id":  targetID,
	})
}

// EnsureWritable rejects write operations (backup, forget, prune, schedule) on restore_only targets.
func EnsureWritable(target domain.TargetConfig) error {
	if target.Mode == domain.TargetModeRestoreOnly {
		return domain.NewCodedError(domain.ErrCodeTargetRestoreOnly, map[string]any{
			"target_id": target.ID,
		})
	}
	return nil
}

// ValidateConfig checks structural, semantic, retention, and provider option invariants.
func ValidateConfig(cfg domain.AppConfig, registry port.DestinationRegistry) error {
	if cfg.Version != 0 && cfg.Version != domain.CurrentConfigVersion {
		return domain.InvalidField("version", "unsupported config version")
	}

	switch cfg.General.Language {
	case "", "auto", "ja", "ko", "zh-TW", "zh-CN", "en":
	default:
		return domain.InvalidField("general.language", "must be auto, ja, ko, zh-TW, zh-CN, or en")
	}

	if cfg.Updates.CheckIntervalHours < 0 {
		return domain.InvalidField("updates.check_interval_hours", "must be non-negative")
	}
	if err := validateBinaryPath("binaries.restic_path", cfg.Binaries.ResticPath, "restic"); err != nil {
		return err
	}
	if err := validateBinaryPath("binaries.rclone_path", cfg.Binaries.RclonePath, "rclone"); err != nil {
		return err
	}
	if len(cfg.Profiles) > MaxProfiles {
		return domain.InvalidField("profiles", fmt.Sprintf("must not exceed %d profiles", MaxProfiles))
	}

	seenProfiles := make(map[string]struct{}, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		if err := ValidateProfile(p, registry); err != nil {
			return err
		}
		if _, dup := seenProfiles[p.ID]; dup {
			return domain.InvalidField("profiles.id", fmt.Sprintf("duplicate profile id %q", p.ID))
		}
		seenProfiles[p.ID] = struct{}{}
	}
	return nil
}

// ValidateProfile validates a single profile and all of its targets.
func ValidateProfile(p domain.Profile, registry port.DestinationRegistry) error {
	if err := domain.CheckProfileInvariants(p); err != nil {
		return err
	}
	if strings.TrimSpace(p.Name) == "" {
		return domain.InvalidField("profile.name", "profile name is required")
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.Name)) > MaxProfileNameLen {
		return domain.InvalidField("profile.name", fmt.Sprintf("must not exceed %d characters", MaxProfileNameLen))
	}
	if len(p.Targets) > MaxTargetsPerProfile {
		return domain.InvalidField("profile.targets", fmt.Sprintf("must not exceed %d targets", MaxTargetsPerProfile))
	}

	for _, t := range p.Targets {
		if err := validateTarget(p, t, registry); err != nil {
			return err
		}
	}

	return nil
}

func validateTarget(p domain.Profile, t domain.TargetConfig, registry port.DestinationRegistry) error {
	if strings.TrimSpace(t.Type) == "" {
		return domain.InvalidField("target.type", "target type is required")
	}
	if t.Mode != "" && t.Mode != domain.TargetModeReadWrite && t.Mode != domain.TargetModeRestoreOnly {
		return domain.InvalidField("target.mode", "must be read_write or restore_only")
	}
	if strings.TrimSpace(t.PasswordKeyringKey) != "" {
		kk, err := domain.ParseKeyringKey(t.PasswordKeyringKey)
		if err != nil {
			return err
		}
		if !kk.MatchesNamespace(p.ID, t.ID) {
			return domain.InvalidField("target.password_keyring_key", "keyring key must match profile and target namespace")
		}
	}

	resolved, err := ResolveTarget(p, t.ID)
	if err != nil {
		return err
	}

	if resolved.Mode == domain.TargetModeReadWrite && resolved.Enabled {
		if _, err := domain.ParseRetention(resolved.Retention, p.ID, t.ID); err != nil {
			return err
		}
	} else if strings.TrimSpace(t.Retention.GroupBy) != "" {
		probe := t.Retention
		probe.MinKeepGuard = 1
		probe.KeepLast = 1
		if _, err := domain.ParseRetention(probe, p.ID, t.ID); err != nil {
			return err
		}
	}
	if _, err := domain.ParseReadDataSubset(t.Maintenance.CheckReadDataSubset); err != nil {
		return err
	}

	if err := validateScheduleExpr("target.schedule", t.Schedule); err != nil {
		return err
	}
	if err := validateScheduleExpr("target.maintenance.prune_schedule", t.Maintenance.PruneSchedule); err != nil {
		return err
	}
	if err := validateScheduleExpr("target.maintenance.check_schedule", t.Maintenance.CheckSchedule); err != nil {
		return err
	}

	if len(resolved.Selection.Paths) > MaxSelectionPaths {
		return domain.InvalidField("target.selection.paths", fmt.Sprintf("must not exceed %d entries", MaxSelectionPaths))
	}
	for _, src := range resolved.Selection.Paths {
		if utf8.RuneCountInString(src) > MaxPathLength {
			return domain.InvalidField("target.selection.paths", fmt.Sprintf("each path must not exceed %d characters", MaxPathLength))
		}
		if strings.IndexByte(src, 0) >= 0 {
			return domain.InvalidField("target.selection.paths", "path must not contain NUL byte")
		}
	}
	if len(resolved.Selection.Exclude) > MaxExcludePatterns {
		return domain.InvalidField("target.selection.exclude", fmt.Sprintf("must not exceed %d entries", MaxExcludePatterns))
	}
	for _, pat := range resolved.Selection.Exclude {
		if utf8.RuneCountInString(pat) > MaxPatternLength {
			return domain.InvalidField("target.selection.exclude", fmt.Sprintf("each pattern must not exceed %d characters", MaxPatternLength))
		}
	}
	if len(resolved.Selection.Include) > MaxIncludePatterns {
		return domain.InvalidField("target.selection.include", fmt.Sprintf("must not exceed %d entries", MaxIncludePatterns))
	}
	for _, pat := range resolved.Selection.Include {
		if utf8.RuneCountInString(pat) > MaxPatternLength {
			return domain.InvalidField("target.selection.include", fmt.Sprintf("each pattern must not exceed %d characters", MaxPatternLength))
		}
	}
	for k, v := range t.Options {
		if s, ok := v.(string); ok && utf8.RuneCountInString(s) > MaxPathLength {
			return domain.InvalidField("target.options."+k, fmt.Sprintf("must not exceed %d characters", MaxPathLength))
		}
	}

	if t.Type == "local" {
		if rawRepo, ok := t.Options["repo_path"].(string); ok && strings.TrimSpace(rawRepo) != "" {
			expandedRepo, err := domain.ExpandHomePath(rawRepo)
			if err != nil {
				expandedRepo = strings.TrimSpace(rawRepo)
			}
			cleanRepo := filepath.Clean(expandedRepo)
			for _, src := range resolved.Selection.Paths {
				expandedSrc, srcErr := domain.ExpandHomePath(src)
				if srcErr != nil {
					expandedSrc = strings.TrimSpace(src)
				}
				cleanSrc := filepath.Clean(expandedSrc)
				if cleanSrc == "" {
					continue
				}
				if isSameOrSubpath(cleanSrc, cleanRepo) {
					return domain.InvalidField(
						"target.options.repo_path",
						fmt.Sprintf("backup destination %q cannot be the same as or inside source %q", cleanRepo, cleanSrc),
					)
				}
			}
		}
	}

	if registry != nil {
		provider, ok := registry.Get(t.Type)
		if !ok {
			return domain.ProviderNotFoundError(t.Type)
		}
		if err := provider.ValidateOptions(t.Options); err != nil {
			return err
		}
	}

	return nil
}

// BuildScheduleJobs derives native OS scheduler jobs for all active read-write targets.
func BuildScheduleJobs(cfg domain.AppConfig, binaryPath string) []domain.ScheduleJob {
	if binaryPath == "" {
		binaryPath = "kura"
	}

	var jobs []domain.ScheduleJob
	for _, p := range cfg.Profiles {
		if !p.Enabled {
			continue
		}
		for _, t := range p.Targets {
			if !t.Enabled || t.Mode == domain.TargetModeRestoreOnly {
				continue
			}
			if sched := strings.TrimSpace(t.Schedule); sched != "" {
				jobs = append(jobs, domain.ScheduleJob{
					ID:         fmt.Sprintf("backup-%s-%s", p.ID, t.ID),
					OnCalendar: sched,
					Command:    []string{binaryPath, "run", "--profile", p.ID, "--target", t.ID},
					Persistent: true,
				})
			}
			if t.Type != "gdrive" {
				if sched := strings.TrimSpace(t.Maintenance.PruneSchedule); sched != "" {
					jobs = append(jobs, domain.ScheduleJob{
						ID:         fmt.Sprintf("prune-%s-%s", p.ID, t.ID),
						OnCalendar: sched,
						Command:    []string{binaryPath, "maintain", "--profile", p.ID, "--target", t.ID, "--mode", "prune"},
						Persistent: true,
					})
				}
				if sched := strings.TrimSpace(t.Maintenance.CheckSchedule); sched != "" {
					jobs = append(jobs, domain.ScheduleJob{
						ID:         fmt.Sprintf("check-%s-%s", p.ID, t.ID),
						OnCalendar: sched,
						Command:    []string{binaryPath, "maintain", "--profile", p.ID, "--target", t.ID, "--mode", "check"},
						Persistent: true,
					})
				}
			}
		}
	}
	return jobs
}

func cloneTarget(t domain.TargetConfig) domain.TargetConfig {
	cp := t
	cp.Selection = cloneSelection(t.Selection)
	if t.Options != nil {
		cp.Options = make(map[string]any, len(t.Options))
		for k, v := range t.Options {
			cp.Options[k] = v
		}
	}
	if t.InheritSelection != nil {
		cp.InheritSelection = boolPtr(*t.InheritSelection)
	}
	if t.InheritRetention != nil {
		cp.InheritRetention = boolPtr(*t.InheritRetention)
	}
	return cp
}

func cloneSelection(s domain.SelectionConfig) domain.SelectionConfig {
	return domain.SelectionConfig{
		Paths:              slices.Clone(s.Paths),
		RespectGitignore:   s.RespectGitignore,
		IncludeGitDir:      s.IncludeGitDir,
		UseGlobalGitignore: s.UseGlobalGitignore,
		Include:            slices.Clone(s.Include),
		Exclude:            slices.Clone(s.Exclude),
	}
}

func normalizePathForContainment(p string) (string, error) {
	abs, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return "", err
	}
	cur := abs
	suffix := make([]string, 0)
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			abs = filepath.Clean(resolved)
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	return abs, nil
}

func isSameOrSubpath(parent, candidate string) bool {
	normParent, err1 := normalizePathForContainment(parent)
	normCand, err2 := normalizePathForContainment(candidate)
	if err1 != nil || err2 != nil {
		return true
	}
	rel, err := filepath.Rel(normParent, normCand)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
