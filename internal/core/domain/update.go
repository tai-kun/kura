package domain

import "time"

type InstallMode string

const (
	InstallModeDebPackage   InstallMode = "deb_package"
	InstallModeUserBinary   InstallMode = "user_binary"
	InstallModeMacApp       InstallMode = "mac_app"
	InstallModeWinInstaller InstallMode = "win_installer"
	InstallModeWinPortable  InstallMode = "win_portable"
)

type ReleaseAsset struct {
	Name        string `json:"name"`
	DownloadURL string `json:"downloadUrl"`
	Size        int64  `json:"size"`
}

type ReleaseInfo struct {
	Version      string         `json:"version"`
	ReleaseURL   string         `json:"releaseUrl"`
	ReleaseNotes string         `json:"releaseNotes"`
	PublishedAt  time.Time      `json:"publishedAt"`
	Assets       []ReleaseAsset `json:"assets"`
}

type UpdateCacheRecord struct {
	LatestVersion string         `json:"latestVersion"`
	ReleaseURL    string         `json:"releaseUrl"`
	ReleaseNotes  string         `json:"releaseNotes"`
	Assets        []ReleaseAsset `json:"assets"`
	CheckedAt     time.Time      `json:"checkedAt"`
}

type UpdateStatus struct {
	CurrentVersion string       `json:"currentVersion"`
	Available      bool         `json:"available"`
	Skipped        bool         `json:"skipped"`
	CheckEnabled   bool         `json:"checkEnabled"`
	CanSelfUpgrade bool         `json:"canSelfUpgrade"`
	InstallMode    InstallMode  `json:"installMode"`
	Release        *ReleaseInfo `json:"release,omitempty"`
	CheckedAt      *time.Time   `json:"checkedAt,omitempty"`
}

type UpdateProgress struct {
	Stage      string  `json:"stage"`
	Percent    float64 `json:"percent"`
	Downloaded int64   `json:"downloaded"`
	Total      int64   `json:"total"`
}

type BinaryStatus struct {
	Available bool   `json:"available"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Error     string `json:"error,omitempty"`
}

type RcloneStatus struct {
	BinaryStatus
	GoVersion  string `json:"goVersion"`
	PQTLSReady bool   `json:"pqTlsReady"`
	ConfigPath string `json:"configPath"`
}

type FuseStatus struct {
	Supported bool   `json:"supported"`
	Available bool   `json:"available"`
	Binary    string `json:"binary,omitempty"`
}

type EnvHealth struct {
	Healthy       bool         `json:"healthy"`
	OS            string       `json:"os"`
	Arch          string       `json:"arch"`
	AppVersion    string       `json:"appVersion"`
	Restic        BinaryStatus `json:"restic"`
	Rclone        RcloneStatus `json:"rclone"`
	Fuse          FuseStatus   `json:"fuse"`
	SchedulerOK   bool         `json:"schedulerOk"`
	SchedulerNote string       `json:"schedulerNote,omitempty"`
	CheckedAt     time.Time    `json:"checkedAt"`
}

type RecoverySheet struct {
	ProfileID   string   `json:"profileId"`
	ProfileName string   `json:"profileName"`
	TargetID    string   `json:"targetId"`
	TargetType  string   `json:"targetType"`
	RepoURI     string   `json:"repoUri"`
	Commands    []string `json:"commands"`
	Markdown    string   `json:"markdown"`
}

type PathRemapItem struct {
	OriginalPath string `json:"originalPath"`
	RemappedPath string `json:"remappedPath"`
	Exists       bool   `json:"exists"`
}

type ImportPreview struct {
	Profile      Profile         `json:"profile"`
	MissingPaths []PathRemapItem `json:"missingPaths"`
}
