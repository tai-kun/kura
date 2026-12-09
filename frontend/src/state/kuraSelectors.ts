import { embeddedCatalogs } from "../api/kura";
import type { StatusIndicatorState } from "../components/StatusIndicator";
import type {
  Language,
  Profile,
  Progress,
  RunRecord,
  RunStatus,
  TargetConfig,
} from "../types/kura";

export const STALE_RUNNING_THRESHOLD_MS = 12 * 60 * 60 * 1000;

export type EffectiveRunStatus = RunStatus | "stale_running";

export interface NormalizedRunRecord extends RunRecord {
  effectiveStatus: EffectiveRunStatus;
  isActive: boolean;
}

export type ActiveJobKind = "in_process" | "external_active";

export interface ActiveJob {
  key: string;
  kind: ActiveJobKind;
  runId: string;
  profileId: string;
  targetId: string;
  progress?: Progress;
  startedAt?: string;
  canCancel: boolean;
}

export interface ActiveJobsMap {
  [targetKey: string]: ActiveJob;
}

export interface TargetViewDerivedContext {
  activeJobs: ActiveJobsMap;
  latestRunByKey: ReadonlyMap<string, NormalizedRunRecord>;
  lastCompletedRunByKey: ReadonlyMap<string, NormalizedRunRecord>;
}

export interface BackupViewState {
  normalizedRuns: Array<NormalizedRunRecord>;
  activeJobs: ActiveJobsMap;
  targetViewContext: TargetViewDerivedContext;
}

export interface TargetView {
  key: string;
  statusIndicator: StatusIndicatorState;
  badgeClass: string;
  statusLabel: string;
  isRunning: boolean;
  canRunNow: boolean;
  activeJob: ActiveJob | null;
  isCanceling: boolean;
  lastCompletedRun: NormalizedRunRecord | null;
  latestRun: NormalizedRunRecord | null;
}

export interface FooterBackupSummary {
  activeCount: number;
  hasActive: boolean;
  text: string;
  title: string | undefined;
}

export interface DashboardSummary {
  totalTargets: number;
  maxBytesProcessed: number;
  failedCount: number;
  latestRun: NormalizedRunRecord | null;
}

export interface GDriveUploadEstimate {
  estimatedBytes: number;
  pendingBackupCount: number;
  hasPreviousSync: boolean;
}

export interface TargetViewSnapshotInput {
  lang: Language;
  dict: Record<string, string>;
  runs: ReadonlyArray<RunRecord>;
  activeProgress: Record<string, Progress>;
  cancelingRunIds: ReadonlyArray<string>;
}

export type TranslateFn = (key: string, params?: Record<string, string | number>) => string;

function targetKeyOf(profileId: string, targetId: string): string {
  return `${profileId}:${targetId}`;
}

function translateFromSnapshot(
  dict: Record<string, string>,
  key: string,
  params?: Record<string, string | number>,
): string {
  let msg = dict[key] ?? embeddedCatalogs.en[key] ?? key;
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      msg = msg.replaceAll(`{${k}}`, String(v));
    }
  }
  return msg;
}

function localizedStatusLabel(status: EffectiveRunStatus, lang: Language, t: TranslateFn): string {
  const isJa = lang === "ja";
  switch (status) {
    case "running":
      return t("dashboard.status.running");
    case "stale_running":
      return t("dashboard.status.interrupted");
    case "success":
      return t("dashboard.status.success");
    case "warning":
      return t("dashboard.status.warning");
    case "failed":
      return t("dashboard.status.failed");
    case "skipped":
      return isJa ? "スキップ" : "skipped";
    case "canceled":
      return isJa ? "キャンセル" : "canceled";
  }
}

/**
 * Classifies each run record's effective status by reconciling active progress,
 * newer completed runs on the same target, and the stale-running age threshold.
 */
