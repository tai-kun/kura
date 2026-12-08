# Kura Implementation Specification (Requirements & Architecture Design)

## 1. Product Overview

**Kura** is a cross-platform desktop backup application built around a local-first storage model with optional, independently configured cloud backups.

| Attribute | Specification |
| :--- | :--- |
| **Application Name** | Kura |
| **CLI Binary Name** | `kura` |
| **Application ID** | `app.kura.backup` (shared across Wayland `.desktop`, D-Bus, and macOS Bundle ID) |
| **Target OS** | Linux (Debian 13 Trixie Wayland-native primary target), macOS, and Windows (single repository, single codebase) |
| **Distribution Format** | **Single Binary (Dual GUI / Headless CLI).** Launches GUI when invoked without arguments; executes headless CLI without initializing GUI or display servers when invoked with subcommands |
| **Core Tech Stack** | Go 1.26+, Wails v3 (Linux: GTK4 + WebKitGTK 6.0 / macOS: WKWebView / Windows: WebView2), React + TypeScript |
| **Backup Engine** | `restic` + `rclone` integration (external binaries unbundled by default; startup health check verifies versions, `fuse3`, and post-quantum TLS support) |
| **Local Persistence** | Configuration: `config.toml`; History & State: Pure Go SQLite (`modernc.org/sqlite`, WAL mode) |
| **Architecture** | Ports & Adapters (Hexagonal Architecture). OS-specific services, storage destinations, persistence, i18n, and self-update mechanisms are abstracted behind interfaces and injected at startup |
| **Internationalization (i18n)** | Initial support for `ja` / `en` (single-source JSON catalogs, OS locale auto-detection, live switching without restart) |

---

## 2. Functional Requirements

### 2.1 Storage Destination Model (Local-First Repository + Encrypted Cloud Mirror)

1. **Local-Only Default:** When creating a new profile, only the **local destination (`primary = true`)** is enabled by default, allowing immediate use without cloud setup or OAuth configuration.
2. **Opt-In Cloud Mirror (`gdrive`):** External cloud destinations such as Google Drive are optional and explicitly enabled per profile (default `enabled = false`).
3. **Local-First Repository + `rclone sync` Mirror Architecture:**
   * The **local `primary` target holds the sole `restic` repository** for the profile. All `restic` operations (`backup`, `forget`, `prune`, `check`, `snapshots`, `ls`, `diff`, `restore`, `mount`) run exclusively against the local repository so normal operations never hit Google Drive API rate limits or timeouts.
   * The `gdrive` target acts as an **encrypted offsite mirror**: it synchronizes the local `restic` repository directory to Google Drive via `rclone sync` (preserving end-to-end `restic` encryption and standalone recoverability) instead of running `restic -r rclone:...` directly against Drive.
   * **Independent Sync Schedule & Manual Trigger:** `gdrive` maintains its own schedule (e.g., daily at `04:00`) and bandwidth limit, and can also be triggered manually ("Sync Now").
   * **Profile-Level Serialization:** Local `backup`/`maintain` and `gdrive` `sync` acquire a shared profile-level repository lock so an incomplete or actively pruned local repository is never uploaded mid-operation.
   * **Sync Deletion Safety Guard:** Before running `rclone sync` (which propagates `prune` deletions to Google Drive so Drive storage is not exhausted), Kura verifies that the local `primary` destination is mounted (via `MountChecker`) and contains a valid `restic` `config` file, and enforces `--max-delete` safety limits to prevent empty directories from wiping remote backups.
4. **Generalized Destination Providers:** Destination-specific differences (option validation, authentication, preflight checks, and `restic` URI / `rclone` remote resolution) are abstracted behind the `DestinationProvider` port.

### 2.2 Single-Repository Configuration & Backward Compatibility

1. **Single Source of Truth in Local (`primary`):** Because `gdrive` mirrors the local `restic` repository rather than maintaining a separate repository, file selections (`paths`, `.gitignore`, Include/Exclude) and GFS retention/maintenance policies are configured once on the `primary` local target.
2. **Mirror Target Settings:** Mirror targets (`gdrive`) expose only mirror-relevant settings: enabled toggle, sync schedule, Google Drive remote/subpath & OAuth credentials, and upload bandwidth cap (`upload_limit_kib`).
3. **Backward Compatibility (`config.toml`):** Legacy `inherit_selection`, `inherit_retention`, and per-target `password_keyring_key` fields in existing `config.toml` files remain tolerated on load for non-breaking upgrades.

### 2.3 File Selection & Recursive `.gitignore` Evaluation

Because `restic` alone cannot fully reproduce nested `.gitignore` files and complex negation patterns, **the Go core (`internal/core/scanner`) recursively walks target directories** and emits a resolved file list passed to `restic backup --files-from-verbatim`. This guarantees 100% parity between GUI dry-run previews and actual backup execution.

1. **Fixed 3-Tier Precedence (higher tier always wins):**
   1. **Explicit Include (Highest):** Forces inclusion even if matched by Exclude rules or `.gitignore` (e.g., `**/.env`, `**/.env.local`).
   2. **Explicit Exclude:** User-defined exclusion patterns (e.g., `**/node_modules/`, `**/*.iso`, `**/*.tmp`).
   3. **`.gitignore` Rules (Enabled by default):** Recursively evaluates `.gitignore` files at every directory level, including negation (`!`) rules. Can be toggled off per profile/target.
2. **Default Edge-Case Policies:**
   * **`.git/` directories:** **Included by default** to protect unpushed branches, commit history, and stashes (configurable to exclude).
   * **Global `.gitignore` (`~/.config/git/ignore`, etc.):** **Ignored by default** to prevent environment-dependent omissions (configurable to enable).
   * **Symbolic links:** Preserved as symlinks per standard `restic` behavior (avoiding infinite loops and duplicate data expansion).

