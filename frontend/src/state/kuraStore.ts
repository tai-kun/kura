import { createToaster } from "@ui-sdk/solid/toast";
import { createSignal, onCleanup } from "solid-js";
import {
  DEFAULT_PRESET_FOLDERS,
  embeddedCatalogs,
  kuraApi,
  parseKuraError,
  resetFallbackApiForTest,
} from "../api/kura";
import { extractErrorSummaryDetail } from "../lib/detailLog";
import { isSupportedLanguage } from "../lib/i18n";
import { BUILTIN_DEFAULT_EXCLUDE_PATTERNS, INPUT_LIMITS } from "../lib/limits";
import type {
  ActiveMount,
  DiagnosticsReadState,
  EnvHealth,
  Language,
  NotificationItem,
  NotificationSeverity,
  PresetFolder,
  Profile,
  Progress,
  RunRecord,
  ServiceKey,
  ThemePreference,
  UpdateProgress,
  UpdateStatus,
} from "../types/kura";
import { selectActiveJobs } from "./kuraSelectors";

export interface KuraSnapshot {
  initialized: boolean;
  revalidating: boolean;
  lang: Language;
  theme: ThemePreference;
  defaultExcludePatterns: Array<string>;
  dict: Record<string, string>;
  profiles: Array<Profile>;
  runs: Array<RunRecord>;
  health: EnvHealth | null;
  presetFolders: Array<PresetFolder>;
  mounts: Array<ActiveMount>;
  gdriveRemotes: Array<string>;
  updateStatus: UpdateStatus | null;
  updateProgress: UpdateProgress | null;
  activeProgress: Record<string, Progress>;
  cancelingRunIds: ReadonlyArray<string>;
  notifications: Array<NotificationItem>;
  diagnosticsRead: DiagnosticsReadState;
  serviceErrors: Partial<Record<ServiceKey, string>>;
  lastSyncedAt: string | null;
}

export interface UnreadDiagnosticsSummary {
  unreadFailedCount: number;
  unreadWarningCount: number;
  hasUnreadHealthIssue: boolean;
  total: number;
}

const LEGACY_SWR_STORAGE_KEY = "kura:swr:v1";
const LANG_STORAGE_KEY = "kura:lang";
const THEME_STORAGE_KEY = "kura:theme:v1";
const DEFAULT_EXCLUDE_STORAGE_KEY = "kura:default-exclude:v1";
export const DIAGNOSTICS_READ_STORAGE_KEY = "kura:diagnostics-read:v1";
export const LOW_SEVERITY_HISTORY_TTL_MS = 5 * 60 * 1000;
export const FAST_SYNC_INTERVAL_MS = 2500;
export const IDLE_SYNC_INTERVAL_MS = 30_000;
export const POST_SAVE_WATCH_MS = 30_000;
export const FOCUS_SYNC_THROTTLE_MS = 3000;

const MAX_NOTIFICATION_HISTORY = 50;
const MAX_RUN_HISTORY = 1000;
const MAX_SEEN_RUN_IDS = 100;
const MAX_NOTIFIED_RUN_IDS = 200;
export const TOAST_AUTO_DISMISS_MS = 5000;
const TOAST_DURATION_MS: Record<NotificationSeverity, number> = {
  info: TOAST_AUTO_DISMISS_MS,
  success: TOAST_AUTO_DISMISS_MS,
  warning: TOAST_AUTO_DISMISS_MS,
  error: TOAST_AUTO_DISMISS_MS,
};

const WARNING_ERROR_CODES = new Set([
  "error.lock.too_fresh",
  "error.lock.active_same_host",
  "error.lock.active_other_host",
  "error.retention.min_keep_guard",
  "error.target.unmounted",
  "error.process.locked",
  "error.backup.partial_skipped",
]);

export const kuraToaster = createToaster({ duration: TOAST_AUTO_DISMISS_MS });

const notificationTimers = new Map<string, ReturnType<typeof setTimeout>>();
let notificationSeq = 0;

const notifiedRunIds = new Set<string>();
const inFlightBackupKeys = new Map<string, string>();

const listeners = new Set<() => void>();
let detachEvents: (() => void) | null = null;
let initialLoadPromise: Promise<void> | null = null;
let revalidateInFlight: { promise: Promise<void>; includeCritical: boolean } | null = null;
let revalidateInFlightCount = 0;
let activeSyncInFlight: Promise<void> | null = null;
let lastActiveSyncAt = 0;
let postSaveWatchUntil = 0;
let pollTimer: ReturnType<typeof setInterval> | null = null;
let currentPollIntervalMs: number | null = null;
let fetchSeq = 0;
let langSeq = 0;
let storeEpoch = 0;
let diagnosticsTabActive = false;
let snapshot: KuraSnapshot = createInitialSnapshot();

function tryStorage(op: () => void): void {
  try {
    if (typeof localStorage !== "undefined") {
      op();
    }
  } catch {
    return;
  }
}

function createIdempotencyKey(prefix: string): string {
  const id =
    typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
      ? crypto.randomUUID()
      : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
  return `${prefix}:${id}`;
}

function translateFromStore(key: string, params?: Record<string, string | number>): string {
  let msg = snapshot.dict[key] ?? embeddedCatalogs.en[key] ?? key;
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      msg = msg.replaceAll(`{${k}}`, String(v));
    }
  }
  return msg;
}

function formatRunErrorDetailFromStore(rec: RunRecord): string | undefined {
  if (!rec.errorCode) {
    if (rec.status === "warning" && rec.skippedCount > 0) {
      return translateFromStore("error.backup.partial_skipped", { count: rec.skippedCount });
    }
    return undefined;
  }
  const params: Record<string, string | number> = {};
  if (rec.errorParams) {
    for (const [k, v] of Object.entries(rec.errorParams)) {
      if (typeof v === "string" || typeof v === "number") {
        params[k] = v;
      }
    }
  }
  if (!("detail" in params) && rec.detailLog) {
    const firstLine = extractErrorSummaryDetail(rec.detailLog);
    if (firstLine) {
      params.detail = firstLine;
    }
  }
  return translateFromStore(rec.errorCode, params);
}

