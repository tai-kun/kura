import { createToaster } from "@ui-sdk/react/toast";
import {
  DEFAULT_PRESET_FOLDERS,
  embeddedCatalogs,
  kuraApi,
  resetFallbackApiForTest,
} from "../api/kura";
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
const THEME_STORAGE_KEY = "kura:theme:v1";
const DEFAULT_EXCLUDE_STORAGE_KEY = "kura:default-exclude:v1";
export const DIAGNOSTICS_READ_STORAGE_KEY = "kura:diagnostics-read:v1";
export const LOW_SEVERITY_HISTORY_TTL_MS = 5 * 60 * 1000;
const MAX_NOTIFICATION_HISTORY = 50;
const MAX_SEEN_RUN_IDS = 100;
const TOAST_DURATION_MS: Record<NotificationSeverity, number> = {
  info: 4500,
  success: 4500,
  warning: 8000,
  error: Number.POSITIVE_INFINITY,
};

export const kuraToaster = createToaster({ duration: 4500 });

const notificationTimers = new Map<string, ReturnType<typeof setTimeout>>();
let notificationSeq = 0;

const listeners = new Set<() => void>();
let detachEvents: (() => void) | null = null;
let initialLoadPromise: Promise<void> | null = null;
let revalidateInFlight: { promise: Promise<void>; includeCritical: boolean } | null = null;
let revalidateInFlightCount = 0;
let fetchSeq = 0;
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
export function buildHealthIssueKey(health: EnvHealth | null): string | null {
  if (!health || health.healthy) {
    return null;
  }
  const issues: Array<string> = [];
  if (!health.restic.available) {
    issues.push("restic");
  }
  if (!health.rclone.available) {
    issues.push("rclone");
  }
  if (health.fuse.supported && !health.fuse.available) {
    issues.push("fuse");
  }
  if (!health.schedulerOk) {
    issues.push("scheduler");
  }
  if (issues.length === 0) {
    issues.push("unhealthy");
  }
  return issues.join(",");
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

const toErrorMessage = (reason: unknown): string =>
  reason instanceof Error ? reason.message : String(reason);

function createInitialSnapshot(): KuraSnapshot {
  tryStorage(() => localStorage.removeItem(LEGACY_SWR_STORAGE_KEY));
  const theme = readStoredTheme();
  applyThemeToDocument(theme);
  return {
    initialized: false,
    revalidating: false,
    lang: "ja",
    theme,
    defaultExcludePatterns: readStoredDefaultExclude(),
    dict: embeddedCatalogs.ja,
    profiles: [],
    runs: [],
    health: null,
    presetFolders: [...DEFAULT_PRESET_FOLDERS],
    mounts: [],
    gdriveRemotes: [],
    updateStatus: null,
    updateProgress: null,
    activeProgress: {},
    notifications: [],
    diagnosticsRead: readStoredDiagnosticsRead(),
    serviceErrors: {},
    lastSyncedAt: null,
  };
}

function updateSnapshot(updater: (prev: KuraSnapshot) => KuraSnapshot): void {
  snapshot = updater(snapshot);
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
    kuraApi.events.onBackupCompleted((rec) =>
      updateSnapshot((prev) => {
        const activeProgress = { ...prev.activeProgress };
        delete activeProgress[`${rec.profileId}:${rec.targetId}`];
        const nextRuns = [rec, ...prev.runs.filter((r) => r.id !== rec.id)].slice(0, 500);
        return {
          ...prev,
          activeProgress,
          runs: nextRuns,
          diagnosticsRead: syncDiagnosticsReadIfActive(nextRuns, prev.health, prev.diagnosticsRead),
        };
      }),
    ),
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

  detachEvents = () => {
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
            activeProgress:
              activeProgressRes.status === "fulfilled" && Array.isArray(activeProgressRes.value)
                ? mergeActiveProgress(prev.activeProgress, activeProgressRes.value)
                : prev.activeProgress,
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
      void fetchAndMerge(false);
      initialLoadPromise = Promise.allSettled([
        kuraApi.profile.list(),
        kuraApi.update.getStatus(),
      ]).then(([profilesRes, updateRes]) => {
        updateSnapshot((prev) => {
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
    (item.detail
      ? snapshot.lang === "ja"
        ? "詳細は通知センターで確認できます"
        : "See details in Notification Center"
      : undefined);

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
  if (typeof document !== "undefined") {
    document.documentElement.lang = lang;
  }
  updateSnapshot((prev) => ({ ...prev, lang, dict: embeddedCatalogs[lang] }));
  void kuraApi.system
    .getTranslations(lang)
    .then((remoteCatalog) => {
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
  kuraToaster.dismiss();
  detachEvents?.();
  detachEvents = null;
  listeners.clear();
  initialLoadPromise = null;
  revalidateInFlight = null;
  revalidateInFlightCount = 0;
  fetchSeq += 1;
  diagnosticsTabActive = false;
  tryStorage(() => {
    localStorage.removeItem(LEGACY_SWR_STORAGE_KEY);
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