### 2.4 Encryption, Post-Quantum Readiness, & Key Management

1. **Data at Rest:**
   * Uses `restic`'s standard **`AES-256-CTR` + `Poly1305-AES` + `scrypt`** cryptography. Symmetric 256-bit keys maintain 128-bit post-quantum security against Grover's algorithm.
   * Encrypted and decrypted using the user's own password; data remains independently recoverable using standard `restic` even if Kura is unavailable.
2. **Data in Transit:**
   * Uses **`rclone` built with Go 1.24 or later**, enabling **post-quantum hybrid TLS (`X25519MLKEM768`)** by default for transfers to cloud providers such as Google Drive.
   * Startup health checks parse `rclone version` to verify the Go toolchain version and report post-quantum TLS readiness in the Diagnostics view.
3. **Secret Storage & Injection:**
   * `restic` repository passwords and dedicated `rclone.conf` credentials/encryption keys are never written in plaintext to `config.toml`. They are stored in the native OS keyring via the `SecretStore` port (Linux: Secret Service API / macOS: Keychain / Windows: Credential Manager).
   * Passwords are supplied to `restic` via `--password-command "kura password-helper --key <keyring-key>"` over stdout, preventing exposure in process arguments or environment variables.
   * Kura maintains an **application-dedicated `rclone.conf`** strictly isolated from the user's `~/.config/rclone/rclone.conf`, and supports custom Google Cloud Client ID / Secret registration to avoid shared API rate limits.
4. **Recovery Key Verification:**
   * The new repository wizard requires explicit user confirmation that the encryption password has been safely backed up externally (e.g., password manager or paper copy), alongside standard `restic` recovery instructions.

### 2.5 Scheduling, Safety Guards, & Notifications

1. **Native OS Scheduling (`Scheduler` Port):**
   * Saving schedule settings in the GUI automatically generates and synchronizes native OS scheduler entries (no background GUI daemon required; zero idle memory overhead).
   * Linux: `~/.config/systemd/user/kura-*.{service,timer}` (with `Persistent=true` to catch up on missed runs after sleep or shutdown).
   * macOS: `~/Library/LaunchAgents/app.kura.backup.*.plist` (`launchd`).
   * Windows: Task Scheduler (`schtasks` / COM).
2. **Overlap Prevention (`ProcessLocker` Port):**
   * Acquires a per-target file lock (Linux/macOS: `flock`; Windows: `LockFileEx`). If a previous run is still active when the next scheduled trigger fires, the overlapping run is safely skipped and logged.
3. **Unmounted Local Target Guard (`MountChecker` Port):**
   * Before executing a `local` target, Kura performs a dual check: (1) verifies `mount_point` is actively mounted (Linux: `/proc/self/mountinfo`, macOS: `/Volumes/` verification, Windows: drive presence check), and (2) verifies the presence of `marker_file`.
   * If unmounted, execution aborts safely as a "skipped (unmounted)" warning instead of writing into an empty mount-point directory.
4. **Desktop Notifications (`Notifier` Port):**
   * Linux: D-Bus Notifications, macOS: UserNotifications, Windows: Toast Notifications.
   * Defaults to **notify on failure and warning only**; success notifications can be enabled in settings.

### 2.6 Retention (GFS) & Split Maintenance

1. **GFS Retention Policies:**
   * Configured on the profile's `primary` local repository with `keep_last`, `keep_daily`, `keep_weekly`, and `keep_monthly` rules (mirrored automatically to Google Drive via `rclone sync` after local `forget`/`prune`).
   * Recommended default preset: `keep_last=5, keep_daily=14, keep_weekly=8, keep_monthly=12`
   * Defaults to **`--group-by tags`** (tag `profile:<id>`) so snapshot retention remains cohesive across host renames or machine migrations.
2. **Deletion Guard & Dry Run:**
   * Enforces **`min_keep_guard >= 1`** (always retaining at least one snapshot) to prevent accidental total deletion from misconfiguration.
   * Provides a GUI dry-run preview (`restic forget --dry-run`) showing exactly which snapshots would be removed.
3. **Decoupled Maintenance:**
   * Only lightweight `forget` runs immediately after a backup.
   * Heavy **`prune`** (physical block reclamation) and **`check`** (integrity verification) run on separate low-frequency maintenance schedules (e.g., weekly/monthly).
4. **Rotating Subset Integrity Verification:**
   * Scheduled `check` operations use `--read-data-subset` (e.g., `10%` cycles through `1/10` -> `2/10` -> ... -> `10/10` -> `1/10`), persisting the rotation cursor in SQLite. This verifies 100% of stored data over several cycles without exhausting cloud bandwidth or API quotas.

### 2.7 Fault Recovery, Self-Healing, & Traffic Control

1. **Conditional Safe Auto-Unlock:**
   * When encountering a repository lock conflict, Kura inspects lock metadata (`hostname`, `pid`, creation timestamp) via `restic list locks --json`.
   * Automatic `restic unlock` is executed **only if all three conditions hold** (`--remove-all` is strictly prohibited):
     1. The lock's `hostname` matches the current machine.
     2. The lock's `pid` is no longer running on the OS.
     3. The lock age exceeds the configured threshold (default: 30 minutes).
   * If any condition fails (e.g., lock belongs to another host or an active process), auto-unlock is aborted; Kura logs a failure and presents a warning with a confirmation-gated manual unlock action in the GUI.
