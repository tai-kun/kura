package port

import (
	"context"

	"github.com/tai-kun/kura/internal/core/domain"
)

// Scheduler manages native OS scheduled jobs (systemd, launchd, Task Scheduler).
type Scheduler interface {
	Sync(ctx context.Context, jobs []domain.ScheduleJob) error
	Status(ctx context.Context, jobID string) (domain.ScheduleStatus, error)
}

// SecretStore manages secrets in the native OS keyring.
type SecretStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error
}

// MountChecker verifies that a local storage mount point and marker file are active.
type MountChecker interface {
	VerifyMounted(ctx context.Context, mountPoint, markerFile string) error
}

// Notifier delivers native OS desktop notifications.
type Notifier interface {
	Notify(ctx context.Context, level domain.NotifyLevel, title, body string) error
}

// ProcessLocker prevents concurrent execution for the same target key.
type ProcessLocker interface {
	Acquire(ctx context.Context, lockKey string) (release func() error, err error)
}

// LocaleDetector resolves the active OS locale code (e.g. "ja", "en").
type LocaleDetector interface {
	Detect(ctx context.Context) string
}

// ProcessInspector inspects local machine identity and process liveness for safe auto-unlock.
type ProcessInspector interface {
	Hostname() (string, error)
	IsProcessAlive(pid int) bool
}

// DestinationCapabilities declares optional features supported by a destination provider.
type DestinationCapabilities struct {
	SupportsMountGuard bool `json:"supportsMountGuard"`
	SupportsOAuth      bool `json:"supportsOAuth"`
	SupportsBandwidth  bool `json:"supportsBandwidth"`
	SupportsFUSE       bool `json:"supportsFuse"`
}

// RepoSpec holds the resolved restic repository URI and isolated environment variables.
type RepoSpec struct {
	URI               string
	Env               map[string]string
	RcloneConnections int
}

// DestinationProvider abstracts storage backend specifics behind a uniform port.
type DestinationProvider interface {
	Type() string
	DisplayNameKey() string
	Capabilities() DestinationCapabilities
	ValidateOptions(opts map[string]any) error
	Preflight(ctx context.Context, target domain.TargetConfig) error
	ResolveRepo(ctx context.Context, target domain.TargetConfig) (RepoSpec, error)
}

// DestinationRegistry provides lookup and enumeration of registered destination providers.
type DestinationRegistry interface {
	Get(destType string) (DestinationProvider, bool)
	List() []DestinationProvider
}

// SnapshotEngine abstracts the underlying backup/restore CLI engine (restic).
type SnapshotEngine interface {
	Init(ctx context.Context, spec RepoSpec, passwordCmd []string) error
	Backup(ctx context.Context, spec RepoSpec, req domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error)
	Snapshots(ctx context.Context, spec RepoSpec, passwordCmd []string, tags []string) ([]domain.SnapshotInfo, error)
	Forget(ctx context.Context, spec RepoSpec, req domain.ForgetRequest) (domain.ForgetResult, error)
	Prune(ctx context.Context, spec RepoSpec, passwordCmd []string) error
	Check(ctx context.Context, spec RepoSpec, req domain.CheckRequest) (domain.CheckResult, error)
	ListLocks(ctx context.Context, spec RepoSpec, passwordCmd []string) ([]domain.LockInfo, error)
	Unlock(ctx context.Context, spec RepoSpec, passwordCmd []string) error
	ListFiles(ctx context.Context, spec RepoSpec, passwordCmd []string, snapshotID string) ([]domain.FileEntry, error)
	Diff(ctx context.Context, spec RepoSpec, passwordCmd []string, fromID, toID string) ([]domain.DiffEntry, error)
	Restore(ctx context.Context, spec RepoSpec, req domain.RestoreRequest, onProgress func(domain.Progress)) error
	Mount(ctx context.Context, spec RepoSpec, passwordCmd []string, mountDir string) (unmount func() error, err error)
}

// MirrorSyncRequest configures an rclone sync from the primary local restic repository to a remote mirror.
type MirrorSyncRequest struct {
	LocalRepoPath  string
	RemoteSpec     RepoSpec
	UploadLimitKiB int
	MaxDelete      int
}

// MirrorPullRequest configures an rclone copy from a remote mirror into a local directory for disaster recovery.
type MirrorPullRequest struct {
	RemoteSpec     RepoSpec
	LocalRepoPath  string
	UploadLimitKiB int
}

// MirrorSyncResult summarizes an rclone sync or pull operation.
type MirrorSyncResult struct {
	FilesTransferred int64  `json:"filesTransferred"`
	FilesNew         int64  `json:"filesNew,omitempty"`
	FilesChanged     int64  `json:"filesChanged,omitempty"`
	FilesDeleted     int64  `json:"filesDeleted,omitempty"`
	FilesUnmodified  int64  `json:"filesUnmodified,omitempty"`
	BytesTransferred int64  `json:"bytesTransferred"`
	TotalBytes       int64  `json:"totalBytes,omitempty"`
	DetailLog        string `json:"detailLog,omitempty"`
}

// RepoMirror synchronizes a local restic repository to/from a remote rclone mirror.
type RepoMirror interface {
	SyncToRemote(ctx context.Context, req MirrorSyncRequest, onProgress func(domain.Progress)) (MirrorSyncResult, error)
	PullFromRemote(ctx context.Context, req MirrorPullRequest, onProgress func(domain.Progress)) (MirrorSyncResult, error)
}

// ConfigStore persists and loads the application TOML configuration.
type ConfigStore interface {
	Load(ctx context.Context) (domain.AppConfig, error)
	Save(ctx context.Context, cfg domain.AppConfig) error
	ConfigPath() string
}

// HistoryStore persists run history, rotation cursors, and update metadata cache.
type HistoryStore interface {
	RecordRun(ctx context.Context, rec domain.RunRecord) error
	QueryRuns(ctx context.Context, filter domain.RunFilter) ([]domain.RunRecord, error)
	DeleteRuns(ctx context.Context, ids []string) (int, error)
	GetCursor(ctx context.Context, key string) (string, error)
	SetCursor(ctx context.Context, key, value string) error
	GetUpdateCache(ctx context.Context) (*domain.UpdateCacheRecord, error)
	SetUpdateCache(ctx context.Context, rec domain.UpdateCacheRecord) error
}

// Translator resolves localized strings from translation keys and named parameters.
type Translator interface {
	T(lang, key string, params map[string]any) string
	AvailableLanguages() []string
}

// ReleaseSource checks for application releases and downloads verified artifacts.
type ReleaseSource interface {
	Latest(ctx context.Context) (domain.ReleaseInfo, error)
	DownloadVerified(ctx context.Context, release domain.ReleaseInfo, dstPath string, onProgress func(downloaded, total int64)) error
}

// AppInstaller applies a verified release artifact and restarts the application.
type AppInstaller interface {
	Mode() domain.InstallMode
	ApplyAndRestart(ctx context.Context, verifiedPackagePath string) error
}

// EnvChecker inspects external binaries and OS runtime capabilities.
type EnvChecker interface {
	Check(ctx context.Context, cfg domain.AppConfig, appVersion string) domain.EnvHealth
}

// EventSink receives real-time typed domain events for GUI or observer consumers.
type EventSink interface {
	EmitBackupProgress(p domain.Progress)
	EmitBackupCompleted(rec domain.RunRecord)
	EmitMountChanged(mounts []domain.ActiveMount)
	EmitUpdateAvailable(info domain.ReleaseInfo)
	EmitUpdateProgress(p domain.UpdateProgress)
}