export function selectNormalizedRuns(
  runs: ReadonlyArray<RunRecord>,
  activeProgress: Record<string, Progress>,
  nowMs: number = Date.now(),
): Array<NormalizedRunRecord> {
  const latestCompletedMsByKey = new Map<string, number>();
  const latestRunningIdByKey = new Map<string, { id: string; ms: number }>();

  for (const run of runs) {
    const key = targetKeyOf(run.profileId, run.targetId);
    const ts = Date.parse(run.finishedAt ?? run.startedAt);
    if (run.status !== "running") {
      if (!Number.isNaN(ts)) {
        const prev = latestCompletedMsByKey.get(key);
        if (prev === undefined || ts > prev) {
          latestCompletedMsByKey.set(key, ts);
        }
      }
    } else if (!run.finishedAt) {
      const startMs = Date.parse(run.startedAt);
      const prev = latestRunningIdByKey.get(key);
      if (
        prev === undefined ||
        (!Number.isNaN(startMs) && (Number.isNaN(prev.ms) || startMs > prev.ms))
      ) {
        latestRunningIdByKey.set(key, { id: run.id, ms: startMs });
      }
    }
  }

  return runs.map((run) => {
    if (run.status !== "running") {
      return {
        ...run,
        effectiveStatus: run.status,
        isActive: false,
      };
    }

    const key = targetKeyOf(run.profileId, run.targetId);
    const activeProg = activeProgress[key];
    const matchesActiveProgress = Boolean(
      activeProg && !activeProg.runId.startsWith("pending:") && activeProg.runId === run.id,
    );
    if (matchesActiveProgress) {
      return {
        ...run,
        effectiveStatus: "running",
        isActive: true,
      };
    }

    if (run.finishedAt) {
      return {
        ...run,
        effectiveStatus: "stale_running",
        isActive: false,
      };
    }

    const newestRunning = latestRunningIdByKey.get(key);
    if (newestRunning && newestRunning.id !== run.id) {
      return {
        ...run,
        effectiveStatus: "stale_running",
        isActive: false,
      };
    }

    const startMs = Date.parse(run.startedAt);
    const latestCompletedMs = latestCompletedMsByKey.get(key);
    if (
      latestCompletedMs !== undefined &&
      (Number.isNaN(startMs) || latestCompletedMs >= startMs)
    ) {
      return {
        ...run,
        effectiveStatus: "stale_running",
        isActive: false,
      };
    }

    const isExpired = Number.isNaN(startMs) || nowMs - startMs > STALE_RUNNING_THRESHOLD_MS;
    if (isExpired) {
      return {
        ...run,
        effectiveStatus: "stale_running",
        isActive: false,
      };
    }

    return {
      ...run,
      effectiveStatus: "running",
      isActive: true,
    };
  });
}

/**
 * Unifies in-process progress entries, external progress entries, and fresh external running
 * records into a single map of active backup jobs keyed by `profileId:targetId`.
 */
export function selectActiveJobs(
  runs: ReadonlyArray<RunRecord>,
  activeProgress: Record<string, Progress>,
  nowMs: number = Date.now(),
  precomputedNormalizedRuns?: ReadonlyArray<NormalizedRunRecord>,
): ActiveJobsMap {
  const jobs: ActiveJobsMap = {};

  for (const [key, prog] of Object.entries(activeProgress)) {
    const isExternal = prog.external === true;
    jobs[key] = {
      key,
      kind: isExternal ? "external_active" : "in_process",
      runId: prog.runId,
      profileId: prog.profileId,
      targetId: prog.targetId,
      progress: prog,
      canCancel: !isExternal && !prog.runId.startsWith("pending:"),
    };
  }

  const normalizedRuns =
    precomputedNormalizedRuns ?? selectNormalizedRuns(runs, activeProgress, nowMs);
  for (const run of normalizedRuns) {
    if (!run.isActive || run.effectiveStatus !== "running") {
      continue;
    }
    const key = targetKeyOf(run.profileId, run.targetId);
    if (!jobs[key]) {
      jobs[key] = {
        key,
        kind: "external_active",
        runId: run.id,
        profileId: run.profileId,
        targetId: run.targetId,
        startedAt: run.startedAt,
        canCancel: false,
      };
    }
  }

  return jobs;
}

