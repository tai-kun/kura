import { embeddedCatalogs } from "../lib/i18n";
import { DEFAULT_GDRIVE_UPLOAD_LIMIT, convertUploadLimitToKiB } from "../lib/limits";
import type {
  ActiveMount,
  MirrorSyncResult,
  DiffEntry,
  DryRunScanResult,
  EnvHealth,
  FileEntry,
  ForgetResult,
  ImportPreview,
  Language,
  PresetFolder,
  Profile,
  Progress,
  RecoverySheet,
  ReleaseInfo,
  RetentionConfig,
  RunRecord,
  SelectionConfig,
  SnapshotInfo,
  TargetConfig,
  UpdateProgress,
  UpdateStatus,
  UploadLimitUnit,
} from "../types/kura";

interface WailsRuntime {
  Browser?: { OpenURL?: (url: string) => Promise<void> };
  Call?: { ByName?: <T>(method: string, ...args: Array<unknown>) => Promise<T> };
  Events?: { On?: <T>(eventName: string, cb: (ev: { data?: T } | T) => void) => () => void };
}

declare global {
  interface Window {
    wails?: WailsRuntime;
    _wails?: WailsRuntime;
  }
  interface ImportMeta {
    readonly env: { readonly DEV: boolean; readonly MODE: string };
  }
}

export interface ParsedKuraError {
  code?: string;
  params?: Record<string, string>;
  summary: string;
  detail?: string;
}

interface RawErrorPayload {
  code?: unknown;
  params?: unknown;
  detail?: unknown;
  message?: unknown;
  cause?: unknown;
}

interface ExtractedErrorSource {
  payload: RawErrorPayload | null;
  rawText: string;
}

interface ResolvedUploadLimit {
  uploadLimitKiB: number;
  uploadLimitValue: number;
  uploadLimitUnit: UploadLimitUnit;
}

const SERVICE_PKG = "github.com/tai-kun/kura/internal/app/wails";
export const DEFAULT_RPC_TIMEOUT_MS = 15_000;

const runtime = (): WailsRuntime | undefined =>
  typeof window === "undefined" ? undefined : (window.wails ?? window._wails);

const allowMockFallback = (): boolean => import.meta.env.DEV || import.meta.env.MODE === "test";

function isPlainObject(value: unknown): value is object {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function readRawErrorPayload(value: unknown): RawErrorPayload | null {
  if (!isPlainObject(value)) {
    return null;
  }
  const payload: RawErrorPayload = {};
  let hasKnownField = false;
  if ("code" in value) {
    payload.code = value.code;
    hasKnownField = true;
  }
  if ("params" in value) {
    payload.params = value.params;
    hasKnownField = true;
  }
  if ("detail" in value) {
    payload.detail = value.detail;
    hasKnownField = true;
  }
  if ("message" in value) {
    payload.message = value.message;
    hasKnownField = true;
  }
  if ("cause" in value) {
    payload.cause = value.cause;
  }
  return hasKnownField ? payload : null;
}

function tryParseErrorJson(raw: string): RawErrorPayload | null {
  const trimmed = raw.trim();
  if (!trimmed) {
    return null;
  }
  const candidates: Array<string> = [];
  if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
    candidates.push(trimmed);
  } else {
    const start = trimmed.indexOf("{");
    const end = trimmed.lastIndexOf("}");
    if (start >= 0 && end > start) {
      candidates.push(trimmed.slice(start, end + 1));
    }
  }
  for (const candidate of candidates) {
    try {
      const parsed: unknown = JSON.parse(candidate);
      const payload = readRawErrorPayload(parsed);
      if (payload) {
        return payload;
      }
    } catch {
      continue;
    }
  }
  return null;
}