function recordNotifiedRunId(runId: string): boolean {
  if (notifiedRunIds.has(runId)) {
    return false;
  }
  notifiedRunIds.add(runId);
  if (notifiedRunIds.size > MAX_NOTIFIED_RUN_IDS) {
    const oldest = notifiedRunIds.values().next().value;
    if (oldest !== undefined) {
      notifiedRunIds.delete(oldest);
    }
  }
  return true;
}

function notifyRunCompleted(rec: RunRecord): void {
  if (rec.status === "running") {
    return;
  }
  if (!recordNotifiedRunId(rec.id)) {
    return;
  }
  const profile = snapshot.profiles.find((p) => p.id === rec.profileId);
  const profileName = profile?.name || rec.profileId;
  const target = profile?.targets.find((tgt) => tgt.id === rec.targetId);
  const targetLabel = target ? translateFromStore(`provider.${target.type}.name`) : rec.targetId;
  const statusText = translateFromStore(`status.label.${rec.status}`);
  const severity: NotificationSeverity =
    rec.status === "failed"
      ? "error"
      : rec.status === "warning" || rec.status === "skipped"
        ? "warning"
        : "success";

  pushNotification({
    title: `${profileName}（${targetLabel}）: ${statusText}`,
    description: formatRunErrorDetailFromStore(rec),
    detail: rec.detailLog,
    errorCode: rec.errorCode,
    severity,
  });
}

function pushStoreActionError(error: unknown): void {
  const fallback = translateFromStore("common.operation_failed");
  const parsed = parseKuraError(error, translateFromStore, fallback);
  const severity: NotificationSeverity =
    parsed.code && WARNING_ERROR_CODES.has(parsed.code) ? "warning" : "error";
  pushNotification({
    title: parsed.summary,
    detail: parsed.detail,
    errorCode: parsed.code,
    severity,
  });
}

function sanitizePatterns(items: ReadonlyArray<unknown>): Array<string> {
  const out: Array<string> = [];
  for (const item of items) {
    if (typeof item !== "string") {
      continue;
    }
    const trimmed = item.trim();
    if (trimmed.length > 0 && trimmed.length <= INPUT_LIMITS.patternMaxLen) {
      out.push(trimmed);
      if (out.length >= INPUT_LIMITS.excludePatternsMaxCount) {
        break;
      }
    }
  }
  return out;
}

function resolveEffectiveTheme(theme: ThemePreference): "light" | "dark" {
  if (theme === "light" || theme === "dark") {
    return theme;
  }
  if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
    return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  return "light";
}

function applyThemeToDocument(theme: ThemePreference): void {
  if (typeof document !== "undefined") {
    document.documentElement.dataset.theme = resolveEffectiveTheme(theme);
  }
}

function readStoredLanguage(): Language {
  let lang: Language = "ja";
  tryStorage(() => {
    const raw = localStorage.getItem(LANG_STORAGE_KEY);
    if (raw && isSupportedLanguage(raw)) {
      lang = raw;
    }
  });
  return lang;
}

function readStoredTheme(): ThemePreference {
  let theme: ThemePreference = "system";
  tryStorage(() => {
    const raw = localStorage.getItem(THEME_STORAGE_KEY);
    if (raw === "light" || raw === "dark" || raw === "system") {
      theme = raw;
    }
  });
  return theme;
}

function readStoredDefaultExclude(): Array<string> {
  let patterns = [...BUILTIN_DEFAULT_EXCLUDE_PATTERNS];
  tryStorage(() => {
    const raw = localStorage.getItem(DEFAULT_EXCLUDE_STORAGE_KEY);
    if (raw) {
      const parsed: unknown = JSON.parse(raw);
      if (Array.isArray(parsed)) {
        patterns = sanitizePatterns(parsed);
      }
    }
  });
  return patterns;
}

function emptyDiagnosticsReadState(): DiagnosticsReadState {
  return {
    lastSeenRunAt: null,
    lastSeenRunIds: [],
    seenHealthIssueKey: null,
  };
}

function readStoredDiagnosticsRead(): DiagnosticsReadState {
  let state = emptyDiagnosticsReadState();
  tryStorage(() => {
    const raw = localStorage.getItem(DIAGNOSTICS_READ_STORAGE_KEY);
    if (!raw) {
      return;
    }
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
      return;
    }
    const lastSeenRunAt =
      "lastSeenRunAt" in parsed &&
      typeof parsed.lastSeenRunAt === "string" &&
      parsed.lastSeenRunAt.trim().length > 0
        ? parsed.lastSeenRunAt
        : null;
    const lastSeenRunIds =
      "lastSeenRunIds" in parsed && Array.isArray(parsed.lastSeenRunIds)
        ? parsed.lastSeenRunIds
            .filter((id): id is string => typeof id === "string" && id.trim().length > 0)
            .slice(0, MAX_SEEN_RUN_IDS)
        : [];
    const seenHealthIssueKey =
      "seenHealthIssueKey" in parsed &&
      typeof parsed.seenHealthIssueKey === "string" &&
      parsed.seenHealthIssueKey.trim().length > 0
        ? parsed.seenHealthIssueKey
        : null;
    state = { lastSeenRunAt, lastSeenRunIds, seenHealthIssueKey };
  });
  return state;
}