/** Indexes normalized runs by target key in a single O(N) pass for O(1) per-target lookups. */
export function buildTargetViewContext(
  normalizedRuns: ReadonlyArray<NormalizedRunRecord>,
  activeJobs: ActiveJobsMap,
): TargetViewDerivedContext {
  const latestRunByKey = new Map<string, NormalizedRunRecord>();
  const lastCompletedRunByKey = new Map<string, NormalizedRunRecord>();

  for (const run of normalizedRuns) {
    const key = targetKeyOf(run.profileId, run.targetId);
    if (!latestRunByKey.has(key)) {
      latestRunByKey.set(key, run);
    }
    if (
      !lastCompletedRunByKey.has(key) &&
      run.effectiveStatus !== "running" &&
      run.effectiveStatus !== "stale_running"
    ) {
      lastCompletedRunByKey.set(key, run);
    }
  }

  return {
    activeJobs,
    latestRunByKey,
    lastCompletedRunByKey,
  };
}

/** Computes normalized runs, active jobs, and per-target lookup context in one O(N) pass with a shared timestamp. */
export function selectBackupViewState(
  runs: ReadonlyArray<RunRecord>,
  activeProgress: Record<string, Progress>,
  nowMs: number = Date.now(),
): BackupViewState {
  const normalizedRuns = selectNormalizedRuns(runs, activeProgress, nowMs);
  const activeJobs = selectActiveJobs(runs, activeProgress, nowMs, normalizedRuns);
  return {
    normalizedRuns,
    activeJobs,
    targetViewContext: buildTargetViewContext(normalizedRuns, activeJobs),
  };
}

/** Derives all display and interaction state for a single Home target row. */
export function selectTargetView(
  profile: Profile,
  target: TargetConfig,
  snapshot: TargetViewSnapshotInput,
  nowMs?: number,
  precomputed?: TargetViewDerivedContext,
): TargetView {
  const key = targetKeyOf(profile.id, target.id);
  const t: TranslateFn = (k, params) => translateFromSnapshot(snapshot.dict, k, params);
  const ctx =
    precomputed ??
    selectBackupViewState(snapshot.runs, snapshot.activeProgress, nowMs).targetViewContext;

  const activeJob = ctx.activeJobs[key] ?? null;
  const isRunning = activeJob !== null;
  const canRunNow = target.mode !== "restore_only" && target.enabled && !isRunning;
  const isCanceling = Boolean(activeJob && snapshot.cancelingRunIds.includes(activeJob.runId));
  const latestRun = ctx.latestRunByKey.get(key) ?? null;
  const lastCompletedRun = ctx.lastCompletedRunByKey.get(key) ?? null;

  let statusIndicator: StatusIndicatorState = "muted";
  let badgeClass = "badge";
  let statusLabel = t("dashboard.status.idle");

  if (isRunning) {
    statusIndicator = "running";
    badgeClass = "badge running";
    statusLabel = t("dashboard.status.running");
  } else if (target.mode !== "restore_only" && target.enabled && lastCompletedRun) {
    switch (lastCompletedRun.effectiveStatus) {
      case "success":
        statusIndicator = "ok";
        badgeClass = "badge ok";
        statusLabel = t("dashboard.status.success");
        break;
      case "warning":
        statusIndicator = "warn";
        badgeClass = "badge warn";
        statusLabel = t("dashboard.status.warning");
        break;
      case "failed":
        statusIndicator = "err";
        badgeClass = "badge err";
        statusLabel = t("dashboard.status.failed");
        break;
      case "skipped":
        statusIndicator = "warn";
        badgeClass = "badge warn";
        statusLabel = localizedStatusLabel("skipped", snapshot.lang, t);
        break;
      case "canceled":
        statusIndicator = "muted";
        badgeClass = "badge";
        statusLabel = localizedStatusLabel("canceled", snapshot.lang, t);
        break;
      default:
        break;
    }
  }

  return {
    key,
    statusIndicator,
    badgeClass,
    statusLabel,
    isRunning,
    canRunNow,
    activeJob,
    isCanceling,
    lastCompletedRun,
    latestRun,
  };
}

