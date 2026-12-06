# Domain Invariants, Business Rules, and Failure-Mode Matrix

This document defines Kura's non-negotiable domain invariants, boundary parsing rules ("Parse, don't validate"), and explicit Fail-Closed vs. Fail-Open defaults. Every invariant listed here is enforced in code (`internal/core/domain/invariants.go`, `internal/core/domain/validated.go`, `internal/core/config/config.go`, `internal/core/usecase/`) and verified by property-based tests.

## 1. Boundary Parsed Types ("Parse, don't validate")

All untrusted external inputs (Wails IPC, CLI flags, imported TOML, repository metadata) are parsed into immutable value objects at the system boundary:

| Type | Constructor | Guarantee |
| :--- | :--- | :--- |
| `ProfileID` | `domain.ParseProfileID` | Matches `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`, no `..`, safe for paths, tags, and OS scheduler units. |
| `TargetID` | `domain.ParseTargetID` | Matches `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`, no `..`, safe for lock files and scheduler units. |
| `SnapshotID` | `domain.ParseSnapshotID` | Either `"latest"` or a 4–64 character hexadecimal ID (`^[a-fA-F0-9]{4,64}$`), preventing CLI flag injection. |
| `ScheduleExpr` | `domain.ParseScheduleExpr` | Empty or 1–128 chars matching `^[a-zA-Z0-9*:,./ -]{1,128}$`, no control chars or newlines. |
| `KeyringKey` | `domain.ParseKeyringKey` | Strictly `kura:profile:<profile>:<target>` without `..`; `MatchesNamespace` verifies profile/target binding. |
| `RcloneRemoteName` | `domain.ParseRcloneRemoteName` | Matches `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`, no `..`. |
| `IdempotencyKey` | `domain.ParseIdempotencyKey` | 1–128 safe ASCII chars matching `^[a-zA-Z0-9._:/-]{1,128}$`. |
| `ValidatedTriggerSource` | `domain.ParseTriggerSource` | Strictly `"manual"` or `"schedule"`. |
| `ValidatedMaintenanceMode` | `domain.ParseMaintenanceMode` | Strictly `"prune"` or `"check"`. |
| `ReadDataSubset` | `domain.ParseReadDataSubset` | Empty, integer `1%..100%`, fraction `1 <= n <= m`, or size `[1-9][0-9]*[KMGTP]?`. |
| `ValidatedRetention` | `domain.ParseRetention` | `MinKeepGuard >= 1`, all GFS counts `>= 0`, sum `>= MinKeepGuard`, `GroupBy` is `"none"` alone or unique subset of `{host, paths, tags}`. |
| `SafePath` | `domain.ParseSafeRestoreDir` / `domain.ParseSafeDiagnosticZipPath` | Absolute, control-char-free, non-root, non-symlink; diagnostic ZIP also requires `.zip` extension and rejects config/data directories. |

## 2. Core Domain Invariants & Business Rules

1. **Profile Structure (`domain.CheckProfileInvariants`, invoked by `config.ValidateProfile`)**:
   - Valid `ProfileID` and unique valid `TargetID` per target.
   - Exactly **one** primary target (`primaryCount == 1`).
   - The primary target **must** be `Enabled == true` and **cannot** inherit selection or retention (`InheritSelection != true`, `InheritRetention != true`).
   - All `RecoveryConfig` values are non-negative and bounded:
     - `RetryMaxAttempts <= 100`
     - `RetryInitialDelaySec <= 3600`
     - `AutoUnlockStaleMinutes <= 10080` (7 days)
   - Every enabled `read_write` target (primary or non-inheriting) must satisfy `ParseRetention` (`MinKeepGuard >= 1`).
   - Local destination `repo_path` must never equal or reside inside any backup source path (circular backup prevention).
2. **Execution Preconditions**:
   - `RunBackup` rejects `!profile.Enabled` (`ErrCodeProfileDisabled`), `!target.Enabled` (`ErrCodeTargetDisabled`), and `TargetModeRestoreOnly` (`ErrCodeTargetRestoreOnly`).
   - `RunMaintenance` rejects `!profile.Enabled` (`ErrCodeProfileDisabled`), `!target.Enabled` (`ErrCodeTargetDisabled`), and `prune` on `TargetModeRestoreOnly`.
   - When `Forget` triggers `MinKeepGuard` (`ForgetResult.GuardTriggered == true`), the run is explicitly marked `RunStatusWarning` with `ErrCodeMinKeepGuard` and a recorded detail log entry rather than silently succeeding.
3. **RunRecord Integrity (`domain.CheckRunRecordInvariants`)**:
   - `ID`, `ProfileID`, `TargetID` are non-empty and `StartedAt` is non-zero.
   - `Status` is a valid `RunStatus` constant.
   - `Status == RunStatusRunning` requires `FinishedAt == nil`; all terminal statuses require `FinishedAt != nil` and `!FinishedAt.Before(StartedAt)`.
   - All file and byte counters (`FilesNew`, `FilesChanged`, `FilesUnmodified`, `BytesAdded`, `BytesProcessed`, `SkippedCount`) are non-negative.
