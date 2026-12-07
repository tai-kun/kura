package domain

const CurrentConfigVersion = 1

type TargetMode string

const (
	TargetModeReadWrite   TargetMode = "read_write"
	TargetModeRestoreOnly TargetMode = "restore_only"
)

type AppConfig struct {
	Version       int                 `toml:"version" json:"version"`
	General       GeneralConfig       `toml:"general" json:"general"`
	Updates       UpdatesConfig       `toml:"updates" json:"updates"`
	Binaries      BinariesConfig      `toml:"binaries" json:"binaries"`
	Notifications NotificationsConfig `toml:"notifications" json:"notifications"`
	Profiles      []Profile           `toml:"profiles" json:"profiles"`
}

type GeneralConfig struct {
	Language             string `toml:"language" json:"language"`
	LastSyncedAppVersion string `toml:"last_synced_app_version" json:"lastSyncedAppVersion"`
}

type UpdatesConfig struct {
	CheckEnabled       bool   `toml:"check_enabled" json:"checkEnabled"`
	CheckIntervalHours int    `toml:"check_interval_hours" json:"checkIntervalHours"`
	SkippedVersion     string `toml:"skipped_version" json:"skippedVersion"`
}

type BinariesConfig struct {
	ResticPath string `toml:"restic_path" json:"resticPath"`
	RclonePath string `toml:"rclone_path" json:"rclonePath"`
}

type NotificationsConfig struct {
	OnSuccess bool `toml:"on_success" json:"onSuccess"`
	OnWarning bool `toml:"on_warning" json:"onWarning"`
	OnFailure bool `toml:"on_failure" json:"onFailure"`
}

type Profile struct {
	ID                string         `toml:"id" json:"id"`
	Name              string         `toml:"name" json:"name"`
	Enabled           bool           `toml:"enabled" json:"enabled"`
	EmbedConfigInRepo bool           `toml:"embed_config_in_repo" json:"embedConfigInRepo"`
	Targets           []TargetConfig `toml:"targets" json:"targets"`
}

type TargetConfig struct {
	ID                 string            `toml:"id" json:"id"`
	Type               string            `toml:"type" json:"type"`
	Primary            bool              `toml:"primary" json:"primary"`
	Mode               TargetMode        `toml:"mode" json:"mode"`
	Enabled            bool              `toml:"enabled" json:"enabled"`
	Schedule           string            `toml:"schedule" json:"schedule"`
	PasswordKeyringKey string            `toml:"password_keyring_key" json:"passwordKeyringKey"`
	InheritSelection   *bool             `toml:"inherit_selection,omitempty" json:"inheritSelection,omitempty"`
	InheritRetention   *bool             `toml:"inherit_retention,omitempty" json:"inheritRetention,omitempty"`
	Options            map[string]any    `toml:"options" json:"options"`
	Selection          SelectionConfig   `toml:"selection" json:"selection"`
	Retention          RetentionConfig   `toml:"retention" json:"retention"`
	Maintenance        MaintenanceConfig `toml:"maintenance" json:"maintenance"`
	Recovery           RecoveryConfig    `toml:"recovery" json:"recovery"`
}

type SelectionConfig struct {
	Paths              []string `toml:"paths" json:"paths"`
	RespectGitignore   bool     `toml:"respect_gitignore" json:"respectGitignore"`
	IncludeGitDir      bool     `toml:"include_git_dir" json:"includeGitDir"`
	UseGlobalGitignore bool     `toml:"use_global_gitignore" json:"useGlobalGitignore"`
	Include            []string `toml:"include" json:"include"`
	Exclude            []string `toml:"exclude" json:"exclude"`
}

type RetentionConfig struct {
	GroupBy      string `toml:"group_by" json:"groupBy"`
	KeepLast     int    `toml:"keep_last" json:"keepLast"`
	KeepDaily    int    `toml:"keep_daily" json:"keepDaily"`
	KeepWeekly   int    `toml:"keep_weekly" json:"keepWeekly"`
	KeepMonthly  int    `toml:"keep_monthly" json:"keepMonthly"`
	MinKeepGuard int    `toml:"min_keep_guard" json:"minKeepGuard"`
}

type MaintenanceConfig struct {
	PruneSchedule       string `toml:"prune_schedule" json:"pruneSchedule"`
	CheckSchedule       string `toml:"check_schedule" json:"checkSchedule"`
	CheckReadDataSubset string `toml:"check_read_data_subset" json:"checkReadDataSubset"`
}

type RecoveryConfig struct {
	AutoUnlockStaleMinutes int `toml:"auto_unlock_stale_minutes" json:"autoUnlockStaleMinutes"`
	RetryMaxAttempts       int `toml:"retry_max_attempts" json:"retryMaxAttempts"`
	RetryInitialDelaySec   int `toml:"retry_initial_delay_sec" json:"retryInitialDelaySec"`
	UploadLimitKiB         int `toml:"upload_limit_kib" json:"uploadLimitKiB"`
}

// EffectiveInheritSelection returns whether selection inheritance is active for a non-primary target.
func (t TargetConfig) EffectiveInheritSelection() bool {
	if t.Primary {
		return false
	}
	if t.InheritSelection == nil {
		return true
	}
	return *t.InheritSelection
}

// EffectiveInheritRetention returns whether retention inheritance is active for a non-primary target.
func (t TargetConfig) EffectiveInheritRetention() bool {
	if t.Primary {
		return false
	}
	if t.InheritRetention == nil {
		return true
	}
	return *t.InheritRetention
}

// PresetFolder represents a detected common user directory offered in the setup wizard.
type PresetFolder struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}
