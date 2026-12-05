import { embeddedCatalogs, kuraApi, resetFallbackApiForTest } from "../api/kura";
import { BUILTIN_DEFAULT_EXCLUDE_PATTERNS, INPUT_LIMITS } from "../lib/limits";
import type {
  ActiveMount,
  EnvHealth,
  Language,
  Profile,
  Progress,
  RunRecord,
  ThemePreference,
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
  mounts: Array<ActiveMount>;
  updateStatus: UpdateStatus | null;
  activeProgress: Record<string, Progress>;
  banner: string;
}

interface SWRCachePayload {
  profiles: Array<Profile>;
  runs: Array<RunRecord>;
  health: EnvHealth | null;
  mounts: Array<ActiveMount>;
  updateStatus: UpdateStatus | null;
}

const SWR_STORAGE_KEY = "kura:swr:v1";
const THEME_STORAGE_KEY = "kura:theme:v1";
const DEFAULT_EXCLUDE_STORAGE_KEY = "kura:default-exclude:v1";
const listeners = new Set<() => void>();
let detachEvents: (() => void) | null = null;
let initialLoadPromise: Promise<void> | null = null;
let revalidateInFlight: Promise<void> | null = null;

let snapshot: KuraSnapshot = createInitialSnapshot();

function isProfile(val: unknown): val is Profile {
  return (
    typeof val === "object" &&
    val !== null &&
    "id" in val &&
    typeof val.id === "string" &&
    "name" in val &&
    typeof val.name === "string" &&
    "targets" in val &&
    Array.isArray(val.targets)
  );
}

function isRunRecord(val: unknown): val is RunRecord {
  return (
    typeof val === "object" &&
    val !== null &&
    "id" in val &&
    typeof val.id === "string" &&
    "profileId" in val &&
    typeof val.profileId === "string" &&
    "status" in val &&
    typeof val.status === "string"
  );
}

function isActiveMount(val: unknown): val is ActiveMount {
  return (
    typeof val === "object" &&
    val !== null &&
    "id" in val &&
    typeof val.id === "string" &&
    "mountDir" in val &&
    typeof val.mountDir === "string"
  );
}

function isEnvHealth(val: unknown): val is EnvHealth {
  return (
    typeof val === "object" &&
    val !== null &&
    "healthy" in val &&
    typeof val.healthy === "boolean" &&
    "restic" in val &&
    typeof val.restic === "object" &&
    val.restic !== null
  );
}

function isUpdateStatus(val: unknown): val is UpdateStatus {
  return (
    typeof val === "object" &&
    val !== null &&
    "currentVersion" in val &&
    typeof val.currentVersion === "string" &&
    "available" in val &&
    typeof val.available === "boolean"
  );
}

function readSWRCache(): SWRCachePayload | null {
  try {
    if (typeof localStorage === "undefined") {
      return null;
    }
    const raw = localStorage.getItem(SWR_STORAGE_KEY);
    if (!raw) {
      return null;
    }
    const parsed: unknown = JSON.parse(raw);
    if (
      typeof parsed !== "object" ||
      parsed === null ||
      !("profiles" in parsed) ||
      !Array.isArray(parsed.profiles) ||
      !("runs" in parsed) ||
      !Array.isArray(parsed.runs)
    ) {
      return null;
    }
    return {
      profiles: parsed.profiles.filter(isProfile),
      runs: parsed.runs.filter(isRunRecord),
      health: "health" in parsed && isEnvHealth(parsed.health) ? parsed.health : null,
      mounts:
        "mounts" in parsed && Array.isArray(parsed.mounts)
          ? parsed.mounts.filter(isActiveMount)
          : [],
      updateStatus:
        "updateStatus" in parsed && isUpdateStatus(parsed.updateStatus)
          ? parsed.updateStatus
          : null,
    };
  } catch {
    return null;
  }
}

function writeSWRCache(data: SWRCachePayload): void {
  try {
    if (typeof localStorage === "undefined") {
      return;
    }
    localStorage.setItem(SWR_STORAGE_KEY, JSON.stringify(data));
  } catch {
    // Fail-open when storage quota or private mode blocks caching.
  }
}