/** Builds a non-sensitive deterministic key identifying active environment health issues. */
/** Counts active environment/diagnostics warnings (missing tools, PQ-TLS not ready, unavailable FUSE/scheduler, or load error). */
export function countEnvWarnings(health: EnvHealth | null, healthError?: string): number {
  if (healthError) {
    return 1;
  }
  if (!health) {
    return 0;
  }
  let count = 0;
  if (!health.restic.available) {
    count += 1;
  }
  if (!health.rclone.available) {
    count += 1;
  } else if (!health.rclone.pqTlsReady) {
    count += 1;
  }
  if (health.fuse.supported && !health.fuse.available) {
    count += 1;
  }
  if (!health.schedulerOk) {
    count += 1;
  }
  if (count === 0 && !health.healthy) {
    return 1;
  }
  return count;
}

export function buildHealthIssueKey(health: EnvHealth | null): string | null {
  if (!health) {
    return null;
  }
  const issues: Array<string> = [];
  if (!health.restic.available) {
    issues.push("restic");
  }
  if (!health.rclone.available) {
    issues.push("rclone");
  } else if (!health.rclone.pqTlsReady) {
    issues.push("rclone_pq_tls");
  }
  if (health.fuse.supported && !health.fuse.available) {
    issues.push("fuse");
  }
  if (!health.schedulerOk) {
    issues.push("scheduler");
  }
  if (issues.length === 0 && !health.healthy) {
    issues.push("unhealthy");
  }
  return issues.length > 0 ? issues.join(",") : null;
}

/** Computes unread failed/warning run counts and unread environment health status. */
export function computeUnreadDiagnostics(
  runs: ReadonlyArray<RunRecord>,
  health: EnvHealth | null,
  readState: DiagnosticsReadState,
): UnreadDiagnosticsSummary {
  const seenIds = new Set(readState.lastSeenRunIds);
  const lastSeenMs = readState.lastSeenRunAt ? Date.parse(readState.lastSeenRunAt) : Number.NaN;
  const hasValidLastSeen = !Number.isNaN(lastSeenMs);

  let unreadFailedCount = 0;
  let unreadWarningCount = 0;

  for (const run of runs) {
    if (run.status !== "failed" && run.status !== "warning") {
      continue;
    }
    if (seenIds.has(run.id)) {
      continue;
    }
    const runAt = run.finishedAt ?? run.startedAt;
    const runMs = Date.parse(runAt);
    if (hasValidLastSeen && !Number.isNaN(runMs) && runMs < lastSeenMs) {
      continue;
    }
    if (run.status === "failed") {
      unreadFailedCount += 1;
    } else {
      unreadWarningCount += 1;
    }
  }

  const healthIssueKey = buildHealthIssueKey(health);
  const hasUnreadHealthIssue =
    healthIssueKey !== null && healthIssueKey !== readState.seenHealthIssueKey;

  return {
    unreadFailedCount,
    unreadWarningCount,
    hasUnreadHealthIssue,
    total: unreadFailedCount + unreadWarningCount + (hasUnreadHealthIssue ? 1 : 0),
  };
}

function mergeActiveProgress(
  prev: KuraSnapshot["activeProgress"],
  serverList: ReadonlyArray<Progress>,
): KuraSnapshot["activeProgress"] {
  const merged: KuraSnapshot["activeProgress"] = {};
  for (const [key, item] of Object.entries(prev)) {
    if (item.runId.startsWith("pending:")) {
      merged[key] = item;
    }
  }
  for (const item of serverList) {
    merged[`${item.profileId}:${item.targetId}`] = item;
  }
  return merged;
}

function pruneCancelingRunIds(
  cancelingRunIds: ReadonlyArray<string>,
  activeProgress: KuraSnapshot["activeProgress"],
): ReadonlyArray<string> {
  if (cancelingRunIds.length === 0) {
    return cancelingRunIds;
  }
  const activeRunIds = new Set(Object.values(activeProgress).map((p) => p.runId));
  const next = cancelingRunIds.filter((id) => activeRunIds.has(id));
  return next.length === cancelingRunIds.length ? cancelingRunIds : next;
}

const toErrorMessage = (reason: unknown): string =>
  reason instanceof Error ? reason.message : String(reason);

function createInitialSnapshot(): KuraSnapshot {
  tryStorage(() => localStorage.removeItem(LEGACY_SWR_STORAGE_KEY));
  const lang = readStoredLanguage();
  const theme = readStoredTheme();
  applyThemeToDocument(theme);
  return {
    initialized: false,
    revalidating: false,
    lang,
    theme,
    defaultExcludePatterns: readStoredDefaultExclude(),
    dict: embeddedCatalogs[lang],
    profiles: [],
    runs: [],
    health: null,
    presetFolders: [...DEFAULT_PRESET_FOLDERS],
    mounts: [],
    gdriveRemotes: [],
    updateStatus: null,
    updateProgress: null,
    activeProgress: {},
    cancelingRunIds: [],
    notifications: [],
    diagnosticsRead: readStoredDiagnosticsRead(),
    serviceErrors: {},
    lastSyncedAt: null,
  };
}

function stopAdaptivePoll(): void {
  if (pollTimer !== null) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
  currentPollIntervalMs = null;
}

function rescheduleAdaptivePoll(): void {
  if (listeners.size === 0) {
    stopAdaptivePoll();
    return;
  }
  if (typeof document !== "undefined" && document.hidden) {
    stopAdaptivePoll();
    return;
  }
  const now = Date.now();
  const hasActiveJobs =
    Object.keys(selectActiveJobs(snapshot.runs, snapshot.activeProgress, now)).length > 0;
  const inPostSaveWatch = now < postSaveWatchUntil;
  const desiredMs =
    hasActiveJobs || inPostSaveWatch ? FAST_SYNC_INTERVAL_MS : IDLE_SYNC_INTERVAL_MS;

  if (currentPollIntervalMs === desiredMs && pollTimer !== null) {
    return;
  }
  stopAdaptivePoll();
  currentPollIntervalMs = desiredMs;
  pollTimer = setInterval(() => {
    void syncActiveBackupState();
  }, desiredMs);
}