2. **Exponential Backoff Retries:**
   * Transient network drops, DNS errors, and cloud rate limits (HTTP 429 / 5xx) trigger automatic retries using capped exponential backoff with jitter.
   * Because `restic` retains previously uploaded packs, subsequent retries leverage deduplication to effectively resume from where transfer stopped.
3. **Bandwidth Throttling:**
   * Network destinations support per-target upload limits (`upload_limit_kib`, `0` = unlimited), passed to `restic --limit-upload` (and `rclone --bwlimit` where applicable).

### 2.8 Restore, Diff, & Disaster Recovery

1. **Built-In File Tree Restore (Primary Local-First Workflow):**
   * Browse snapshots (`restic snapshots --json`) -> search and select items in a directory tree (`restic ls --json`) -> restore selected items (`restic restore`) strictly against the local repository for instant, rate-limit-free operation.
   * **Non-destructive restore is the default**, extracting into a user-chosen destination folder (e.g., `<dest>/restored_<timestamp>`). Overwriting original paths in place requires an explicit opt-in toggle and confirmation dialog.
2. **Disaster Recovery Pull from Google Drive (`rclone copy` -> Local Restore):**
   * When local storage is lost or restoring on a new machine, users never run `restic` directly over Google Drive APIs.
   * Instead, both the **Restore & Diff** toolbar ("Fetch from Google Drive") and the **Connect Existing Repository Wizard** pull the encrypted `restic` repository from Google Drive to a chosen local directory via `rclone copy` (with Drive-tuned pacing/TPS limits), and then browse and restore from that local copy normally.
2. **Snapshot Diff (`restic diff`):**
   * Compares any two snapshots and lists added, modified, and removed files.
3. **On-Demand FUSE Mount (OS-Conditional):**
   * Available on Linux (when `fuse3` is installed) and macOS (when `macFUSE` or `FUSE-T` is installed) to browse snapshots directly in the native file manager via `restic mount`. Hidden automatically on unsupported platforms (such as Windows).
   * Active mounts are tracked centrally and forcibly unmounted (`fusermount3 -u` / `umount`) with child process termination on window close (`common:WindowClosing`) and `SIGINT` / `SIGTERM` signals to prevent stale mounts.
4. **Existing Repository Attachment & Machine Migration:**
   * When attaching an existing repository, users choose between **`restore_only`** (read-only) and **`read_write`** (continue backing up from this machine).
   * `restore_only` targets strictly block `backup`, `forget`, `prune`, and timer registration at both the UI and core use-case layers.
   * Supports manual TOML profile export/import (excluding secrets) as well as optional automatic embedding of the profile config snapshot inside the encrypted repository (`embed_config_in_repo = true` by default).
   * When importing profiles across machines or OSes, missing source paths are highlighted with a guided path-remapping flow.
5. **App-Independent Recovery Sheet:**
   * Users can view or save a recovery guide at any time containing exact standard `restic` (and `rclone`) commands to decrypt and restore data without Kura (with password left as an empty placeholder).

### 2.9 Internationalization (i18n)

1. **Single-Source Catalogs:**
   * `locales/ja.json` and `locales/en.json` at the repository root act as the single source of truth (flat keys, named placeholders `{name}`, fallback to `en` on missing keys).
   * Embedded into the Go binary via `//go:embed` for CLI/notifications, and shared with the React frontend (bundled or fetched via Wails Service).
   * CI tests enforce exact key and placeholder parity across all locale files.
2. **Structured, Language-Agnostic Errors (`domain.CodedError`):**
   * `internal/core` never returns pre-translated strings; it returns `{Code, Params, Cause}`.
   * The GUI renders errors dynamically in the active UI language (supporting live language switching with no restart). CLI and OS notifications resolve text through the Go `Translator` port.
   * `DestinationProvider` display names, option labels, and help texts are also expressed as translation keys.
3. **Locale & Logging Separation:**
   * When `general.language = "auto"`, the `LocaleDetector` port resolves the OS locale.
   * All persisted timestamps use UTC (RFC 3339) and sizes use raw byte integers; formatting happens exclusively in the presentation layer.
   * Structured diagnostic logs (`slog`) and external command invocations (`LC_ALL=C`) are **fixed to English** so log analysis and stdout/stderr parsing never break under non-English OS locales.

### 2.10 History Persistence & Diagnostics

1. **Run History & State (`HistoryStore` Port):**
   * Pure Go SQLite (`modernc.org/sqlite`) configured with `WAL` mode and `busy_timeout` in the OS standard data directory, ensuring safe concurrent access between GUI browsing and scheduled headless CLI runs.
   * Lightweight schema versioning managed via `PRAGMA user_version` with no external migration framework.
2. **Redacted Diagnostic Bundle (ZIP):**
   * Generated via GUI or CLI (`kura diag --out diag.zip`).
   * Includes OS/app version, external binary diagnostics (`restic`, `rclone`, Go TLS version, `fuse3`), secret-stripped `config.toml`, recent run history, and English structured logs.
   * Passwords, OAuth tokens, and Client Secrets are unconditionally redacted; an optional flag also anonymizes usernames and local file paths.

### 2.11 Non-Intrusive Update Notifications & Self-Upgrade

1. **Subtle Notification UX:**
   * Checks GitHub Releases asynchronously **only on GUI startup**, caching results in SQLite with a **24-hour TTL** (never performs network calls during scheduled headless CLI runs).
   * Never shows modal popups or OS notifications; renders only a compact version badge on the right edge of the bottom status bar.
   * Clicking the badge opens a popover displaying release notes and three actions: **Upgrade Now**, **Skip This Version**, and **Disable Update Checks**.
