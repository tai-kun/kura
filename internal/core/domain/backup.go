package domain

import "time"

type NotifyLevel string

const (
	NotifyLevelInfo    NotifyLevel = "info"
	NotifyLevelWarning NotifyLevel = "warning"
	NotifyLevelError   NotifyLevel = "error"
)

type RunOperation string

const (
	RunOpBackup  RunOperation = "backup"
	RunOpSync    RunOperation = "sync"
	RunOpPull    RunOperation = "pull"
	RunOpPrune   RunOperation = "prune"
	RunOpCheck   RunOperation = "check"
	RunOpRestore RunOperation = "restore"
	RunOpUnlock  RunOperation = "unlock"
)

type TriggerSource string

const (
	TriggerManual   TriggerSource = "manual"
	TriggerSchedule TriggerSource = "schedule"
)

type RunStatus string

const (
	RunStatusRunning  RunStatus = "running"
	RunStatusSuccess  RunStatus = "success"
	RunStatusWarning  RunStatus = "warning"
	RunStatusFailed   RunStatus = "failed"
	RunStatusCanceled RunStatus = "canceled"
	RunStatusSkipped  RunStatus = "skipped"
)

type RunRecord struct {
	ID              string         `json:"id"`
	ProfileID       string         `json:"profileId"`
	TargetID        string         `json:"targetId"`
	Operation       RunOperation   `json:"operation"`
	TriggerSource   TriggerSource  `json:"triggerSource"`
	Status          RunStatus      `json:"status"`
	StartedAt       time.Time      `json:"startedAt"`
	FinishedAt      *time.Time     `json:"finishedAt,omitempty"`
	SnapshotID      string         `json:"snapshotId,omitempty"`
	FilesNew        int64          `json:"filesNew"`
	FilesChanged    int64          `json:"filesChanged"`
	FilesUnmodified int64          `json:"filesUnmodified"`
	BytesAdded      int64          `json:"bytesAdded"`
	BytesProcessed  int64          `json:"bytesProcessed"`
	SkippedCount    int64          `json:"skippedCount"`
	ErrorCode       string         `json:"errorCode,omitempty"`
	ErrorParams     map[string]any `json:"errorParams,omitempty"`
	DetailLog       string         `json:"detailLog,omitempty"`
}

type RunFilter struct {
	ProfileID string       `json:"profileId,omitempty"`
	TargetID  string       `json:"targetId,omitempty"`
	Operation RunOperation `json:"operation,omitempty"`
	Status    RunStatus    `json:"status,omitempty"`
	Limit     int          `json:"limit,omitempty"`
	Offset    int          `json:"offset,omitempty"`
}

type Progress struct {
	RunID       string  `json:"runId"`
	ProfileID   string  `json:"profileId"`
	TargetID    string  `json:"targetId"`
	Percent     float64 `json:"percent"`
	BytesDone   int64   `json:"bytesDone"`
	BytesTotal  int64   `json:"bytesTotal"`
	CurrentFile string  `json:"currentFile"`
	SpeedBps    int64   `json:"speedBps"`
	External    bool    `json:"external,omitempty"`
}

type BackupRequest struct {
	PasswordCmd    []string
	Files          []string
	Tags           []string
	UploadLimitKiB int
	DryRun         bool
}

type BackupResult struct {
	SnapshotID      string `json:"snapshotId"`
	FilesNew        int64  `json:"filesNew"`
	FilesChanged    int64  `json:"filesChanged"`
	FilesUnmodified int64  `json:"filesUnmodified"`
	BytesAdded      int64  `json:"bytesAdded"`
	BytesProcessed  int64  `json:"bytesProcessed"`
	SkippedCount    int64  `json:"skippedCount"`
	DetailLog       string `json:"detailLog,omitempty"`
}

type SnapshotInfo struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"shortId"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Username string    `json:"username"`
	Paths    []string  `json:"paths"`
	Tags     []string  `json:"tags"`
	Size     int64     `json:"size,omitempty"`
}

type ForgetRequest struct {
	PasswordCmd []string
	Tags        []string
	Retention   RetentionConfig
	DryRun      bool
}

type ForgetResult struct {
	KeptSnapshots    []SnapshotInfo `json:"keptSnapshots"`
	RemovedSnapshots []SnapshotInfo `json:"removedSnapshots"`
	GuardTriggered   bool           `json:"guardTriggered"`
}

type CheckRequest struct {
	PasswordCmd    []string
	ReadDataSubset string
}

type CheckResult struct {
	Passed    bool   `json:"passed"`
	Subset    string `json:"subset"`
	DetailLog string `json:"detailLog,omitempty"`
}

type LockInfo struct {
	ID        string    `json:"id"`
	Hostname  string    `json:"hostname"`
	PID       int       `json:"pid"`
	CreatedAt time.Time `json:"createdAt"`
	Exclusive bool      `json:"exclusive"`
}

type FileEntry struct {
	Name  string    `json:"name"`
	Type  string    `json:"type"`
	Path  string    `json:"path"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
	Mode  uint32    `json:"mode"`
}

type DiffEntry struct {
	Path     string `json:"path"`
	Modifier string `json:"modifier"`
	SizeDiff int64  `json:"sizeDiff,omitempty"`
}

type RestoreRequest struct {
	PasswordCmd []string
	SnapshotID  string
	TargetDir   string
	Include     []string
	Overwrite   bool
}

type ActiveMount struct {
	ID        string    `json:"id"`
	ProfileID string    `json:"profileId"`
	TargetID  string    `json:"targetId"`
	MountDir  string    `json:"mountDir"`
	MountedAt time.Time `json:"mountedAt"`
}

type DryRunTreeNode struct {
	Name     string            `json:"name"`
	Path     string            `json:"path"`
	IsDir    bool              `json:"isDir"`
	Included bool              `json:"included"`
	Reason   string            `json:"reason"`
	Size     int64             `json:"size"`
	Children []*DryRunTreeNode `json:"children,omitempty"`
}

type SkippedPathDetail struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type DryRunScanResult struct {
	IncludedFiles  []string            `json:"includedFiles"`
	ExcludedCount  int                 `json:"excludedCount"`
	SkippedPaths   []string            `json:"skippedPaths"`
	SkippedDetails []SkippedPathDetail `json:"skippedDetails,omitempty"`
	TotalBytes     int64               `json:"totalBytes"`
	Tree           []*DryRunTreeNode   `json:"tree"`
}

type ScheduleJob struct {
	ID         string   `json:"id"`
	OnCalendar string   `json:"onCalendar"`
	Command    []string `json:"command"`
	Persistent bool     `json:"persistent"`
}

type ScheduleStatus struct {
	Enabled bool       `json:"enabled"`
	NextRun *time.Time `json:"nextRun,omitempty"`
	LastRun *time.Time `json:"lastRun,omitempty"`
}