function updateSnapshot(updater: (prev: KuraSnapshot) => KuraSnapshot): void {
  snapshot = updater(snapshot);
  rescheduleAdaptivePoll();
  for (const listener of listeners) {
    listener();
  }
}

function attachRuntimeEvents(): void {
  if (detachEvents !== null) {
    return;
  }
  const offs: Array<() => void> = [
    kuraApi.events.onBackupProgress((p) =>
      updateSnapshot((prev) => ({
        ...prev,
        activeProgress: { ...prev.activeProgress, [`${p.profileId}:${p.targetId}`]: p },
      })),
    ),
    kuraApi.events.onBackupCompleted((rec) => {
      updateSnapshot((prev) => {
        const activeProgress = { ...prev.activeProgress };
        delete activeProgress[`${rec.profileId}:${rec.targetId}`];
        const nextRuns = [rec, ...prev.runs.filter((r) => r.id !== rec.id)].slice(
          0,
          MAX_RUN_HISTORY,
        );
        return {
          ...prev,
          activeProgress,
          cancelingRunIds: prev.cancelingRunIds.filter((id) => id !== rec.id),
          runs: nextRuns,
          diagnosticsRead: syncDiagnosticsReadIfActive(nextRuns, prev.health, prev.diagnosticsRead),
        };
      });
      notifyRunCompleted(rec);
    }),
    kuraApi.events.onMountChanged((mounts) => updateSnapshot((prev) => ({ ...prev, mounts }))),
    kuraApi.events.onUpdateAvailable((rel) =>
      updateSnapshot((prev) => ({
        ...prev,
        updateStatus: prev.updateStatus
          ? { ...prev.updateStatus, available: true, release: rel }
          : {
              currentVersion: prev.health?.appVersion ?? "",
              available: true,
              skipped: false,
              checkEnabled: true,
              canSelfUpgrade: true,
              installMode: "user_binary",
              release: rel,
            },
      })),
    ),
    kuraApi.events.onUpdateProgress((updateProgress) =>
      updateSnapshot((prev) => ({ ...prev, updateProgress })),
    ),
  ];

  if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onMediaChange = () => {
      if (snapshot.theme === "system") {
        applyThemeToDocument("system");
      }
    };
    mq.addEventListener("change", onMediaChange);
    offs.push(() => mq.removeEventListener("change", onMediaChange));
  }

  const handleForegroundSync = () => {
    const isHidden = typeof document !== "undefined" && document.hidden;
    rescheduleAdaptivePoll();
    if (!isHidden && Date.now() - lastActiveSyncAt >= FOCUS_SYNC_THROTTLE_MS) {
      void syncActiveBackupState();
    }
  };

  if (typeof window !== "undefined") {
    window.addEventListener("focus", handleForegroundSync);
    offs.push(() => window.removeEventListener("focus", handleForegroundSync));
  }
  if (typeof document !== "undefined") {
    document.addEventListener("visibilitychange", handleForegroundSync);
    offs.push(() => document.removeEventListener("visibilitychange", handleForegroundSync));
  }

  rescheduleAdaptivePoll();

  detachEvents = () => {
    stopAdaptivePoll();
    for (const off of offs) {
      off();
    }
  };
}

export function subscribeKuraStore(listener: () => void): () => void {
  listeners.add(listener);
  attachRuntimeEvents();
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && detachEvents !== null) {
      detachEvents();
      detachEvents = null;
    }
  };
}

export function getKuraSnapshot(): KuraSnapshot {
  return snapshot;
}

export function useKuraStore(): () => KuraSnapshot {
  const [snap, setSnap] = createSignal(getKuraSnapshot());
  const unsubscribe = subscribeKuraStore(() => {
    setSnap(getKuraSnapshot());
  });
  onCleanup(unsubscribe);
  return snap;
}

function applyServiceError(
  errors: Partial<Record<ServiceKey, string>>,
  key: ServiceKey,
  result: PromiseSettledResult<unknown>,
): void {
  if (result.status === "rejected") {
    errors[key] = toErrorMessage(result.reason);
  } else {
    delete errors[key];
  }
}

