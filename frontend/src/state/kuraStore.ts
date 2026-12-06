import {
  DEFAULT_PRESET_FOLDERS,
  embeddedCatalogs,
  kuraApi,
  resetFallbackApiForTest,
} from "../api/kura";
import { BUILTIN_DEFAULT_EXCLUDE_PATTERNS, INPUT_LIMITS } from "../lib/limits";
import type {
  ActiveMount,
  BannerSeverity,
  EnvHealth,
  Language,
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
  banner: string;
  bannerSeverity: BannerSeverity;
  serviceErrors: Partial<Record<ServiceKey, string>>;
  lastSyncedAt: string | null;
}

const LEGACY_SWR_STORAGE_KEY = "kura:swr:v1";
const THEME_STORAGE_KEY = "kura:theme:v1";
const DEFAULT_EXCLUDE_STORAGE_KEY = "kura:default-exclude:v1";
const listeners = new Set<() => void>();
let detachEvents: (() => void) | null = null;
let initialLoadPromise: Promise<void> | null = null;
let revalidateInFlight: Promise<void> | null = null;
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
    banner: "",
    bannerSeverity: "info",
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
        return {
          ...prev,
          activeProgress,
          runs: [rec, ...prev.runs.filter((r) => r.id !== rec.id)].slice(0, 500),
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
  updateSnapshot((prev) => ({ ...prev, revalidating: true }));
  const task = Promise.allSettled([
    includeCritical ? kuraApi.profile.list() : Promise.resolve(null),
    kuraApi.backup.listRuns({ limit: 1000 }),
    kuraApi.system.healthCheck(),
    kuraApi.system.getPresetFolders(),
    kuraApi.restore.listMounts(),
    kuraApi.system.listGDriveRemotes(),
    includeCritical ? kuraApi.update.getStatus() : Promise.resolve(null),
  ])
    .then(
      ([profilesRes, runsRes, healthRes, presetsRes, mountsRes, gdriveRemotesRes, updateRes]) => {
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
          return {
            ...prev,
            initialized: includeCritical ? true : prev.initialized,
            revalidating: false,
            profiles:
              includeCritical &&
              profilesRes.status === "fulfilled" &&
              Array.isArray(profilesRes.value)
                ? profilesRes.value
                : prev.profiles,
            runs:
              runsRes.status === "fulfilled" && Array.isArray(runsRes.value)
                ? runsRes.value
                : prev.runs,
            health: healthRes.status === "fulfilled" ? healthRes.value : prev.health,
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
            serviceErrors: nextErrors,
            lastSyncedAt: anyFulfilled ? new Date().toISOString() : prev.lastSyncedAt,
          };
        });
      },
    )
    .finally(() => {
      if (revalidateInFlight === task) {
        revalidateInFlight = null;
      }
    });
  revalidateInFlight = task;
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
  return revalidateInFlight ?? fetchAndMerge(true);
}

export function setStoreBanner(banner: string, severity: BannerSeverity = "info"): void {
  updateSnapshot((prev) => ({ ...prev, banner, bannerSeverity: banner ? severity : "info" }));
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
  detachEvents?.();
  detachEvents = null;
  listeners.clear();
  initialLoadPromise = null;
  revalidateInFlight = null;
  tryStorage(() => {
    localStorage.removeItem(LEGACY_SWR_STORAGE_KEY);
    localStorage.removeItem(THEME_STORAGE_KEY);
    localStorage.removeItem(DEFAULT_EXCLUDE_STORAGE_KEY);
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