function applyThemeToDocument(theme: ThemePreference): void {
  if (typeof document === "undefined") {
    return;
  }
  if (theme === "system") {
    delete document.documentElement.dataset.theme;
  } else {
    document.documentElement.dataset.theme = theme;
  }
}

function readStoredTheme(): ThemePreference {
  try {
    if (typeof localStorage === "undefined") {
      return "system";
    }
    const raw = localStorage.getItem(THEME_STORAGE_KEY);
    if (raw === "light" || raw === "dark" || raw === "system") {
      return raw;
    }
  } catch {
    // ignore
  }
  return "system";
}

function readStoredDefaultExclude(): Array<string> {
  try {
    if (typeof localStorage === "undefined") {
      return [...BUILTIN_DEFAULT_EXCLUDE_PATTERNS];
    }
    const raw = localStorage.getItem(DEFAULT_EXCLUDE_STORAGE_KEY);
    if (!raw) {
      return [...BUILTIN_DEFAULT_EXCLUDE_PATTERNS];
    }
    const parsed: unknown = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      const out: Array<string> = [];
      for (const item of parsed) {
        if (typeof item === "string") {
          const trimmed = item.trim();
          if (trimmed.length > 0 && trimmed.length <= INPUT_LIMITS.patternMaxLen) {
            out.push(trimmed);
            if (out.length >= INPUT_LIMITS.excludePatternsMaxCount) {
              break;
            }
          }
        }
      }
      return out;
    }
  } catch {
    // ignore
  }
  return [...BUILTIN_DEFAULT_EXCLUDE_PATTERNS];
}

function createInitialSnapshot(): KuraSnapshot {
  const cached = readSWRCache();
  const theme = readStoredTheme();
  applyThemeToDocument(theme);
  return {
    initialized: cached !== null,
    revalidating: false,
    lang: "ja",
    theme,
    defaultExcludePatterns: readStoredDefaultExclude(),
    dict: embeddedCatalogs.ja,
    profiles: cached?.profiles ?? [],
    runs: cached?.runs ?? [],
    health: cached?.health ?? null,
    mounts: cached?.mounts ?? [],
    updateStatus: cached?.updateStatus ?? null,
    activeProgress: {},
    banner: "",
  };
}

function emit(): void {
  for (const listener of listeners) {
    listener();
  }
}

function updateSnapshot(updater: (prev: KuraSnapshot) => KuraSnapshot): void {
  snapshot = updater(snapshot);
  emit();
}

