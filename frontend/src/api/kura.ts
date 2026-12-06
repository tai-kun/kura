import enCatalog from "../../../locales/en.json";
import jaCatalog from "../../../locales/ja.json";
import type {
  ActiveMount,
  DiffEntry,
  DryRunScanResult,
  EnvHealth,
  PresetFolder,
  FileEntry,
  ForgetResult,
  ImportPreview,
  Language,
  Profile,
  Progress,
  RecoverySheet,
  ReleaseInfo,
  RetentionConfig,
  RunRecord,
  SnapshotInfo,
  TargetConfig,
  UpdateProgress,
  UpdateStatus,
} from "../types/kura";

interface WailsRuntime {
  Browser?: {
    OpenURL?: (url: string) => Promise<void>;
  };
  Call?: {
    ByName?: <T>(method: string, ...args: Array<unknown>) => Promise<T>;
  };
  Events?: {
    On?: <T>(eventName: string, cb: (ev: { data?: T } | T) => void) => () => void;
  };
}

declare global {
  interface Window {
    wails?: WailsRuntime;
    _wails?: WailsRuntime;
  }
  interface ImportMeta {
    readonly env: {
      readonly DEV: boolean;
      readonly MODE: string;
    };
  }
}

const SERVICE_PKG = "github.com/tai-kun/kura/internal/app/wails";

function runtime(): WailsRuntime | undefined {
  if (typeof window === "undefined") {
    return undefined;
  }
  return window.wails ?? window._wails;
}

function allowMockFallback(): boolean {
  return import.meta.env.DEV || import.meta.env.MODE === "test";
}

async function callGo<T>(
  service: string,
  method: string,
  args: Array<unknown>,
  fallback: () => T,
): Promise<T> {
  const rt = runtime();
  if (rt?.Call?.ByName) {
    return rt.Call.ByName<T>(`${SERVICE_PKG}.${service}.${method}`, ...args);
  }
  if (allowMockFallback()) {
    return fallback();
  }
  throw new Error(
    `Wails runtime is unavailable; cannot invoke ${service}.${method} in production mode.`,
  );
}

function isWrappedEvent<T>(ev: { data?: T } | T): ev is { data?: T } {
  return typeof ev === "object" && ev !== null && "data" in ev;
}

export async function openExternalUrl(url: string): Promise<void> {
  if (!/^https?:\/\//i.test(url)) {
    return;
  }
  const rt = runtime();
  if (rt?.Browser?.OpenURL) {
    await rt.Browser.OpenURL(url);
    return;
  }
  if (typeof window !== "undefined") {
    window.open(url, "_blank", "noopener,noreferrer");
  }
}

export function onEvent<T>(eventName: string, handler: (payload: T) => void): () => void {
  const rt = runtime();
  if (rt?.Events?.On) {
    return rt.Events.On<T>(eventName, (ev) => {
      if (isWrappedEvent(ev)) {
        if (ev.data !== undefined) {
          handler(ev.data);
        }
        return;
      }
      handler(ev);
    });
  }
  return () => {};
}

export const embeddedCatalogs: Record<Language, Record<string, string>> = {
  en: enCatalog,
  ja: jaCatalog,
};

let fallbackProfiles: Array<Profile> = [];
let fallbackRuns: Array<RunRecord> = [];
export const DEFAULT_PRESET_FOLDERS: Array<PresetFolder> = [
  { id: "docs", path: "~/Documents" },
  { id: "pics", path: "~/Pictures" },
  { id: "desk", path: "~/Desktop" },
  { id: "dl", path: "~/Downloads" },
  { id: "proj", path: "~/Projects" },
];

let fallbackMounts: Array<ActiveMount> = [];
let fallbackUpdate: UpdateStatus = {
  currentVersion: "0.1.0",
  available: false,
  skipped: false,
  checkEnabled: true,
  canSelfUpgrade: true,
  installMode: "user_binary",
};