function fetchAndMerge(includeCritical: boolean): Promise<void> {
  const seq = ++fetchSeq;
  revalidateInFlightCount += 1;
  updateSnapshot((prev) => ({ ...prev, revalidating: true }));
  const task = Promise.allSettled([
    includeCritical ? kuraApi.profile.list() : Promise.resolve(null),
    kuraApi.backup.listRuns({ limit: 1000 }),
    kuraApi.system.healthCheck(),
    kuraApi.system.getPresetFolders(),
    kuraApi.restore.listMounts(),
    kuraApi.system.listGDriveRemotes(),
    includeCritical ? kuraApi.update.getStatus() : Promise.resolve(null),
    kuraApi.backup.listActiveProgress(),
  ])
    .then(
      ([
        profilesRes,
        runsRes,
        healthRes,
        presetsRes,
        mountsRes,
        gdriveRemotesRes,
        updateRes,
        activeProgressRes,
      ]) => {
        revalidateInFlightCount = Math.max(0, revalidateInFlightCount - 1);
        if (seq !== fetchSeq) {
          updateSnapshot((prev) =>
            prev.revalidating === revalidateInFlightCount > 0
              ? prev
              : { ...prev, revalidating: revalidateInFlightCount > 0 },
          );
          return;
        }
        lastActiveSyncAt = Date.now();
        updateSnapshot((prev) => {
          const nextErrors: Partial<Record<ServiceKey, string>> = includeCritical
            ? {}
            : { ...prev.serviceErrors };
          if (includeCritical) {
            applyServiceError(nextErrors, "profiles", profilesRes);
            applyServiceError(nextErrors, "update", updateRes);
          }
          applyServiceError(nextErrors, "runs", runsRes);
          applyServiceError(nextErrors, "health", healthRes);
          applyServiceError(nextErrors, "presets", presetsRes);
          applyServiceError(nextErrors, "mounts", mountsRes);
          const results = includeCritical
            ? [profilesRes, runsRes, healthRes, presetsRes, mountsRes, updateRes]
            : [runsRes, healthRes, presetsRes, mountsRes];
          const anyFulfilled = results.some((r) => r.status === "fulfilled");
          const nextRuns =
            runsRes.status === "fulfilled" && Array.isArray(runsRes.value)
              ? runsRes.value
              : prev.runs;
          const nextHealth = healthRes.status === "fulfilled" ? healthRes.value : prev.health;
          const nextActiveProgress =
            activeProgressRes.status === "fulfilled" && Array.isArray(activeProgressRes.value)
              ? mergeActiveProgress(prev.activeProgress, activeProgressRes.value)
              : prev.activeProgress;
          return {
            ...prev,
            initialized: includeCritical ? true : prev.initialized,
            revalidating: revalidateInFlightCount > 0,
            profiles:
              includeCritical &&
              profilesRes.status === "fulfilled" &&
              Array.isArray(profilesRes.value)
                ? profilesRes.value
                : prev.profiles,
            runs: nextRuns,
            health: nextHealth,
            diagnosticsRead: reconcileDiagnosticsRead(
              nextRuns,
              nextHealth,
              healthRes.status === "fulfilled",
              prev.diagnosticsRead,
            ),
            presetFolders:
              presetsRes.status === "fulfilled" &&
              Array.isArray(presetsRes.value) &&
              presetsRes.value.length > 0
                ? presetsRes.value
                : prev.presetFolders,
            mounts:
              mountsRes.status === "fulfilled" && Array.isArray(mountsRes.value)
                ? mountsRes.value
                : prev.mounts,
            gdriveRemotes:
              gdriveRemotesRes.status === "fulfilled" && Array.isArray(gdriveRemotesRes.value)
                ? gdriveRemotesRes.value
                : prev.gdriveRemotes,
            updateStatus:
              includeCritical && updateRes.status === "fulfilled" && updateRes.value !== null
                ? updateRes.value
                : prev.updateStatus,
            activeProgress: nextActiveProgress,
            cancelingRunIds: pruneCancelingRunIds(prev.cancelingRunIds, nextActiveProgress),
            serviceErrors: nextErrors,
            lastSyncedAt: anyFulfilled ? new Date().toISOString() : prev.lastSyncedAt,
          };
        });
      },
    )
    .finally(() => {
      if (revalidateInFlight?.promise === task) {
        revalidateInFlight = null;
      }
    });
  if (includeCritical || revalidateInFlight === null) {
    revalidateInFlight = { promise: task, includeCritical };
  }
  return task;
}

export function getInitialLoadPromise(): Promise<void> {
  if (initialLoadPromise === null) {
    if (snapshot.initialized) {
      initialLoadPromise = Promise.resolve();
      void refreshKuraData();
    } else {
      const epoch = storeEpoch;
      void fetchAndMerge(false);
      const seq = fetchSeq;
      initialLoadPromise = Promise.allSettled([
        kuraApi.profile.list(),
        kuraApi.update.getStatus(),
      ]).then(([profilesRes, updateRes]) => {
        if (epoch !== storeEpoch) {
          return;
        }
        updateSnapshot((prev) => {
          if (seq !== fetchSeq) {
            return prev.initialized ? prev : { ...prev, initialized: true };
          }
          const serviceErrors = { ...prev.serviceErrors };
          applyServiceError(serviceErrors, "profiles", profilesRes);
          applyServiceError(serviceErrors, "update", updateRes);
          const anyFulfilled =
            profilesRes.status === "fulfilled" || updateRes.status === "fulfilled";
          return {
            ...prev,
            initialized: true,
            profiles: profilesRes.status === "fulfilled" ? profilesRes.value : prev.profiles,
            updateStatus: updateRes.status === "fulfilled" ? updateRes.value : prev.updateStatus,
            serviceErrors,
            lastSyncedAt: anyFulfilled ? new Date().toISOString() : prev.lastSyncedAt,
          };
        });
      });
    }
  }
  return initialLoadPromise;
}

export function refreshKuraData(): Promise<void> {
  if (revalidateInFlight?.includeCritical) {
    return revalidateInFlight.promise;
  }
  return fetchAndMerge(true);
}

/** Lightweight sync of active progress and run history to detect external or background jobs. */
export function syncActiveBackupState(): Promise<void> {
  if (activeSyncInFlight !== null) {
    return activeSyncInFlight;
  }
  const epoch = storeEpoch;
  const prevRunningIds = new Set<string>();
  for (const run of snapshot.runs) {
    if (run.status === "running") {
      prevRunningIds.add(run.id);
    }
  }
  for (const prog of Object.values(snapshot.activeProgress)) {
    if (!prog.runId.startsWith("pending:")) {
      prevRunningIds.add(prog.runId);
    }
  }
  lastActiveSyncAt = Date.now();
  const task = Promise.allSettled([
    kuraApi.backup.listActiveProgress(),
    kuraApi.backup.listRuns({ limit: 1000 }),
  ])
    .then(([activeProgressRes, runsRes]) => {
      if (epoch !== storeEpoch) {
        return;
      }
      const completedExternalRuns: Array<RunRecord> = [];
      updateSnapshot((prev) => {
        const nextRuns =
          runsRes.status === "fulfilled" && Array.isArray(runsRes.value)
            ? runsRes.value
            : prev.runs;
        const nextActiveProgress =
          activeProgressRes.status === "fulfilled" && Array.isArray(activeProgressRes.value)
            ? mergeActiveProgress(prev.activeProgress, activeProgressRes.value)
            : prev.activeProgress;
        const nextErrors = { ...prev.serviceErrors };
        applyServiceError(nextErrors, "runs", runsRes);

        if (runsRes.status === "fulfilled" && Array.isArray(runsRes.value)) {
          for (const rec of nextRuns) {
            if (rec.status !== "running" && prevRunningIds.has(rec.id)) {
              completedExternalRuns.push(rec);
            }
          }
        }

        return {
          ...prev,
          runs: nextRuns,
          activeProgress: nextActiveProgress,
          cancelingRunIds: pruneCancelingRunIds(prev.cancelingRunIds, nextActiveProgress),
          diagnosticsRead: reconcileDiagnosticsRead(
            nextRuns,
            prev.health,
            false,
            prev.diagnosticsRead,
          ),
          serviceErrors: nextErrors,
        };
      });
      for (const rec of completedExternalRuns) {
        notifyRunCompleted(rec);
      }
    })
    .finally(() => {
      if (epoch !== storeEpoch) {
        return;
      }
      if (activeSyncInFlight === task) {
        activeSyncInFlight = null;
      }
      rescheduleAdaptivePoll();
    });
  activeSyncInFlight = task;
  return task;
}