function attachRuntimeEvents(): void {
  if (detachEvents !== null) {
    return;
  }
  const offProgress = kuraApi.events.onBackupProgress((p) => {
    updateSnapshot((prev) => ({
      ...prev,
      activeProgress: {
        ...prev.activeProgress,
        [`${p.profileId}:${p.targetId}`]: p,
      },
    }));
  });
  const offCompleted = kuraApi.events.onBackupCompleted((rec) => {
    updateSnapshot((prev) => {
      const nextProgress = { ...prev.activeProgress };
      delete nextProgress[`${rec.profileId}:${rec.targetId}`];
      return {
        ...prev,
        activeProgress: nextProgress,
        runs: [rec, ...prev.runs.filter((r) => r.id !== rec.id)].slice(0, 500),
      };
    });
  });
  const offMounts = kuraApi.events.onMountChanged((mounts) => {
    updateSnapshot((prev) => ({ ...prev, mounts }));
  });
  const offUpdate = kuraApi.events.onUpdateAvailable((rel) => {
    updateSnapshot((prev) => ({
      ...prev,
      updateStatus: prev.updateStatus
        ? { ...prev.updateStatus, available: true, release: rel }
        : {
            currentVersion: "0.1.0",
            available: true,
            skipped: false,
            checkEnabled: true,
            installMode: "user_binary",
            release: rel,
          },
    }));
  });
  detachEvents = () => {
    offProgress();
    offCompleted();
    offMounts();
    offUpdate();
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

export function getInitialLoadPromise(): Promise<void> {
  if (initialLoadPromise === null) {
    // Stale-while-revalidate: serve cached data immediately if present while revalidating in background.
    if (snapshot.initialized) {
      initialLoadPromise = Promise.resolve();
      void refreshKuraData();
    } else {
      initialLoadPromise = refreshKuraData();
    }
  }
  return initialLoadPromise;
}

export function refreshKuraData(): Promise<void> {
  // Request coalescing: share a single in-flight revalidation promise across concurrent callers.
  if (revalidateInFlight !== null) {
    return revalidateInFlight;
  }
  updateSnapshot((prev) => ({ ...prev, revalidating: true }));
  revalidateInFlight = Promise.all([
    kuraApi.profile.list(),
    kuraApi.backup.listRuns({ limit: 1000 }),
    kuraApi.system.healthCheck(),
    kuraApi.restore.listMounts(),
    kuraApi.update.getStatus(),
  ])
    .then(([profiles, runs, health, mounts, updateStatus]) => {
      writeSWRCache({ profiles, runs, health, mounts, updateStatus });
      updateSnapshot((prev) => ({
        ...prev,
        initialized: true,
        revalidating: false,
        profiles,
        runs,
        health,
        mounts,
        updateStatus,
      }));
    })
    .catch(() => {
      updateSnapshot((prev) => ({ ...prev, revalidating: false }));
    })
    .finally(() => {
      revalidateInFlight = null;
    });
  return revalidateInFlight;
}

export function setStoreBanner(banner: string): void {
  updateSnapshot((prev) => ({ ...prev, banner }));
}

export function setStoreProfiles(profiles: Array<Profile>): void {
  updateSnapshot((prev) => {
    writeSWRCache({
      profiles,
      runs: prev.runs,
      health: prev.health,
      mounts: prev.mounts,
      updateStatus: prev.updateStatus,
    });
    return { ...prev, profiles };
  });
}

export function setStoreMounts(mounts: Array<ActiveMount>): void {
  updateSnapshot((prev) => ({ ...prev, mounts }));
}

export function changeStoreLanguage(lang: Language): void {
  if (typeof document !== "undefined") {
    document.documentElement.lang = lang;
  }
  updateSnapshot((prev) => ({
    ...prev,
    lang,
    dict: embeddedCatalogs[lang],
  }));
  void kuraApi.system
    .getTranslations(lang)
    .then((remoteCatalog) => {
      updateSnapshot((prev) =>
        prev.lang === lang
          ? { ...prev, dict: { ...embeddedCatalogs[lang], ...remoteCatalog } }
          : prev,
      );
    })
    .catch(() => {
      // Fall back to embedded catalog already applied synchronously above.
    });
}

export function changeStoreTheme(theme: ThemePreference): void {
  applyThemeToDocument(theme);
  try {
    if (typeof localStorage !== "undefined") {
      localStorage.setItem(THEME_STORAGE_KEY, theme);
    }
  } catch {
    // ignore
  }
  updateSnapshot((prev) => ({ ...prev, theme }));
}

export function saveStoreDefaultExcludePatterns(patterns: ReadonlyArray<string>): void {
  const sanitized: Array<string> = [];
  for (const item of patterns) {
    const trimmed = item.trim();
    if (trimmed.length > 0 && trimmed.length <= INPUT_LIMITS.patternMaxLen) {
      sanitized.push(trimmed);
      if (sanitized.length >= INPUT_LIMITS.excludePatternsMaxCount) {
        break;
      }
    }
  }
  try {
    if (typeof localStorage !== "undefined") {
      localStorage.setItem(DEFAULT_EXCLUDE_STORAGE_KEY, JSON.stringify(sanitized));
    }
  } catch {
    // ignore
  }
  updateSnapshot((prev) => ({ ...prev, defaultExcludePatterns: sanitized }));
}

export function resetKuraStoreForTest(): void {
  if (detachEvents !== null) {
    detachEvents();
    detachEvents = null;
  }
  listeners.clear();
  initialLoadPromise = null;
  revalidateInFlight = null;
  try {
    if (typeof localStorage !== "undefined") {
      localStorage.removeItem(SWR_STORAGE_KEY);
      localStorage.removeItem(THEME_STORAGE_KEY);
      localStorage.removeItem(DEFAULT_EXCLUDE_STORAGE_KEY);
    }
  } catch {
    // ignore
  }
  applyThemeToDocument("system");
  resetFallbackApiForTest();
  snapshot = createInitialSnapshot();
}