export const kuraApi = {
  profile: {
    list: () =>
      callGo<Array<Profile>>("ProfileService", "ListProfiles", [], () => [...fallbackProfiles]),
    save: (profile: Profile, initialPassword: string, initRepo: boolean) =>
      callGo<Profile>("ProfileService", "SaveProfile", [profile, initialPassword, initRepo], () => {
        const idx = fallbackProfiles.findIndex((p) => p.id === profile.id);
        if (idx >= 0) {
          fallbackProfiles[idx] = profile;
        } else {
          fallbackProfiles = [...fallbackProfiles, profile];
        }
        return profile;
      }),
    remove: (profileId: string) =>
      callGo<void>("ProfileService", "DeleteProfile", [profileId], () => {
        fallbackProfiles = fallbackProfiles.filter((p) => p.id !== profileId);
      }),
    dryRunScan: (profileId: string, targetId: string) =>
      callGo<DryRunScanResult>("ProfileService", "DryRunScan", [profileId, targetId], () => ({
        includedFiles: [],
        excludedCount: 0,
        skippedPaths: [],
        totalBytes: 0,
        tree: [],
      })),
    dryRunForget: (profileId: string, targetId: string) =>
      callGo<ForgetResult>("ProfileService", "DryRunForget", [profileId, targetId], () => ({
        keptSnapshots: [],
        removedSnapshots: [],
        guardTriggered: false,
      })),
    exportToml: (profileId: string) =>
      callGo<string>(
        "ProfileService",
        "ExportProfileTOML",
        [profileId],
        () => `id = "${profileId}"\n`,
      ),
    previewImportToml: (tomlText: string) =>
      callGo<ImportPreview>("ProfileService", "PreviewImportTOML", [tomlText], () => ({
        profile:
          fallbackProfiles[0] ??
          createDefaultProfile("imported", "Imported", [], "/mnt/backup/repo"),
        missingPaths: [],
      })),
    importToml: (tomlText: string, remaps: Record<string, string>) =>
      callGo<Profile>("ProfileService", "ImportProfileTOML", [tomlText, remaps], () => {
        const p = createDefaultProfile(
          `imported-${Date.now()}`,
          "Imported Profile",
          [],
          "/mnt/backup/repo",
        );
        fallbackProfiles = [...fallbackProfiles, p];
        return p;
      }),
    connectExisting: (
      profileId: string,
      profileName: string,
      target: TargetConfig,
      password: string,
    ) =>
      callGo<Profile>(
        "ProfileService",
        "ConnectExistingRepo",
        [profileId, profileName, target, password],
        () => {
          const p: Profile = {
            id: profileId,
            name: profileName,
            enabled: true,
            embedConfigInRepo: target.mode === "read_write",
            targets: [target],
          };
          fallbackProfiles = [...fallbackProfiles, p];
          return p;
        },
      ),
  },

  backup: {
    runNow: (profileId: string, targetId: string) =>
      callGo<RunRecord>("BackupService", "RunNow", [profileId, targetId], () => {
        const now = new Date().toISOString();
        const rec: RunRecord = {
          id: `run-${Date.now()}`,
          profileId,
          targetId,
          operation: "backup",
          triggerSource: "manual",
          status: "success",
          startedAt: now,
          finishedAt: now,
          filesNew: 0,
          filesChanged: 0,
          filesUnmodified: 0,
          bytesAdded: 0,
          bytesProcessed: 0,
          skippedCount: 0,
        };
        fallbackRuns = [rec, ...fallbackRuns];
        return rec;
      }),
    cancel: (runId: string) => callGo<boolean>("BackupService", "CancelRun", [runId], () => true),
    runMaintenance: (profileId: string, targetId: string, mode: "prune" | "check") =>
      callGo<RunRecord>("BackupService", "RunMaintenance", [profileId, targetId, mode], () => ({
        id: `maint-${Date.now()}`,
        profileId,
        targetId,
        operation: mode,
        triggerSource: "manual",
        status: "success",
        startedAt: new Date().toISOString(),
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      })),
    unlockManual: (profileId: string, targetId: string) =>
      callGo<void>("BackupService", "UnlockManual", [profileId, targetId], () => undefined),
    listRuns: (filter: {
      profileId?: string;
      targetId?: string;
      status?: string;
      limit?: number;
    }) => callGo<Array<RunRecord>>("BackupService", "ListRuns", [filter], () => [...fallbackRuns]),
  },

  restore: {
    listSnapshots: (profileId: string, targetId: string) =>
      callGo<Array<SnapshotInfo>>(
        "RestoreService",
        "ListSnapshots",
        [profileId, targetId],
        () => [],
      ),
    listFiles: (profileId: string, targetId: string, snapshotId: string) =>
      callGo<Array<FileEntry>>(
        "RestoreService",
        "ListFiles",
        [profileId, targetId, snapshotId],
        () => [],
      ),
    diff: (profileId: string, targetId: string, fromId: string, toId: string) =>
      callGo<Array<DiffEntry>>(
        "RestoreService",
        "DiffSnapshots",
        [profileId, targetId, fromId, toId],
        () => [],
      ),
    restoreFiles: (
      profileId: string,
      targetId: string,
      snapshotId: string,
      destDir: string,
      includePaths: Array<string>,
      overwrite: boolean,
    ) =>
      callGo<string>(
        "RestoreService",
        "RestoreFiles",
        [profileId, targetId, snapshotId, destDir, includePaths, overwrite],
        () => destDir,
      ),
    mount: (profileId: string, targetId: string) =>
      callGo<ActiveMount>("RestoreService", "MountSnapshot", [profileId, targetId], () => {
        const m: ActiveMount = {
          id: `mount-${Date.now()}`,
          profileId,
          targetId,
          mountDir: `/tmp/kura-mount-${profileId}`,
          mountedAt: new Date().toISOString(),
        };
        fallbackMounts = [...fallbackMounts, m];
        return m;
      }),
    unmount: (mountId: string) =>
      callGo<void>("RestoreService", "UnmountSnapshot", [mountId], () => {
        fallbackMounts = fallbackMounts.filter((m) => m.id !== mountId);
      }),
    unmountAll: () =>
      callGo<void>("RestoreService", "UnmountAll", [], () => {
        fallbackMounts = [];
      }),
    listMounts: () =>
      callGo<Array<ActiveMount>>("RestoreService", "ListActiveMounts", [], () => [
        ...fallbackMounts,
      ]),
  },

  system: {
    healthCheck: () =>
      callGo<EnvHealth>("SystemService", "HealthCheck", [], () => ({
        healthy: true,
        os: "linux",
        arch: "amd64",
        appVersion: "0.1.0",
        restic: { available: true, path: "/usr/bin/restic", version: "restic" },
        rclone: {
          available: true,
          path: "/usr/bin/rclone",
          version: "rclone",
          goVersion: "go1.25",
          pqTlsReady: true,
          configPath: "~/.config/kura/rclone.conf",
        },
        fuse: { supported: true, available: true, binary: "fusermount3" },
        schedulerOk: true,
        schedulerNote: "systemd --user",
        checkedAt: new Date().toISOString(),
      })),
    getRecoverySheet: (profileId: string, targetId: string) =>
      callGo<RecoverySheet>("SystemService", "GetRecoverySheet", [profileId, targetId], () => ({
        profileId,
        profileName: profileId,
        targetId,
        targetType: "local",
        repoUri: "/mnt/backup/repo",
        commands: [],
        markdown: "",
      })),
    exportDiagnosticZip: (outPath: string, anonymizePaths: boolean) =>
      callGo<void>(
        "SystemService",
        "ExportDiagnosticZip",
        [outPath, anonymizePaths],
        () => undefined,
      ),
    getPresetFolders: () =>
      callGo<Array<PresetFolder>>("SystemService", "GetPresetFolders", [], () => [
        ...DEFAULT_PRESET_FOLDERS,
      ]),
    getTranslations: (lang: Language) =>
      callGo<Record<string, string>>(
        "SystemService",
        "GetTranslations",
        [lang],
        () => embeddedCatalogs[lang],
      ),
  },

  update: {
    getStatus: () =>
      callGo<UpdateStatus>("UpdateService", "GetUpdateStatus", [], () => fallbackUpdate),
    checkNow: () => callGo<UpdateStatus>("UpdateService", "CheckNow", [], () => fallbackUpdate),
    skipVersion: (version: string) =>
      callGo<void>("UpdateService", "SkipVersion", [version], () => {
        fallbackUpdate = { ...fallbackUpdate, skipped: true, available: false };
      }),
    disableChecks: () =>
      callGo<void>("UpdateService", "DisableChecks", [], () => {
        fallbackUpdate = { ...fallbackUpdate, checkEnabled: false, available: false };
      }),
    applyUpgrade: () => callGo<void>("UpdateService", "ApplyUpgrade", [], () => undefined),
  },

  events: {
    onBackupProgress: (cb: (p: Progress) => void) => onEvent<Progress>("backup:progress", cb),
    onBackupCompleted: (cb: (rec: RunRecord) => void) => onEvent<RunRecord>("backup:completed", cb),
    onMountChanged: (cb: (mounts: Array<ActiveMount>) => void) =>
      onEvent<Array<ActiveMount>>("mount:changed", cb),
    onUpdateAvailable: (cb: (info: ReleaseInfo) => void) =>
      onEvent<ReleaseInfo>("update:available", cb),
    onUpdateProgress: (cb: (p: UpdateProgress) => void) =>
      onEvent<UpdateProgress>("update:progress", cb),
  },
};