4. **Resilience & Concurrency Guarantees**:
   - **Retry Liveness**: `executeWithRecovery` enforces finite attempts (`<= MaxRetryMaxAttempts`), bounded overflow-proof exponential backoff (`computeBackoff` caps exponent at 20 and duration at 5m + 25% jitter), overall retry budget (`maxRetryTime`), and immediate cancellation on `ctx.Done()`.
   - **Circuit Breaker Isolation**: `KeyedBreakers(3, 60s)` isolates failures per repository URI in both `BackupUseCase` and `RestoreUseCase` (`ListSnapshots`, `ListFiles`, `DiffSnapshots`, `RestoreFiles`, `MountSnapshot`) with bounded map eviction (even when all breakers are open). `ExecuteClassified` ensures `context.Canceled` (and `ErrCodeNoUpdateAvailable` in `GitHubReleaseSource`) never trips the breaker; `RestoreUseCase` fails fast with `ErrCodeCircuitOpen` while open.
   - **Idempotency**: `IdempotencyGuard[T]` deduplicates concurrent and repeated `RunBackupWithKey`, `RunMaintenanceWithKey`, and `RestoreFilesWithKey` calls using Singleflight + bounded FIFO cache.
   - **Backpressure**: `BackpressureSink[T]` bounds in-flight progress events with timeout/context flow control so slow consumers cannot exhaust memory, and `BackupUseCase` counts and records dropped progress events in `RunRecord.DetailLog`.
   - **Deadlock Freedom**: Production mutexes use `resilience.OrderedMutex` with a strictly ascending global `LockRank` hierarchy and runtime `LockScope` verification for nested acquisitions (such as `KeyedBreakers.evictOneLocked`).
   - **Blast Radius Minimization**: `ProfileService.SaveProfile` snapshots any pre-existing keyring secret before updating and rolls back (restoring the previous secret or deleting a newly created one) whenever `initRepo` or `configStore.Save` fails.

## 3. Production Lock Rank Hierarchy (Deadlock Freedom)

All production components holding multiple locks or nested locks acquire `resilience.OrderedMutex` instances strictly in ascending `LockRank` order:

| Rank | Constant | Production Lock Name | Component & Guarded State |
| :--- | :--- | :--- | :--- |
| `10` | `RankConfig` | `config` | Configuration layer (reserved top-level rank) |
| `20` | `RankProfile` | `profile` | Profile mutation layer (reserved rank) |
| `30` | `RankTarget` | `backup.targets` | `BackupUseCase.targetMu` (`activeTargets` in-process mutual exclusion) |
| `40` | `RankRun` | `backup.runs` | `BackupUseCase.runMu` (`activeRuns` cancellation registry) |
| `50` | `RankIdempotency` | `idempotency.results` | `IdempotencyGuard[T].mu` (bounded FIFO idempotency cache) |
| `60` | `RankCache` | `swr.cache` | `SWRCache[T].mu` (stale-while-revalidate cache entries & eviction order) |
| `70` | `RankMount` | `restore.mounts` | `RestoreUseCase.mu` (`mounts` active FUSE mount registry) |
| `80` | `RankBreakerRegistry` | `breakers.registry` | `KeyedBreakers.mu` (per-URI circuit breaker map, acquired before `RankBreakerState` during eviction via `LockScope`) |
| `90` | `RankBreakerState` | `breakers.state` | `CircuitBreaker.mu` (leaf lock for per-breaker state transitions) |

## 4. Failure-Mode Default Matrix (Fail-Closed vs. Fail-Open)

Mirrored programmatically in `domain.FailureModeMatrix`:

| Subsystem | Default Behavior | Rationale |
| :--- | :--- | :--- |
| **Mount Guard (`LocalProvider.Preflight`)** | **Fail-Closed** | Never write to an unmounted removable drive or when `MountChecker` is nil/failing; skip run with `ErrCodeTargetUnmounted`. |
| **Release Verification (`GitHubReleaseSource`)** | **Fail-Closed** | Refuse self-upgrade if ML-DSA-87 public key, signature, or SHA256SUMS verification fails, or if archive contains path traversal / non-regular entries. |
| **Auto-Unlock Safety (`trySafeAutoUnlock`)** | **Fail-Closed** | Never auto-unlock if lock belongs to another host, PID is still alive, lock age is below `AutoUnlockStaleMinutes`, or `ProcessInspector` is unavailable. |
| **Retention MinKeepGuard (`ParseRetention` / `Forget`)** | **Fail-Closed** | Reject any configuration with `MinKeepGuard < 1` or total keep counts `< MinKeepGuard`; surface `GuardTriggered` as warning. |
| **Restore & Diagnostic Output Paths** | **Fail-Closed** | Reject relative paths, root paths, symlinks, non-`.zip` diagnostic targets, and paths inside Kura's config or data directories. |
| **Version Comparison (`isNewerVersion`)** | **Fail-Closed** | Reject malformed versions, downgrades, dirty/ahead git-describe candidates, and stable-to-prerelease auto-upgrades. |
| **Startup Update Check (`CheckUpdate(force=false)`)** | **Fail-Open** | Fall back to cached update status when offline or circuit breaker is open so startup is never blocked. |
| **Desktop Notifications & Optional Log Read** | **Fail-Open** | Notification dispatch errors or missing log directories never abort or fail a completed backup or diagnostic export. |