function normalizeErrorParams(raw: unknown): Record<string, string> | undefined {
  if (!isPlainObject(raw)) {
    return undefined;
  }
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (v !== undefined && v !== null) {
      out[k] = String(v);
    }
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

function firstNonEmptyLine(text: string): string {
  for (const line of text.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (trimmed) {
      return trimmed;
    }
  }
  return "";
}

function hasStructuredFields(payload: RawErrorPayload | null): boolean {
  return (
    payload !== null &&
    (payload.code !== undefined || payload.detail !== undefined || payload.params !== undefined)
  );
}

function extractErrorSource(error: unknown): ExtractedErrorSource {
  if (typeof error === "string") {
    return { payload: tryParseErrorJson(error), rawText: error.trim() };
  }
  if (error instanceof Error) {
    const causePayload = readRawErrorPayload(error.cause);
    if (causePayload && hasStructuredFields(causePayload)) {
      return { payload: causePayload, rawText: error.message.trim() };
    }
    const selfPayload = readRawErrorPayload(error);
    if (selfPayload && hasStructuredFields(selfPayload)) {
      return { payload: selfPayload, rawText: error.message.trim() };
    }
    return { payload: tryParseErrorJson(error.message), rawText: error.message.trim() };
  }
  if (isPlainObject(error)) {
    const objPayload = readRawErrorPayload(error);
    const causePayload = objPayload ? readRawErrorPayload(objPayload.cause) : null;
    const target = hasStructuredFields(causePayload) ? causePayload : objPayload;
    if (target && hasStructuredFields(target)) {
      return {
        payload: target,
        rawText: typeof target.message === "string" ? target.message.trim() : "",
      };
    }
    if (target && typeof target.message === "string") {
      return { payload: tryParseErrorJson(target.message), rawText: target.message.trim() };
    }
    try {
      return { payload: null, rawText: JSON.stringify(error) };
    } catch {
      return { payload: null, rawText: "" };
    }
  }
  return { payload: null, rawText: "" };
}

function buildParsedError(
  summary: string,
  code?: string,
  params?: Record<string, string>,
  detail?: string,
): ParsedKuraError {
  const result: ParsedKuraError = { summary };
  if (code) {
    result.code = code;
  }
  if (params) {
    result.params = params;
  }
  if (detail) {
    result.detail = detail;
  }
  return result;
}

/** Parses Wails, structured JSON, object, or standard errors into localized summary and detail. */
export function parseKuraError(
  error: unknown,
  t: (key: string, params?: Record<string, string>) => string,
  fallback: string,
): ParsedKuraError {
  const { payload, rawText } = extractErrorSource(error);

  if (payload) {
    const code =
      typeof payload.code === "string" && payload.code.trim().length > 0
        ? payload.code.trim()
        : undefined;
    const params = normalizeErrorParams(payload.params);
    const explicitDetail =
      typeof payload.detail === "string" && payload.detail.trim().length > 0
        ? payload.detail.trim()
        : undefined;
    const paramDetail = params?.detail?.trim() || undefined;
    const detail = explicitDetail ?? paramDetail;

    if (code) {
      const summaryParams =
        params && detail
          ? { ...params, detail: firstNonEmptyLine(detail) }
          : detail
            ? { detail: firstNonEmptyLine(detail) }
            : params;
      const translated = t(code, summaryParams).trim();
      const summary =
        translated && translated !== code
          ? translated
          : detail
            ? firstNonEmptyLine(detail) || fallback
            : fallback;
      return buildParsedError(summary, code, params, detail);
    }

    const msgText =
      typeof payload.message === "string" && payload.message.trim().length > 0
        ? payload.message.trim()
        : rawText;
    if (msgText) {
      const firstLine = firstNonEmptyLine(msgText) || fallback;
      const resolvedDetail = detail ?? (msgText.includes("\n") ? msgText : undefined);
      return buildParsedError(firstLine, undefined, params, resolvedDetail);
    }

    if (detail) {
      return buildParsedError(firstNonEmptyLine(detail) || fallback, undefined, params, detail);
    }
  }

  if (rawText) {
    const firstLine = firstNonEmptyLine(rawText) || fallback;
    return buildParsedError(
      firstLine,
      undefined,
      undefined,
      rawText.includes("\n") ? rawText : undefined,
    );
  }

  return { summary: fallback };
}

function withTimeout<T>(promise: Promise<T>, timeoutMs: number, label: string): Promise<T> {
  if (timeoutMs <= 0) {
    return promise;
  }
  return new Promise<T>((resolve, reject) => {
    const timer = globalThis.setTimeout(
      () => reject(new Error(`RPC timeout (${timeoutMs}ms): ${label}`)),
      timeoutMs,
    );
    promise.then(
      (value) => {
        globalThis.clearTimeout(timer);
        resolve(value);
      },
      (error: unknown) => {
        globalThis.clearTimeout(timer);
        reject(error);
      },
    );
  });
}

async function callGo<T>(
  service: string,
  method: string,
  args: Array<unknown>,
  fallback: () => T,
  timeoutMs = DEFAULT_RPC_TIMEOUT_MS,
): Promise<T> {
  const rt = runtime();
  if (rt?.Call?.ByName) {
    return withTimeout(
      rt.Call.ByName<T>(`${SERVICE_PKG}.${service}.${method}`, ...args),
      timeoutMs,
      `${service}.${method}`,
    );
  }
  if (allowMockFallback()) {
    return fallback();
  }
  throw new Error(
    `Wails runtime is unavailable; cannot invoke ${service}.${method} in production mode.`,
  );
}

export async function openExternalUrl(url: string): Promise<void> {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return;
  }
  if (
    (parsed.protocol !== "https:" && parsed.protocol !== "http:") ||
    parsed.username ||
    parsed.password
  ) {
    return;
  }
  const rt = runtime();
  if (rt?.Browser?.OpenURL) {
    await rt.Browser.OpenURL(url);
  } else if (typeof window !== "undefined") {
    window.open(url, "_blank", "noopener,noreferrer");
  }
}