2. **Integrity Verification & Active-Job Guards:**
   * Downloaded artifacts are applied **only after passing dual verification**: `SHA256SUMS` hash check **and** post-quantum cryptographic signature verification (`SHA256SUMS.mldsa87.sig`, ML-DSA-87 / FIPS 204) against an embedded release public key.
   * Blocks upgrades while any backup or maintenance lock is active; prompts to cleanly unmount active FUSE mounts before proceeding.
3. **OS & Install-Mode Self-Upgrade (`AppInstaller` Port):**
   * **Linux (`.deb` / system-managed):** Saves verified `.deb` to temp storage -> runs `pkexec apt-get install -y ./kura.deb` -> restarts.
   * **Linux (user-writable standalone binary):** Extracts to a temp file on the same filesystem -> atomic `rename` swap -> restarts.
   * **macOS (`.app` / `.dmg`):** Atomically swaps `.app` bundle and relaunches via `open -n` when writable; prompts for elevation or opens `.dmg` when restricted.
   * **Windows (installer `.exe`):** Launches verified installer with minimal/silent UI and exits current process (auto-restarts on completion).
   * **Windows (portable `.exe`):** Renames active `.exe` to `.exe.old` -> places new `.exe` -> restarts (cleans up `.old` on next launch).
   * **Post-Upgrade Hook:** On first launch after an upgrade, automatically runs `Scheduler.Sync` to keep OS timer definitions aligned with any binary path or CLI changes.

---

## 3. System Architecture

### 3.1 Ports & Adapters (Dependency Direction)

* `internal/core/{domain,port,config,scanner,usecase}` depend exclusively on the Go standard library and internal core packages; they never import OS-specific APIs, Wails, SQLite, or `restic`/`rclone` adapters.
* `internal/adapter/*` implements all `internal/core/port` interfaces.
* `main.go` serves as the Composition Root, wiring platform-specific adapters (selected via Go build tags) and storage/engine adapters into the use cases at startup.

```text
+-------------------------------------------------------------------+
| adapter.in (internal/app)                                         |
|   ├── wails/ (Wails v3 Services & Typed Events -> React Frontend) |
|   └── cli/   (kura run / maintain / password-helper / diag)       |
+-------------------------------+-----------------------------------+
                                | calls
                                v
+-------------------------------------------------------------------+
| core (internal/core)                                              |
|   ├── domain/   (Profile, Target, CodedError, ReleaseInfo, ...)   |
|   ├── config/   (Validation, primary -> option inheritance)       |
|   ├── scanner/  (Recursive .gitignore, 3-tier precedence, dryrun) |
|   ├── usecase/  (Backup, Maintain, Restore, Migration, Update)    |
|   └── port/     (OS / Destination / Engine / Store / i18n / Upd)  |
+-------------------------------+-----------------------------------+
                                ^ implemented & injected in main.go
+-------------------------------------------------------------------+
| adapter.out (internal/adapter)                                    |
|   ├── platform/    (linux / darwin / windows build-tagged impls)  |
|   ├── destination/ (registry, local, gdrive; future: s3, sftp...) |
|   ├── engine/      (restic, rclone, health check)                 |
|   ├── store/       (toml_config, sqlite_history WAL)              |
|   ├── i18n/        (json_translator + //go:embed locales)         |
|   └── updater/     (github_release + SHA256 + ML-DSA-87 verify)     |
+-------------------------------------------------------------------+
```

### 3.2 Core Port Definitions (`internal/core/port`)

