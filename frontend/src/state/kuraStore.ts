import {
  DEFAULT_PRESET_FOLDERS,
  embeddedCatalogs,
  kuraApi,
  resetFallbackApiForTest,
} from "../api/kura";
import { BUILTIN_DEFAULT_EXCLUDE_PATTERNS, INPUT_LIMITS } from "../lib/limits";
import type {
  ActiveMount,
  EnvHealth,
  PresetFolder,
  Language,
  Profile,
  Progress,
  RunRecord,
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
  updateStatus: UpdateStatus | null;
  updateProgress: UpdateProgress | null;
  activeProgress: Record<string, Progress>;
  banner: string;
}

const LEGACY_SWR_STORAGE_KEY = "kura:swr:v1";
const THEME_STORAGE_KEY = "kura:theme:v1";
const DEFAULT_EXCLUDE_STORAGE_KEY = "kura:default-exclude:v1";
const listeners = new Set<() => void>();
let detachEvents: (() => void) | null = null;
let initialLoadPromise: Promise<void> | null = null;
let revalidateInFlight: Promise<void> | null = null;

let snapshot: KuraSnapshot = createInitialSnapshot();

function writeStorageItem(key: string, value: string): void {
  try {
    if (typeof localStorage !== "undefined") {
      localStorage.setItem(key, value);
    }
  } catch {
    return;
  }
}

function removeStorageItem(key: string): void {
  try {
    if (typeof localStorage !== "undefined") {
      localStorage.removeItem(key);
    }
  } catch {
    return;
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
    return "system";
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
    return [...BUILTIN_DEFAULT_EXCLUDE_PATTERNS];
  }
  return [...BUILTIN_DEFAULT_EXCLUDE_PATTERNS];
}

function createInitialSnapshot(): KuraSnapshot {
  removeStorageItem(LEGACY_SWR_STORAGE_KEY);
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
    updateStatus: null,
    updateProgress: null,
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
            currentVersion: prev.health?.appVersion ?? "",
            available: true,
            skipped: false,
            checkEnabled: true,
            canSelfUpgrade: true,
            installMode: "user_binary",
            release: rel,
          },
    }));
  });
  const offUpdateProgress = kuraApi.events.onUpdateProgress((p) => {
    updateSnapshot((prev) => ({
      ...prev,
      updateProgress: p,
    }));
  });
  detachEvents = () => {
    offProgress();
    offCompleted();
    offMounts();
    offUpdate();
    offUpdateProgress();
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
  if (revalidateInFlight !== null) {
    return revalidateInFlight;
  }
  updateSnapshot((prev) => ({ ...prev, revalidating: true }));
  revalidateInFlight = Promise.allSettled([
    kuraApi.profile.list(),
    kuraApi.backup.listRuns({ limit: 1000 }),
    kuraApi.system.healthCheck(),
    kuraApi.system.getPresetFolders(),
    kuraApi.restore.listMounts(),
    kuraApi.update.getStatus(),
  ])
    .then(([profilesRes, runsRes, healthRes, presetsRes, mountsRes, updateRes]) => {
      const firstError = [profilesRes, runsRes, healthRes, presetsRes, mountsRes, updateRes].find(
        (r): r is PromiseRejectedResult => r.status === "rejected",
      );
      const errorMessage = firstError
        ? firstError.reason instanceof Error
          ? firstError.reason.message
          : String(firstError.reason)
        : "";
      updateSnapshot((prev) => ({
        ...prev,
        initialized: true,
        revalidating: false,
        profiles: profilesRes.status === "fulfilled" ? profilesRes.value : prev.profiles,
        runs: runsRes.status === "fulfilled" ? runsRes.value : prev.runs,
        health: healthRes.status === "fulfilled" ? healthRes.value : prev.health,
        presetFolders:
          presetsRes.status === "fulfilled" && presetsRes.value.length > 0
            ? presetsRes.value
            : prev.presetFolders,
        mounts: mountsRes.status === "fulfilled" ? mountsRes.value : prev.mounts,
        updateStatus: updateRes.status === "fulfilled" ? updateRes.value : prev.updateStatus,
        banner: prev.banner || errorMessage,
      }));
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
  updateSnapshot((prev) => ({ ...prev, profiles }));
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
    .catch(() => undefined);
}

export function changeStoreTheme(theme: ThemePreference): void {
  applyThemeToDocument(theme);
  writeStorageItem(THEME_STORAGE_KEY, theme);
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
  writeStorageItem(DEFAULT_EXCLUDE_STORAGE_KEY, JSON.stringify(sanitized));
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
  removeStorageItem(LEGACY_SWR_STORAGE_KEY);
  removeStorageItem(THEME_STORAGE_KEY);
  removeStorageItem(DEFAULT_EXCLUDE_STORAGE_KEY);
  applyThemeToDocument("system");
  resetFallbackApiForTest();
  snapshot = createInitialSnapshot();
}

export function clearUpdateProgress(): void {
  updateSnapshot((prev) =>
    prev.updateProgress === null ? prev : { ...prev, updateProgress: null },
  );
}