export function createSecondaryTarget(
  profileId: string,
  type: "local" | "gdrive",
  existingIds: ReadonlyArray<string> = [],
): TargetConfig {
  let id: string = type;
  let seq = 2;
  while (existingIds.includes(id)) {
    id = `${type}-${seq}`;
    seq += 1;
  }

  if (type === "gdrive") {
    return {
      id,
      type: "gdrive",
      primary: false,
      mode: "read_write",
      enabled: true,
      schedule: "daily",
      passwordKeyringKey: `kura:profile:${profileId}:${id}`,
      inheritSelection: true,
      inheritRetention: true,
      options: {
        rclone_remote: "kura-gdrive",
        repo_subpath: `KuraBackups/${profileId}`,
        custom_client_id_enabled: false,
      },
      selection: {
        paths: [],
        respectGitignore: true,
        includeGitDir: true,
        useGlobalGitignore: false,
        include: [],
        exclude: [],
      },
      retention: {
        groupBy: "tags",
        keepLast: 3,
        keepDaily: 7,
        keepWeekly: 4,
        keepMonthly: 6,
        minKeepGuard: 1,
      },
      maintenance: {
        pruneSchedule: "Sun *-*-* 04:00:00",
        checkSchedule: "*-*-15 04:30:00",
        checkReadDataSubset: "5%",
      },
      recovery: {
        autoUnlockStaleMinutes: 30,
        retryMaxAttempts: 5,
        retryInitialDelaySec: 10,
        uploadLimitKiB: 4096,
      },
    };
  }

  return {
    id,
    type: "local",
    primary: false,
    mode: "read_write",
    enabled: true,
    schedule: "hourly",
    passwordKeyringKey: `kura:profile:${profileId}:${id}`,
    inheritSelection: true,
    inheritRetention: true,
    options: {
      repo_path: `~/Backups/kura/${profileId}`,
      mount_point: "",
      marker_file: ".kura-target",
    },
    selection: {
      paths: [],
      respectGitignore: true,
      includeGitDir: true,
      useGlobalGitignore: false,
      include: [],
      exclude: [],
    },
    retention: {
      groupBy: "tags",
      keepLast: 5,
      keepDaily: 14,
      keepWeekly: 8,
      keepMonthly: 12,
      minKeepGuard: 1,
    },
    maintenance: {
      pruneSchedule: "Sun *-*-* 03:00:00",
      checkSchedule: "*-*-01 04:00:00",
      checkReadDataSubset: "10%",
    },
    recovery: {
      autoUnlockStaleMinutes: 30,
      retryMaxAttempts: 4,
      retryInitialDelaySec: 5,
      uploadLimitKiB: 0,
    },
  };
}