export function onEvent<T>(eventName: string, handler: (payload: T) => void): () => void {
  const rt = runtime();
  if (!rt?.Events?.On) {
    return () => {};
  }
  const isWrapped = (ev: { data?: T } | T): ev is { data?: T } =>
    typeof ev === "object" && ev !== null && "data" in ev;
  return rt.Events.On<T>(eventName, (ev) => {
    if (isWrapped(ev)) {
      if (ev.data !== undefined) {
        handler(ev.data);
      }
      return;
    }
    handler(ev);
  });
}

export { embeddedCatalogs };

export const DEFAULT_PRESET_FOLDERS: Array<PresetFolder> = [
  { id: "docs", path: "~/Documents" },
  { id: "pics", path: "~/Pictures" },
  { id: "desk", path: "~/Desktop" },
  { id: "dl", path: "~/Downloads" },
  { id: "proj", path: "~/Projects" },
];

const INITIAL_UPDATE: UpdateStatus = {
  currentVersion: "0.1.0",
  available: false,
  skipped: false,
  checkEnabled: true,
  canSelfUpgrade: true,
  installMode: "user_binary",
};

let fallbackProfiles: Array<Profile> = [];
let fallbackRuns: Array<RunRecord> = [];
let fallbackMounts: Array<ActiveMount> = [];
let fallbackGDriveRemotes: Array<string> = [];
let fallbackUpdate: UpdateStatus = { ...INITIAL_UPDATE };