```go
package port

import (
	"context"
	"time"
)

// ============================================================
// OS Abstraction Ports (implemented in internal/adapter/platform via build tags)
// ============================================================

type Scheduler interface {
	Sync(ctx context.Context, jobs []ScheduleJob) error
	Status(ctx context.Context, jobID string) (ScheduleStatus, error)
}

type SecretStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error
}

type MountChecker interface {
	VerifyMounted(ctx context.Context, mountPoint, markerFile string) error
}

type Notifier interface {
	Notify(ctx context.Context, level NotifyLevel, title, body string) error
}

type ProcessLocker interface {
	Acquire(ctx context.Context, lockKey string) (release func() error, err error)
}

type LocaleDetector interface {
	Detect(ctx context.Context) string // e.g. "ja", "en"
}

type ProcessInspector interface {
	Hostname() (string, error)
	IsProcessAlive(pid int) bool
}

// ============================================================
// Destination & Persistence Ports
// ============================================================

type DestinationCapabilities struct {
	SupportsMountGuard bool // Requires local mount verification
	SupportsOAuth      bool // Provides OAuth authentication flow
	SupportsBandwidth  bool // Supports upload rate limiting
	SupportsFUSE       bool // Supports on-demand FUSE mount
}

type RepoSpec struct {
	URI string            // e.g. "/mnt/hdd/repo" or "rclone:kura-gdrive:KuraBackups/repo"
	Env map[string]string // e.g. RCLONE_CONFIG, backend credentials
}

type DestinationProvider interface {
	Type() string
	DisplayNameKey() string
	Capabilities() DestinationCapabilities
	ValidateOptions(opts map[string]any) error
	Preflight(ctx context.Context, target TargetConfig) error
	ResolveRepo(ctx context.Context, target TargetConfig) (RepoSpec, error)
}

type DestinationRegistry interface {
	Get(destType string) (DestinationProvider, bool)
	List() []DestinationProvider
}

type SnapshotEngine interface {
	Init(ctx context.Context, spec RepoSpec, passwordCmd []string) error
	Backup(ctx context.Context, spec RepoSpec, req BackupRequest, onProgress func(Progress)) (BackupResult, error)
	Snapshots(ctx context.Context, spec RepoSpec, passwordCmd []string, tags []string) ([]SnapshotInfo, error)
	Forget(ctx context.Context, spec RepoSpec, req ForgetRequest) (ForgetResult, error)
	Prune(ctx context.Context, spec RepoSpec, passwordCmd []string) error
	Check(ctx context.Context, spec RepoSpec, req CheckRequest) (CheckResult, error)
	ListLocks(ctx context.Context, spec RepoSpec, passwordCmd []string) ([]LockInfo, error)
	Unlock(ctx context.Context, spec RepoSpec, passwordCmd []string) error
	ListFiles(ctx context.Context, spec RepoSpec, passwordCmd []string, snapshotID string) ([]FileEntry, error)
	Diff(ctx context.Context, spec RepoSpec, passwordCmd []string, fromID, toID string) ([]DiffEntry, error)
	Restore(ctx context.Context, spec RepoSpec, req RestoreRequest, onProgress func(Progress)) error
	Mount(ctx context.Context, spec RepoSpec, passwordCmd []string, mountDir string) (unmount func() error, err error)
}

// RepoMirror synchronizes a local restic repository to/from a remote rclone mirror.
type RepoMirror interface {
	SyncToRemote(ctx context.Context, req MirrorSyncRequest, onProgress func(Progress)) (MirrorSyncResult, error)
	PullFromRemote(ctx context.Context, req MirrorPullRequest, onProgress func(Progress)) (MirrorSyncResult, error)
}

type ConfigStore interface {
	Load(ctx context.Context) (AppConfig, error)
	Save(ctx context.Context, cfg AppConfig) error
	ConfigPath() string
}

type HistoryStore interface {
	RecordRun(ctx context.Context, rec RunRecord) error
	QueryRuns(ctx context.Context, filter RunFilter) ([]RunRecord, error)
	GetCursor(ctx context.Context, key string) (string, error)
	SetCursor(ctx context.Context, key, value string) error
	GetUpdateCache(ctx context.Context) (*UpdateCacheRecord, error)
	SetUpdateCache(ctx context.Context, rec UpdateCacheRecord) error
}

// ============================================================
// i18n & Self-Update Ports
// ============================================================

type Translator interface {
	T(lang, key string, params map[string]any) string
	AvailableLanguages() []string
}

type ReleaseSource interface {
	Latest(ctx context.Context) (ReleaseInfo, error)
	DownloadVerified(ctx context.Context, release ReleaseInfo, dstPath string, onProgress func(downloaded, total int64)) error
}

type InstallMode string

const (
	InstallModeDebPackage   InstallMode = "deb_package"
	InstallModeUserBinary   InstallMode = "user_binary"
	InstallModeMacApp       InstallMode = "mac_app"
	InstallModeWinInstaller InstallMode = "win_installer"
	InstallModeWinPortable  InstallMode = "win_portable"
)

type AppInstaller interface {
	Mode() InstallMode
	ApplyAndRestart(ctx context.Context, verifiedPackagePath string) error
}

// Structured error type (placed in internal/core/domain)
type CodedError struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitempty"`
	Cause  error          `json:"-"`
}

func (e *CodedError) Error() string { return e.Code }
func (e *CodedError) Unwrap() error { return e.Cause }

// Supporting types (abbreviated)
type NotifyLevel string

type ScheduleJob struct {
	ID         string
	OnCalendar string
	Command    []string
	Persistent bool
}

type ScheduleStatus struct {
	Enabled bool
	NextRun *time.Time
	LastRun *time.Time
}