/** Opens a short high-frequency sync window after profile changes so scheduler-triggered runs appear promptly. */
export function notifyProfileMutated(): void {
  postSaveWatchUntil = Date.now() + POST_SAVE_WATCH_MS;
  rescheduleAdaptivePoll();
  void syncActiveBackupState();
}

/** Triggers a manual backup for a target through the centralized store lifecycle with double-run protection. */
export async function runBackupTarget(
  profileId: string,
  targetId: string,
): Promise<RunRecord | null> {
  const key = `${profileId}:${targetId}`;
  const activeJobs = selectActiveJobs(snapshot.runs, snapshot.activeProgress);
  if (activeJobs[key] || inFlightBackupKeys.has(key)) {
    return null;
  }

  const idempotencyKey = createIdempotencyKey(`backup:${key}`);
  inFlightBackupKeys.set(key, idempotencyKey);

  const pendingRunId = `pending:${key}`;
  setOptimisticProgress(key, {
    runId: pendingRunId,
    profileId,
    targetId,
    percent: 0,
    bytesDone: 0,
    bytesTotal: 0,
    currentFile: translateFromStore("common.preparing"),
    speedBps: 0,
  });

  try {
    const rec = await kuraApi.backup.runNow(profileId, targetId, idempotencyKey);
    updateSnapshot((prev) => {
      const activeProgress = { ...prev.activeProgress };
      const current = activeProgress[key];
      if (current && (current.runId === pendingRunId || current.runId === rec.id)) {
        delete activeProgress[key];
      }
      const nextRuns = [rec, ...prev.runs.filter((r) => r.id !== rec.id)].slice(0, MAX_RUN_HISTORY);
      return {
        ...prev,
        activeProgress,
        cancelingRunIds: prev.cancelingRunIds.filter((id) => id !== rec.id),
        runs: nextRuns,
        diagnosticsRead: syncDiagnosticsReadIfActive(nextRuns, prev.health, prev.diagnosticsRead),
      };
    });
    notifyRunCompleted(rec);
    void syncActiveBackupState();
    return rec;
  } catch (error) {
    updateSnapshot((prev) => {
      const activeProgress = { ...prev.activeProgress };
      if (activeProgress[key]?.runId === pendingRunId) {
        delete activeProgress[key];
      }
      return { ...prev, activeProgress };
    });
    pushStoreActionError(error);
    return null;
  } finally {
    inFlightBackupKeys.delete(key);
  }
}

/** Requests cancellation of an in-process backup run and tracks canceling state in the store. */
export async function cancelBackupRun(runId: string): Promise<boolean> {
  if (!runId || runId.startsWith("pending:") || snapshot.cancelingRunIds.includes(runId)) {
    return false;
  }
  updateSnapshot((prev) => ({
    ...prev,
    cancelingRunIds: [...prev.cancelingRunIds, runId],
  }));
  try {
    const canceled = await kuraApi.backup.cancel(runId);
    if (!canceled) {
      updateSnapshot((prev) => ({
        ...prev,
        cancelingRunIds: prev.cancelingRunIds.filter((id) => id !== runId),
      }));
    }
    return canceled;
  } catch (error) {
    updateSnapshot((prev) => ({
      ...prev,
      cancelingRunIds: prev.cancelingRunIds.filter((id) => id !== runId),
    }));
    pushStoreActionError(error);
    return false;
  }
}

/** Deletes completed run history records by ID and updates store state consistently. */
export async function deleteRuns(ids: ReadonlyArray<string>): Promise<number> {
  const idSet = new Set<string>();
  for (const rawId of ids) {
    const trimmed = rawId.trim();
    if (trimmed.length > 0) {
      idSet.add(trimmed);
    }
  }
  const uniqueIds = [...idSet];
  if (uniqueIds.length === 0) {
    return 0;
  }
  try {
    const deleted = await kuraApi.backup.deleteRuns(uniqueIds);
    updateSnapshot((prev) => {
      const activeRunIds = new Set(
        Object.values(selectActiveJobs(prev.runs, prev.activeProgress)).map((job) => job.runId),
      );
      const nextRuns = prev.runs.filter((r) => !idSet.has(r.id) || activeRunIds.has(r.id));
      return {
        ...prev,
        runs: nextRuns,
        diagnosticsRead: reconcileDiagnosticsRead(
          nextRuns,
          prev.health,
          false,
          prev.diagnosticsRead,
        ),
      };
    });
    if (deleted > 0) {
      pushNotification(
        translateFromStore("diagnostics.selection.deleted", { count: deleted }),
        "success",
      );
    }
    return deleted;
  } catch (error) {
    pushStoreActionError(error);
    return 0;
  }
}