function makeFallbackRun(
  prefix: string,
  profileId: string,
  targetId: string,
  operation: RunRecord["operation"],
): RunRecord {
  const now = new Date().toISOString();
  return {
    id: `${prefix}-${Date.now()}`,
    profileId,
    targetId,
    operation,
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
}

export const kuraApi = {
  profile: {
    list: () =>
      callGo<Array<Profile>>("ProfileService", "ListProfiles", [], () => [...fallbackProfiles]),
    save: (profile: Profile, initialPassword: string, initRepo: boolean) =>
      callGo<Profile>(
        "ProfileService",
        "SaveProfile",
        [profile, initialPassword, initRepo],
        () => {
          const idx = fallbackProfiles.findIndex((p) => p.id === profile.id);
          fallbackProfiles =
            idx >= 0
              ? fallbackProfiles.map((p, i) => (i === idx ? profile : p))
              : [...fallbackProfiles, profile];
          return profile;
        },
        initRepo ? 0 : DEFAULT_RPC_TIMEOUT_MS,
      ),
    remove: (profileId: string) =>
      callGo<void>("ProfileService", "DeleteProfile", [profileId], () => {
        fallbackProfiles = fallbackProfiles.filter((p) => p.id !== profileId);
      }),
    dryRunScan: (profileId: string, targetId: string) =>
      callGo<DryRunScanResult>(
        "ProfileService",
        "DryRunScan",
        [profileId, targetId],
        () => ({ includedFiles: [], excludedCount: 0, skippedPaths: [], totalBytes: 0, tree: [] }),
        0,
      ),
    dryRunForget: (profileId: string, targetId: string) =>
      callGo<ForgetResult>(
        "ProfileService",
        "DryRunForget",
        [profileId, targetId],
        () => ({ keptSnapshots: [], removedSnapshots: [], guardTriggered: false }),
        0,
      ),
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
        0,
      ),
  },

  backup: {
    runNow: (profileId: string, targetId: string, idempotencyKey?: string) =>
      callGo<RunRecord>(
        "BackupService",
        idempotencyKey ? "RunNowWithKey" : "RunNow",
        idempotencyKey ? [profileId, targetId, idempotencyKey] : [profileId, targetId],
        () => {
          const rec = makeFallbackRun("run", profileId, targetId, "backup");
          fallbackRuns = [rec, ...fallbackRuns];
          return rec;
        },
        0,
      ),
    cancel: (runId: string) => callGo<boolean>("BackupService", "CancelRun", [runId], () => true),
    runMaintenance: (
      profileId: string,
      targetId: string,
      mode: "prune" | "check",
      idempotencyKey?: string,
    ) =>
      callGo<RunRecord>(
        "BackupService",
        idempotencyKey ? "RunMaintenanceWithKey" : "RunMaintenance",
        idempotencyKey ? [profileId, targetId, mode, idempotencyKey] : [profileId, targetId, mode],
        () => makeFallbackRun("maint", profileId, targetId, mode),
        0,
      ),
    unlockManual: (profileId: string, targetId: string) =>
      callGo<void>("BackupService", "UnlockManual", [profileId, targetId], () => undefined),
    listRuns: (filter: {
      profileId?: string;
      targetId?: string;
      operation?: string;
      status?: string;
      limit?: number;
      offset?: number;
    }) => callGo<Array<RunRecord>>("BackupService", "ListRuns", [filter], () => [...fallbackRuns]),
    listActiveProgress: () =>
      callGo<Array<Progress>>("BackupService", "ListActiveProgress", [], () => []),
    deleteRuns: (ids: ReadonlyArray<string>) =>
      callGo<number>("BackupService", "DeleteRuns", [ids], () => {
        const idSet = new Set(ids);
        const nowMs = Date.now();
        const staleThresholdMs = 12 * 60 * 60 * 1000;
        const before = fallbackRuns.length;
        fallbackRuns = fallbackRuns.filter((r) => {
          if (!idSet.has(r.id)) {
            return true;
          }
          if (r.status !== "running" || r.finishedAt) {
            return false;
          }
          const startMs = Date.parse(r.startedAt);
          return !Number.isNaN(startMs) && nowMs - startMs <= staleThresholdMs;
        });
        return before - fallbackRuns.length;
      }),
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
        0,
      ),
    restoreFiles: (
      profileId: string,
      targetId: string,
      snapshotId: string,
      destDir: string,
      includePaths: Array<string>,
      overwrite: boolean,
      idempotencyKey?: string,
    ) =>
      callGo<string>(
        "RestoreService",
        idempotencyKey ? "RestoreFilesWithKey" : "RestoreFiles",
        idempotencyKey
          ? [profileId, targetId, snapshotId, destDir, includePaths, overwrite, idempotencyKey]
          : [profileId, targetId, snapshotId, destDir, includePaths, overwrite],
        () => destDir,
        0,
      ),
    mount: (profileId: string, targetId: string) =>
      callGo<ActiveMount>(
        "RestoreService",
        "MountSnapshot",
        [profileId, targetId],
        () => {
          const m: ActiveMount = {
            id: `mount-${Date.now()}`,
            profileId,
            targetId,
            mountDir: `/tmp/kura-mount-${profileId}`,
            mountedAt: new Date().toISOString(),
          };
          fallbackMounts = [...fallbackMounts, m];
          return m;
        },
        0,
      ),
    unmount: (mountId: string) =>
      callGo<void>("RestoreService", "UnmountSnapshot", [mountId], () => {
        fallbackMounts = fallbackMounts.filter((m) => m.id !== mountId);
      }),
    unmountAll: () =>
      callGo<void>("RestoreService", "UnmountAll", [], () => {
        fallbackMounts = [];
        fallbackGDriveRemotes = [];
      }),
    listMounts: () =>
      callGo<Array<ActiveMount>>("RestoreService", "ListActiveMounts", [], () => [
        ...fallbackMounts,
      ]),
    pullFromMirror: (profileId: string, targetId: string, destDir: string) =>
      callGo<MirrorSyncResult>(
        "RestoreService",
        "PullFromMirror",
        [profileId, targetId, destDir],
        () => ({ filesTransferred: 12, bytesTransferred: 1024 * 1024 * 4 }),
        0,
      ),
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
        0,
      ),
    getPresetFolders: () =>
      callGo<Array<PresetFolder>>("SystemService", "GetPresetFolders", [], () => [
        ...DEFAULT_PRESET_FOLDERS,
      ]),
    listGDriveRemotes: () =>
      callGo<Array<string>>("SystemService", "ListGDriveRemotes", [], () => [
        ...fallbackGDriveRemotes,
      ]),
    startGDriveOAuth: (remoteName: string, clientId = "", clientSecret = "") =>
      callGo<void>(
        "SystemService",
        "StartGDriveOAuth",
        [remoteName, clientId, clientSecret],
        () => {
          const normalized = remoteName.trim() || "kura-gdrive";
          if (!fallbackGDriveRemotes.includes(normalized)) {
            fallbackGDriveRemotes = [...fallbackGDriveRemotes, normalized].sort();
          }
        },
        0,
      ),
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
    applyUpgrade: () => callGo<void>("UpdateService", "ApplyUpgrade", [], () => undefined, 0),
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