type LockInfo struct {
	ID        string
	Hostname  string
	PID       int
	CreatedAt time.Time
	Exclusive bool
}
```

### 3.3 Single-Binary CLI Subcommands

`main.go` inspects `os.Args` prior to initializing Wails. When a subcommand is present, it runs headlessly without touching GTK4, Wayland, or WebView.

| Command | Purpose | Invoker |
| :--- | :--- | :--- |
| `kura` (no args) | Launches the Wails v3 desktop GUI | User / `.desktop` |
| `kura run --profile <id> --target <id>` | Executes a backup followed by `forget` | OS Scheduler / Manual CLI |
| `kura maintain --profile <id> --target <id> --mode <prune\|check>` | Executes `prune` or rotating subset `check` | OS Scheduler / Manual CLI |
| `kura password-helper --key <keyring-key>` | Prints password from OS keyring to stdout (no logging allowed) | `restic --password-command` |
| `kura diag --out <path.zip> [--anonymize-paths]` | Exports a secret-redacted diagnostic ZIP bundle | User / Support |
| `kura check-env [--json]` | Diagnoses `restic`, `rclone`, PQ-TLS, `fuse3`, and scheduler | User / CI |
| `kura version` | Prints version, commit SHA, and build metadata | User |

### 3.4 Wails v3 Services & Typed Events

| Wails Service | Exposed Methods (Auto-Generated TypeScript Bindings) |
| :--- | :--- |
| `ProfileService` | `ListProfiles`, `SaveProfile`, `DeleteProfile`, `DryRunScan(profileID, targetID)`, `DryRunForget(profileID, targetID)`, `ExportProfileTOML`, `ImportProfileTOML`, `ConnectExistingRepo` |
| `BackupService` | `RunNow(profileID, targetID)`, `CancelRun(runID)`, `RunMaintenance(profileID, targetID, mode)`, `UnlockManual(profileID, targetID)`, `ListRuns(filter)` |
| `RestoreService` | `ListSnapshots`, `ListFiles`, `DiffSnapshots`, `RestoreFiles`, `MountSnapshot`, `UnmountSnapshot`, `ListActiveMounts`, `PullFromMirror` |
| `SystemService` | `HealthCheck`, `GetSettings`, `SaveSettings`, `GetRecoverySheet`, `ExportDiagnosticZip`, `GetTranslations(lang)`, `StartGDriveOAuth` |
| `UpdateService` | `GetUpdateStatus`, `CheckNow`, `SkipVersion`, `ApplyUpgrade` |

| Typed Event | Payload Summary |
| :--- | :--- |
| `backup:progress` | `runID`, `profileID`, `targetID`, `percent`, `bytesDone`, `bytesTotal`, `currentFile`, `speedBps` |
| `backup:completed` | `runID`, `profileID`, `targetID`, `status` (`success`/`warning`/`failed`), `errorCode`, `summary` |
| `mount:changed` | List of currently active FUSE snapshot mounts |
| `update:available` | New release metadata (updates the status bar badge) |
| `update:progress` | Download, verification, and installation progress |

---

## 4. Data, Configuration, & File Layout Specifications

### 4.1 OS Directory Layout

Follows Go's `os.UserConfigDir()` / `os.UserCacheDir()` and the XDG Base Directory Specification.

| Purpose | Linux (Debian 13) | macOS | Windows |
| :--- | :--- | :--- | :--- |
| **Configuration (`config.toml`, dedicated `rclone.conf`)** | `~/.config/kura/` | `~/Library/Application Support/kura/` | `%AppData%\kura\` |
| **Application Data (`history.db`)** | `~/.local/share/kura/` | `~/Library/Application Support/kura/` | `%LocalAppData%\kura\` |
| **State & Logs (`logs/*.jsonl`)** | `~/.local/state/kura/` | `~/Library/Logs/kura/` | `%LocalAppData%\kura\logs\` |
| **Locks & Ephemeral Mounts (`*.lock`, FUSE mounts)** | `$XDG_RUNTIME_DIR/kura/` (fallback `/tmp/kura-$UID/`) | `$TMPDIR/kura/` | `%Temp%\kura\` |

### 4.2 Complete Configuration Schema (`config.toml`)

```toml
version = 1

[general]
language = "auto"                # "auto" | "ja" | "en"
last_synced_app_version = "0.1.0"

[updates]
check_enabled = true
check_interval_hours = 24
skipped_version = ""

[binaries]
restic_path = "restic"
rclone_path = "rclone"

[notifications]
on_success = false
on_warning = true
on_failure = true

[[profiles]]
id = "work-main"
name = "Projects & Documents"
enabled = true
embed_config_in_repo = true      # Automatically embed config snapshot in encrypted repo

# --- Default Primary Target (Local-Only Baseline) ---
[[profiles.targets]]
id = "local"
type = "local"
primary = true
mode = "read_write"              # "read_write" | "restore_only"
enabled = true
schedule = "hourly"              # Preset or systemd OnCalendar-compatible expression
password_keyring_key = "kura:profile:work-main:local"

[profiles.targets.options]
repo_path = "/mnt/backup/kura/work-main"
mount_point = "/mnt/backup"
marker_file = ".kura-target"

[profiles.targets.selection]
paths = ["/home/user/projects", "/home/user/Documents"]
respect_gitignore = true
include_git_dir = true           # Include .git/ by default
use_global_gitignore = false     # Ignore global .gitignore by default
include = ["**/.env", "**/.env.local"]
exclude = ["**/node_modules/", "**/*.tmp", "**/target/"]

[profiles.targets.retention]
group_by = "tags"                # Group snapshots by profile:<id> tag
keep_last = 5
keep_daily = 14
keep_weekly = 8
keep_monthly = 12
min_keep_guard = 1               # Enforce retaining at least 1 snapshot

[profiles.targets.maintenance]
prune_schedule = "Sun *-*-* 03:00:00"
check_schedule = "*-*-01 04:00:00"
check_read_data_subset = "10%"   # Rotating subset per scheduled integrity check

[profiles.targets.recovery]
auto_unlock_stale_minutes = 30
retry_max_attempts = 4
retry_initial_delay_sec = 5
upload_limit_kib = 0             # 0 = unlimited

# --- Optional Target (Disabled or Omitted by Default) ---
[[profiles.targets]]
id = "gdrive"
type = "gdrive"
primary = false
mode = "read_write"
enabled = false
schedule = "daily"
password_keyring_key = "kura:profile:work-main:gdrive"
inherit_selection = true         # Inherits primary (local) selection while true
inherit_retention = true         # Inherits primary (local) retention while true

[profiles.targets.options]
rclone_remote = "kura-gdrive"
repo_subpath = "KuraBackups/work-main"
custom_client_id_enabled = false

[profiles.targets.maintenance]
prune_schedule = "Sun *-*-* 04:00:00"
check_schedule = "*-*-15 04:30:00"
check_read_data_subset = "5%"

[profiles.targets.recovery]
auto_unlock_stale_minutes = 30
retry_max_attempts = 5
retry_initial_delay_sec = 10
upload_limit_kib = 4096          # e.g., 4 MiB/s upload cap
```

### 4.3 SQLite Schema (`history.db`)

Initialized with `PRAGMA journal_mode = WAL;`, `PRAGMA busy_timeout = 5000;`, and `PRAGMA foreign_keys = ON;`. Versioned via `PRAGMA user_version`.

```sql
-- user_version = 1
CREATE TABLE IF NOT EXISTS runs (
    id                TEXT PRIMARY KEY,
    profile_id        TEXT NOT NULL,
    target_id         TEXT NOT NULL,
    operation         TEXT NOT NULL, -- 'backup' | 'sync' | 'pull' | 'prune' | 'check' | 'restore' | 'unlock'
    trigger_source    TEXT NOT NULL, -- 'manual' | 'schedule'
    status            TEXT NOT NULL, -- 'running' | 'success' | 'warning' | 'failed' | 'canceled' | 'skipped'
    started_at        TEXT NOT NULL, -- RFC3339 UTC
    finished_at       TEXT,
    snapshot_id       TEXT,
    files_new         INTEGER DEFAULT 0,
    files_changed     INTEGER DEFAULT 0,
    files_unmodified  INTEGER DEFAULT 0,
    bytes_added       INTEGER DEFAULT 0,
    bytes_processed   INTEGER DEFAULT 0,
    skipped_count     INTEGER DEFAULT 0,
    error_code        TEXT,
    error_params_json TEXT,
    detail_log        TEXT
);