function buildNextDiagnosticsReadState(
  runs: ReadonlyArray<RunRecord>,
  health: EnvHealth | null,
  prev: DiagnosticsReadState,
): DiagnosticsReadState {
  let latestMs = prev.lastSeenRunAt ? Date.parse(prev.lastSeenRunAt) : Number.NaN;
  let latestIso = !Number.isNaN(latestMs) ? prev.lastSeenRunAt : null;

  const flaggedRuns = runs.filter((run) => run.status === "failed" || run.status === "warning");

  for (const run of flaggedRuns) {
    const runAt = run.finishedAt ?? run.startedAt;
    const ms = Date.parse(runAt);
    if (!Number.isNaN(ms) && (Number.isNaN(latestMs) || ms > latestMs)) {
      latestMs = ms;
      latestIso = runAt;
    }
  }

  const seenIdSet = new Set<string>();
  if (latestIso !== null && latestIso === prev.lastSeenRunAt) {
    for (const id of prev.lastSeenRunIds) {
      seenIdSet.add(id);
    }
  }
  for (const run of flaggedRuns) {
    const runAt = run.finishedAt ?? run.startedAt;
    const ms = Date.parse(runAt);
    if (Number.isNaN(ms) || (!Number.isNaN(latestMs) && ms === latestMs)) {
      seenIdSet.add(run.id);
    }
  }

  return {
    lastSeenRunAt: latestIso,
    lastSeenRunIds: [...seenIdSet].slice(0, MAX_SEEN_RUN_IDS),
    seenHealthIssueKey: buildHealthIssueKey(health),
  };
}

function diagnosticsReadEqual(a: DiagnosticsReadState, b: DiagnosticsReadState): boolean {
  return (
    a.lastSeenRunAt === b.lastSeenRunAt &&
    a.seenHealthIssueKey === b.seenHealthIssueKey &&
    a.lastSeenRunIds.length === b.lastSeenRunIds.length &&
    a.lastSeenRunIds.every((id, idx) => id === b.lastSeenRunIds[idx])
  );
}

function syncDiagnosticsReadIfActive(
  runs: ReadonlyArray<RunRecord>,
  health: EnvHealth | null,
  prev: DiagnosticsReadState,
): DiagnosticsReadState {
  if (!diagnosticsTabActive) {
    return prev;
  }
  const nextState = buildNextDiagnosticsReadState(runs, health, prev);
  if (diagnosticsReadEqual(prev, nextState)) {
    return prev;
  }
  tryStorage(() => localStorage.setItem(DIAGNOSTICS_READ_STORAGE_KEY, JSON.stringify(nextState)));
  return nextState;
}

function reconcileDiagnosticsRead(
  runs: ReadonlyArray<RunRecord>,
  health: EnvHealth | null,
  healthFulfilled: boolean,
  prev: DiagnosticsReadState,
): DiagnosticsReadState {
  if (diagnosticsTabActive) {
    return syncDiagnosticsReadIfActive(runs, health, prev);
  }
  if (healthFulfilled && health?.healthy && prev.seenHealthIssueKey !== null) {
    const nextState: DiagnosticsReadState = { ...prev, seenHealthIssueKey: null };
    tryStorage(() => localStorage.setItem(DIAGNOSTICS_READ_STORAGE_KEY, JSON.stringify(nextState)));
    return nextState;
  }
  return prev;
}

/** Marks current diagnostics warnings/failures and environment health issues as read. */
export function markDiagnosticsRead(): void {
  const nextState = buildNextDiagnosticsReadState(
    snapshot.runs,
    snapshot.health,
    snapshot.diagnosticsRead,
  );
  if (diagnosticsReadEqual(snapshot.diagnosticsRead, nextState)) {
    return;
  }
  tryStorage(() => localStorage.setItem(DIAGNOSTICS_READ_STORAGE_KEY, JSON.stringify(nextState)));
  updateSnapshot((curr) => ({ ...curr, diagnosticsRead: nextState }));
}

/** Tracks whether the diagnostics tab is active so newly arriving events stay read. */
export function setDiagnosticsTabActive(active: boolean): void {
  diagnosticsTabActive = active;
  if (active) {
    markDiagnosticsRead();
  }
}

function clearNotificationTimer(id: string): void {
  const timer = notificationTimers.get(id);
  if (timer !== undefined) {
    clearTimeout(timer);
    notificationTimers.delete(id);
  }
}

function clearAllNotificationTimers(): void {
  for (const timer of notificationTimers.values()) {
    clearTimeout(timer);
  }
  notificationTimers.clear();
}

export interface PushNotificationInput {
  title: string;
  description?: string;
  detail?: string;
  errorCode?: string;
  severity?: NotificationSeverity;
}

export function pushNotification(
  input: PushNotificationInput | string,
  severityArg?: NotificationSeverity,
): string {
  const title = (typeof input === "string" ? input : input.title).trim();
  const description =
    typeof input === "string" ? undefined : input.description?.trim() || undefined;
  const detail = typeof input === "string" ? undefined : input.detail?.trim() || undefined;
  const errorCode = typeof input === "string" ? undefined : input.errorCode?.trim() || undefined;
  const severity: NotificationSeverity =
    (typeof input === "string" ? severityArg : input.severity) ?? "info";
  if (!title && !description) {
    return "";
  }
  const id = `notif-${Date.now()}-${++notificationSeq}`;
  const item: NotificationItem = {
    id,
    title: title || description || "",
    description: title ? description : undefined,
    severity,
    createdAt: new Date().toISOString(),
    read: false,
  };
  if (detail) {
    item.detail = detail;
  }
  if (errorCode) {
    item.errorCode = errorCode;
  }

  updateSnapshot((prev) => {
    const next = [item, ...prev.notifications];
    if (next.length > MAX_NOTIFICATION_HISTORY) {
      for (const dropped of next.slice(MAX_NOTIFICATION_HISTORY)) {
        clearNotificationTimer(dropped.id);
      }
    }
    return { ...prev, notifications: next.slice(0, MAX_NOTIFICATION_HISTORY) };
  });

  const toastDescription =
    item.description ??
    (item.detail ? translateFromStore("notifications.detail_in_center") : undefined);

  const toastOpts = {
    id,
    description: toastDescription,
    duration: TOAST_DURATION_MS[severity],
    priority: severity === "error" ? ("assertive" as const) : ("polite" as const),
  };
  switch (severity) {
    case "success":
      kuraToaster.success(item.title, toastOpts);
      break;
    case "warning":
      kuraToaster.warning(item.title, toastOpts);
      break;
    case "error":
      kuraToaster.error(item.title, toastOpts);
      break;
    default:
      kuraToaster.info(item.title, toastOpts);
      break;
  }

  if (severity === "info" || severity === "success") {
    const timer = setTimeout(() => {
      notificationTimers.delete(id);
      updateSnapshot((prev) => {
        if (!prev.notifications.some((n) => n.id === id)) {
          return prev;
        }
        return { ...prev, notifications: prev.notifications.filter((n) => n.id !== id) };
      });
    }, LOW_SEVERITY_HISTORY_TTL_MS);
    notificationTimers.set(id, timer);
  }

  return id;
}

