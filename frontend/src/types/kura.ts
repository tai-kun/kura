export type Language = "ja" | "ko" | "zh-TW" | "zh-CN" | "en";
export type ThemePreference = "system" | "light" | "dark";
export type NavTab = "dashboard" | "restore" | "profiles" | "diagnostics";
export type TargetMode = "read_write" | "restore_only";
export type RunStatus = "running" | "success" | "warning" | "failed" | "canceled" | "skipped";
export type NotificationSeverity = "info" | "success" | "warning" | "error";
export type UploadLimitUnit = "kbps" | "Mbps" | "KiB" | "MiB";

export interface NotificationItem {
  id: string;
  title: string;
  description?: string;
  detail?: string;
  errorCode?: string;
  severity: NotificationSeverity;
  createdAt: string;
  read: boolean;
}

export interface DiagnosticsReadState {
  lastSeenRunAt: string | null;
  lastSeenRunIds: Array<string>;
  seenHealthIssueKey: string | null;
}

export type ServiceKey = "profiles" | "runs" | "health" | "presets" | "mounts" | "update";

export interface SelectionConfig {
  paths: Array<string>;
  respectGitignore: boolean;
  includeGitDir: boolean;
  useGlobalGitignore: boolean;
  include: Array<string>;
  exclude: Array<string>;
}

export interface RetentionConfig {
  groupBy: string;
  keepLast: number;
  keepDaily: number;
  keepWeekly: number;
  keepMonthly: number;
  minKeepGuard: number;
}

export interface MaintenanceConfig {
  pruneSchedule: string;
  checkSchedule: string;
  checkReadDataSubset: string;
}

export interface RecoveryConfig {
  autoUnlockStaleMinutes: number;
  retryMaxAttempts: number;
  retryInitialDelaySec: number;
  uploadLimitKiB: number;
  uploadLimitValue?: number;
  uploadLimitUnit?: UploadLimitUnit;
}

export interface TargetConfig {
  id: string;
  type: string;
  primary: boolean;
  mode: TargetMode;
  enabled: boolean;
  schedule: string;
  passwordKeyringKey: string;
  inheritSelection?: boolean;
  inheritRetention?: boolean;
  options: Record<string, string | number | boolean>;
  selection: SelectionConfig;
  retention: RetentionConfig;
  maintenance: MaintenanceConfig;
  recovery: RecoveryConfig;
}

export interface Profile {
  id: string;
  name: string;
  enabled: boolean;
  embedConfigInRepo: boolean;
  targets: Array<TargetConfig>;
}

export interface RunRecord {
  id: string;
  profileId: string;
  targetId: string;
  operation: string;
  triggerSource: string;
  status: RunStatus;
  startedAt: string;
  finishedAt?: string;
  snapshotId?: string;
  filesNew: number;
  filesChanged: number;
  filesUnmodified: number;
  bytesAdded: number;
  bytesProcessed: number;
  skippedCount: number;
  errorCode?: string;
  errorParams?: Record<string, string | number | boolean>;
  detailLog?: string;
}

export interface Progress {
  runId: string;
  profileId: string;
  targetId: string;
  percent: number;
  bytesDone: number;
  bytesTotal: number;
  currentFile: string;
  speedBps: number;
  external?: boolean;
}

export interface SnapshotInfo {
  id: string;
  shortId: string;
  time: string;
  hostname: string;
  username: string;
  paths: Array<string>;
  tags: Array<string>;
  size?: number;
}

export interface FileEntry {
  name: string;
  type: string;
  path: string;
  size: number;
  mtime: string;
  mode: number;
}

export interface DiffEntry {
  path: string;
  modifier: string;
  sizeDiff?: number;
}

export interface ActiveMount {
  id: string;
  profileId: string;
  targetId: string;
  mountDir: string;
  mountedAt: string;
}

export interface DryRunTreeNode {
  name: string;
  path: string;
  isDir: boolean;
  included: boolean;
  reason: string;
  size: number;
  children?: Array<DryRunTreeNode>;
}

export interface SkippedPathDetail {
  path: string;
  reason: string;
}

export interface DryRunScanResult {
  includedFiles: Array<string>;
  excludedCount: number;
  skippedPaths: Array<string>;
  skippedDetails?: Array<SkippedPathDetail>;
  totalBytes: number;
  tree: Array<DryRunTreeNode>;
}

export interface ForgetResult {
  keptSnapshots: Array<SnapshotInfo>;
  removedSnapshots: Array<SnapshotInfo>;
  guardTriggered: boolean;
}

export interface BinaryStatus {
  available: boolean;
  path: string;
  version: string;
  error?: string;
}

export interface RcloneStatus extends BinaryStatus {
  goVersion: string;
  pqTlsReady: boolean;
  configPath: string;
}

export interface FuseStatus {
  supported: boolean;
  available: boolean;
  binary?: string;
}

export interface PresetFolder {
  id: string;
  path: string;
}

export interface EnvHealth {
  healthy: boolean;
  os: string;
  arch: string;
  appVersion: string;
  restic: BinaryStatus;
  rclone: RcloneStatus;
  fuse: FuseStatus;
  schedulerOk: boolean;
  schedulerNote?: string;
  checkedAt: string;
}

export interface ReleaseAsset {
  name: string;
  downloadUrl: string;
  size: number;
}

export interface ReleaseInfo {
  version: string;
  releaseUrl: string;
  releaseNotes: string;
  publishedAt: string;
  assets?: Array<ReleaseAsset>;
}

export interface UpdateStatus {
  currentVersion: string;
  available: boolean;
  skipped: boolean;
  checkEnabled: boolean;
  canSelfUpgrade?: boolean;
  installMode: string;
  release?: ReleaseInfo;
  checkedAt?: string;
}

export interface UpdateProgress {
  stage: string;
  percent: number;
  downloaded: number;
  total: number;
}

export interface RecoverySheet {
  profileId: string;
  profileName: string;
  targetId: string;
  targetType: string;
  repoUri: string;
  commands: Array<string>;
  markdown: string;
}

export interface ImportPreview {
  profile: Profile;
  missingPaths: Array<{ originalPath: string; remappedPath: string; exists: boolean }>;
}

export interface MirrorSyncResult {
  filesTransferred: number;
  filesNew?: number;
  filesChanged?: number;
  filesDeleted?: number;
  filesUnmodified?: number;
  bytesTransferred: number;
  totalBytes?: number;
  detailLog?: string;
}
