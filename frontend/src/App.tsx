import {
  Suspense,
  use,
  useCallback,
  useMemo,
  useOptimistic,
  useRef,
  useState,
  useSyncExternalStore,
  useTransition,
} from "react";
import type { ReactNode } from "react";
import { Button } from "@ui-sdk/react/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/react/collapsible";
import { Input } from "@ui-sdk/react/input";
import {
  Popover,
  PopoverClose,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@ui-sdk/react/popover";
import {
  Progress as SdkProgress,
  ProgressIndicator,
  ProgressTrack,
  ProgressValue,
} from "@ui-sdk/react/progress";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/react/tabs";

import {
  createSecondaryTarget,
  embeddedCatalogs,
  kuraApi,
  openExternalUrl,
  parseKuraError,
} from "./api/kura";
import type { ParsedKuraError } from "./api/kura";
import { ErrorBoundary } from "./components/ErrorBoundary";
import { FieldHelp } from "./components/FieldHelp";
import {
  CheckRow,
  ConfirmDialog,
  DisclosureSection,
  EmptyState,
  LabeledField,
  SelectBox,
  SettingSwitchRow,
} from "./components/FormControls";
import {
  CheckIcon,
  ChevronIcon,
  CopyIcon,
  DashboardIcon,
  DiagnosticsIcon,
  KuraMarkIcon,
  LinkIcon,
  PlayIcon,
  PlusIcon,
  ProfilesIcon,
  RestoreIcon,
} from "./components/Icons";
import { KuraToastRegion, NotificationCenterButton } from "./components/NotificationCenter";
import { RetentionPopover } from "./components/RetentionPopover";
import { ConnectExistingDialog, FirstRunWizardDialog } from "./components/SetupWizards";
import { StatusIndicator } from "./components/StatusIndicator";
import type { StatusIndicatorState } from "./components/StatusIndicator";
import { TargetEditor } from "./components/TargetEditor";
import { VirtualList } from "./components/VirtualList";
import { formatDateTime, formatSchedule } from "./lib/formatters";
import { INPUT_LIMITS } from "./lib/limits";
import {
  changeStoreLanguage,
  changeStoreTheme,
  clearUpdateProgress,
  computeUnreadDiagnostics,
  getInitialLoadPromise,
  getKuraSnapshot,
  pushNotification,
  refreshKuraData,
  saveStoreDefaultExcludePatterns,
  setDiagnosticsTabActive,
  setOptimisticProgress,
  setStoreMounts,
  setStoreProfiles,
  setStoreUpdateStatus,
  subscribeKuraStore,
} from "./state/kuraStore";
import type {
  DiffEntry,
  DryRunScanResult,
  FileEntry,
  ForgetResult,
  Language,
  NavTab,
  NotificationSeverity,
  Profile,
  Progress,
  RecoverySheet,
  RunRecord,
  ServiceKey,
  SnapshotInfo,
  TargetConfig,
  UpdateStatus,
} from "./types/kura";

const STATUS_JA = new Map<string, string>([
  ["success", "成功"],
  ["warning", "警告"],
  ["failed", "失敗"],
  ["skipped", "スキップ"],
  ["canceled", "キャンセル"],
  ["running", "実行中"],
]);
const OP_JA = new Map<string, string>([
  ["backup", "バックアップ"],
  ["prune", "古い履歴の整理"],
  ["check", "整合性チェック"],
  ["restore", "復元"],
]);

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) {
    return "0 B";
  }
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  const idx = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / 1024 ** idx).toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

function createIdempotencyKey(prefix: string): string {
  const id =
    typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
      ? crypto.randomUUID()
      : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
  return `${prefix}:${id}`;
}

interface ConfirmSpec {
  title: string;
  description: string;
  confirmLabel: string;
  onConfirm: () => void;
}

interface TargetStatusInfo {
  indicator: StatusIndicatorState;
  badgeClass: string;
  label: string;
}

interface RestoreState {
  profileId: string;
  targetId: string;
  snapshots: Array<SnapshotInfo>;
  selectedId: string;
  compareId: string;
  files: Array<FileEntry>;
  selectedPaths: Array<string>;
  filter: string;
  extFilter: string;
  destDir: string;
  overwrite: boolean;
  diff: Array<DiffEntry>;
}

const EMPTY_RESTORE: RestoreState = {
  profileId: "",
  targetId: "",
  snapshots: [],
  selectedId: "",
  compareId: "",
  files: [],
  selectedPaths: [],
  filter: "",
  extFilter: "",
  destDir: "",
  overwrite: false,
  diff: [],
};

function RunDetailLogCollapsible({ detail, lang }: { detail: string; lang: Language }) {
  const isJa = lang === "ja";
  const [copied, setCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);

  const rootRef = useCallback((_node: HTMLDivElement | null) => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = null;
      }
    };
  }, []);

  const handleCopy = () => {
    if (!navigator.clipboard?.writeText) {
      return;
    }
    void navigator.clipboard
      .writeText(detail)
      .then(() => {
        setCopied(true);
        if (copyTimerRef.current !== null) {
          window.clearTimeout(copyTimerRef.current);
        }
        copyTimerRef.current = window.setTimeout(() => {
          copyTimerRef.current = null;
          setCopied(false);
        }, 2000);
      })
      .catch(() => undefined);
  };

  return (
    <div ref={rootRef} className="notif-detail-wrap">
      <Collapsible defaultOpen className="notif-detail-collapsible">
        <div className="notif-detail-actions">
          <CollapsibleTrigger className="notif-detail-toggle">
            {(state) =>
              state.open
                ? isJa
                  ? "詳細ログを隠す"
                  : "Hide detail log"
                : isJa
                  ? "詳細ログを表示"
                  : "Show detail log"
            }
          </CollapsibleTrigger>
          <Button
            type="button"
            className="notif-detail-copy"
            aria-label={isJa ? "詳細ログをコピー" : "Copy detail log"}
            onClick={handleCopy}
          >
            {copied ? <CheckIcon size={12} /> : <CopyIcon size={12} />}
            <span>{copied ? (isJa ? "コピー済み" : "Copied") : isJa ? "コピー" : "Copy"}</span>
          </Button>
        </div>
        <CollapsiblePanel className="notif-detail-panel">
          <pre className="notif-detail-pre">{detail}</pre>
        </CollapsiblePanel>
      </Collapsible>
    </div>
  );
}

export function App() {
  return (
    <ErrorBoundary>
      <Suspense fallback={<AppSkeleton />}>
        <AppWorkspace initialLoad={getInitialLoadPromise()} />
      </Suspense>
    </ErrorBoundary>
  );
}

function SkeletonLines({ title }: { title?: boolean }) {
  return (
    <div className="stack" aria-busy="true">
      {title && <div className="skeleton-line skeleton-title" />}
      <div className="skeleton-line" />
      <div className="skeleton-line skeleton-short" />
    </div>
  );
}

function AppSkeleton() {
  return (
    <div className="app-shell" aria-busy="true" aria-label="Loading Kura">
      <header className="row-between top-nav">
        <div className="row">
          <span className="row-compact brand">Kura</span>
          <div className="skeleton-line" style={{ width: 320 }} />
        </div>
        <div className="skeleton-line" style={{ width: 96 }} />
      </header>
      <main className="flex-col main-content">
        <div className="flex-col page-frame">
          <div className="vault-summary">
            {[0, 1, 2, 3].map((i) => (
              <div key={i} className="stack stat-card">
                <SkeletonLines title />
              </div>
            ))}
          </div>
          <div className="grid-2">
            {[0, 1].map((i) => (
              <div key={i} className="card">
                <SkeletonLines title />
              </div>
            ))}
          </div>
        </div>
      </main>
      <footer className="row-between status-bar">
        <div className="skeleton-line" style={{ width: 120 }} />
        <div className="skeleton-line" style={{ width: 140 }} />
      </footer>
    </div>
  );
}