export function markAllNotificationsRead(): void {
  updateSnapshot((prev) => {
    if (prev.notifications.every((n) => n.read)) {
      return prev;
    }
    return {
      ...prev,
      notifications: prev.notifications.map((n) => (n.read ? n : { ...n, read: true })),
    };
  });
}

export function dismissNotification(id: string): void {
  clearNotificationTimer(id);
  kuraToaster.dismiss(id);
  updateSnapshot((prev) => ({
    ...prev,
    notifications: prev.notifications.filter((n) => n.id !== id),
  }));
}

export function clearNotifications(): void {
  clearAllNotificationTimers();
  kuraToaster.dismiss();
  updateSnapshot((prev) =>
    prev.notifications.length === 0 ? prev : { ...prev, notifications: [] },
  );
}

export function setStoreProfiles(profiles: Array<Profile>): void {
  fetchSeq += 1;
  updateSnapshot((prev) => {
    const serviceErrors = { ...prev.serviceErrors };
    delete serviceErrors.profiles;
    return { ...prev, profiles, serviceErrors };
  });
}

export function addStoreGDriveRemote(remoteName: string): void {
  const normalized = remoteName.trim() || "kura-gdrive";
  updateSnapshot((prev) => {
    if (prev.gdriveRemotes.includes(normalized)) {
      return prev;
    }
    return { ...prev, gdriveRemotes: [...prev.gdriveRemotes, normalized].sort() };
  });
}

export function setStoreMounts(mounts: Array<ActiveMount>): void {
  updateSnapshot((prev) => ({ ...prev, mounts }));
}

export function setStoreUpdateStatus(updateStatus: UpdateStatus | null): void {
  updateSnapshot((prev) => ({ ...prev, updateStatus }));
}

export function setOptimisticProgress(key: string, progress: Progress | null): void {
  updateSnapshot((prev) => {
    const activeProgress = { ...prev.activeProgress };
    if (progress === null) {
      delete activeProgress[key];
    } else {
      activeProgress[key] = progress;
    }
    return { ...prev, activeProgress };
  });
}

export function changeStoreLanguage(lang: Language): void {
  const seq = ++langSeq;
  if (typeof document !== "undefined") {
    document.documentElement.lang = lang;
  }
  tryStorage(() => localStorage.setItem(LANG_STORAGE_KEY, lang));
  updateSnapshot((prev) => ({ ...prev, lang, dict: embeddedCatalogs[lang] }));
  void kuraApi.system
    .getTranslations(lang)
    .then((remoteCatalog) => {
      if (seq !== langSeq) {
        return;
      }
      updateSnapshot((prev) =>
        prev.lang === lang
          ? { ...prev, dict: { ...embeddedCatalogs[lang], ...remoteCatalog } }
          : prev,
      );
    })
    .catch(() => undefined);
}

export function changeStoreTheme(theme: ThemePreference): void {
  applyThemeToDocument(theme);
  tryStorage(() => localStorage.setItem(THEME_STORAGE_KEY, theme));
  updateSnapshot((prev) => ({ ...prev, theme }));
}

export function saveStoreDefaultExcludePatterns(patterns: ReadonlyArray<string>): void {
  const sanitized = sanitizePatterns(patterns);
  tryStorage(() => localStorage.setItem(DEFAULT_EXCLUDE_STORAGE_KEY, JSON.stringify(sanitized)));
  updateSnapshot((prev) => ({ ...prev, defaultExcludePatterns: sanitized }));
}

export function resetKuraStoreForTest(): void {
  clearAllNotificationTimers();
  stopAdaptivePoll();
  kuraToaster.dismiss();
  detachEvents?.();
  detachEvents = null;
  listeners.clear();
  notifiedRunIds.clear();
  inFlightBackupKeys.clear();
  initialLoadPromise = null;
  revalidateInFlight = null;
  revalidateInFlightCount = 0;
  activeSyncInFlight = null;
  lastActiveSyncAt = 0;
  postSaveWatchUntil = 0;
  fetchSeq += 1;
  langSeq += 1;
  storeEpoch += 1;
  diagnosticsTabActive = false;
  tryStorage(() => {
    localStorage.removeItem(LEGACY_SWR_STORAGE_KEY);
    localStorage.removeItem(LANG_STORAGE_KEY);
    localStorage.removeItem(THEME_STORAGE_KEY);
    localStorage.removeItem(DEFAULT_EXCLUDE_STORAGE_KEY);
    localStorage.removeItem(DIAGNOSTICS_READ_STORAGE_KEY);
  });
  applyThemeToDocument("system");
  resetFallbackApiForTest();
  snapshot = createInitialSnapshot();
}

export function clearUpdateProgress(): void {
  updateSnapshot((prev) =>
    prev.updateProgress === null ? prev : { ...prev, updateProgress: null },
  );
}