export function createDefaultProfile(
  id: string,
  name: string,
  paths: Array<string>,
  repoPath: string,
  mountPoint = "",
  markerFile = ".kura-target",
  overrides?: {
    primaryType?: "local" | "gdrive";
    rcloneRemote?: string;
    repoSubpath?: string;
    exclude?: Array<string>;
    respectGitignore?: boolean;
    schedule?: string;
    retention?: Partial<RetentionConfig>;
  },
): Profile {
  const primaryType = overrides?.primaryType ?? "local";
  const selection = {
    paths,
    respectGitignore: overrides?.respectGitignore ?? true,
    includeGitDir: true,
    useGlobalGitignore: false,
    include: ["**/.env", "**/.env.local"],
    exclude: overrides?.exclude ?? ["**/node_modules/", "**/*.tmp", "**/target/"],
  };
  const retention: RetentionConfig = {
    groupBy: "tags",
    keepLast: overrides?.retention?.keepLast ?? 5,
    keepDaily: overrides?.retention?.keepDaily ?? 14,
    keepWeekly: overrides?.retention?.keepWeekly ?? 8,
    keepMonthly: overrides?.retention?.keepMonthly ?? 12,
    minKeepGuard: Math.max(1, overrides?.retention?.minKeepGuard ?? 1),
  };

  if (primaryType === "gdrive") {
    return {
      id,
      name,
      enabled: true,
      embedConfigInRepo: true,
      targets: [
        {
          id: "gdrive",
          type: "gdrive",
          primary: true,
          mode: "read_write",
          enabled: true,
          schedule: overrides?.schedule ?? "daily",
          passwordKeyringKey: `kura:profile:${id}:gdrive`,
          options: {
            rclone_remote: overrides?.rcloneRemote?.trim() || "kura-gdrive",
            repo_subpath: overrides?.repoSubpath?.trim() || `KuraBackups/${id}`,
            custom_client_id_enabled: false,
          },
          selection,
          retention,
          maintenance: {
            pruneSchedule: "Sun *-*-* 04:00:00",
            checkSchedule: "*-*-15 04:30:00",
            checkReadDataSubset: "5%",
          },
          recovery: {
            autoUnlockStaleMinutes: 30,
            retryMaxAttempts: 5,
            retryInitialDelaySec: 10,
            uploadLimitKiB: 0,
          },
        },
      ],
    };
  }

  const secondaryGDrive = createSecondaryTarget(id, "gdrive", ["local"]);
  secondaryGDrive.enabled = false;

  return {
    id,
    name,
    enabled: true,
    embedConfigInRepo: true,
    targets: [
      {
        id: "local",
        type: "local",
        primary: true,
        mode: "read_write",
        enabled: true,
        schedule: overrides?.schedule ?? "hourly",
        passwordKeyringKey: `kura:profile:${id}:local`,
        options: {
          repo_path: repoPath,
          mount_point: mountPoint,
          marker_file: markerFile,
        },
        selection,
        retention,
        maintenance: {
          pruneSchedule: "Sun *-*-* 03:00:00",
          checkSchedule: "*-*-01 04:00:00",
          checkReadDataSubset: "10%",
        },
        recovery: {
          autoUnlockStaleMinutes: 30,
          retryMaxAttempts: 4,
          retryInitialDelaySec: 5,
          uploadLimitKiB: 0,
        },
      },
      secondaryGDrive,
    ],
  };
}

export function resetFallbackApiForTest(): void {
  fallbackProfiles = [];
  fallbackRuns = [];
  fallbackMounts = [];
  fallbackUpdate = {
    currentVersion: "0.1.0",
    available: false,
    skipped: false,
    checkEnabled: true,
    installMode: "user_binary",
  };
}
