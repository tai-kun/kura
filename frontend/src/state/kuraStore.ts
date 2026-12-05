import { embeddedCatalogs, kuraApi } from "../api/kura";
import type {
  ActiveMount,
  EnvHealth,
  Language,
  Profile,
  Progress,
  RunRecord,
  UpdateStatus,
} from "../types/kura";

export interface KuraSnapshot {
  initialized: boolean;
  lang: Language;
  dict: Record<string, string>;
  profiles: Profile[];
  runs: RunRecord[];
  health: EnvHealth | null;
  mounts: ActiveMount[];
  updateStatus: UpdateStatus | null;
  activeProgress: Record<string, Progress>;
  banner: string;
}

const listeners = new Set<() => void>();
let detachEvents: (() => void) | null = null;
let initialLoadPromise: Promise<void> | null = null;

let snapshot: KuraSnapshot = createInitialSnapshot();

function createInitialSnapshot(): KuraSnapshot {
  return {
    initialized: false,
    lang: "ja",
    dict: embeddedCatalogs.ja,
    profiles: [],
    runs: [],
    health: null,
    mounts: [],
    updateStatus: null,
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
  if (detachEvents !== null) return;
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
        runs: [rec, ...prev.runs],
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
    initialLoadPromise = refreshKuraData();
  }
  return initialLoadPromise;
}

export async function refreshKuraData(): Promise<void> {
  const [profiles, runs, health, mounts, updateStatus] = await Promise.all([
    kuraApi.profile.list(),
    kuraApi.backup.listRuns({ limit: 100 }),
    kuraApi.system.healthCheck(),
    kuraApi.restore.listMounts(),
    kuraApi.update.getStatus(),
  ]);
  updateSnapshot((prev) => ({
    ...prev,
    initialized: true,
    profiles,
    runs,
    health,
    mounts,
    updateStatus,
  }));
}

export function setStoreBanner(banner: string): void {
  updateSnapshot((prev) => ({ ...prev, banner }));
}

export function setStoreProfiles(profiles: Profile[]): void {
  updateSnapshot((prev) => ({ ...prev, profiles }));
}

export function setStoreMounts(mounts: ActiveMount[]): void {
  updateSnapshot((prev) => ({ ...prev, mounts }));
}

export function changeStoreLanguage(lang: Language): void {
  updateSnapshot((prev) => ({
    ...prev,
    lang,
    dict: embeddedCatalogs[lang],
  }));
  void kuraApi.system.getTranslations(lang).then((remoteCatalog) => {
    updateSnapshot((prev) =>
      prev.lang === lang
        ? { ...prev, dict: { ...embeddedCatalogs[lang], ...remoteCatalog } }
        : prev,
    );
  });
}

export function resetKuraStoreForTest(): void {
  if (detachEvents !== null) {
    detachEvents();
    detachEvents = null;
  }
  listeners.clear();
  initialLoadPromise = null;
  snapshot = createInitialSnapshot();
}