/** Derives footer status bar text, tooltip, and active job count from the unified active jobs map. */
export function selectFooterBackupSummary(
  profiles: ReadonlyArray<Profile>,
  activeJobs: ActiveJobsMap,
  lang: Language,
  t: TranslateFn,
): FooterBackupSummary {
  const jobs = Object.values(activeJobs);
  const first = jobs[0];
  if (!first) {
    return {
      activeCount: 0,
      hasActive: false,
      text: t("status.backups_idle"),
      title: undefined,
    };
  }

  const profileNames = new Map(profiles.map((p) => [p.id, p.name]));
  const resolveName = (id: string) => profileNames.get(id) || id;

  if (jobs.length === 1) {
    const text = first.progress
      ? t("status.active_backup_single", {
          name: resolveName(first.profileId),
          percent: Math.round(first.progress.percent),
        })
      : t("status.active_backup_single_external", {
          name: resolveName(first.profileId),
        });
    return {
      activeCount: 1,
      hasActive: true,
      text,
      title: undefined,
    };
  }

  const text = t("status.active_backup_multi", {
    name: resolveName(first.profileId),
    others: jobs.length - 1,
  });
  const bgLabel = lang === "ja" ? "バックグラウンド" : "background";
  const title = jobs
    .map((job) =>
      job.progress
        ? `${resolveName(job.profileId)} (${Math.round(job.progress.percent)}%)`
        : `${resolveName(job.profileId)} (${bgLabel})`,
    )
    .join(", ");

  return {
    activeCount: jobs.length,
    hasActive: true,
    text,
    title,
  };
}

/** Derives dashboard summary card metrics consistently from profiles and normalized runs. */
export function selectDashboardSummary(
  profiles: ReadonlyArray<Profile>,
  normalizedRuns: ReadonlyArray<NormalizedRunRecord>,
): DashboardSummary {
  let maxBytesProcessed = 0;
  let failedCount = 0;
  for (const run of normalizedRuns) {
    if (run.bytesProcessed > maxBytesProcessed) {
      maxBytesProcessed = run.bytesProcessed;
    }
    if (run.effectiveStatus === "failed") {
      failedCount += 1;
    }
  }
  return {
    totalTargets: profiles.reduce((acc, p) => acc + p.targets.length, 0),
    maxBytesProcessed,
    failedCount,
    latestRun: normalizedRuns[0] ?? null,
  };
}

/**
 * Estimates the data volume to be uploaded on the next Google Drive mirror sync
 * by summing `bytesAdded` of completed local backup runs since the last successful sync.
 */
export function selectGDriveUploadEstimate(
  profile: Profile,
  target: TargetConfig,
  normalizedRuns: ReadonlyArray<NormalizedRunRecord>,
): GDriveUploadEstimate | null {
  if (target.type !== "gdrive" || target.mode === "restore_only") {
    return null;
  }

  const localTarget =
    profile.targets.find((t) => t.primary && t.type === "local") ??
    profile.targets.find((t) => t.type === "local");
  if (!localTarget) {
    return null;
  }

  let lastSyncMs: number | null = null;
  for (const run of normalizedRuns) {
    if (run.profileId !== profile.id || run.targetId !== target.id) {
      continue;
    }
    if (run.operation !== "sync" && run.operation !== "backup") {
      continue;
    }
    if (run.effectiveStatus !== "success" && run.effectiveStatus !== "warning") {
      continue;
    }
    const ts = Date.parse(run.finishedAt ?? run.startedAt);
    if (!Number.isNaN(ts) && (lastSyncMs === null || ts > lastSyncMs)) {
      lastSyncMs = ts;
    }
  }

  let estimatedBytes = 0;
  let pendingBackupCount = 0;
  for (const run of normalizedRuns) {
    if (run.profileId !== profile.id || run.targetId !== localTarget.id) {
      continue;
    }
    if (run.operation !== "backup") {
      continue;
    }
    if (run.effectiveStatus !== "success" && run.effectiveStatus !== "warning") {
      continue;
    }
    const ts = Date.parse(run.finishedAt ?? run.startedAt);
    if (lastSyncMs !== null && (Number.isNaN(ts) || ts <= lastSyncMs)) {
      continue;
    }
    estimatedBytes += Math.max(0, run.bytesAdded || 0);
    pendingBackupCount += 1;
  }

  return {
    estimatedBytes,
    pendingBackupCount,
    hasPreviousSync: lastSyncMs !== null,
  };
}