CREATE INDEX IF NOT EXISTS idx_runs_profile_target_started
    ON runs (profile_id, target_id, started_at DESC);

CREATE TABLE IF NOT EXISTS cursors (
    key        TEXT PRIMARY KEY, -- e.g. 'check_subset:work-main:local'
    value      TEXT NOT NULL,    -- e.g. '3/10'
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS update_cache (
    id             INTEGER PRIMARY KEY CHECK (id = 1),
    latest_version TEXT NOT NULL,
    release_url    TEXT NOT NULL,
    release_notes  TEXT NOT NULL,
    assets_json    TEXT NOT NULL,
    checked_at     TEXT NOT NULL
);
```

### 4.4 Translation Catalog Convention (`locales/en.json` / `locales/ja.json`)

```json
{
  "app.name": "Kura",
  "nav.dashboard": "Dashboard",
  "nav.restore": "Restore & Diff",
  "nav.profiles": "Profiles",
  "nav.diagnostics": "Logs & Diagnostics",
  "provider.local.name": "Local Storage",
  "provider.gdrive.name": "Google Drive",
  "error.target.unmounted": "Skipped backup because destination {mount_point} is not mounted.",
  "error.target.restore_only": "Write operations are disabled because this target is in restore-only mode.",
  "error.lock.active_other_host": "Auto-unlock aborted because an active lock from another host ({hostname}) was detected.",
  "update.badge": "Update {version}"
}
```

---

## 5. UI/UX Specification

### 5.1 Primary Layout

* **Top Fixed Navigation Tabs (4 Views, Preserving Existing Layout):**
  1. **Dashboard:** Profile cards with per-target status (local shown by default; `gdrive` mirror shown when enabled), last successful run/sync time, next scheduled run, unmounted indicator, "Run Now" / "Sync Now" trigger, live progress bar (transfer speed, current file, cancel button).
  2. **Restore & Diff:** Profile selector (local repository) + **"Fetch from Google Drive"** disaster-recovery button in the toolbar -> resizable split with snapshot list (ID, time, size, numbered 1/2 compare checkboxes) and searchable middle-truncated file tree -> **"Restore to Folder" (default)** / "Overwrite Original Path" (confirmation-gated) / "Diff Against Snapshot" (virtualized tree dialog) / "Mount & Browse" (supported OSes only).
  3. **Profiles:** Left pane for profile list + "New Profile", "Connect Existing Repo", and "Import/Export". Right pane split into **"Primary (Local)"** (selection, `.gitignore`, GFS retention, dry-run previews) and **"Additional Mirror (Google Drive)"** (enabled toggle, sync schedule, OAuth/remote path, bandwidth limit — omitting redundant per-mirror selection/retention inheritance toggles).
  4. **Logs & Diagnostics:** Filterable run history (by profile, operation including `sync`/`pull`, status, date range), skipped-file breakdown, external tool health checks (`restic`, `rclone`, Go PQ-TLS support, `fuse3`, scheduler status), App-Independent Recovery Sheet viewer/exporter, and Diagnostic ZIP export.
* **Bottom Status Bar:**
  * Left: Environment health summary (Healthy / Attention Needed).
  * Center: Active background job indicator and mounted FUSE snapshot counter (with one-click Unmount All).
  * Right: Subtle update badge (visible only when a newer release is available; opens popover with changelog, Upgrade Now, Skip Version, and Disable Checks).

### 5.2 Core Wizards

* **First-Run Setup Wizard:** (1) Select source directories -> (2) Configure local repository & mount guard -> (3) Set encryption password + mandatory recovery backup confirmation -> Complete (Google Drive presented as an optional next step).
* **Connect Existing Repository Wizard:** (1) Choose provider (Local / Google Drive) & enter connection details -> (2) Enter password & test connection -> (3) Select mode (**Restore-Only** or **Continue on This Machine**) -> (4) If an embedded profile config is detected, offer import with a guided cross-OS path-remapping view.

---

## 6. Repository Structure, Development Setup, & CI/CD

### 6.1 Repository Layout

```text
kura/
├── main.go                          # Composition Root (GUI/CLI dispatch & full port DI)
├── go.mod
├── locales/
│   ├── embed.go                     # //go:embed ja.json en.json
│   ├── ja.json
│   └── en.json
├── internal/
│   ├── core/
│   │   ├── domain/                  # Profile, Target, CodedError, RunRecord, ReleaseInfo
│   │   ├── port/                    # All port interface definitions
│   │   ├── config/                  # Validation & primary -> option inheritance resolution
│   │   ├── scanner/                 # Recursive .gitignore, 3-tier precedence, dry-run tree
│   │   └── usecase/                 # Backup, Maintain, Restore, Migration, Update, Diagnostics
│   ├── adapter/
│   │   ├── platform/
│   │   │   ├── factory_linux.go     # systemd, SecretService, mountinfo, D-Bus, flock, locale, updater
│   │   │   ├── factory_darwin.go    # launchd, Keychain, Volumes, UserNotifications, flock, locale, updater
│   │   │   └── factory_windows.go   # TaskScheduler, CredentialMgr, Drive, Toast, LockFileEx, locale, updater
│   │   ├── destination/
│   │   │   ├── registry.go
│   │   │   ├── local.go
│   │   │   └── gdrive.go
│   │   ├── engine/
│   │   │   ├── restic.go
│   │   │   ├── rclone.go
│   │   │   └── health.go
│   │   ├── store/
│   │   │   ├── toml_config.go
│   │   │   └── sqlite_history.go
│   │   ├── i18n/
│   │   │   └── json_translator.go
│   │   └── updater/
│   │       └── github_release.go
│   └── app/
│       ├── cli/
│       └── wails/
├── frontend/                        # React + TypeScript + Wails v3 bindings
├── packaging/
│   ├── linux/
│   │   └── app.kura.backup.desktop
│   ├── darwin/
│   └── windows/
└── .github/workflows/
    ├── ci.yml
    └── release.yml
```

### 6.2 Development Environment Setup (Debian 13 Wayland)

```bash
# 1. Install Debian 13 build dependencies (GTK4 + WebKitGTK 6.0) and runtime tools
sudo apt update
sudo apt install -y gcc pkg-config libgtk-4-dev libwebkitgtk-6.0-dev restic rclone fuse3

# 2. Verify Go 1.26+ and install Wails v3 CLI
go version
go install github.com/wailsapp/wails/v3/cmd/wails3@latest
wails3 doctor
```

*Wayland Rendering Note:* If a specific GPU driver causes a blank white window under WebKitGTK 6.0 DMA-BUF compositing, launch with `WEBKIT_DISABLE_DMABUF_RENDERER=1` as a workaround.

### 6.3 Testing Strategy & CI/CD Pipeline

* **Unit Tests (Mock DI):** `core/config` (inheritance resolution, `min_keep_guard`, `restore_only` enforcement), `core/scanner` (nested `.gitignore`, `!` negation, explicit Include precedence, `.git/` default inclusion, special-character paths), `core/usecase` (unmounted skip, lock overlap skip, 3-condition auto-unlock, exponential backoff, update signature rejection), and `adapter/i18n` (100% key and placeholder parity between `ja.json` and `en.json`).
* **Integration Tests:** End-to-end verification using temp directories and a real `restic` binary covering `init` -> `backup` -> `snapshots` -> `ls` -> `diff` -> `restore` -> `forget` -> `prune` -> `check`, plus concurrent SQLite WAL read/write tests.
* **CI (`.github/workflows/ci.yml`):** Go tests with `-race`, frontend type-check/build/tests, i18n parity check, linters, and security scanning.
* **Release (`.github/workflows/release.yml`):** Triggered on `v*` tag pushes; executes a parallel Ubuntu / macOS / Windows build matrix and publishes to GitHub Releases:
  * Linux: `.deb` (bundling `.desktop` and icon) + standalone archive
  * macOS: `.dmg` (`.app` bundle)
  * Windows: installer `.exe` + portable `.zip`
  * Verification artifacts: `SHA256SUMS`, `SHA256SUMS.mldsa87.sig` (signed with ML-DSA-87 release key), and GitHub Artifact Attestations

---

## 7. Phased Implementation Milestones

### Milestone 1: Core Foundation & Local CLI Completion
* **Scope:** `domain`, `port`, `config` (inheritance resolution & validation), `scanner` (recursive `.gitignore` engine), `i18n` (shared JSON catalogs & parity tests), `store` (TOML + SQLite WAL), `destination/local`, `engine/restic`, `usecase/backup`, and `app/cli`.
* **Exit Criteria:** Standalone CLI (`kura run --profile ... --target local`) performs `.gitignore`-aware dry runs, encrypted local backups, and history persistence with all unit and integration tests passing.

### Milestone 2: Cross-OS Platform Adapters, Google Drive, Self-Healing, & Maintenance
* **Scope:** `adapter/platform` (Linux first: `systemd`, SecretService, `mountinfo`, `flock`, D-Bus, `locale`, followed by macOS and Windows), `destination/gdrive` (isolated `rclone.conf`, custom Client ID, PQ-TLS check), conditional auto-unlock, exponential backoff, bandwidth throttling, and decoupled maintenance (`prune` + rotating subset `check`).
* **Exit Criteria:** Headless scheduled backups and maintenance run autonomously for both local and Google Drive targets under `systemd --user`, recovering cleanly from unmounted drives and interrupted runs.

### Milestone 3: Wails v3 GUI, Restore, & Cross-Machine Migration
* **Scope:** `app/wails` (Services & Typed Events) and `frontend/` (4 fixed tabs, first-run wizard, local-baseline inheritance toggles, dry-run previews, built-in tree restore, `diff`, OS-conditional FUSE mount with cleanup hooks, existing repository attachment, embedded config restore, and App-Independent Recovery Sheet).
* **Exit Criteria:** Full end-to-end GUI functionality on Debian 13 Wayland including Japanese IME input and restart-free `ja` / `en` language switching.

### Milestone 4: Diagnostics, Self-Upgrade, & 3-OS Automated Releases
* **Scope:** Redacted diagnostic ZIP exporter, subtle status-bar update badge, `adapter/updater` (`SHA256SUMS` + `ML-DSA-87` dual verification), OS/install-mode `AppInstaller`, post-upgrade `Scheduler.Sync`, and GitHub Actions 3-OS release workflow.
* **Exit Criteria:** Tagging a release automatically builds and publishes signed packages for Linux, macOS, and Windows, and older GUI builds safely self-upgrade and restart from the status bar.