const EMPTY_SELECTION: SelectionConfig = {
  paths: [],
  respectGitignore: true,
  includeGitDir: true,
  useGlobalGitignore: false,
  include: [],
  exclude: [],
};

function resolveTargetUploadLimit(
  isGDrive: boolean,
  params: {
    uploadLimitKiB?: number;
    uploadLimitValue?: number;
    uploadLimitUnit?: UploadLimitUnit;
  },
): ResolvedUploadLimit {
  if (
    params.uploadLimitValue === undefined &&
    params.uploadLimitUnit === undefined &&
    params.uploadLimitKiB === undefined
  ) {
    if (isGDrive) {
      return {
        uploadLimitKiB: DEFAULT_GDRIVE_UPLOAD_LIMIT.kib,
        uploadLimitValue: DEFAULT_GDRIVE_UPLOAD_LIMIT.value,
        uploadLimitUnit: DEFAULT_GDRIVE_UPLOAD_LIMIT.unit,
      };
    }
    return {
      uploadLimitKiB: 0,
      uploadLimitValue: 0,
      uploadLimitUnit: "KiB",
    };
  }
  if (params.uploadLimitValue !== undefined && params.uploadLimitUnit !== undefined) {
    return {
      uploadLimitValue: params.uploadLimitValue,
      uploadLimitUnit: params.uploadLimitUnit,
      uploadLimitKiB:
        params.uploadLimitKiB ??
        convertUploadLimitToKiB(params.uploadLimitValue, params.uploadLimitUnit),
    };
  }
  const kib = params.uploadLimitKiB ?? 0;
  return {
    uploadLimitKiB: kib,
    uploadLimitValue: params.uploadLimitValue ?? kib,
    uploadLimitUnit: params.uploadLimitUnit ?? "KiB",
  };
}