function AppWorkspace({ initialLoad }: { initialLoad: Promise<void> }) {
  use(initialLoad);

  const store = useSyncExternalStore(subscribeKuraStore, getKuraSnapshot, getKuraSnapshot);
  const [tab, setTab] = useState<NavTab>("dashboard");
  const [updateOpen, setUpdateOpen] = useState(false);
  const [updateCheckResult, setUpdateCheckResult] = useState<"up_to_date" | null>(null);
  const [isPending, startTransition] = useTransition();

  const [optimisticProfiles, applyOptimisticProfiles] = useOptimistic(
    store.profiles,
    (_cur: Array<Profile>, next: Array<Profile>) => next,
  );
  const [optimisticMounts, applyOptimisticMounts] = useOptimistic(
    store.mounts,
    (_cur, next: typeof store.mounts) => next,
  );
  const [optimisticUpdateStatus, applyOptimisticUpdateStatus] = useOptimistic(
    store.updateStatus,
    (_cur: UpdateStatus | null, next: UpdateStatus | null) => next,
  );

  const [showFirstRunWizard, setShowFirstRunWizard] = useState(false);
  const [showConnectWizard, setShowConnectWizard] = useState(false);
  const [confirmSpec, setConfirmSpec] = useState<ConfirmSpec | null>(null);

  const [selectedProfileId, setSelectedProfileId] = useState("");
  const [draftProfile, setDraftProfile] = useState<Profile | null>(null);
  const [dirtyTargetIds, setDirtyTargetIds] = useState<Set<string>>(() => new Set());
  const [dryRunScan, setDryRunScan] = useState<DryRunScanResult | null>(null);
  const [dryRunForget, setDryRunForget] = useState<ForgetResult | null>(null);

  const [restore, setRestore] = useState<RestoreState>(EMPTY_RESTORE);
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const [diag, setDiag] = useState<{
    expandedRunId: string | null;
    statusFilter: string;
    opFilter: string;
    recoverySheet: RecoverySheet | null;
    outPath: string;
    anonymizePaths: boolean;
  }>({
    expandedRunId: null,
    statusFilter: "",
    opFilter: "",
    recoverySheet: null,
    outPath: "",
    anonymizePaths: true,
  });

  const snapshotCacheRef = useRef<Map<string, Array<SnapshotInfo>>>(new Map());
  const fileCacheRef = useRef<Map<string, Array<FileEntry>>>(new Map());
  const reqIdRef = useRef({ snapshots: 0, files: 0, diff: 0 });
  const idempotencyKeysRef = useRef<Map<string, string>>(new Map());
  const workspaceCleanupRef = useCallback((_node: HTMLElement | null) => {
    return () => {
      setDiagnosticsTabActive(false);
    };
  }, []);

  const isJa = store.lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);
  const patchRestore = (patch: Partial<RestoreState>) => setRestore((p) => ({ ...p, ...patch }));
  const patchDiag = (patch: Partial<typeof diag>) => setDiag((p) => ({ ...p, ...patch }));

  const t = (key: string, params?: Record<string, string | number>) => {
    let msg = store.dict[key] ?? embeddedCatalogs.en[key] ?? key;
    if (params) {
      for (const [k, v] of Object.entries(params)) {
        msg = msg.replaceAll(`{${k}}`, String(v));
      }
    }
    return msg;
  };

  const formatActionError = (err: unknown): ParsedKuraError =>
    parseKuraError(err, t, ui("操作に失敗しました", "Operation failed"));

  const warningErrorCodes = new Set([
    "error.lock.too_fresh",
    "error.lock.active_same_host",
    "error.lock.active_other_host",
    "error.retention.min_keep_guard",
    "error.target.unmounted",
    "error.process.locked",
  ]);

  const resolveActionSeverity = (parsed: ParsedKuraError): NotificationSeverity =>
    parsed.code && warningErrorCodes.has(parsed.code) ? "warning" : "error";

  const pushActionError = (err: unknown): void => {
    const parsed = formatActionError(err);
    pushNotification({
      title: parsed.summary,
      detail: parsed.detail,
      errorCode: parsed.code,
      severity: resolveActionSeverity(parsed),
    });
  };

  const formatRunErrorDetail = (rec: RunRecord): string | undefined => {
    if (!rec.errorCode) {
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
      const firstLine = rec.detailLog
        .split(/\r?\n/)
        .map((line) => line.trim())
        .find((line) => line.length > 0);
      if (firstLine) {
        params.detail = firstLine;
      }
    }
    return t(rec.errorCode, params);
  };

  const runSafe = async (action: () => Promise<void>) => {
    try {
      await action();
    } catch (error) {
      pushActionError(error);
    }
  };

  const setBusyKey = (key: string, active: boolean) =>
    setBusy((prev) => {
      if (active) {
        return { ...prev, [key]: true };
      }
      const next = { ...prev };
      delete next[key];
      return next;
    });

  const runBusy = (key: string, action: () => Promise<void>) => {
    setBusyKey(key, true);
    void runSafe(action).finally(() => setBusyKey(key, false));
  };

  const runOptimistic = (apply: () => void, task: () => Promise<void>, onError?: () => void) => {
    startTransition(async () => {
      apply();
      try {
        await task();
      } catch (error) {
        onError?.();
        pushActionError(error);
      }
    });
  };

  const acquireIdempotencyKey = (slot: string): string => {
    const existing = idempotencyKeysRef.current.get(slot);
    if (existing) {
      return existing;
    }
    const created = createIdempotencyKey(slot);
    idempotencyKeysRef.current.set(slot, created);
    return created;
  };

  const profileMap = useMemo(
    () => new Map(optimisticProfiles.map((p) => [p.id, p])),
    [optimisticProfiles],
  );
  const resolveProfileName = (id: string) => profileMap.get(id)?.name || id;
  const resolveTargetLabel = (profileId: string, targetId: string) => {
    const tgt = profileMap.get(profileId)?.targets.find((x) => x.id === targetId);
    return tgt ? t(`provider.${tgt.type}.name`) : targetId;
  };

  const latestRunByKey = useMemo(() => {
    const map = new Map<string, RunRecord>();
    for (const run of store.runs) {
      const key = `${run.profileId}:${run.targetId}`;
      if (!map.has(key)) {
        map.set(key, run);
      }
    }
    return map;
  }, [store.runs]);

  const runsSummary = useMemo(() => {
    let maxBytesProcessed = 0;
    let failedCount = 0;
    for (const run of store.runs) {
      if (run.bytesProcessed > maxBytesProcessed) {
        maxBytesProcessed = run.bytesProcessed;
      }
      if (run.status === "failed") {
        failedCount += 1;
      }
    }
    return {
      totalTargets: optimisticProfiles.reduce((acc, p) => acc + p.targets.length, 0),
      maxBytesProcessed,
      failedCount,
    };
  }, [store.runs, optimisticProfiles]);

  const selectedPathSet = useMemo(() => new Set(restore.selectedPaths), [restore.selectedPaths]);
  const effectiveSelectedProfileId = selectedProfileId || optimisticProfiles[0]?.id || "";
  const effectiveRestoreProfileId = restore.profileId || optimisticProfiles[0]?.id || "";
  const effectiveRestoreTargets = profileMap.get(effectiveRestoreProfileId)?.targets ?? [];
  const effectiveRestoreTargetId = effectiveRestoreTargets.some((t) => t.id === restore.targetId)
    ? restore.targetId
    : (effectiveRestoreTargets.find((t) => t.primary)?.id ?? effectiveRestoreTargets[0]?.id ?? "");
  const selectedProfile =
    profileMap.get(effectiveSelectedProfileId) ?? optimisticProfiles[0] ?? null;
  const activeProfile =
    draftProfile && selectedProfile && draftProfile.id === selectedProfile.id
      ? draftProfile
      : selectedProfile;
  const hasUnsavedChanges = Boolean(
    draftProfile &&
    selectedProfile &&
    draftProfile.id === selectedProfile.id &&
    dirtyTargetIds.size > 0,
  );

  const filteredFiles = useMemo(() => {
    const q = restore.filter.trim().toLowerCase();
    const ext = restore.extFilter.trim().toLowerCase().replace(/^\./, "");
    if (!q && !ext) {
      return restore.files;
    }
    return restore.files.filter((f) => {
      const p = f.path.toLowerCase();
      return (!q || p.includes(q)) && (!ext || p.endsWith(`.${ext}`));
    });
  }, [restore.files, restore.filter, restore.extFilter]);

  const filteredRuns = useMemo(
    () =>
      store.runs.filter(
        (r) =>
          (!diag.statusFilter || r.status === diag.statusFilter) &&
          (!diag.opFilter || r.operation === diag.opFilter),
      ),
    [store.runs, diag.statusFilter, diag.opFilter],
  );
  const expandedRun = diag.expandedRunId
    ? (filteredRuns.find((r) => r.id === diag.expandedRunId) ?? null)
    : null;

  const statusLabel = (st: string) => (isJa ? (STATUS_JA.get(st) ?? st) : st);
  const opLabel = (op: string) => (isJa ? (OP_JA.get(op) ?? op) : op);

  const handleSaveProfileOptimistic = (
    profile: Profile,
    initialPassword: string,
    initRepo: boolean,
    clearDraft = false,
  ) => {
    const exists = store.profiles.some((p) => p.id === profile.id);
    const optimisticList = exists
      ? store.profiles.map((p) => (p.id === profile.id ? profile : p))
      : [...store.profiles, profile];
    runOptimistic(
      () => applyOptimisticProfiles(optimisticList),
      async () => {
        const saved = await kuraApi.profile.save(profile, initialPassword, initRepo);
        const latestProfiles = getKuraSnapshot().profiles;
        const latestExists = latestProfiles.some((p) => p.id === saved.id);
        setStoreProfiles(
          latestExists
            ? latestProfiles.map((p) => (p.id === saved.id ? saved : p))
            : [...latestProfiles, saved],
        );
        setSelectedProfileId(saved.id);
        if (clearDraft || (draftProfile && draftProfile.id !== saved.id)) {
          setDraftProfile(null);
          setDirtyTargetIds(new Set());
        }
        pushNotification(`${saved.name} — ${t("profiles.save")}`, "success");
      },
    );
  };

  const handleDeleteProfileOptimistic = (profileId: string) => {
    const nextList = store.profiles.filter((p) => p.id !== profileId);
    runOptimistic(
      () => applyOptimisticProfiles(nextList),
      async () => {
        await kuraApi.profile.remove(profileId);
        setStoreProfiles(getKuraSnapshot().profiles.filter((p) => p.id !== profileId));
        if (draftProfile?.id === profileId || selectedProfile?.id === profileId) {
          setDraftProfile(null);
          setDirtyTargetIds(new Set());
        }
      },
    );
  };

  const handleToggleTargetOptimistic = (
    profile: Profile,
    targetId: string,
    mutate: (t: Profile["targets"][0], p?: Profile["targets"][0]) => Profile["targets"][0],
  ) => {
    const persisted = store.profiles.find((p) => p.id === profile.id) ?? profile;
    const primary = persisted.targets.find((tgt) => tgt.primary);
    const updatedPersisted: Profile = {
      ...persisted,
      targets: persisted.targets.map((tgt) => (tgt.id === targetId ? mutate(tgt, primary) : tgt)),
    };
    const prevDraft = draftProfile;
    if (prevDraft && prevDraft.id === updatedPersisted.id) {
      const draftPrimary = prevDraft.targets.find((tgt) => tgt.primary);
      setDraftProfile({
        ...prevDraft,
        targets: prevDraft.targets.map((tgt) =>
          tgt.id === targetId ? mutate(tgt, draftPrimary) : tgt,
        ),
      });
    }
    runOptimistic(
      () =>
        applyOptimisticProfiles(
          store.profiles.map((p) => (p.id === updatedPersisted.id ? updatedPersisted : p)),
        ),
      async () => {
        const saved = await kuraApi.profile.save(updatedPersisted, "", false);
        const latestProfiles = getKuraSnapshot().profiles;
        const latestExists = latestProfiles.some((p) => p.id === saved.id);
        setStoreProfiles(
          latestExists
            ? latestProfiles.map((p) => (p.id === saved.id ? saved : p))
            : [...latestProfiles, saved],
        );
      },
      () => setDraftProfile(prevDraft),
    );
  };

  const handleUpdateDismissOptimistic = (action: "skip" | "disable") => {
    const current = store.updateStatus;
    if (!current) {
      return;
    }
    const next: UpdateStatus =
      action === "skip"
        ? { ...current, skipped: true, available: false }
        : { ...current, checkEnabled: false, available: false };
    runOptimistic(
      () => applyOptimisticUpdateStatus(next),
      async () => {
        if (action === "skip" && current.release?.version) {
          await kuraApi.update.skipVersion(current.release.version);
        } else if (action === "disable") {
          await kuraApi.update.disableChecks();
        }
        setStoreUpdateStatus(next);
        await refreshKuraData();
      },
    );
  };

  const handleCheckForUpdates = () => {
    if (busy.updateCheck) {
      return;
    }
    setUpdateCheckResult(null);
    setBusyKey("updateCheck", true);
    void (async () => {
      try {
        const status = await kuraApi.update.checkNow();
        setStoreUpdateStatus(status);
        if (status.available && status.release) {
          setUpdateCheckResult(null);
          pushNotification(t("update.badge", { version: status.release.version }), "info");
        } else {
          setUpdateCheckResult("up_to_date");
          pushNotification(t("updates.up_to_date"), "info");
        }
      } catch (error) {
        const parsed = formatActionError(error);
        pushNotification({
          title: t("updates.check_failed"),
          description: parsed.summary,
          detail: parsed.detail,
          errorCode: parsed.code,
          severity: "error",
        });
      } finally {
        setBusyKey("updateCheck", false);
      }
    })();
  };

  const handleRunBackupNow = (profile: Profile, tgt: Profile["targets"][0]) => {
    const key = `${profile.id}:${tgt.id}`;
    if (getKuraSnapshot().activeProgress[key]) {
      return;
    }
    const slot = `backup:${key}`;
    const idempotencyKey = acquireIdempotencyKey(slot);
    setOptimisticProgress(key, {
      runId: `pending:${key}`,
      profileId: profile.id,
      targetId: tgt.id,
      percent: 0,
      bytesDone: 0,
      bytesTotal: 0,
      currentFile: ui("準備中…", "Preparing…"),
      speedBps: 0,
    });
    void (async () => {
      try {
        const rec = await kuraApi.backup.runNow(profile.id, tgt.id, idempotencyKey);
        setOptimisticProgress(key, null);
        const severity: NotificationSeverity =
          rec.status === "failed"
            ? "error"
            : rec.status === "warning" || rec.status === "skipped"
              ? "warning"
              : "success";
        pushNotification({
          title: `${profile.name}（${t(`provider.${tgt.type}.name`)}）: ${statusLabel(rec.status)}`,
          description: formatRunErrorDetail(rec),
          detail: rec.detailLog,
          errorCode: rec.errorCode,
          severity,
        });
        await refreshKuraData();
      } catch (error) {
        setOptimisticProgress(key, null);
        pushActionError(error);
      } finally {
        idempotencyKeysRef.current.delete(slot);
      }
    })();
  };

  const loadWithSwr = async <T,>(
    kind: "snapshots" | "files",
    cache: Map<string, T>,
    cacheKey: string,
    fetcher: () => Promise<T>,
    apply: (data: T) => void,
  ) => {
    const cached = cache.get(cacheKey);
    if (cached) {
      apply(cached);
    }
    const reqId = ++reqIdRef.current[kind];
    setBusyKey(kind, true);
    try {
      const fresh = await fetcher();
      if (reqIdRef.current[kind] !== reqId) {
        return;
      }
      cache.set(cacheKey, fresh);
      apply(fresh);
    } catch (error) {
      if (reqIdRef.current[kind] === reqId) {
        pushActionError(error);
      }
    } finally {
      if (reqIdRef.current[kind] === reqId) {
        setBusyKey(kind, false);
      }
    }
  };

  const executeRestore = async () => {
    if (busy.restore) {
      return;
    }
    const slot = `restore:${effectiveRestoreProfileId}:${effectiveRestoreTargetId}:${restore.selectedId}`;
    const idempotencyKey = acquireIdempotencyKey(slot);
    setBusyKey("restore", true);
    try {
      await runSafe(async () => {
        const out = await kuraApi.restore.restoreFiles(
          effectiveRestoreProfileId,
          effectiveRestoreTargetId,
          restore.selectedId,
          restore.destDir.trim(),
          restore.selectedPaths,
          restore.overwrite,
          idempotencyKey,
        );
        pushNotification(ui(`${out} へ復元しました`, `Restored to ${out}`), "success");
      });
    } finally {
      idempotencyKeysRef.current.delete(slot);
      setBusyKey("restore", false);
    }
  };

  const serviceErrorLabels: Record<ServiceKey, string> = {
    profiles: ui("バックアップ設定", "Profiles"),
    runs: ui("実行履歴", "Run history"),
    health: ui("動作環境", "Environment health"),
    presets: ui("定番フォルダー", "Preset folders"),
    mounts: ui("マウント一覧", "Active mounts"),
    update: ui("更新確認", "Update status"),
  };
  const activeServiceErrors = Object.entries(store.serviceErrors).filter(
    (entry): entry is [ServiceKey, string] => Boolean(entry[1]),
  );
  const profilesLoadBlocked = Boolean(
    store.serviceErrors.profiles && optimisticProfiles.length === 0,
  );
  const unreadDiagnostics = useMemo(
    () => computeUnreadDiagnostics(store.runs, store.health, store.diagnosticsRead),
    [store.runs, store.health, store.diagnosticsRead],
  );
  const resolveTargetStatus = (
    tgt: TargetConfig,
    prog: Progress | undefined,
    lastRun: RunRecord | undefined,
  ): TargetStatusInfo => {
    if (prog) {
      return {
        indicator: "running",
        badgeClass: "badge running",
        label: t("dashboard.status.running"),
      };
    }
    if (tgt.mode === "restore_only" || !tgt.enabled || !lastRun) {
      return {
        indicator: "muted",
        badgeClass: "badge",
        label: t("dashboard.status.idle"),
      };
    }
    switch (lastRun.status) {
      case "success":
        return {
          indicator: "ok",
          badgeClass: "badge ok",
          label: t("dashboard.status.success"),
        };
      case "warning":
        return {
          indicator: "warn",
          badgeClass: "badge warn",
          label: t("dashboard.status.warning"),
        };
      case "failed":
        return {
          indicator: "err",
          badgeClass: "badge err",
          label: t("dashboard.status.failed"),
        };
      case "skipped":
        return {
          indicator: "warn",
          badgeClass: "badge warn",
          label: statusLabel("skipped"),
        };
      case "canceled":
        return {
          indicator: "muted",
          badgeClass: "badge",
          label: statusLabel("canceled"),
        };
      default:
        return {
          indicator: "muted",
          badgeClass: "badge",
          label: t("dashboard.status.idle"),
        };
    }
  };

  const activeProgressList = Object.values(store.activeProgress);
  const firstActive = activeProgressList[0];
  const activeBackupText = !firstActive
    ? t("status.backups_idle")
    : activeProgressList.length === 1
      ? t("status.active_backup_single", {
          name: resolveProfileName(firstActive.profileId),
          percent: Math.round(firstActive.percent),
        })
      : t("status.active_backup_multi", {
          name: resolveProfileName(firstActive.profileId),
          others: activeProgressList.length - 1,
        });
  const activeBackupTitle =
    activeProgressList.length > 1
      ? activeProgressList
          .map((p) => `${resolveProfileName(p.profileId)} (${Math.round(p.percent)}%)`)
          .join(", ")
      : undefined;

  const rawAppVersion = (
    store.health?.appVersion ||
    optimisticUpdateStatus?.currentVersion ||
    ""
  ).trim();
  const displayVersion = rawAppVersion
    ? rawAppVersion.startsWith("v") || rawAppVersion === "dev"
      ? rawAppVersion
      : `v${rawAppVersion}`
    : "";

  const navTabs: ReadonlyArray<{
    value: NavTab;
    icon: ReactNode;
    label: string;
    badge?: ReactNode;
  }> = [
    {
      value: "dashboard",
      icon: <DashboardIcon />,
      label: t("nav.dashboard"),
      badge: activeProgressList.length > 0 && (
        <span className="badge ok">{activeProgressList.length}</span>
      ),
    },
    {
      value: "restore",
      icon: <RestoreIcon />,
      label: t("nav.restore"),
      badge: optimisticMounts.length > 0 && (
        <span className="badge ok">{optimisticMounts.length}</span>
      ),
    },
    {
      value: "profiles",
      icon: <ProfilesIcon />,
      label: t("nav.profiles"),
      badge: <span className="badge">{optimisticProfiles.length}</span>,
    },
    {
      value: "diagnostics",
      icon: <DiagnosticsIcon />,
      label: t("nav.diagnostics"),
      badge: unreadDiagnostics.total > 0 && (
        <span
          className={`badge ${unreadDiagnostics.unreadFailedCount > 0 || unreadDiagnostics.hasUnreadHealthIssue ? "err" : "warn"}`}
          data-testid="diagnostics-unread-badge"
        >
          {unreadDiagnostics.total > 99 ? "99+" : unreadDiagnostics.total}
        </span>
      ),
    },
  ];

  const renderDashboard = () => (
    <div className="scroll-y" style={{ paddingRight: 2 }}>
      {profilesLoadBlocked ? (
        <EmptyState
          card
          role="alert"
          title={ui("バックアップ設定を読み込めませんでした", "Unable to load backup profiles")}
          description={store.serviceErrors.profiles}
        >
          <Button
            data-variant="solid"
            disabled={store.revalidating}
            onClick={() => void refreshKuraData()}
          >
            {store.revalidating ? ui("再試行中…", "Retrying…") : ui("再試行", "Retry")}
          </Button>
        </EmptyState>
      ) : optimisticProfiles.length === 0 ? (
        <EmptyState card title={t("dashboard.no_profiles")} description={t("app.tagline")}>
          <div className="onboarding-steps">
            {(
              [
                [
                  "STEP 1",
                  ui("対象のフォルダーを選ぶ", "Pick folders to back up"),
                  ui(
                    "ドキュメントや写真など、大切なフォルダーをチェックで選びます。",
                    "Select Documents, Pictures, or any custom folder you want to protect.",
                  ),
                ],
                [
                  "STEP 2",
                  ui("保存先とパスワードを決める", "Choose destination & password"),
                  ui(
                    "パソコン内の別フォルダーや外付けドライブ、クラウドなどを指定し、暗号化パスワードを設定します。",
                    "Pick an external drive or cloud storage and set your encryption password.",
                  ),
                ],
                [
                  "STEP 3",
                  ui("あとは自動でおまかせ", "Automatic encrypted backups"),
                  ui(
                    "ホームからワンクリックで実行でき、過去の履歴からいつでも復元できます。",
                    "Run anytime from Home and restore individual files whenever needed.",
                  ),
                ],
              ] as const
            ).map(([num, title, desc]) => (
              <div key={num} className="card-nested stack onboarding-step">
                <span className="onboarding-step-num">{num}</span>
                <strong>{title}</strong>
                <span>{desc}</span>
              </div>
            ))}
          </div>
          <div className="row">
            <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
              <PlusIcon />
              {t("dashboard.setup_wizard")}
            </Button>
            <Button onClick={() => setShowConnectWizard(true)}>
              <LinkIcon />
              {t("profiles.connect_existing")}
            </Button>
          </div>
        </EmptyState>
      ) : (
        <>
          <div className="vault-summary" aria-label={t("nav.dashboard")}>
            {(
              [
                [
                  t("nav.profiles"),
                  String(optimisticProfiles.length),
                  `${runsSummary.totalTargets} ${ui("保存先", "destinations")}`,
                  true,
                  false,
                ],
                [
                  ui("保護データ量", "Protected data"),
                  formatBytes(runsSummary.maxBytesProcessed),
                  `+${formatBytes(store.runs[0]?.bytesAdded ?? 0)} ${ui("直近増分", "latest delta")}`,
                  false,
                  false,
                ],
                [
                  ui("直近の実行", "Latest run"),
                  store.runs[0]
                    ? store.runs[0].status === "success"
                      ? ui("正常", "Healthy")
                      : statusLabel(store.runs[0].status)
                    : t("dashboard.never"),
                  formatDateTime(store.runs[0]?.startedAt, store.lang),
                  false,
                  false,
                ],
                [
                  ui("耐量子 TLS", "Post-quantum TLS"),
                  store.health?.rclone.pqTlsReady ? ui("対応", "Ready") : "—",
                  store.health?.rclone.goVersion || "rclone",
                  false,
                  true,
                ],
              ] as const
            ).map(([label, value, meta, accent, monoMeta]) => (
              <div key={label} className="stack stat-card">
                <span className="stat-label">{label}</span>
                <span className={`stat-value${accent ? " accent" : ""}`}>{value}</span>
                <span className={`stat-meta${monoMeta ? " mono" : ""}`}>{meta}</span>
              </div>
            ))}
          </div>
          <div className="grid-2">
            {optimisticProfiles.map((profile) => (
              <div key={profile.id} className="card">
                <div className="row-between">
                  <strong>{profile.name}</strong>
                  <span className="badge mono">{profile.id}</span>
                </div>
                {profile.targets
                  .filter((tgt) => tgt.primary || tgt.enabled)
                  .map((tgt) => {
                    const key = `${profile.id}:${tgt.id}`;
                    const prog = store.activeProgress[key];
                    const lastRun = latestRunByKey.get(key);
                    const isRunning = Boolean(prog);
                    const isCanceling = Boolean(prog && busy[`cancel:${prog.runId}`]);
                    const targetStatus = resolveTargetStatus(tgt, prog, lastRun);
                    return (
                      <div key={tgt.id} className="target-row">
                        <div className="target-row-header">
                          <div className="target-row-info">
                            <StatusIndicator state={targetStatus.indicator} size={14} />
                            <div className="row-compact" style={{ gap: "4px 8px", minWidth: 0 }}>
                              <span>{t(`provider.${tgt.type}.name`)}</span>
                              <span className={targetStatus.badgeClass}>{targetStatus.label}</span>
                              <span className="badge">{t(`profiles.mode.${tgt.mode}`)}</span>
                              {lastRun?.errorCode === "error.target.unmounted" && (
                                <span className="badge warn">{t("dashboard.unmounted")}</span>
                              )}
                            </div>
                          </div>
                          <Button
                            className="target-row-action"
                            data-variant="solid"
                            disabled={tgt.mode === "restore_only" || !tgt.enabled || isRunning}
                            aria-busy={isRunning || undefined}
                            onClick={() => handleRunBackupNow(profile, tgt)}
                          >
                            {isRunning ? (
                              <StatusIndicator state="running" size={14} />
                            ) : (
                              <PlayIcon />
                            )}
                            {isRunning ? t("dashboard.running") : t("dashboard.run_now")}
                          </Button>
                        </div>
                        <div className="row target-meta">
                          <span>
                            {t("dashboard.last_run")}:{" "}
                            {lastRun
                              ? formatDateTime(lastRun.startedAt, store.lang)
                              : t("dashboard.never")}
                          </span>
                          <span>
                            {t("dashboard.next_run")}: {formatSchedule(tgt.schedule, store.lang)}
                          </span>
                        </div>
                        {prog && (
                          <div style={{ marginTop: 10 }}>
                            <SdkProgress
                              value={Math.min(100, Math.round(prog.percent))}
                              aria-label={ui(
                                `${profile.name} のバックアップ進捗`,
                                `Backup progress for ${profile.name}`,
                              )}
                            >
                              <ProgressTrack>
                                <ProgressIndicator />
                              </ProgressTrack>
                              <ProgressValue />
                            </SdkProgress>
                            <div
                              className="row-between"
                              style={{ fontSize: 12, marginTop: 4, flexWrap: "nowrap" }}
                            >
                              <span className="truncate-text" title={prog.currentFile}>
                                {prog.currentFile} ({formatBytes(prog.speedBps)}/s)
                              </span>
                              <Button
                                disabled={isCanceling || prog.runId.startsWith("pending:")}
                                onClick={() => {
                                  const runId = prog.runId;
                                  setBusyKey(`cancel:${runId}`, true);
                                  void runSafe(async () => {
                                    try {
                                      await kuraApi.backup.cancel(runId);
                                    } catch (error) {
                                      setBusyKey(`cancel:${runId}`, false);
                                      throw error;
                                    }
                                  });
                                }}
                              >
                                {isCanceling
                                  ? ui("キャンセル中…", "Canceling…")
                                  : t("dashboard.cancel")}
                              </Button>
                            </div>
                          </div>
                        )}
                      </div>
                    );
                  })}
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  );

  const renderRestore = () => (
    <div className="card flex-col" style={{ marginBottom: 0 }}>
      <div className="row card-nested guide-strip">
        {[
          ui("設定と保存先を選ぶ", "Choose plan & destination"),
          ui("「過去の履歴を読み込む」を押す", "Click Load Snapshots"),
          ui("復元したいファイルを選んで実行", "Select files and restore"),
        ].map((label, idx) => (
          <span key={label} style={{ display: "contents" }}>
            {idx > 0 && <span aria-hidden="true">→</span>}
            <span className="row-compact" style={{ gap: 6 }}>
              <span className="guide-num">{idx + 1}</span>
              <span>{label}</span>
            </span>
          </span>
        ))}
      </div>
      <div className="row" style={{ marginBottom: 14 }}>
        <SelectBox
          ariaLabel="Restore profile"
          value={effectiveRestoreProfileId}
          options={optimisticProfiles.map((p) => [p.id, p.name] as const)}
          onChange={(profileId) => {
            reqIdRef.current.snapshots += 1;
            reqIdRef.current.files += 1;
            reqIdRef.current.diff += 1;
            setBusyKey("snapshots", false);
            setBusyKey("files", false);
            setBusyKey("diff", false);
            const nextTargets = profileMap.get(profileId)?.targets ?? [];
            const nextTargetId =
              nextTargets.find((tgt) => tgt.primary)?.id ?? nextTargets[0]?.id ?? "";
            setRestore({
              ...EMPTY_RESTORE,
              profileId,
              targetId: nextTargetId,
              destDir: restore.destDir,
              overwrite: restore.overwrite,
            });
          }}
        />
        <SelectBox
          ariaLabel="Restore target"
          value={effectiveRestoreTargetId}
          options={effectiveRestoreTargets.map(
            (tgt) => [tgt.id, `${t(`provider.${tgt.type}.name`)} (${tgt.id})`] as const,
          )}
          onChange={(targetId) => {
            reqIdRef.current.snapshots += 1;
            reqIdRef.current.files += 1;
            reqIdRef.current.diff += 1;
            setBusyKey("snapshots", false);
            setBusyKey("files", false);
            setBusyKey("diff", false);
            patchRestore({
              targetId,
              snapshots: [],
              selectedId: "",
              compareId: "",
              files: [],
              selectedPaths: [],
              diff: [],
            });
          }}
        />
        <Button
          data-variant="solid"
          disabled={!effectiveRestoreProfileId || !effectiveRestoreTargetId || busy.snapshots}
          onClick={() =>
            effectiveRestoreProfileId &&
            effectiveRestoreTargetId &&
            void loadWithSwr(
              "snapshots",
              snapshotCacheRef.current,
              `${effectiveRestoreProfileId}:${effectiveRestoreTargetId}`,
              () =>
                kuraApi.restore.listSnapshots(effectiveRestoreProfileId, effectiveRestoreTargetId),
              (snapshots) => patchRestore({ snapshots }),
            )
          }
        >
          <RestoreIcon />
          {busy.snapshots ? ui("読み込み中…", "Loading…") : t("restore.select_snapshot")}
        </Button>
        {store.health?.fuse.supported && (
          <Button
            disabled={
              !store.health.fuse.available ||
              !effectiveRestoreProfileId ||
              !effectiveRestoreTargetId ||
              busy.mount
            }
            onClick={() =>
              runBusy("mount", async () => {
                const m = await kuraApi.restore.mount(
                  effectiveRestoreProfileId,
                  effectiveRestoreTargetId,
                );
                pushNotification(`${t("restore.mount")}: ${m.mountDir}`, "success");
                setStoreMounts(await kuraApi.restore.listMounts());
              })
            }
          >
            {busy.mount ? ui("マウント中…", "Mounting…") : t("restore.mount")}
          </Button>
        )}
      </div>

      <div className="scroll-y" style={{ paddingRight: 2 }}>
        {busy.snapshots && restore.snapshots.length === 0 ? (
          <SkeletonLines title />
        ) : restore.snapshots.length === 0 ? (
          <EmptyState
            title={ui("まだ履歴を読み込んでいません", "No backup history loaded yet")}
            description={ui(
              "上のプルダウンで設定と保存先を選び、「過去の履歴を読み込む」ボタンを押してください。",
              "Choose your backup plan and destination above, then click Load Snapshots.",
            )}
          />
        ) : (
          <div className="grid-2">
            <div className={`stack${busy.snapshots ? " is-refreshing" : ""}`}>
              <div className="table-scroll">
                <table>
                  <thead>
                    <tr>
                      <th>{ui("履歴ID", "ID")}</th>
                      <th>{ui("日時", "Time")}</th>
                      <th>{ui("パソコン名", "Host")}</th>
                      <th>{ui("容量", "Size")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {restore.snapshots.map((s) => (
                      <tr
                        key={s.id}
                        className="snapshot-row"
                        tabIndex={0}
                        aria-selected={restore.selectedId === s.id}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            e.currentTarget.click();
                          }
                        }}
                        onClick={() => {
                          patchRestore(
                            restore.selectedId === s.id
                              ? { selectedId: s.id }
                              : { selectedId: s.id, selectedPaths: [] },
                          );
                          void loadWithSwr(
                            "files",
                            fileCacheRef.current,
                            `${effectiveRestoreProfileId}:${effectiveRestoreTargetId}:${s.id}`,
                            () =>
                              kuraApi.restore.listFiles(
                                effectiveRestoreProfileId,
                                effectiveRestoreTargetId,
                                s.id,
                              ),
                            (files) => patchRestore({ files }),
                          );
                        }}
                      >
                        <td>
                          <code>{s.shortId}</code>
                        </td>
                        <td>{formatDateTime(s.time, store.lang)}</td>
                        <td>{s.hostname}</td>
                        <td>{formatBytes(s.size ?? 0)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>

              <DisclosureSection
                label={t("restore.diff")}
                badge={
                  restore.diff.length > 0 && <span className="badge">{restore.diff.length}</span>
                }
              >
                <div className="stack" style={{ marginTop: 8 }}>
                  <div className="row">
                    <SelectBox
                      ariaLabel="Compare snapshot"
                      value={restore.compareId}
                      options={[
                        ["", ui("比較する履歴を選択", "Select snapshot to compare")],
                        ...restore.snapshots.map(
                          (s) =>
                            [s.id, `${s.shortId} (${formatDateTime(s.time, store.lang)})`] as const,
                        ),
                      ]}
                      onChange={(compareId) => patchRestore({ compareId })}
                    />
                    <Button
                      disabled={!restore.selectedId || !restore.compareId || busy.diff}
                      onClick={() => {
                        const reqId = ++reqIdRef.current.diff;
                        setBusyKey("diff", true);
                        void (async () => {
                          try {
                            const diff = await kuraApi.restore.diff(
                              effectiveRestoreProfileId,
                              effectiveRestoreTargetId,
                              restore.compareId,
                              restore.selectedId,
                            );
                            if (reqIdRef.current.diff !== reqId) {
                              return;
                            }
                            patchRestore({ diff });
                          } catch (error) {
                            if (reqIdRef.current.diff === reqId) {
                              pushActionError(error);
                            }
                          } finally {
                            if (reqIdRef.current.diff === reqId) {
                              setBusyKey("diff", false);
                            }
                          }
                        })();
                      }}
                    >
                      {busy.diff ? ui("比較中…", "Comparing…") : t("restore.diff")}
                    </Button>
                  </div>
                  {restore.diff.length > 0 && (
                    <div className="card-nested pre-box" style={{ maxHeight: 180 }}>
                      {restore.diff.map((d) => `${d.modifier}  ${d.path}`).join("\n")}
                    </div>
                  )}
                </div>
              </DisclosureSection>
            </div>

            <div className={`stack${busy.files ? " is-refreshing" : ""}`}>
              <Input
                aria-label={ui("ファイル名で絞り込み", "Filter files")}
                maxLength={INPUT_LIMITS.patternMaxLen}
                placeholder={ui("ファイル名で絞り込み", "Filter files")}
                value={restore.filter}
                onChange={(e) => patchRestore({ filter: e.target.value })}
              />
              <DisclosureSection
                label={ui("拡張子フィルタ", "Extension filter")}
                badge={restore.extFilter && <span className="badge ok">.{restore.extFilter}</span>}
              >
                <div style={{ marginTop: 8 }}>
                  <Input
                    aria-label={ui("拡張子で絞り込み", "Filter by extension")}
                    maxLength={24}
                    placeholder={ui("例：pdf, jpg, md", "e.g. pdf, jpg, md")}
                    value={restore.extFilter}
                    onChange={(e) => patchRestore({ extFilter: e.target.value })}
                  />
                </div>
              </DisclosureSection>

              {busy.files && restore.files.length === 0 ? (
                <SkeletonLines />
              ) : filteredFiles.length === 0 ? (
                <EmptyState
                  icon={false}
                  compact
                  description={ui("表示するファイルがありません", "No files to display")}
                >
                  {(restore.filter || restore.extFilter) && (
                    <Button onClick={() => patchRestore({ filter: "", extFilter: "" })}>
                      {ui("絞り込みを解除", "Clear filter")}
                    </Button>
                  )}
                </EmptyState>
              ) : (
                <VirtualList
                  items={filteredFiles}
                  itemHeight={32}
                  viewportHeight={224}
                  ariaLabel="Snapshot files"
                  getKey={(f) => f.path}
                  renderItem={(f) => (
                    <CheckRow
                      style={{ width: "100%", minWidth: 0, flexWrap: "nowrap" }}
                      checked={selectedPathSet.has(f.path)}
                      onChange={(checked) =>
                        patchRestore({
                          selectedPaths: checked
                            ? [...restore.selectedPaths, f.path]
                            : restore.selectedPaths.filter((x) => x !== f.path),
                        })
                      }
                    >
                      <span className="truncate-text" title={f.path}>
                        {f.path} ({formatBytes(f.size)})
                      </span>
                    </CheckRow>
                  )}
                />
              )}

              <LabeledField
                label={ui("復元先フォルダーのパスを入力", "Destination folder path")}
                help={{
                  buttonLabel: ui("復元先フォルダーのヘルプ", "Help for restore folder"),
                  title: ui("安全な別フォルダーへの復元", "Restoring to a separate folder"),
                  body: ui(
                    "現在のファイルを壊さないよう、まずは別のフォルダーへ取り出して中身を確認するのがおすすめです。",
                    "Restoring to a separate folder lets you inspect recovered files safely without touching current files.",
                  ),
                  example: "~/kura-restore",
                }}
              >
                <Input
                  disabled={restore.overwrite}
                  value={restore.destDir}
                  onChange={(e) => patchRestore({ destDir: e.target.value })}
                  placeholder={ui("例：~/kura-restore", "e.g. ~/kura-restore")}
                />
              </LabeledField>

              <DisclosureSection
                label={ui("高度な復元オプション", "Advanced restore options")}
                badge={restore.overwrite && <span className="badge warn">ON</span>}
              >
                <div className="row-compact" style={{ marginTop: 8 }}>
                  <CheckRow
                    checked={restore.overwrite}
                    onChange={(overwrite) => patchRestore({ overwrite })}
                  >
                    <span>{t("restore.overwrite")}</span>
                  </CheckRow>
                  <FieldHelp
                    buttonLabel={ui("上書き復元のヘルプ", "Help for overwrite restore")}
                    title={ui("元の場所へ上書き復元とは", "Overwrite original files")}
                    body={ui(
                      "チェックを入れると、復元先フォルダーではなく元の場所に直接戻します。実行前に確認画面が出ます。",
                      "When checked, files are restored directly to their original paths after a confirmation prompt.",
                    )}
                  />
                </div>
              </DisclosureSection>

              <Button
                data-variant="solid"
                className={restore.overwrite ? "btn-danger-solid" : undefined}
                disabled={
                  busy.restore ||
                  !restore.selectedId ||
                  (!restore.overwrite && restore.destDir.trim().length === 0)
                }
                onClick={() =>
                  restore.overwrite
                    ? setConfirmSpec({
                        title: t("restore.overwrite"),
                        description: t("restore.overwrite_confirm"),
                        confirmLabel: t("restore.overwrite"),
                        onConfirm: () => void executeRestore(),
                      })
                    : void executeRestore()
                }
              >
                {busy.restore
                  ? ui("復元中…", "Restoring…")
                  : restore.overwrite
                    ? t("restore.overwrite")
                    : t("restore.to_folder")}
              </Button>
            </div>
          </div>
        )}
      </div>
    </div>
  );

  const renderProfiles = () => {
    const primaryTarget = activeProfile?.targets.find((tgt) => tgt.primary);
    const hasLocal = activeProfile?.targets.some((tgt) => tgt.type === "local") ?? false;
    const hasGDrive = activeProfile?.targets.some((tgt) => tgt.type === "gdrive") ?? false;
    const addTarget = (type: "local" | "gdrive") => {
      if (!activeProfile) {
        return;
      }
      const next = createSecondaryTarget(
        activeProfile.id,
        type,
        activeProfile.targets.map((x) => x.id),
      );
      handleSaveProfileOptimistic(
        { ...activeProfile, targets: [...activeProfile.targets, next] },
        "",
        false,
        true,
      );
    };

    return (
      <div className="split-pane">
        <aside className="card stack scroll-y sidebar-pane" style={{ marginBottom: 0 }}>
          <div className="stack" style={{ gap: 8 }}>
            <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
              <PlusIcon />
              {t("profiles.new")}
            </Button>
            <Button onClick={() => setShowConnectWizard(true)}>
              <LinkIcon />
              {t("profiles.connect_existing")}
            </Button>
          </div>
          <hr className="sidebar-divider" />
          <div className="sidebar-section">
            <div className="sidebar-section-title">
              {ui("バックアップ設定の一覧", "Backup plans")}
            </div>
            {optimisticProfiles.length === 0 ? (
              <EmptyState icon={false} compact description={t("dashboard.no_profiles")} />
            ) : (
              <div className="sidebar-nav-list">
                {optimisticProfiles.map((p) => (
                  <button
                    key={p.id}
                    type="button"
                    className="row-between profile-nav-item"
                    aria-current={selectedProfile?.id === p.id ? "true" : undefined}
                    onClick={() => {
                      if (selectedProfile?.id !== p.id) {
                        setDraftProfile(null);
                        setDirtyTargetIds(new Set());
                      }
                      setSelectedProfileId(p.id);
                    }}
                  >
                    <span className="truncate-text">{p.name}</span>
                    <span className="badge mono">{p.targets.length}</span>
                  </button>
                ))}
              </div>
            )}
          </div>
        </aside>

        <section className="flex-col profile-detail-pane">
          {activeProfile ? (
            <div className="card flex-col profile-detail-card" style={{ marginBottom: 0 }}>
              <div className="row-between profile-detail-header">
                <div className="row-compact">
                  <h3 style={{ margin: 0 }}>{activeProfile.name}</h3>
                  {hasUnsavedChanges && (
                    <span className="badge warn">{ui("未保存の編集あり", "Unsaved edits")}</span>
                  )}
                </div>
                <div className="row-compact">
                  <Button
                    className="btn-danger"
                    onClick={() =>
                      setConfirmSpec({
                        title: t("profiles.delete"),
                        description: ui(
                          `設定「${activeProfile.name}」を削除しますか？（保存先にあるバックアップデータ自体は消去されません）`,
                          `Delete backup plan "${activeProfile.name}"? Existing backup data at the destination will not be erased.`,
                        ),
                        confirmLabel: t("profiles.delete"),
                        onConfirm: () => handleDeleteProfileOptimistic(activeProfile.id),
                      })
                    }
                  >
                    {t("profiles.delete")}
                  </Button>
                  <Button
                    onClick={() =>
                      void runSafe(async () => {
                        pushNotification(
                          (await kuraApi.profile.exportToml(activeProfile.id)).slice(0, 160),
                          "info",
                        );
                      })
                    }
                  >
                    {t("profiles.import_export")}
                  </Button>
                </div>
              </div>

              <div className="scroll-y profile-detail-scroll">
                <div className="stack" style={{ paddingTop: 12 }}>
                  {activeProfile.targets.map((tgt) => {
                    const savedTarget = selectedProfile?.targets.find((x) => x.id === tgt.id);
                    const effectiveRetention =
                      !tgt.primary && (tgt.inheritRetention ?? true) && primaryTarget
                        ? primaryTarget.retention
                        : tgt.retention;
                    const switches: ReadonlyArray<
                      readonly [string, string, boolean, (checked: boolean) => void]
                    > = [
                      [
                        ui("この予備の保存先を有効にする", "Enable this destination"),
                        ui(
                          "オンにすると即時反映され、自動バックアップの対象に含まれます。",
                          "Takes effect immediately and includes this destination in scheduled backups.",
                        ),
                        tgt.enabled,
                        (checked) =>
                          handleToggleTargetOptimistic(activeProfile, tgt.id, (x) => ({
                            ...x,
                            enabled: checked,
                          })),
                      ],
                      [
                        t("profiles.inherit_selection"),
                        ui(
                          "オフにすると、この保存先だけの対象フォルダーや除外ルールを個別に編集できます。",
                          "Turn off to edit separate folders and exclusions for this destination.",
                        ),
                        tgt.inheritSelection ?? true,
                        (checked) =>
                          handleToggleTargetOptimistic(activeProfile, tgt.id, (x, p) =>
                            !checked && p
                              ? {
                                  ...x,
                                  inheritSelection: false,
                                  selection: {
                                    ...p.selection,
                                    paths: [...p.selection.paths],
                                    include: [...p.selection.include],
                                    exclude: [...p.selection.exclude],
                                  },
                                }
                              : { ...x, inheritSelection: checked },
                          ),
                      ],
                      [
                        t("profiles.inherit_retention"),
                        ui(
                          "オフにすると、この保存先だけの世代数（日次・週次・月次）を個別に設定できます。",
                          "Turn off to configure separate daily, weekly, and monthly counts.",
                        ),
                        tgt.inheritRetention ?? true,
                        (checked) =>
                          handleToggleTargetOptimistic(activeProfile, tgt.id, (x, p) =>
                            !checked && p
                              ? { ...x, inheritRetention: false, retention: { ...p.retention } }
                              : { ...x, inheritRetention: checked },
                          ),
                      ],
                    ];

                    return (
                      <div key={tgt.id} className="card-nested stack">
                        <div className="row-between">
                          <strong>
                            {tgt.primary
                              ? t("profiles.local_baseline")
                              : t("profiles.additional_destinations")}{" "}
                            — {t(`provider.${tgt.type}.name`)}
                          </strong>
                          <div className="row-compact">
                            {!tgt.primary && (
                              <Button
                                className="btn-danger"
                                onClick={() => {
                                  const label = t(`provider.${tgt.type}.name`);
                                  setConfirmSpec({
                                    title: ui("予備の保存先を削除", "Remove destination"),
                                    description: ui(
                                      `保存先「${label}」をこの設定から削除しますか？（保存先にあるバックアップデータ自体は消去されません）`,
                                      `Remove destination "${label}" from this plan? Existing backup data will not be erased.`,
                                    ),
                                    confirmLabel: ui("この保存先を削除", "Remove"),
                                    onConfirm: () => {
                                      const persisted =
                                        store.profiles.find((p) => p.id === activeProfile.id) ??
                                        activeProfile;
                                      handleSaveProfileOptimistic(
                                        {
                                          ...persisted,
                                          targets: persisted.targets.filter((x) => x.id !== tgt.id),
                                        },
                                        "",
                                        false,
                                        true,
                                      );
                                    },
                                  });
                                }}
                              >
                                {ui("この保存先を削除", "Remove")}
                              </Button>
                            )}
                            <Button
                              disabled={busy.scan}
                              onClick={() =>
                                runBusy("scan", async () =>
                                  setDryRunScan(
                                    await kuraApi.profile.dryRunScan(activeProfile.id, tgt.id),
                                  ),
                                )
                              }
                            >
                              {busy.scan ? ui("確認中…", "Scanning…") : t("profiles.dry_run_scan")}
                            </Button>
                            <Button
                              disabled={busy.forget}
                              onClick={() =>
                                runBusy("forget", async () =>
                                  setDryRunForget(
                                    await kuraApi.profile.dryRunForget(activeProfile.id, tgt.id),
                                  ),
                                )
                              }
                            >
                              {busy.forget
                                ? ui("確認中…", "Checking…")
                                : t("profiles.dry_run_forget")}
                            </Button>
                          </div>
                        </div>

                        {!tgt.primary && (
                          <div className="setting-list">
                            {switches.map(([title, description, checked, onCheckedChange]) => (
                              <SettingSwitchRow
                                key={title}
                                title={title}
                                description={description}
                                checked={checked}
                                onCheckedChange={onCheckedChange}
                              />
                            ))}
                          </div>
                        )}

                        <Collapsible>
                          <div className="row-between disclosure-bar">
                            <CollapsibleTrigger className="disclosure-trigger">
                              <ChevronIcon />
                              <span>
                                {ui("詳細設定を編集", "Edit settings")} ·{" "}
                                {ui("自動実行", "Schedule")}:{" "}
                                {formatSchedule(tgt.schedule, store.lang)}
                              </span>
                            </CollapsibleTrigger>
                            <span className="disclosure-retention">
                              {ui("保存期間", "Retention")}:{" "}
                              <RetentionPopover retention={effectiveRetention} lang={store.lang} />
                            </span>
                          </div>
                          <CollapsiblePanel>
                            <TargetEditor
                              target={tgt}
                              onSaveDefaultExclude={saveStoreDefaultExcludePatterns}
                              primary={primaryTarget}
                              lang={store.lang}
                              isDirty={hasUnsavedChanges && dirtyTargetIds.has(tgt.id)}
                              onChange={(nextTarget) => {
                                setDraftProfile({
                                  ...activeProfile,
                                  targets: activeProfile.targets.map((x) =>
                                    x.id === tgt.id ? nextTarget : x,
                                  ),
                                });
                                setDirtyTargetIds((prev) => new Set(prev).add(tgt.id));
                              }}
                              onSave={() =>
                                handleSaveProfileOptimistic(activeProfile, "", false, true)
                              }
                              onReset={() => {
                                if (!savedTarget) {
                                  return;
                                }
                                const nextDirty = new Set(dirtyTargetIds);
                                nextDirty.delete(tgt.id);
                                setDirtyTargetIds(nextDirty);
                                if (nextDirty.size === 0) {
                                  setDraftProfile(null);
                                } else {
                                  setDraftProfile({
                                    ...activeProfile,
                                    targets: activeProfile.targets.map((x) =>
                                      x.id === tgt.id ? savedTarget : x,
                                    ),
                                  });
                                }
                              }}
                            />
                          </CollapsiblePanel>
                        </Collapsible>
                      </div>
                    );
                  })}

                  {(!hasLocal || !hasGDrive) && (
                    <div className="row-compact">
                      {!hasLocal && (
                        <Button onClick={() => addTarget("local")}>
                          <PlusIcon />{" "}
                          {ui("パソコン・外付けドライブを追加", "Add Local / External Drive")}
                        </Button>
                      )}
                      {!hasGDrive && (
                        <Button onClick={() => addTarget("gdrive")}>
                          <PlusIcon /> {ui("Google ドライブを追加", "Add Google Drive")}
                        </Button>
                      )}
                    </div>
                  )}

                  {dryRunScan && (
                    <div className="card-nested pre-box">
                      {ui(
                        `対象: ${dryRunScan.includedFiles.length}件 (${formatBytes(dryRunScan.totalBytes)}) | 除外: ${dryRunScan.excludedCount}件 | スキップ: ${dryRunScan.skippedPaths.length}件`,
                        `Included: ${dryRunScan.includedFiles.length} (${formatBytes(dryRunScan.totalBytes)}) | Excluded: ${dryRunScan.excludedCount} | Skipped: ${dryRunScan.skippedPaths.length}`,
                      )}
                    </div>
                  )}
                  {dryRunForget && (
                    <div className="card-nested pre-box">
                      {ui(
                        `保持: ${dryRunForget.keptSnapshots.length}件 | 削除予定: ${dryRunForget.removedSnapshots.length}件 | 安全ガード: ${dryRunForget.guardTriggered ? "発動" : "待機"}`,
                        `Keep: ${dryRunForget.keptSnapshots.length} | Remove: ${dryRunForget.removedSnapshots.length} | Guard: ${String(dryRunForget.guardTriggered)}`,
                      )}
                    </div>
                  )}
                </div>
              </div>
            </div>
          ) : (
            <EmptyState card title={t("dashboard.no_profiles")}>
              <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                <PlusIcon />
                {t("dashboard.setup_wizard")}
              </Button>
            </EmptyState>
          )}
        </section>
      </div>
    );
  };

  const renderDiagnostics = () => {
    const h = store.health;
    const rcloneStatusNode: ReactNode = !h?.rclone.available ? (
      ui("未検出", "Missing")
    ) : h.rclone.pqTlsReady ? (
      t("diagnostics.pq_tls_ready", { go_version: h.rclone.goVersion || "unknown" })
    ) : (
      <span className="env-status-error">
        <span>
          {t("diagnostics.pq_tls_not_ready", { go_version: h.rclone.goVersion || "unknown" })}
        </span>
        <FieldHelp
          tone="error"
          buttonLabel={ui(
            "耐量子暗号通信（PQ-TLS）への対応方法",
            "How to enable post-quantum TLS (PQ-TLS)",
          )}
          title={ui(
            "耐量子暗号通信（PQ-TLS）に対応するには",
            "How to enable post-quantum TLS (PQ-TLS)",
          )}
          body={ui(
            "表示されている Go バージョンは、Kura 本体ではなく OS 上の外部コマンド「rclone」をビルドした Go のバージョンです。Go 1.24 以降でビルドされた最新の rclone へ更新すると耐量子ハイブリッド鍵交換（ML-KEM）が有効になります（apt 版などは古い Go でビルドされていることがあります）。",
            "The Go version shown here is the toolchain used to build the external rclone binary (not Kura itself). Update rclone to a release built with Go 1.24 or newer to enable post-quantum hybrid key exchange (ML-KEM).",
          )}
          example={ui(
            "公式版を導入: curl https://rclone.org/install.sh | sudo bash\n公式版を更新: sudo rclone selfupdate",
            "Install official rclone: curl https://rclone.org/install.sh | sudo bash\nUpdate official rclone: sudo rclone selfupdate",
          )}
        />
      </span>
    );

    const envRows: Array<readonly [string, ReactNode]> = h
      ? [
          ["restic", h.restic.available ? h.restic.version : ui("未検出", "Missing")],
          ["rclone / PQ-TLS", rcloneStatusNode],
          [
            "FUSE",
            h.fuse.supported
              ? h.fuse.available
                ? h.fuse.binary
                : ui("未インストール", "Not installed")
              : ui("非対応", "Unsupported"),
          ],
          [
            ui("自動実行（スケジューラー）", "Scheduler"),
            h.schedulerOk ? h.schedulerNote : ui("利用不可", "Unavailable"),
          ],
        ]
      : [];

    return (
      <div className="flex-col" style={{ gap: 16 }}>
        <div className="grid-2" style={{ flexShrink: 0 }}>
          <div className="card" style={{ marginBottom: 0 }}>
            <h3 style={{ marginTop: 0 }}>{t("diagnostics.env_health")}</h3>
            {envRows.length > 0 ? (
              <div className="table-scroll">
                <table className="kv-table">
                  <tbody>
                    {envRows.map(([k, v]) => (
                      <tr key={k}>
                        <td>{k}</td>
                        <td>{v}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : store.serviceErrors.health ? (
              <p className="field-hint" style={{ margin: 0 }}>
                {ui(
                  "動作環境情報を取得できませんでした。上の「再試行」から再取得してください。",
                  "Unable to load environment health. Use Retry above to try again.",
                )}
              </p>
            ) : (
              <SkeletonLines />
            )}
          </div>

          <div className="card stack" style={{ marginBottom: 0 }}>
            <div className="row-compact field-label-row">
              <h3 style={{ margin: 0 }}>{t("diagnostics.export_zip")}</h3>
              <FieldHelp
                buttonLabel={ui("不具合報告用データのヘルプ", "Help for diagnostic export")}
                title={ui("不具合報告用データとは", "What is included in diagnostic ZIP?")}
                body={ui(
                  "動作環境や実行ログを 1 つの ZIP にまとめます。暗号化パスワードは一切含まれません。",
                  "Bundles environment info and logs into a single ZIP without any passwords.",
                )}
                example="~/kura-diag.zip"
              />
            </div>
            <LabeledField label={ui("保存先のファイルパス", "Output ZIP path")}>
              <Input
                maxLength={INPUT_LIMITS.pathMaxLen}
                value={diag.outPath}
                onChange={(e) => patchDiag({ outPath: e.target.value })}
                placeholder={ui("例：~/kura-diag.zip", "e.g. ~/kura-diag.zip")}
              />
            </LabeledField>
            <CheckRow
              checked={diag.anonymizePaths}
              onChange={(anonymizePaths) => patchDiag({ anonymizePaths })}
            >
              <span>{t("diagnostics.anonymize_paths")}</span>
            </CheckRow>
            <div className="row">
              <Button
                data-variant="solid"
                disabled={diag.outPath.trim().length === 0 || busy.diag}
                onClick={() =>
                  runBusy("diag", async () => {
                    const out = diag.outPath.trim();
                    await kuraApi.system.exportDiagnosticZip(out, diag.anonymizePaths);
                    pushNotification(ui(`${out} へ保存しました`, `Exported ${out}`), "success");
                  })
                }
              >
                {busy.diag ? ui("保存中…", "Exporting…") : t("diagnostics.export_zip")}
              </Button>
              {selectedProfile && (
                <Button
                  disabled={busy.recovery}
                  onClick={() =>
                    runBusy("recovery", async () =>
                      patchDiag({
                        recoverySheet: await kuraApi.system.getRecoverySheet(
                          selectedProfile.id,
                          selectedProfile.targets[0]?.id ?? "local",
                        ),
                      }),
                    )
                  }
                >
                  {busy.recovery ? ui("生成中…", "Loading…") : t("diagnostics.recovery_sheet")}
                </Button>
              )}
            </div>
            {diag.recoverySheet && (
              <div className="card-nested pre-box">{diag.recoverySheet.markdown}</div>
            )}
          </div>
        </div>

        <div className="card flex-col stack" style={{ marginBottom: 0 }}>
          <div className="history-header">
            <h3 style={{ margin: 0 }}>{t("diagnostics.history")}</h3>
            <div className="history-filters">
              <SelectBox
                ariaLabel="Filter status"
                value={diag.statusFilter}
                options={[
                  ["", ui("すべての結果", "All statuses")],
                  ["success", ui("成功", "success")],
                  ["warning", ui("警告", "warning")],
                  ["failed", ui("失敗", "failed")],
                  ["skipped", ui("スキップ", "skipped")],
                ]}
                onChange={(statusFilter) => patchDiag({ statusFilter })}
              />
              <SelectBox
                ariaLabel="Filter operation"
                value={diag.opFilter}
                options={[
                  ["", ui("すべての作業", "All operations")],
                  ["backup", ui("バックアップ", "backup")],
                  ["prune", ui("古い履歴の整理", "prune")],
                  ["check", ui("整合性チェック", "check")],
                  ["restore", ui("復元", "restore")],
                ]}
                onChange={(opFilter) => patchDiag({ opFilter })}
              />
              {(diag.statusFilter || diag.opFilter) && (
                <Button
                  className="btn-compact"
                  onClick={() => patchDiag({ statusFilter: "", opFilter: "" })}
                >
                  {ui("絞り込みを解除", "Reset filters")}
                </Button>
              )}
            </div>
          </div>

          {filteredRuns.length === 0 ? (
            <EmptyState title={t("diagnostics.history")} description={t("dashboard.never")}>
              {(diag.statusFilter || diag.opFilter) && (
                <Button onClick={() => patchDiag({ statusFilter: "", opFilter: "" })}>
                  {ui("絞り込みを解除", "Reset filters")}
                </Button>
              )}
            </EmptyState>
          ) : (
            <>
              <VirtualList
                items={filteredRuns}
                itemHeight={40}
                viewportHeight={expandedRun ? 200 : 340}
                ariaLabel="Run history"
                getKey={(r) => r.id}
                renderItem={(r) => {
                  const profName = resolveProfileName(r.profileId);
                  const tgtLabel = resolveTargetLabel(r.profileId, r.targetId);
                  const isExpanded = diag.expandedRunId === r.id;
                  return (
                    <button
                      type="button"
                      className="history-row history-row-btn"
                      aria-expanded={isExpanded}
                      onClick={() => patchDiag({ expandedRunId: isExpanded ? null : r.id })}
                    >
                      <span
                        className="truncate-text"
                        title={formatDateTime(r.startedAt, store.lang)}
                      >
                        {formatDateTime(r.startedAt, store.lang)}
                      </span>
                      <span
                        className="truncate-text"
                        title={`${profName} / ${tgtLabel} (${opLabel(r.operation)})`}
                      >
                        {profName} / {tgtLabel}（{opLabel(r.operation)}）
                      </span>
                      <span
                        className={`badge ${r.status === "success" ? "ok" : r.status === "failed" ? "err" : "warn"}`}
                      >
                        {statusLabel(r.status)}
                      </span>
                      <span style={{ whiteSpace: "nowrap" }}>
                        {ui("スキップ", "skipped")}: {r.skippedCount}
                      </span>
                    </button>
                  );
                }}
              />
              {expandedRun && (
                <div className="card-nested stack" style={{ padding: "12px 14px" }}>
                  <div className="row-between">
                    <strong>
                      {resolveProfileName(expandedRun.profileId)} /{" "}
                      {resolveTargetLabel(expandedRun.profileId, expandedRun.targetId)}
                    </strong>
                    <Button
                      className="btn-compact"
                      onClick={() => patchDiag({ expandedRunId: null })}
                    >
                      {ui("閉じる", "Close")}
                    </Button>
                  </div>
                  <dl className="detail-grid" style={{ marginTop: 0 }}>
                    <dt>{ui("ファイル内訳", "Files")}</dt>
                    <dd>
                      {ui(
                        `新規 ${expandedRun.filesNew} / 変更 ${expandedRun.filesChanged} / 未変更 ${expandedRun.filesUnmodified}`,
                        `new ${expandedRun.filesNew} / changed ${expandedRun.filesChanged} / unmodified ${expandedRun.filesUnmodified}`,
                      )}
                    </dd>
                    <dt>{ui("データ量", "Bytes")}</dt>
                    <dd>
                      {ui(
                        `増分 ${formatBytes(expandedRun.bytesAdded)} / 合計 ${formatBytes(expandedRun.bytesProcessed)}`,
                        `added ${formatBytes(expandedRun.bytesAdded)} / processed ${formatBytes(expandedRun.bytesProcessed)}`,
                      )}
                    </dd>
                    {expandedRun.errorCode && (
                      <>
                        <dt>{ui("エラー内容", "Error summary")}</dt>
                        <dd>{formatRunErrorDetail(expandedRun)}</dd>
                        <dt>{ui("エラーコード", "Error code")}</dt>
                        <dd>{expandedRun.errorCode}</dd>
                      </>
                    )}
                  </dl>
                  {expandedRun.detailLog && (
                    <RunDetailLogCollapsible detail={expandedRun.detailLog} lang={store.lang} />
                  )}
                </div>
              )}
            </>
          )}
        </div>
      </div>
    );
  };

  return (
    <Tabs
      className="app-shell"
      value={tab}
      onValueChange={(next) => {
        if (!next) {
          return;
        }
        setDiagnosticsTabActive(next === "diagnostics");
        startTransition(() => setTab(next));
      }}
    >
      <header className="row-between top-nav">
        <div className="row">
          <span className="row-compact brand">
            <KuraMarkIcon />
            <span>{t("app.name")}</span>
          </span>
          <TabsList aria-label={t("app.name")}>
            {navTabs.map((item) => (
              <TabsTab key={item.value} value={item.value}>
                <span className="row-compact tab-label">
                  {item.icon}
                  <span>{item.label}</span>
                  {item.badge}
                </span>
              </TabsTab>
            ))}
          </TabsList>
        </div>
        <div className="row-compact" style={{ flexShrink: 0 }}>
          <SelectBox
            ariaLabel={ui("テーマ", "Theme")}
            value={store.theme}
            options={[
              ["system", ui("システム（既定）", "System (Default)")],
              ["light", ui("ライト", "Light")],
              ["dark", ui("ダーク", "Dark")],
            ]}
            onChange={(v) =>
              (v === "system" || v === "light" || v === "dark") && changeStoreTheme(v)
            }
          />
          <SelectBox
            ariaLabel={ui("言語", "Language")}
            value={store.lang}
            options={[
              ["ja", "日本語"],
              ["en", "English"],
            ]}
            onChange={(v) => (v === "ja" || v === "en") && changeStoreLanguage(v)}
          />
        </div>
      </header>

      <main ref={workspaceCleanupRef} className="flex-col main-content" aria-busy={isPending}>
        <div className="flex-col page-frame">
          {activeServiceErrors.length > 0 && !profilesLoadBlocked && (
            <div className="card row-between banner banner-error" role="alert">
              <span className="banner-text">
                {ui(
                  `一部データの取得に失敗しました（${activeServiceErrors.map(([k]) => serviceErrorLabels[k]).join("・")}）。取得済みの情報を表示しています。`,
                  `Failed to refresh: ${activeServiceErrors.map(([k]) => serviceErrorLabels[k]).join(", ")}. Showing last known data.`,
                )}
              </span>
              <Button disabled={store.revalidating} onClick={() => void refreshKuraData()}>
                {store.revalidating ? ui("再試行中…", "Retrying…") : ui("再試行", "Retry")}
              </Button>
            </div>
          )}
          <TabsPanel value="dashboard">{renderDashboard()}</TabsPanel>
          <TabsPanel value="restore">{renderRestore()}</TabsPanel>
          <TabsPanel value="profiles">{renderProfiles()}</TabsPanel>
          <TabsPanel value="diagnostics">{renderDiagnostics()}</TabsPanel>
        </div>
      </main>

      <footer className="row-between status-bar">
        <div className="row">
          <span className="row-compact" style={{ color: "var(--text-secondary)" }}>
            <StatusIndicator
              state={
                store.health === null && store.revalidating
                  ? "running"
                  : store.health?.healthy
                    ? "ok"
                    : "warn"
              }
              size={14}
            />
            {store.health === null && store.revalidating
              ? ui("確認中…", "Checking…")
              : store.health?.healthy
                ? t("status.healthy")
                : t("status.attention")}
          </span>
          {store.revalidating && (
            <span style={{ color: "var(--accent)" }} aria-live="polite">
              {ui("同期中…", "Syncing…")}
            </span>
          )}
        </div>

        <div className="row">
          <span className="row-compact" style={{ gap: 6 }} title={activeBackupTitle}>
            {firstActive && <StatusIndicator state="running" size={12} />}
            <span>{activeBackupText}</span>
          </span>
          {optimisticMounts.length > 0 && (
            <>
              <span>{t("status.active_mounts", { count: optimisticMounts.length })}</span>
              <Button
                onClick={() =>
                  runOptimistic(
                    () => applyOptimisticMounts([]),
                    async () => {
                      await kuraApi.restore.unmountAll();
                      setStoreMounts([]);
                    },
                  )
                }
              >
                {t("status.unmount_all")}
              </Button>
            </>
          )}
        </div>

        <div className="row">
          {optimisticUpdateStatus?.available && optimisticUpdateStatus.release && (
            <Popover open={updateOpen} onOpenChange={setUpdateOpen}>
              <PopoverTrigger>
                {t("update.badge", { version: optimisticUpdateStatus.release.version })}
              </PopoverTrigger>
              <PopoverContent className="update-popover">
                <PopoverTitle>{optimisticUpdateStatus.release.version}</PopoverTitle>
                {optimisticUpdateStatus.release.releaseNotes && (
                  <div className="card-nested pre-box" style={{ maxHeight: 160 }}>
                    {optimisticUpdateStatus.release.releaseNotes}
                  </div>
                )}
                {store.updateProgress && (
                  <div className="muted" data-testid="update-progress">
                    {store.updateProgress.stage === "installing"
                      ? ui("インストールして再起動中...", "Installing and restarting...")
                      : ui(
                          `ダウンロード中... ${Math.round(store.updateProgress.percent)}%`,
                          `Downloading... ${Math.round(store.updateProgress.percent)}%`,
                        )}
                  </div>
                )}
                <div className="row">
                  {optimisticUpdateStatus.canSelfUpgrade === false &&
                  optimisticUpdateStatus.release.releaseUrl ? (
                    <Button
                      data-variant="solid"
                      onClick={() =>
                        optimisticUpdateStatus.release?.releaseUrl &&
                        void openExternalUrl(optimisticUpdateStatus.release.releaseUrl)
                      }
                    >
                      {ui("リリースページを開く", "Open Release Page")}
                    </Button>
                  ) : (
                    <Button
                      data-variant="solid"
                      disabled={busy.upgrade}
                      onClick={() =>
                        !busy.upgrade &&
                        runBusy("upgrade", async () => {
                          try {
                            await kuraApi.update.applyUpgrade();
                          } finally {
                            clearUpdateProgress();
                          }
                        })
                      }
                    >
                      {busy.upgrade ? ui("更新中...", "Updating...") : t("update.upgrade_now")}
                    </Button>
                  )}
                  <PopoverClose onClick={() => handleUpdateDismissOptimistic("skip")}>
                    {t("update.skip_version")}
                  </PopoverClose>
                  <PopoverClose onClick={() => handleUpdateDismissOptimistic("disable")}>
                    {t("update.disable_checks")}
                  </PopoverClose>
                </div>
              </PopoverContent>
            </Popover>
          )}
          {!optimisticUpdateStatus?.available && (
            <Button
              type="button"
              disabled={Boolean(busy.updateCheck)}
              aria-busy={busy.updateCheck || undefined}
              onClick={handleCheckForUpdates}
            >
              {busy.updateCheck && <StatusIndicator state="running" size={12} />}
              {busy.updateCheck ? t("updates.checking") : t("updates.check_now")}
            </Button>
          )}
          {updateCheckResult === "up_to_date" && !optimisticUpdateStatus?.available && (
            <span className="status-update-note" role="status">
              {t("updates.up_to_date")}
            </span>
          )}
          {displayVersion && (
            <span className="mono" data-testid="status-app-version">
              {displayVersion}
            </span>
          )}
          <a
            className="status-repo-link"
            href="https://github.com/tai-kun/kura"
            target="_blank"
            rel="noopener noreferrer"
            aria-label={ui("GitHub リポジトリを開く", "Open GitHub repository")}
            onClick={(e) => {
              e.preventDefault();
              void openExternalUrl("https://github.com/tai-kun/kura");
            }}
          >
            GitHub
          </a>
          <NotificationCenterButton lang={store.lang} notifications={store.notifications} />
        </div>
      </footer>

      <ConfirmDialog
        open={confirmSpec !== null}
        onOpenChange={(open) => !open && setConfirmSpec(null)}
        title={confirmSpec?.title ?? ""}
        description={confirmSpec?.description ?? ""}
        cancelLabel={t("dashboard.cancel")}
        confirmLabel={confirmSpec?.confirmLabel ?? ""}
        onConfirm={() => {
          confirmSpec?.onConfirm();
          setConfirmSpec(null);
        }}
      />

      <FirstRunWizardDialog
        open={showFirstRunWizard}
        presetFolders={store.presetFolders}
        defaultExcludePatterns={store.defaultExcludePatterns}
        onSaveDefaultExclude={saveStoreDefaultExcludePatterns}
        onOpenChange={setShowFirstRunWizard}
        lang={store.lang}
        t={t}
        onComplete={(profile, password) => {
          setShowFirstRunWizard(false);
          handleSaveProfileOptimistic(profile, password, true);
        }}
      />

      <ConnectExistingDialog
        open={showConnectWizard}
        onOpenChange={setShowConnectWizard}
        lang={store.lang}
        t={t}
        onComplete={(id, name, target, password) => {
          setShowConnectWizard(false);
          void runSafe(async () => {
            await kuraApi.profile.connectExisting(id, name, target, password);
            await refreshKuraData();
          });
        }}
      />
      <KuraToastRegion lang={store.lang} />
    </Tabs>
  );
}