function buildTarget(params: {
  profileId: string;
  id: string;
  type: "local" | "gdrive";
  primary: boolean;
  enabled?: boolean;
  schedule?: string;
  options: Record<string, string | number | boolean>;
  selection?: SelectionConfig;
  retention?: RetentionConfig;
  uploadLimitKiB?: number;
  uploadLimitValue?: number;
  uploadLimitUnit?: UploadLimitUnit;
}): TargetConfig {
  const isGDrive = params.type === "gdrive";
  const uploadLimit = resolveTargetUploadLimit(isGDrive, params);
  const target: TargetConfig = {
    id: params.id,
    type: params.type,
    primary: params.primary,
    mode: "read_write",
    enabled: params.enabled ?? true,
    schedule: params.schedule ?? (isGDrive ? "daily" : "hourly"),
    passwordKeyringKey: `kura:profile:${params.profileId}:${params.id}`,
    options: params.options,
    selection: params.selection ?? { ...EMPTY_SELECTION, paths: [], include: [], exclude: [] },
    retention: params.retention ?? {
      groupBy: "tags",
      keepLast: isGDrive ? 3 : 5,
      keepDaily: isGDrive ? 7 : 14,
      keepWeekly: isGDrive ? 4 : 8,
      keepMonthly: isGDrive ? 6 : 12,
      minKeepGuard: 1,
    },
    maintenance: isGDrive
      ? {
          pruneSchedule: "Sun *-*-* 04:00:00",
          checkSchedule: "*-*-15 04:30:00",
          checkReadDataSubset: "5%",
        }
      : {
          pruneSchedule: "Sun *-*-* 03:00:00",
          checkSchedule: "*-*-01 04:00:00",
          checkReadDataSubset: "10%",
        },
    recovery: {
      autoUnlockStaleMinutes: 30,
      retryMaxAttempts: isGDrive ? 5 : 4,
      retryInitialDelaySec: isGDrive ? 10 : 5,
      uploadLimitKiB: uploadLimit.uploadLimitKiB,
      uploadLimitValue: uploadLimit.uploadLimitValue,
      uploadLimitUnit: uploadLimit.uploadLimitUnit,
    },
  };
  if (!params.primary) {
    target.inheritSelection = true;
    target.inheritRetention = true;
  }
  return target;
}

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
  return buildTarget({
    profileId,
    id,
    type,
    primary: false,
    options:
      type === "gdrive"
        ? {
            rclone_remote: "kura-gdrive",
            repo_subpath: `KuraBackups/${profileId}`,
            custom_client_id_enabled: false,
          }
        : {
            repo_path: `~/Backups/kura/${profileId}`,
            mount_point: "",
            marker_file: ".kura-target",
          },
  });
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
  const selection: SelectionConfig = {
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
        buildTarget({
          profileId: id,
          id: "gdrive",
          type: "gdrive",
          primary: true,
          schedule: overrides?.schedule ?? "daily",
          options: {
            rclone_remote: overrides?.rcloneRemote?.trim() || "kura-gdrive",
            repo_subpath: overrides?.repoSubpath?.trim() || `KuraBackups/${id}`,
            custom_client_id_enabled: false,
          },
          selection,
          retention,
        }),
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
      buildTarget({
        profileId: id,
        id: "local",
        type: "local",
        primary: true,
        schedule: overrides?.schedule ?? "hourly",
        options: { repo_path: repoPath, mount_point: mountPoint, marker_file: markerFile },
        selection,
        retention,
      }),
      secondaryGDrive,
    ],
  };
}

export function resetFallbackApiForTest(): void {
  fallbackProfiles = [];
  fallbackRuns = [];
  fallbackMounts = [];
  fallbackUpdate = { ...INITIAL_UPDATE };
}
