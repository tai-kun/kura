import type { JSX } from "@solidjs/web";
import { Button } from "@ui-sdk/solid/button";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/solid/checkbox";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/solid/collapsible";
import {
  Dialog,
  DialogBackdrop,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@ui-sdk/solid/dialog";
import { Input } from "@ui-sdk/solid/input";
import {
  Popover,
  PopoverClose,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@ui-sdk/solid/popover";
import {
  Progress as SdkProgress,
  ProgressIndicator,
  ProgressTrack,
  ProgressValue,
} from "@ui-sdk/solid/progress";
import { Resizable, ResizableHandle, ResizablePanel } from "@ui-sdk/solid/resizable";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/solid/tabs";
import { For, Loading, Match, Show, Switch, createMemo, createSignal, onCleanup } from "solid-js";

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
  ChevronRightIcon,
  DashboardIcon,
  DiagnosticsIcon,
  GlobeIcon,
  KuraMarkIcon,
  LinkIcon,
  MonitorIcon,
  MoonIcon,
  PlayIcon,
  PlusIcon,
  ProfilesIcon,
  RestoreIcon,
  SunIcon,
} from "./components/Icons";
import { KuraToastRegion, NotificationCenterButton } from "./components/NotificationCenter";
import { RetentionPopover } from "./components/RetentionPopover";
import { RunHistoryPanel } from "./components/RunHistoryPanel";
import type { DateRangeFilter } from "./components/RunHistoryPanel";
import { ConnectExistingDialog, FirstRunWizardDialog } from "./components/SetupWizards";
import { SnapshotDiffDialog } from "./components/SnapshotDiffDialog";
import { StatusIndicator } from "./components/StatusIndicator";
import { TargetEditor } from "./components/TargetEditor";
import { VirtualList } from "./components/VirtualList";
import { matchesFileFilter } from "./lib/fileFilter";
import type { FileFilterMode } from "./lib/fileFilter";
import { formatDateTime, formatSchedule, splitPathForMiddleEllipsis } from "./lib/formatters";
import { INPUT_LIMITS } from "./lib/limits";
import {
  selectBackupViewState,
  selectDashboardSummary,
  selectFooterBackupSummary,
  selectGDriveUploadEstimate,
  selectTargetView,
} from "./state/kuraSelectors";
import {
  cancelBackupRun,
  changeStoreLanguage,
  changeStoreTheme,
  clearUpdateProgress,
  computeUnreadDiagnostics,
  deleteRuns,
  getInitialLoadPromise,
  getKuraSnapshot,
  notifyProfileMutated,
  pushNotification,
  refreshKuraData,
  runBackupTarget,
  saveStoreDefaultExcludePatterns,
  setDiagnosticsTabActive,
  setStoreMounts,
  setStoreProfiles,
  setStoreUpdateStatus,
  useKuraStore,
} from "./state/kuraStore";
import type {
  ActiveMount,
  DiffEntry,
  DryRunScanResult,
  FileEntry,
  ForgetResult,
  NavTab,
  NotificationSeverity,
  Profile,
  RecoverySheet,
  RunRecord,
  ServiceKey,
  SnapshotInfo,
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
  ["sync", "同期"],
  ["pull", "クラウド取得"],
  ["prune", "古い履歴の整理"],
  ["check", "整合性チェック"],
  ["restore", "復元"],
]);

const WARNING_ERROR_CODES = new Set([
  "error.lock.too_fresh",
  "error.lock.active_same_host",
  "error.lock.active_other_host",
  "error.retention.min_keep_guard",
  "error.target.unmounted",
  "error.process.locked",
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

interface RestoreState {
  profileId: string;
  targetId: string;
  snapshots: Array<SnapshotInfo>;
  selectedId: string;
  compareIds: Array<string>;
  files: Array<FileEntry>;
  selectedPaths: Array<string>;
  filterMode: FileFilterMode;
  filter: string;
  destDir: string;
  overwrite: boolean;
  diff: Array<DiffEntry>;
  diffOpen: boolean;
}

const EMPTY_RESTORE: RestoreState = {
  profileId: "",
  targetId: "",
  snapshots: [],
  selectedId: "",
  compareIds: [],
  files: [],
  selectedPaths: [],
  filterMode: "name",
  filter: "",
  destDir: "",
  overwrite: false,
  diff: [],
  diffOpen: false,
};

export function App() {
  const initialReady = createMemo(async () => {
    await getInitialLoadPromise();
    return true;
  });

  return (
    <ErrorBoundary>
      <Loading fallback={<AppSkeleton />}>
        <Show when={initialReady()}>
          <AppWorkspace />
        </Show>
      </Loading>
    </ErrorBoundary>
  );
}

function RestoreFilesSkeleton() {
  const widths = ["62%", "48%", "74%", "56%", "68%", "44%", "70%", "52%"];
  return (
    <div class="restore-files-skeleton" aria-busy="true">
      <For each={widths}>
        {(w) => (
          <div class="restore-files-skeleton-row">
            <span class="skeleton-box" />
            <span class="skeleton-line" style={{ width: w }} />
            <span class="skeleton-line restore-files-skeleton-size" />
          </div>
        )}
      </For>
    </div>
  );
}

function EnvTableSkeleton() {
  const widths = ["42%", "58%", "36%", "48%", "52%", "44%"];
  return (
    <div class="table-scroll" aria-busy="true">
      <table class="kv-table kv-skeleton-table">
        <tbody>
          <For each={widths}>
            {(w) => (
              <tr>
                <td>
                  <span class="skeleton-line" style={{ width: "68%" }} />
                </td>
                <td>
                  <span class="skeleton-line" style={{ width: w }} />
                </td>
              </tr>
            )}
          </For>
        </tbody>
      </table>
    </div>
  );
}

function AppSkeleton() {
  return (
    <div class="app-shell" aria-busy="true" aria-label="Loading Kura">
      <header class="row-between top-nav">
        <div class="row">
          <span class="row-compact brand">
            <KuraMarkIcon />
            <span>Kura</span>
          </span>
          <div class="row-compact">
            <For each={[72, 88, 108, 84]}>
              {(w) => <div class="skeleton-line" style={{ width: `${w}px`, height: "22px" }} />}
            </For>
          </div>
        </div>
        <div class="row-compact">
          <div
            class="skeleton-box"
            style={{ width: "32px", height: "32px", "border-radius": "8px" }}
          />
          <div
            class="skeleton-box"
            style={{ width: "32px", height: "32px", "border-radius": "8px" }}
          />
        </div>
      </header>
      <main class="flex-col main-content">
        <div class="flex-col page-frame">
          <div class="vault-summary">
            <For each={[0, 1, 2, 3]}>
              {() => (
                <div class="stack stat-card">
                  <div class="skeleton-line" style={{ width: "48%", height: "12px" }} />
                  <div class="skeleton-line" style={{ width: "36%", height: "26px" }} />
                  <div class="skeleton-line" style={{ width: "70%", height: "12px" }} />
                </div>
              )}
            </For>
          </div>
          <div class="grid-2">
            <For each={[0, 1]}>
              {() => (
                <div class="card stack">
                  <div class="row-between">
                    <div class="skeleton-line skeleton-title" style={{ width: "42%" }} />
                    <div
                      class="skeleton-line"
                      style={{ width: "92px", height: "30px", "border-radius": "8px" }}
                    />
                  </div>
                  <div
                    class="skeleton-line"
                    style={{ width: "100%", height: "42px", "border-radius": "8px" }}
                  />
                  <div
                    class="skeleton-line"
                    style={{ width: "100%", height: "42px", "border-radius": "8px" }}
                  />
                </div>
              )}
            </For>
          </div>
        </div>
      </main>
      <footer class="row-between status-bar">
        <div class="skeleton-line" style={{ width: "120px" }} />
        <div class="skeleton-line" style={{ width: "140px" }} />
      </footer>
    </div>
  );
}

function resolveActionSeverity(parsed: ParsedKuraError): NotificationSeverity {
  return parsed.code && WARNING_ERROR_CODES.has(parsed.code) ? "warning" : "error";
}

function AppWorkspace() {
  const store = useKuraStore();
  const [tab, setTab] = createSignal<NavTab>("dashboard");
  const [updateOpen, setUpdateOpen] = createSignal(false);
  const [updateCheckResult, setUpdateCheckResult] = createSignal<"up_to_date" | null>(null);
  const [pullOpen, setPullOpen] = createSignal(false);
  const [pullDestDir, setPullDestDir] = createSignal("");

  const [optimisticProfilesOverride, setOptimisticProfilesOverride] =
    createSignal<Array<Profile> | null>(null);
  const [optimisticMountsOverride, setOptimisticMountsOverride] =
    createSignal<Array<ActiveMount> | null>(null);
  const [optimisticUpdateStatusOverride, setOptimisticUpdateStatusOverride] = createSignal<
    UpdateStatus | null | undefined
  >(undefined);

  const optimisticProfiles = createMemo(() => optimisticProfilesOverride() ?? store().profiles);
  const optimisticMounts = createMemo(() => optimisticMountsOverride() ?? store().mounts);
  const optimisticUpdateStatus = createMemo(() => {
    const override = optimisticUpdateStatusOverride();
    return override === undefined ? store().updateStatus : override;
  });

  const [showFirstRunWizard, setShowFirstRunWizard] = createSignal(false);
  const [showConnectWizard, setShowConnectWizard] = createSignal(false);
  const [confirmSpec, setConfirmSpec] = createSignal<ConfirmSpec | null>(null);

  const [selectedProfileId, setSelectedProfileId] = createSignal("");
  const [draftProfile, setDraftProfile] = createSignal<Profile | null>(null);
  const [dirtyTargetIds, setDirtyTargetIds] = createSignal<Set<string>>(new Set());
  const [dryRunScan, setDryRunScan] = createSignal<DryRunScanResult | null>(null);
  const [dryRunForget, setDryRunForget] = createSignal<ForgetResult | null>(null);

  const [restore, setRestore] = createSignal<RestoreState>(EMPTY_RESTORE);
  const [busy, setBusy] = createSignal<Record<string, boolean>>({});
  const [diag, setDiag] = createSignal<{
    subTab: "history" | "environment";
    expandedRunId: string | null;
    startedAtFilter: DateRangeFilter | null;
    finishedAtFilter: DateRangeFilter | null;
    profileFilter: string;
    statusFilter: string;
    opFilter: string;
    recoverySheet: RecoverySheet | null;
    outPath: string;
    anonymizePaths: boolean;
  }>({
    subTab: "history",
    expandedRunId: null,
    startedAtFilter: null,
    finishedAtFilter: null,
    profileFilter: "",
    statusFilter: "",
    opFilter: "",
    recoverySheet: null,
    outPath: "",
    anonymizePaths: true,
  });

  const snapshotCache = new Map<string, Array<SnapshotInfo>>();
  const fileCache = new Map<string, Array<FileEntry>>();
  const reqId = { snapshots: 0, files: 0, diff: 0 };
  let snapshotScrollEl: HTMLDivElement | null = null;
  const idempotencyKeys = new Map<string, string>();

  onCleanup(() => {
    setDiagnosticsTabActive(false);
  });

  const isJa = () => store().lang === "ja";
  const ui = (ja: string, en: string) => (isJa() ? ja : en);
  const patchRestore = (patch: Partial<RestoreState>) => setRestore((p) => ({ ...p, ...patch }));
  const patchDiag = (patch: Partial<ReturnType<typeof diag>>) =>
    setDiag((p) => ({ ...p, ...patch }));

  const t = (key: string, params?: Record<string, string | number>) => {
    let msg = store().dict[key] ?? embeddedCatalogs.en[key] ?? key;
    if (params) {
      for (const [k, v] of Object.entries(params)) {
        msg = msg.replaceAll(`{${k}}`, String(v));
      }
    }
    return msg;
  };

  const formatActionError = (err: unknown): ParsedKuraError =>
    parseKuraError(err, t, ui("操作に失敗しました", "Operation failed"));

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

  const runOptimistic = (
    apply: () => void,
    clear: () => void,
    task: () => Promise<void>,
    onError?: () => void,
  ) => {
    apply();
    void (async () => {
      try {
        await task();
      } catch (error) {
        onError?.();
        pushActionError(error);
      } finally {
        clear();
      }
    })();
  };

  const acquireIdempotencyKey = (slot: string): string => {
    const existing = idempotencyKeys.get(slot);
    if (existing) {
      return existing;
    }
    const created = createIdempotencyKey(slot);
    idempotencyKeys.set(slot, created);
    return created;
  };

  const profileMap = createMemo(() => new Map(optimisticProfiles().map((p) => [p.id, p])));
  const resolveProfileName = (id: string) => profileMap().get(id)?.name || id;
  const resolveTargetLabel = (profileId: string, targetId: string) => {
    const tgt = profileMap()
      .get(profileId)
      ?.targets.find((x) => x.id === targetId);
    return tgt ? t(`provider.${tgt.type}.name`) : targetId;
  };

  const backupViewState = createMemo(() =>
    selectBackupViewState(store().runs, store().activeProgress),
  );
  const dashboardSummary = createMemo(() =>
    selectDashboardSummary(optimisticProfiles(), backupViewState().normalizedRuns),
  );

  const selectedPathSet = createMemo(() => new Set(restore().selectedPaths));
  const effectiveSelectedProfileId = createMemo(
    () => selectedProfileId() || optimisticProfiles()[0]?.id || "",
  );
  const effectiveRestoreProfileId = createMemo(
    () => restore().profileId || optimisticProfiles()[0]?.id || "",
  );
  const allRestoreTargets = createMemo(
    () => profileMap().get(effectiveRestoreProfileId())?.targets ?? [],
  );
  const localRestoreTargets = createMemo(() =>
    allRestoreTargets().filter((tgt) => tgt.type !== "gdrive"),
  );
  const effectiveRestoreTargets = createMemo(() =>
    localRestoreTargets().length > 0 ? localRestoreTargets() : allRestoreTargets(),
  );
  const restoreGDriveTarget = createMemo(() =>
    allRestoreTargets().find((tgt) => tgt.type === "gdrive"),
  );
  const effectiveRestoreTargetId = createMemo(() => {
    const targets = effectiveRestoreTargets();
    const curTargetId = restore().targetId;
    return targets.some((tgt) => tgt.id === curTargetId)
      ? curTargetId
      : (targets.find((tgt) => tgt.primary)?.id ?? targets[0]?.id ?? "");
  });
  const selectedProfile = createMemo(
    () => profileMap().get(effectiveSelectedProfileId()) ?? optimisticProfiles()[0] ?? null,
  );
  const activeProfile = createMemo(() => {
    const draft = draftProfile();
    const selected = selectedProfile();
    return draft && selected && draft.id === selected.id ? draft : selected;
  });
  const hasUnsavedChanges = createMemo(() => {
    const draft = draftProfile();
    const selected = selectedProfile();
    return Boolean(draft && selected && draft.id === selected.id && dirtyTargetIds().size > 0);
  });

  const filteredFiles = createMemo(() => {
    const r = restore();
    if (!r.filter.trim()) {
      return r.files;
    }
    return r.files.filter((f) => matchesFileFilter(f.path, r.filterMode, r.filter));
  });

  const statusLabel = (st: string) => (isJa() ? (STATUS_JA.get(st) ?? st) : st);
  const opLabel = (op: string) => (isJa() ? (OP_JA.get(op) ?? op) : op);

  const handleSaveProfileOptimistic = (
    profile: Profile,
    initialPassword: string,
    initRepo: boolean,
    clearDraft = false,
  ) => {
    const currentProfiles = store().profiles;
    const exists = currentProfiles.some((p) => p.id === profile.id);
    const optimisticList = exists
      ? currentProfiles.map((p) => (p.id === profile.id ? profile : p))
      : [...currentProfiles, profile];
    runOptimistic(
      () => setOptimisticProfilesOverride(optimisticList),
      () => setOptimisticProfilesOverride(null),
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
        const draft = draftProfile();
        if (clearDraft || (draft && draft.id !== saved.id)) {
          setDraftProfile(null);
          setDirtyTargetIds(new Set<string>());
        }
        pushNotification(`${saved.name} — ${t("profiles.save")}`, "success");
        notifyProfileMutated();
      },
    );
  };

  const handleDeleteProfileOptimistic = (profileId: string) => {
    const nextList = store().profiles.filter((p) => p.id !== profileId);
    runOptimistic(
      () => setOptimisticProfilesOverride(nextList),
      () => setOptimisticProfilesOverride(null),
      async () => {
        await kuraApi.profile.remove(profileId);
        setStoreProfiles(getKuraSnapshot().profiles.filter((p) => p.id !== profileId));
        if (draftProfile()?.id === profileId || selectedProfile()?.id === profileId) {
          setDraftProfile(null);
          setDirtyTargetIds(new Set<string>());
        }
      },
    );
  };

  const handleToggleTargetOptimistic = (
    profile: Profile,
    targetId: string,
    mutate: (tgt: Profile["targets"][0], p?: Profile["targets"][0]) => Profile["targets"][0],
  ) => {
    const persisted = store().profiles.find((p) => p.id === profile.id) ?? profile;
    const primary = persisted.targets.find((tgt) => tgt.primary);
    const updatedPersisted: Profile = {
      ...persisted,
      targets: persisted.targets.map((tgt) => (tgt.id === targetId ? mutate(tgt, primary) : tgt)),
    };
    const prevDraft = draftProfile();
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
        setOptimisticProfilesOverride(
          store().profiles.map((p) => (p.id === updatedPersisted.id ? updatedPersisted : p)),
        ),
      () => setOptimisticProfilesOverride(null),
      async () => {
        const saved = await kuraApi.profile.save(updatedPersisted, "", false);
        const latestProfiles = getKuraSnapshot().profiles;
        const latestExists = latestProfiles.some((p) => p.id === saved.id);
        setStoreProfiles(
          latestExists
            ? latestProfiles.map((p) => (p.id === saved.id ? saved : p))
            : [...latestProfiles, saved],
        );
        notifyProfileMutated();
      },
      () => setDraftProfile(prevDraft),
    );
  };

  const handleUpdateDismissOptimistic = (action: "skip" | "disable") => {
    const current = store().updateStatus;
    if (!current) {
      return;
    }
    const next: UpdateStatus =
      action === "skip"
        ? { ...current, skipped: true, available: false }
        : { ...current, checkEnabled: false, available: false };
    runOptimistic(
      () => setOptimisticUpdateStatusOverride(next),
      () => setOptimisticUpdateStatusOverride(undefined),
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
    if (busy().updateCheck) {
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
    const currentReqId = ++reqId[kind];
    setBusyKey(kind, true);
    try {
      const fresh = await fetcher();
      if (reqId[kind] !== currentReqId) {
        return;
      }
      cache.set(cacheKey, fresh);
      apply(fresh);
    } catch (error) {
      if (reqId[kind] === currentReqId) {
        pushActionError(error);
      }
    } finally {
      if (reqId[kind] === currentReqId) {
        setBusyKey(kind, false);
      }
    }
  };

  const executeRestore = async () => {
    if (busy().restore) {
      return;
    }
    const profileId = effectiveRestoreProfileId();
    const targetId = effectiveRestoreTargetId();
    const r = restore();
    const slot = `restore:${profileId}:${targetId}:${r.selectedId}`;
    const idempotencyKey = acquireIdempotencyKey(slot);
    setBusyKey("restore", true);
    try {
      await runSafe(async () => {
        const out = await kuraApi.restore.restoreFiles(
          profileId,
          targetId,
          r.selectedId,
          r.destDir.trim(),
          r.selectedPaths,
          r.overwrite,
          idempotencyKey,
        );
        pushNotification(ui(`${out} へ復元しました`, `Restored to ${out}`), "success");
      });
    } finally {
      idempotencyKeys.delete(slot);
      setBusyKey("restore", false);
    }
  };

  const serviceErrorLabel = (key: ServiceKey): string => {
    switch (key) {
      case "profiles":
        return ui("バックアップ設定", "Profiles");
      case "runs":
        return ui("実行履歴", "Run history");
      case "health":
        return ui("動作環境", "Environment health");
      case "presets":
        return ui("定番フォルダー", "Preset folders");
      case "mounts":
        return ui("マウント一覧", "Active mounts");
      case "update":
        return ui("更新確認", "Update status");
    }
  };

  const activeServiceErrors = createMemo(() =>
    Object.entries(store().serviceErrors).filter((entry): entry is [ServiceKey, string] =>
      Boolean(entry[1]),
    ),
  );
  const profilesLoadBlocked = createMemo(() =>
    Boolean(store().serviceErrors.profiles && optimisticProfiles().length === 0),
  );
  const unreadDiagnostics = createMemo(() =>
    computeUnreadDiagnostics(store().runs, store().health, store().diagnosticsRead),
  );
  const footerBackupSummary = createMemo(() =>
    selectFooterBackupSummary(optimisticProfiles(), backupViewState().activeJobs, store().lang, t),
  );

  const displayVersion = createMemo(() => {
    const raw = (
      store().health?.appVersion ||
      optimisticUpdateStatus()?.currentVersion ||
      ""
    ).trim();
    if (!raw) {
      return "";
    }
    return raw.startsWith("v") || raw === "dev" ? raw : `v${raw}`;
  });

  const compareSnapshotA = createMemo(() =>
    restore().snapshots.find((s) => s.id === restore().compareIds[0]),
  );
  const compareSnapshotB = createMemo(() =>
    restore().snapshots.find((s) => s.id === restore().compareIds[1]),
  );

  const primaryTarget = createMemo(() => activeProfile()?.targets.find((tgt) => tgt.primary));
  const hasLocal = createMemo(
    () => activeProfile()?.targets.some((tgt) => tgt.type === "local") ?? false,
  );
  const hasGDrive = createMemo(
    () => activeProfile()?.targets.some((tgt) => tgt.type === "gdrive") ?? false,
  );

  const addTarget = (type: "local" | "gdrive") => {
    const prof = activeProfile();
    if (!prof) {
      return;
    }
    const next = createSecondaryTarget(
      prof.id,
      type,
      prof.targets.map((x) => x.id),
    );
    handleSaveProfileOptimistic({ ...prof, targets: [...prof.targets, next] }, "", false, true);
  };

  const hasEnvIssue = createMemo(() => {
    const h = store().health;
    return Boolean(store().serviceErrors.health || (h && (!h.healthy || !h.rclone.pqTlsReady)));
  });

  const onboardingSteps = createMemo(
    () =>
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
      ] as const,
  );

  const statCards = createMemo(() => {
    const summary = dashboardSummary();
    const s = store();
    return [
      [
        t("nav.profiles"),
        String(optimisticProfiles().length),
        `${summary.totalTargets} ${ui("保存先", "destinations")}`,
        true,
        false,
      ],
      [
        ui("保護データ量", "Protected data"),
        formatBytes(summary.maxBytesProcessed),
        `+${formatBytes(summary.latestRun?.bytesAdded ?? 0)} ${ui("直近増分", "latest delta")}`,
        false,
        false,
      ],
      [
        ui("直近の実行", "Latest run"),
        summary.latestRun
          ? summary.latestRun.effectiveStatus === "success"
            ? ui("正常", "Healthy")
            : summary.latestRun.effectiveStatus === "stale_running"
              ? t("dashboard.status.interrupted")
              : statusLabel(summary.latestRun.effectiveStatus)
          : t("dashboard.never"),
        formatDateTime(summary.latestRun?.startedAt, s.lang),
        false,
        false,
      ],
      [
        ui("耐量子 TLS", "Post-quantum TLS"),
        s.health?.rclone.pqTlsReady ? ui("対応", "Ready") : "—",
        s.health?.rclone.goVersion || "rclone",
        false,
        true,
      ],
    ] as const;
  });

  const restoreGuideSteps = createMemo(() => [
    ui("設定と保存先を選ぶ", "Choose plan & destination"),
    ui("「過去の履歴を読み込む」を押す", "Click Load Snapshots"),
    ui("復元したいファイルを選んで実行", "Select files and restore"),
  ]);

  const envRows = createMemo<Array<readonly [string, () => JSX.Element]>>(() => {
    const h = store().health;
    if (!h) {
      return [];
    }
    return [
      ["restic", () => (h.restic.available ? h.restic.version : ui("未検出", "Missing"))],
      [
        "rclone / PQ-TLS",
        () =>
          !h.rclone.available ? (
            ui("未検出", "Missing")
          ) : h.rclone.pqTlsReady ? (
            t("diagnostics.pq_tls_ready", { go_version: h.rclone.goVersion || "unknown" })
          ) : (
            <span class="env-status-error">
              <span>
                {t("diagnostics.pq_tls_not_ready", {
                  go_version: h.rclone.goVersion || "unknown",
                })}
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
          ),
      ],
      [
        "FUSE",
        () =>
          h.fuse.supported
            ? h.fuse.available
              ? h.fuse.binary
              : ui("未インストール", "Not installed")
            : ui("非対応", "Unsupported"),
      ],
      [
        ui("自動実行（スケジューラー）", "Scheduler"),
        () => (h.schedulerOk ? h.schedulerNote : ui("利用不可", "Unavailable")),
      ],
    ];
  });

  return (
    <Tabs
      class="app-shell"
      value={tab()}
      onValueChange={(next) => {
        if (!next) {
          return;
        }
        setDiagnosticsTabActive(next === "diagnostics");
        setTab(next);
      }}
    >
      <header class="row-between top-nav">
        <div class="row">
          <span class="row-compact brand">
            <KuraMarkIcon />
            <span>{t("app.name")}</span>
          </span>
          <TabsList aria-label={t("app.name")}>
            <TabsTab value="dashboard">
              <span class="row-compact tab-label">
                <DashboardIcon />
                <span>{t("nav.dashboard")}</span>
                <Show when={footerBackupSummary().hasActive}>
                  <span class="badge ok">{footerBackupSummary().activeCount}</span>
                </Show>
              </span>
            </TabsTab>
            <TabsTab value="restore">
              <span class="row-compact tab-label">
                <RestoreIcon />
                <span>{t("nav.restore")}</span>
                <Show when={optimisticMounts().length > 0}>
                  <span class="badge ok">{optimisticMounts().length}</span>
                </Show>
              </span>
            </TabsTab>
            <TabsTab value="profiles">
              <span class="row-compact tab-label">
                <ProfilesIcon />
                <span>{t("nav.profiles")}</span>
                <span class="badge">{optimisticProfiles().length}</span>
              </span>
            </TabsTab>
            <TabsTab value="diagnostics">
              <span class="row-compact tab-label">
                <DiagnosticsIcon />
                <span>{t("nav.diagnostics")}</span>
                <Show when={unreadDiagnostics().total > 0}>
                  <span
                    class={`badge ${unreadDiagnostics().unreadFailedCount > 0 || unreadDiagnostics().hasUnreadHealthIssue ? "err" : "warn"}`}
                    data-testid="diagnostics-unread-badge"
                  >
                    {unreadDiagnostics().total > 99 ? "99+" : unreadDiagnostics().total}
                  </span>
                </Show>
              </span>
            </TabsTab>
          </TabsList>
        </div>
        <div class="row-compact" style={{ "flex-shrink": 0 }}>
          <SelectBox
            ariaLabel={ui("テーマ", "Theme")}
            title={
              store().theme === "light"
                ? ui("テーマ: ライト", "Theme: Light")
                : store().theme === "dark"
                  ? ui("テーマ: ダーク", "Theme: Dark")
                  : ui("テーマ: システム（既定）", "Theme: System (Default)")
            }
            contentAlign="end"
            triggerIcon={
              <Switch fallback={<MonitorIcon size={16} />}>
                <Match when={store().theme === "light"}>
                  <SunIcon size={16} />
                </Match>
                <Match when={store().theme === "dark"}>
                  <MoonIcon size={16} />
                </Match>
              </Switch>
            }
            value={store().theme}
            options={[
              ["system", ui("システム（既定）", "System (Default)")],
              ["light", ui("ライト", "Light")],
              ["dark", ui("ダーク", "Dark")],
            ]}
            onChange={(v) => {
              if (v === "system" || v === "light" || v === "dark") {
                changeStoreTheme(v);
              }
            }}
          />
          <SelectBox
            ariaLabel={ui("言語", "Language")}
            title={store().lang === "ja" ? "言語: 日本語" : "Language: English"}
            contentAlign="end"
            triggerIcon={<GlobeIcon size={16} />}
            value={store().lang}
            options={[
              ["ja", "日本語"],
              ["en", "English"],
            ]}
            onChange={(v) => {
              if (v === "ja" || v === "en") {
                changeStoreLanguage(v);
              }
            }}
          />
        </div>
      </header>

      <main class="flex-col main-content">
        <div class="flex-col page-frame">
          <Show when={activeServiceErrors().length > 0 && !profilesLoadBlocked()}>
            <div class="card row-between banner banner-error" role="alert">
              <span class="banner-text">
                {ui(
                  `一部データの取得に失敗しました（${activeServiceErrors()
                    .map(([k]) => serviceErrorLabel(k))
                    .join("・")}）。取得済みの情報を表示しています。`,
                  `Failed to refresh: ${activeServiceErrors()
                    .map(([k]) => serviceErrorLabel(k))
                    .join(", ")}. Showing last known data.`,
                )}
              </span>
              <Button disabled={store().revalidating} onClick={() => void refreshKuraData()}>
                {store().revalidating ? ui("再試行中…", "Retrying…") : ui("再試行", "Retry")}
              </Button>
            </div>
          </Show>

          <TabsPanel value="dashboard">
            <div class="scroll-y" style={{ "padding-right": "2px" }}>
              <Switch
                fallback={
                  <>
                    <div class="vault-summary" aria-label={t("nav.dashboard")}>
                      <For each={statCards()}>
                        {([label, value, meta, accent, monoMeta]) => (
                          <div class="stack stat-card">
                            <span class="stat-label">{label}</span>
                            <span class={`stat-value${accent ? " accent" : ""}`}>{value}</span>
                            <span class={`stat-meta${monoMeta ? " mono" : ""}`}>{meta}</span>
                          </div>
                        )}
                      </For>
                    </div>
                    <div class="grid-2">
                      <For each={optimisticProfiles()}>
                        {(profile) => (
                          <div class="card">
                            <div class="row-between">
                              <strong>{profile.name}</strong>
                              <span class="badge mono">{profile.id}</span>
                            </div>
                            <For each={profile.targets.filter((tgt) => tgt.primary || tgt.enabled)}>
                              {(tgt) => {
                                const view = createMemo(() =>
                                  selectTargetView(
                                    profile,
                                    tgt,
                                    store(),
                                    undefined,
                                    backupViewState().targetViewContext,
                                  ),
                                );
                                const lastRunForMeta = () =>
                                  view().lastCompletedRun ?? view().latestRun;
                                const uploadEstimate = createMemo(() =>
                                  selectGDriveUploadEstimate(
                                    profile,
                                    tgt,
                                    backupViewState().normalizedRuns,
                                  ),
                                );
                                return (
                                  <div class="target-row">
                                    <div class="target-row-header">
                                      <div class="target-row-info">
                                        <StatusIndicator state={view().statusIndicator} size={14} />
                                        <div
                                          class="row-compact"
                                          style={{ gap: "4px 8px", "min-width": 0 }}
                                        >
                                          <span>{t(`provider.${tgt.type}.name`)}</span>
                                          <span class={view().badgeClass}>
                                            {view().statusLabel}
                                          </span>
                                          <span class="badge">
                                            {t(`profiles.mode.${tgt.mode}`)}
                                          </span>
                                          <Show
                                            when={
                                              view().lastCompletedRun?.errorCode ===
                                              "error.target.unmounted"
                                            }
                                          >
                                            <span class="badge warn">
                                              {t("dashboard.unmounted")}
                                            </span>
                                          </Show>
                                        </div>
                                      </div>
                                      <Button
                                        class="target-row-action"
                                        data-variant="solid"
                                        disabled={!view().canRunNow}
                                        aria-busy={view().isRunning ? "true" : undefined}
                                        onClick={() => void runBackupTarget(profile.id, tgt.id)}
                                      >
                                        <Show when={view().isRunning} fallback={<PlayIcon />}>
                                          <StatusIndicator state="running" size={14} />
                                        </Show>
                                        {tgt.type === "gdrive"
                                          ? view().isRunning
                                            ? ui("同期中…", "Syncing…")
                                            : ui("今すぐ同期", "Sync now")
                                          : view().isRunning
                                            ? t("dashboard.running")
                                            : t("dashboard.run_now")}
                                      </Button>
                                    </div>
                                    <div class="row target-meta">
                                      <span>
                                        {t("dashboard.last_run")}:{" "}
                                        {lastRunForMeta()
                                          ? formatDateTime(
                                              lastRunForMeta()?.startedAt,
                                              store().lang,
                                            )
                                          : t("dashboard.never")}
                                      </span>
                                      <span>
                                        {t("dashboard.next_run")}:{" "}
                                        {formatSchedule(tgt.schedule, store().lang)}
                                      </span>
                                      <Show when={uploadEstimate()}>
                                        {(est) => (
                                          <span
                                            title={
                                              est().hasPreviousSync
                                                ? ui(
                                                    `前回の同期以降のローカルバックアップ増分（${est().pendingBackupCount}件）から算出した目安です`,
                                                    `Estimated from ${est().pendingBackupCount} local backup(s) since the last sync`,
                                                  )
                                                : ui(
                                                    `これまでのローカルバックアップ増分（${est().pendingBackupCount}件）から算出した目安です`,
                                                    `Estimated from ${est().pendingBackupCount} completed local backup(s)`,
                                                  )
                                            }
                                          >
                                            {t("dashboard.estimated_upload")}:{" "}
                                            {est().estimatedBytes > 0
                                              ? ui(
                                                  `約 ${formatBytes(est().estimatedBytes)}`,
                                                  `~${formatBytes(est().estimatedBytes)}`,
                                                )
                                              : formatBytes(0)}
                                          </span>
                                        )}
                                      </Show>
                                    </div>
                                    <Show when={view().activeJob}>
                                      {(job) => (
                                        <div style={{ "margin-top": "10px" }}>
                                          <Show
                                            when={job().progress}
                                            fallback={
                                              <>
                                                <SdkProgress
                                                  aria-label={ui(
                                                    `${profile.name} のバックアップ進捗`,
                                                    `Backup progress for ${profile.name}`,
                                                  )}
                                                >
                                                  <ProgressTrack>
                                                    <ProgressIndicator />
                                                  </ProgressTrack>
                                                </SdkProgress>
                                                <div
                                                  class="row-between"
                                                  style={{
                                                    "font-size": "12px",
                                                    "margin-top": "4px",
                                                    "flex-wrap": "nowrap",
                                                  }}
                                                >
                                                  <span class="truncate-text">
                                                    {t("dashboard.running_background")}
                                                  </span>
                                                  <span
                                                    style={{
                                                      color: "var(--text-muted)",
                                                      "white-space": "nowrap",
                                                    }}
                                                  >
                                                    {t("dashboard.cancel_external_unavailable")}
                                                  </span>
                                                </div>
                                              </>
                                            }
                                          >
                                            {(prog) => (
                                              <>
                                                <SdkProgress
                                                  value={Math.min(100, Math.round(prog().percent))}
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
                                                  class="row-between"
                                                  style={{
                                                    "font-size": "12px",
                                                    "margin-top": "4px",
                                                    "flex-wrap": "nowrap",
                                                  }}
                                                >
                                                  <span
                                                    class="truncate-text"
                                                    title={prog().currentFile || undefined}
                                                  >
                                                    {prog().currentFile ||
                                                      t("dashboard.running_background")}{" "}
                                                    ({formatBytes(prog().speedBps)}/s)
                                                  </span>
                                                  <Show
                                                    when={
                                                      !job().canCancel &&
                                                      !job().runId.startsWith("pending:")
                                                    }
                                                    fallback={
                                                      <Button
                                                        disabled={
                                                          view().isCanceling || !job().canCancel
                                                        }
                                                        onClick={() =>
                                                          void cancelBackupRun(job().runId)
                                                        }
                                                      >
                                                        {view().isCanceling
                                                          ? ui("キャンセル中…", "Canceling…")
                                                          : t("dashboard.cancel")}
                                                      </Button>
                                                    }
                                                  >
                                                    <span
                                                      style={{
                                                        color: "var(--text-muted)",
                                                        "white-space": "nowrap",
                                                      }}
                                                    >
                                                      {t("dashboard.cancel_external_unavailable")}
                                                    </span>
                                                  </Show>
                                                </div>
                                              </>
                                            )}
                                          </Show>
                                        </div>
                                      )}
                                    </Show>
                                  </div>
                                );
                              }}
                            </For>
                          </div>
                        )}
                      </For>
                    </div>
                  </>
                }
              >
                <Match when={profilesLoadBlocked()}>
                  <EmptyState
                    card
                    role="alert"
                    title={ui(
                      "バックアップ設定を読み込めませんでした",
                      "Unable to load backup profiles",
                    )}
                    description={store().serviceErrors.profiles}
                  >
                    <Button
                      data-variant="solid"
                      disabled={store().revalidating}
                      onClick={() => void refreshKuraData()}
                    >
                      {store().revalidating ? ui("再試行中…", "Retrying…") : ui("再試行", "Retry")}
                    </Button>
                  </EmptyState>
                </Match>
                <Match when={optimisticProfiles().length === 0}>
                  <EmptyState
                    card
                    title={t("dashboard.no_profiles")}
                    description={t("app.tagline")}
                  >
                    <div class="onboarding-steps">
                      <For each={onboardingSteps()}>
                        {([num, title, desc]) => (
                          <div class="card-nested stack onboarding-step">
                            <span class="onboarding-step-num">{num}</span>
                            <strong>{title}</strong>
                            <span>{desc}</span>
                          </div>
                        )}
                      </For>
                    </div>
                    <div class="row">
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
                </Match>
              </Switch>
            </div>
          </TabsPanel>

          <TabsPanel value="restore">
            <div class="card flex-col restore-card" style={{ "margin-bottom": 0 }}>
              <div class="row card-nested guide-strip">
                <For each={restoreGuideSteps()}>
                  {(label, idx) => (
                    <span style={{ display: "contents" }}>
                      <Show when={idx() > 0}>
                        <span aria-hidden="true">→</span>
                      </Show>
                      <span class="row-compact" style={{ gap: "6px" }}>
                        <span class="guide-num">{idx() + 1}</span>
                        <span>{label}</span>
                      </span>
                    </span>
                  )}
                </For>
              </div>
              <div class="row restore-toolbar">
                <SelectBox
                  ariaLabel="Restore profile"
                  value={effectiveRestoreProfileId()}
                  options={optimisticProfiles().map((p) => [p.id, p.name] as const)}
                  onChange={(profileId) => {
                    reqId.snapshots += 1;
                    reqId.files += 1;
                    reqId.diff += 1;
                    setBusyKey("snapshots", false);
                    setBusyKey("files", false);
                    setBusyKey("diff", false);
                    const nextTargets = profileMap().get(profileId)?.targets ?? [];
                    const nextTargetId =
                      nextTargets.find((tgt) => tgt.primary)?.id ?? nextTargets[0]?.id ?? "";
                    const prev = restore();
                    setRestore({
                      ...EMPTY_RESTORE,
                      profileId,
                      targetId: nextTargetId,
                      destDir: prev.destDir,
                      overwrite: prev.overwrite,
                    });
                  }}
                />
                <SelectBox
                  ariaLabel="Restore target"
                  value={effectiveRestoreTargetId()}
                  options={effectiveRestoreTargets().map(
                    (tgt) => [tgt.id, t(`provider.${tgt.type}.name`)] as const,
                  )}
                  onChange={(targetId) => {
                    reqId.snapshots += 1;
                    reqId.files += 1;
                    reqId.diff += 1;
                    setBusyKey("snapshots", false);
                    setBusyKey("files", false);
                    setBusyKey("diff", false);
                    patchRestore({
                      targetId,
                      snapshots: [],
                      selectedId: "",
                      compareIds: [],
                      files: [],
                      selectedPaths: [],
                      diff: [],
                      diffOpen: false,
                    });
                  }}
                />
                <Button
                  data-variant="solid"
                  disabled={
                    !effectiveRestoreProfileId() ||
                    !effectiveRestoreTargetId() ||
                    Boolean(busy().snapshots)
                  }
                  onClick={() => {
                    const pid = effectiveRestoreProfileId();
                    const tid = effectiveRestoreTargetId();
                    if (!pid || !tid) {
                      return;
                    }
                    void loadWithSwr(
                      "snapshots",
                      snapshotCache,
                      `${pid}:${tid}`,
                      () => kuraApi.restore.listSnapshots(pid, tid),
                      (snapshots) => {
                        const idSet = new Set(snapshots.map((s) => s.id));
                        setRestore((prev) => ({
                          ...prev,
                          snapshots,
                          compareIds: prev.compareIds.filter((id) => idSet.has(id)),
                        }));
                      },
                    );
                  }}
                >
                  <RestoreIcon />
                  {busy().snapshots ? ui("読み込み中…", "Loading…") : t("restore.select_snapshot")}
                </Button>
                <div class="row-compact restore-mount-btn">
                  <Show when={restoreGDriveTarget()}>
                    <Button
                      disabled={!effectiveRestoreProfileId() || Boolean(busy().pull)}
                      onClick={() => {
                        const primaryLocal = effectiveRestoreTargets().find((tgt) => tgt.primary);
                        const defaultRepo =
                          typeof primaryLocal?.options.repo_path === "string"
                            ? primaryLocal.options.repo_path
                            : "";
                        setPullDestDir(defaultRepo);
                        setPullOpen(true);
                      }}
                    >
                      {busy().pull
                        ? ui("取得中…", "Fetching…")
                        : ui("Google ドライブから取得", "Fetch from Google Drive")}
                    </Button>
                  </Show>
                  <Show when={store().health?.fuse.supported}>
                    <Button
                      disabled={
                        !store().health?.fuse.available ||
                        !effectiveRestoreProfileId() ||
                        !effectiveRestoreTargetId() ||
                        Boolean(busy().mount) ||
                        Boolean(busy().snapshots)
                      }
                      onClick={() => {
                        const pid = effectiveRestoreProfileId();
                        const tid = effectiveRestoreTargetId();
                        runBusy("mount", async () => {
                          const m = await kuraApi.restore.mount(pid, tid);
                          pushNotification(`${t("restore.mount")}: ${m.mountDir}`, "success");
                          setStoreMounts(await kuraApi.restore.listMounts());
                        });
                      }}
                    >
                      {busy().mount ? ui("マウント中…", "Mounting…") : t("restore.mount")}
                    </Button>
                  </Show>
                </div>
              </div>

              <div class="restore-body">
                <Switch
                  fallback={
                    <Resizable
                      orientation="horizontal"
                      autoSaveId="kura-restore-split"
                      class="restore-resizable"
                    >
                      <ResizablePanel
                        id="restore-snapshots"
                        defaultSize={46}
                        minSize="260px"
                        class="restore-resizable-panel"
                      >
                        <div
                          class={`restore-pane restore-snapshot-pane${busy().snapshots ? " is-refreshing" : ""}`}
                        >
                          <div
                            ref={(el) => {
                              snapshotScrollEl = el;
                            }}
                            class="restore-snapshot-scroll"
                          >
                            <table class="restore-snapshot-table">
                              <thead>
                                <tr>
                                  <th class="snapshot-check-col">
                                    <span class="sr-only">{ui("比較選択", "Compare")}</span>
                                  </th>
                                  <th>{ui("履歴ID", "ID")}</th>
                                  <th>{ui("日時", "Time")}</th>
                                  <th>{ui("容量", "Size")}</th>
                                </tr>
                              </thead>
                              <tbody>
                                <For each={restore().snapshots}>
                                  {(s, rowIdx) => {
                                    const compareIdx = () => restore().compareIds.indexOf(s.id);
                                    const isCompared = () => compareIdx() !== -1;
                                    const compareDisabled = () =>
                                      !isCompared() && restore().compareIds.length >= 2;
                                    return (
                                      <tr
                                        class="snapshot-row"
                                        tabindex={0}
                                        aria-selected={
                                          restore().selectedId === s.id ? "true" : "false"
                                        }
                                        onKeyDown={(e) => {
                                          if (e.key === "Enter" || e.key === " ") {
                                            e.preventDefault();
                                            e.currentTarget.click();
                                          }
                                        }}
                                        onClick={() => {
                                          const pid = effectiveRestoreProfileId();
                                          const tid = effectiveRestoreTargetId();
                                          patchRestore(
                                            restore().selectedId === s.id
                                              ? { selectedId: s.id }
                                              : { selectedId: s.id, selectedPaths: [] },
                                          );
                                          void loadWithSwr(
                                            "files",
                                            fileCache,
                                            `${pid}:${tid}:${s.id}`,
                                            () => kuraApi.restore.listFiles(pid, tid, s.id),
                                            (files) => patchRestore({ files }),
                                          );
                                        }}
                                      >
                                        <td
                                          class="snapshot-check-cell"
                                          onClick={(e) => e.stopPropagation()}
                                          onKeyDown={(e) => e.stopPropagation()}
                                        >
                                          <Checkbox
                                            class="compare-checkbox"
                                            aria-label={ui(
                                              `比較対象として選択: ${s.shortId}`,
                                              `Select for comparison: ${s.shortId}`,
                                            )}
                                            checked={isCompared()}
                                            disabled={compareDisabled()}
                                            onCheckedChange={(nextChecked) => {
                                              const checked = nextChecked === true;
                                              const curCompareIds = restore().compareIds;
                                              const prevLen = curCompareIds.length;
                                              const nextCompareIds = checked
                                                ? prevLen < 2 && !curCompareIds.includes(s.id)
                                                  ? [...curCompareIds, s.id]
                                                  : curCompareIds
                                                : curCompareIds.filter((id) => id !== s.id);
                                              patchRestore({ compareIds: nextCompareIds });
                                              if (
                                                prevLen === 0 &&
                                                nextCompareIds.length > 0 &&
                                                rowIdx() === restore().snapshots.length - 1
                                              ) {
                                                requestAnimationFrame(() => {
                                                  if (snapshotScrollEl) {
                                                    snapshotScrollEl.scrollTop =
                                                      snapshotScrollEl.scrollHeight;
                                                  }
                                                });
                                              }
                                            }}
                                          >
                                            <CheckboxIndicator>
                                              <span class="compare-check-num">
                                                {isCompared() ? compareIdx() + 1 : ""}
                                              </span>
                                            </CheckboxIndicator>
                                          </Checkbox>
                                        </td>
                                        <td>
                                          <code>{s.shortId}</code>
                                        </td>
                                        <td>{formatDateTime(s.time, store().lang)}</td>
                                        <td>{formatBytes(s.size ?? 0)}</td>
                                      </tr>
                                    );
                                  }}
                                </For>
                              </tbody>
                            </table>
                          </div>

                          <Show when={restore().compareIds.length > 0}>
                            <div
                              class="restore-compare-footer"
                              role="region"
                              aria-label={ui("履歴比較", "Snapshot comparison")}
                            >
                              <span class="restore-compare-count">
                                {ui(
                                  `2件中${restore().compareIds.length}件選択`,
                                  `${restore().compareIds.length} of 2 selected`,
                                )}
                              </span>
                              <Button
                                data-variant="solid"
                                class="btn-compact"
                                disabled={restore().compareIds.length !== 2 || Boolean(busy().diff)}
                                onClick={() => {
                                  const [firstId, secondId] = restore().compareIds;
                                  if (!firstId || !secondId) {
                                    return;
                                  }
                                  const pid = effectiveRestoreProfileId();
                                  const tid = effectiveRestoreTargetId();
                                  const currentReqId = ++reqId.diff;
                                  setBusyKey("diff", true);
                                  patchRestore({ diff: [], diffOpen: true });
                                  void (async () => {
                                    try {
                                      const diff = await kuraApi.restore.diff(
                                        pid,
                                        tid,
                                        firstId,
                                        secondId,
                                      );
                                      if (reqId.diff !== currentReqId) {
                                        return;
                                      }
                                      patchRestore({ diff: Array.isArray(diff) ? diff : [] });
                                    } catch (error) {
                                      if (reqId.diff === currentReqId) {
                                        pushActionError(error);
                                        patchRestore({ diffOpen: false });
                                      }
                                    } finally {
                                      if (reqId.diff === currentReqId) {
                                        setBusyKey("diff", false);
                                      }
                                    }
                                  })();
                                }}
                              >
                                {busy().diff
                                  ? ui("比較中…", "Comparing…")
                                  : ui("差分を表示する", "Show diff")}
                              </Button>
                            </div>
                          </Show>
                        </div>
                      </ResizablePanel>

                      <ResizableHandle
                        class="restore-resize-handle"
                        aria-label={ui(
                          "バックアップ一覧とファイル一覧の幅を調整",
                          "Resize snapshot list and file list panes",
                        )}
                      >
                        <span class="restore-resize-grip" aria-hidden="true" />
                      </ResizableHandle>

                      <ResizablePanel
                        id="restore-files"
                        defaultSize={54}
                        minSize="300px"
                        class="restore-resizable-panel"
                      >
                        <div
                          class={`restore-pane restore-files-pane${busy().files ? " is-refreshing" : ""}`}
                        >
                          <div class="restore-filter-bar">
                            <SelectBox
                              ariaLabel={ui("絞り込み方法", "Filter mode")}
                              value={restore().filterMode}
                              disabled={Boolean(busy().files && restore().files.length === 0)}
                              options={[
                                ["name", ui("ファイル名", "File name")],
                                ["ext", ui("拡張子", "Extension")],
                                ["glob", ui("globパターン", "Glob pattern")],
                              ]}
                              onChange={(mode) => {
                                if (mode === "name" || mode === "ext" || mode === "glob") {
                                  patchRestore({ filterMode: mode });
                                }
                              }}
                            />
                            <Input
                              class="restore-filter-input"
                              aria-label={
                                restore().filterMode === "ext"
                                  ? ui("拡張子で絞り込み", "Filter by extension")
                                  : restore().filterMode === "glob"
                                    ? ui("globパターンで絞り込み", "Filter by glob pattern")
                                    : ui("ファイル名で絞り込み", "Filter by file name")
                              }
                              maxlength={INPUT_LIMITS.patternMaxLen}
                              placeholder={
                                restore().filterMode === "ext"
                                  ? ui("例：pdf, jpg, md", "e.g. pdf, jpg, md")
                                  : restore().filterMode === "glob"
                                    ? ui(
                                        "例：**/*.md, ~/Documents/*.pdf",
                                        "e.g. **/*.md, ~/Documents/*.pdf",
                                      )
                                    : ui("ファイル名で絞り込み", "Filter by file name")
                              }
                              disabled={Boolean(busy().files && restore().files.length === 0)}
                              value={restore().filter}
                              onInput={(e) => patchRestore({ filter: e.currentTarget.value })}
                              onChange={(e) => patchRestore({ filter: e.currentTarget.value })}
                            />
                          </div>

                          <div class="restore-files-area">
                            <Switch
                              fallback={
                                <VirtualList
                                  fillHeight
                                  items={filteredFiles()}
                                  itemHeight={32}
                                  viewportHeight={224}
                                  ariaLabel="Snapshot files"
                                  getKey={(f) => f.path}
                                  renderItem={(f) => {
                                    const parts = splitPathForMiddleEllipsis(f.path);
                                    return (
                                      <CheckRow
                                        style={{
                                          width: "100%",
                                          "min-width": 0,
                                          "flex-wrap": "nowrap",
                                        }}
                                        checked={selectedPathSet().has(f.path)}
                                        onChange={(checked) =>
                                          patchRestore({
                                            selectedPaths: checked
                                              ? [...restore().selectedPaths, f.path]
                                              : restore().selectedPaths.filter((x) => x !== f.path),
                                          })
                                        }
                                      >
                                        <span class="restore-file-row-text" title={f.path}>
                                          <span class="restore-file-path">
                                            <span class="restore-file-path-start">
                                              {parts.start}
                                            </span>
                                            <Show when={parts.end}>
                                              <span class="restore-file-path-end">{parts.end}</span>
                                            </Show>
                                          </span>
                                          <span class="restore-file-size">
                                            {" "}
                                            ({formatBytes(f.size)})
                                          </span>
                                        </span>
                                      </CheckRow>
                                    );
                                  }}
                                />
                              }
                            >
                              <Match when={busy().files && restore().files.length === 0}>
                                <RestoreFilesSkeleton />
                              </Match>
                              <Match when={filteredFiles().length === 0}>
                                <EmptyState
                                  icon={false}
                                  compact
                                  description={ui(
                                    "表示するファイルがありません",
                                    "No files to display",
                                  )}
                                >
                                  <Show when={restore().filter.trim()}>
                                    <Button onClick={() => patchRestore({ filter: "" })}>
                                      {ui("絞り込みを解除", "Clear filter")}
                                    </Button>
                                  </Show>
                                </EmptyState>
                              </Match>
                            </Switch>
                          </div>

                          <div class="restore-controls">
                            <LabeledField
                              label={ui("復元先フォルダーのパスを入力", "Destination folder path")}
                              help={{
                                buttonLabel: ui(
                                  "復元先フォルダーのヘルプ",
                                  "Help for restore folder",
                                ),
                                title: ui(
                                  "安全な別フォルダーへの復元",
                                  "Restoring to a separate folder",
                                ),
                                body: ui(
                                  "現在のファイルを壊さないよう、まずは別のフォルダーへ取り出して中身を確認するのがおすすめです。",
                                  "Restoring to a separate folder lets you inspect recovered files safely without touching current files.",
                                ),
                                example: "~/kura-restore",
                              }}
                            >
                              <Input
                                disabled={restore().overwrite}
                                value={restore().destDir}
                                onInput={(e) => patchRestore({ destDir: e.currentTarget.value })}
                                onChange={(e) => patchRestore({ destDir: e.currentTarget.value })}
                                placeholder={ui("例：~/kura-restore", "e.g. ~/kura-restore")}
                              />
                            </LabeledField>

                            <DisclosureSection
                              label={ui("高度な復元オプション", "Advanced restore options")}
                              badge={
                                <Show when={restore().overwrite}>
                                  <span class="badge warn">ON</span>
                                </Show>
                              }
                            >
                              <div class="row-compact" style={{ "margin-top": "8px" }}>
                                <CheckRow
                                  checked={restore().overwrite}
                                  onChange={(overwrite) => patchRestore({ overwrite })}
                                >
                                  <span>{t("restore.overwrite")}</span>
                                </CheckRow>
                                <FieldHelp
                                  buttonLabel={ui(
                                    "上書き復元のヘルプ",
                                    "Help for overwrite restore",
                                  )}
                                  title={ui("元の場所へ上書き復元とは", "Overwrite original files")}
                                  body={ui(
                                    "チェックを入れると、復元先フォルダーではなく元の場所に直接戻します。実行前に確認画面が出ます。",
                                    "When checked, files are restored directly to their original paths after a confirmation prompt.",
                                  )}
                                />
                              </div>
                            </DisclosureSection>

                            <div class="restore-action-row">
                              <Button
                                data-variant="solid"
                                class={restore().overwrite ? "btn-danger-solid" : undefined}
                                disabled={
                                  Boolean(busy().restore) ||
                                  Boolean(busy().files) ||
                                  Boolean(busy().snapshots) ||
                                  !restore().selectedId ||
                                  (!restore().overwrite && restore().destDir.trim().length === 0)
                                }
                                onClick={() =>
                                  restore().overwrite
                                    ? setConfirmSpec({
                                        title: t("restore.overwrite"),
                                        description: t("restore.overwrite_confirm"),
                                        confirmLabel: t("restore.overwrite"),
                                        onConfirm: () => void executeRestore(),
                                      })
                                    : void executeRestore()
                                }
                              >
                                {busy().restore
                                  ? ui("復元中…", "Restoring…")
                                  : restore().overwrite
                                    ? t("restore.overwrite")
                                    : t("restore.to_folder")}
                              </Button>
                            </div>
                          </div>
                        </div>
                      </ResizablePanel>
                    </Resizable>
                  }
                >
                  <Match when={busy().snapshots && restore().snapshots.length === 0}>
                    <Resizable
                      orientation="horizontal"
                      autoSaveId="kura-restore-split"
                      class="restore-resizable"
                      aria-busy="true"
                    >
                      <ResizablePanel
                        id="restore-snapshots"
                        defaultSize={46}
                        minSize="260px"
                        class="restore-resizable-panel"
                      >
                        <div class="restore-pane restore-snapshot-pane">
                          <div class="restore-snapshot-scroll">
                            <table class="restore-snapshot-table">
                              <thead>
                                <tr>
                                  <th class="snapshot-check-col">
                                    <span class="sr-only">{ui("比較選択", "Compare")}</span>
                                  </th>
                                  <th>{ui("履歴ID", "ID")}</th>
                                  <th>{ui("日時", "Time")}</th>
                                  <th>{ui("容量", "Size")}</th>
                                </tr>
                              </thead>
                              <tbody>
                                <For each={[0, 1, 2, 3, 4, 5]}>
                                  {() => (
                                    <tr class="snapshot-skeleton-row">
                                      <td class="snapshot-check-cell">
                                        <span class="skeleton-box" />
                                      </td>
                                      <td>
                                        <span class="skeleton-line" style={{ width: "68px" }} />
                                      </td>
                                      <td>
                                        <span class="skeleton-line" style={{ width: "136px" }} />
                                      </td>
                                      <td>
                                        <span class="skeleton-line" style={{ width: "56px" }} />
                                      </td>
                                    </tr>
                                  )}
                                </For>
                              </tbody>
                            </table>
                          </div>
                        </div>
                      </ResizablePanel>
                      <ResizableHandle
                        class="restore-resize-handle"
                        aria-label={ui(
                          "バックアップ一覧とファイル一覧の幅を調整",
                          "Resize snapshot list and file list panes",
                        )}
                      >
                        <span class="restore-resize-grip" aria-hidden="true" />
                      </ResizableHandle>
                      <ResizablePanel
                        id="restore-files"
                        defaultSize={54}
                        minSize="300px"
                        class="restore-resizable-panel"
                      >
                        <div class="restore-pane restore-files-pane">
                          <div class="restore-filter-bar">
                            <SelectBox
                              ariaLabel={ui("絞り込み方法", "Filter mode")}
                              value={restore().filterMode}
                              disabled
                              options={[
                                ["name", ui("ファイル名", "File name")],
                                ["ext", ui("拡張子", "Extension")],
                                ["glob", ui("globパターン", "Glob pattern")],
                              ]}
                              onChange={() => undefined}
                            />
                            <Input
                              class="restore-filter-input"
                              aria-label={ui("ファイル名で絞り込み", "Filter by file name")}
                              placeholder={ui("ファイル名で絞り込み", "Filter by file name")}
                              value=""
                              disabled
                              readonly
                            />
                          </div>
                          <div class="restore-files-area">
                            <RestoreFilesSkeleton />
                          </div>
                          <div class="restore-controls">
                            <LabeledField
                              label={ui("復元先フォルダーのパスを入力", "Destination folder path")}
                            >
                              <Input
                                disabled
                                readonly
                                value={restore().destDir}
                                placeholder={ui("例：~/kura-restore", "e.g. ~/kura-restore")}
                              />
                            </LabeledField>
                            <div class="restore-action-row">
                              <Button data-variant="solid" disabled>
                                {t("restore.to_folder")}
                              </Button>
                            </div>
                          </div>
                        </div>
                      </ResizablePanel>
                    </Resizable>
                  </Match>
                  <Match when={restore().snapshots.length === 0}>
                    <EmptyState
                      title={ui("まだ履歴を読み込んでいません", "No backup history loaded yet")}
                      description={ui(
                        "上のプルダウンで設定と保存先を選び、「過去の履歴を読み込む」ボタンを押してください。",
                        "Choose your backup plan and destination above, then click Load Snapshots.",
                      )}
                    />
                  </Match>
                </Switch>
              </div>

              <SnapshotDiffDialog
                open={restore().diffOpen}
                onOpenChange={(diffOpen) => patchRestore({ diffOpen })}
                title={t("restore.diff")}
                snapshotA={compareSnapshotA()}
                snapshotB={compareSnapshotB()}
                entries={restore().diff}
                loading={Boolean(busy().diff)}
                lang={store().lang}
              />

              <Dialog open={pullOpen()} onOpenChange={setPullOpen}>
                <DialogBackdrop />
                <DialogContent>
                  <DialogTitle>
                    {ui("Google ドライブからバックアップを取得", "Fetch backup from Google Drive")}
                  </DialogTitle>
                  <DialogDescription>
                    {ui(
                      "Google ドライブ上の暗号化バックアップをローカルフォルダーへダウンロードします。完了後、この画面からそのまま履歴の確認と復元を行えます。",
                      "Downloads the encrypted repository from Google Drive to a local folder so you can browse snapshots and restore safely.",
                    )}
                  </DialogDescription>
                  <LabeledField label={ui("保存先ローカルフォルダー", "Destination local folder")}>
                    <Input
                      maxlength={INPUT_LIMITS.pathMaxLen}
                      value={pullDestDir()}
                      onInput={(e) => setPullDestDir(e.currentTarget.value)}
                      onChange={(e) => setPullDestDir(e.currentTarget.value)}
                      placeholder={ui(
                        "例：~/Backups/kura/work-docs",
                        "e.g. ~/Backups/kura/work-docs",
                      )}
                    />
                  </LabeledField>
                  <div
                    class="row-compact"
                    style={{ "justify-content": "flex-end", "margin-top": "8px" }}
                  >
                    <DialogClose disabled={Boolean(busy().pull)}>
                      {t("dashboard.cancel")}
                    </DialogClose>
                    <Button
                      data-variant="solid"
                      disabled={
                        Boolean(busy().pull) ||
                        pullDestDir().trim().length === 0 ||
                        !restoreGDriveTarget()
                      }
                      onClick={() => {
                        const target = restoreGDriveTarget();
                        if (!target) {
                          return;
                        }
                        const pid = effectiveRestoreProfileId();
                        const dest = pullDestDir().trim();
                        runBusy("pull", async () => {
                          await kuraApi.restore.pullFromMirror(pid, target.id, dest);
                          snapshotCache.clear();
                          setPullOpen(false);
                          pushNotification(
                            ui(
                              "Google ドライブからローカルへの取得が完了しました",
                              "Fetched repository from Google Drive to local storage",
                            ),
                            "success",
                          );
                        });
                      }}
                    >
                      {busy().pull ? ui("取得中…", "Fetching…") : ui("取得を開始", "Start fetch")}
                    </Button>
                  </div>
                </DialogContent>
              </Dialog>
            </div>
          </TabsPanel>

          <TabsPanel value="profiles">
            <div class="split-pane">
              <aside class="card stack scroll-y sidebar-pane" style={{ "margin-bottom": 0 }}>
                <div class="stack" style={{ gap: "8px" }}>
                  <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                    <PlusIcon />
                    {t("profiles.new")}
                  </Button>
                  <Button onClick={() => setShowConnectWizard(true)}>
                    <LinkIcon />
                    {t("profiles.connect_existing")}
                  </Button>
                </div>
                <hr class="sidebar-divider" />
                <div class="sidebar-section">
                  <div class="sidebar-section-title">
                    {ui("バックアップ設定の一覧", "Backup plans")}
                  </div>
                  <Show
                    when={optimisticProfiles().length > 0}
                    fallback={
                      <EmptyState icon={false} compact description={t("dashboard.no_profiles")} />
                    }
                  >
                    <div class="sidebar-nav-list">
                      <For each={optimisticProfiles()}>
                        {(p) => (
                          <button
                            type="button"
                            class="row-between profile-nav-item"
                            aria-current={selectedProfile()?.id === p.id ? "true" : undefined}
                            onClick={() => {
                              if (selectedProfile()?.id !== p.id) {
                                setDraftProfile(null);
                                setDirtyTargetIds(new Set<string>());
                              }
                              setSelectedProfileId(p.id);
                            }}
                          >
                            <span class="truncate-text">{p.name}</span>
                            <span class="badge mono">{p.targets.length}</span>
                          </button>
                        )}
                      </For>
                    </div>
                  </Show>
                </div>
              </aside>

              <section class="flex-col profile-detail-pane">
                <Show
                  when={activeProfile()}
                  fallback={
                    <EmptyState card title={t("dashboard.no_profiles")}>
                      <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                        <PlusIcon />
                        {t("dashboard.setup_wizard")}
                      </Button>
                    </EmptyState>
                  }
                >
                  {(prof) => {
                    const targetIds = createMemo(() => prof().targets.map((x) => x.id), {
                      equals: (a, b) => a.length === b.length && a.every((id, i) => id === b[i]),
                    });
                    return (
                      <div class="card flex-col profile-detail-card" style={{ "margin-bottom": 0 }}>
                        <div class="row-between profile-detail-header">
                          <div class="row-compact">
                            <h3 style={{ margin: 0 }}>{prof().name}</h3>
                            <Show when={hasUnsavedChanges()}>
                              <span class="badge warn">
                                {ui("未保存の編集あり", "Unsaved edits")}
                              </span>
                            </Show>
                          </div>
                          <div class="row-compact">
                            <Button
                              class="btn-danger"
                              onClick={() => {
                                const current = prof();
                                setConfirmSpec({
                                  title: t("profiles.delete"),
                                  description: ui(
                                    `設定「${current.name}」を削除しますか？（保存先にあるバックアップデータ自体は消去されません）`,
                                    `Delete backup plan "${current.name}"? Existing backup data at the destination will not be erased.`,
                                  ),
                                  confirmLabel: t("profiles.delete"),
                                  onConfirm: () => handleDeleteProfileOptimistic(current.id),
                                });
                              }}
                            >
                              {t("profiles.delete")}
                            </Button>
                            <Button
                              onClick={() =>
                                void runSafe(async () => {
                                  pushNotification(
                                    (await kuraApi.profile.exportToml(prof().id)).slice(0, 160),
                                    "info",
                                  );
                                })
                              }
                            >
                              {t("profiles.import_export")}
                            </Button>
                          </div>
                        </div>

                        <div class="scroll-y profile-detail-scroll">
                          <div class="stack" style={{ "padding-top": "12px" }}>
                            <For each={targetIds()}>
                              {(tgtId) => {
                                const tgtMemo = createMemo(() =>
                                  prof().targets.find((x) => x.id === tgtId),
                                );
                                return (
                                  <Show when={tgtMemo()}>
                                    {(tgt) => {
                                      const isMirrorTarget = () => tgt().type === "gdrive";
                                      const effectiveRetention = () => {
                                        const cur = tgt();
                                        const primary = primaryTarget();
                                        return !cur.primary &&
                                          (cur.inheritRetention ?? true) &&
                                          primary
                                          ? primary.retention
                                          : cur.retention;
                                      };

                                      return (
                                        <div class="card-nested stack">
                                          <div class="row-between">
                                            <strong>
                                              {tgt().primary
                                                ? t("profiles.local_baseline")
                                                : t("profiles.additional_destinations")}{" "}
                                              — {t(`provider.${tgt().type}.name`)}
                                            </strong>
                                            <div class="row-compact">
                                              <Show when={!tgt().primary}>
                                                <Button
                                                  class="btn-danger"
                                                  onClick={() => {
                                                    const label = t(`provider.${tgt().type}.name`);
                                                    const currentProf = prof();
                                                    setConfirmSpec({
                                                      title: ui(
                                                        "予備の保存先を削除",
                                                        "Remove destination",
                                                      ),
                                                      description: ui(
                                                        `保存先「${label}」をこの設定から削除しますか？（保存先にあるバックアップデータ自体は消去されません）`,
                                                        `Remove destination "${label}" from this plan? Existing backup data will not be erased.`,
                                                      ),
                                                      confirmLabel: ui(
                                                        "この保存先を削除",
                                                        "Remove",
                                                      ),
                                                      onConfirm: () => {
                                                        const persisted =
                                                          store().profiles.find(
                                                            (p) => p.id === currentProf.id,
                                                          ) ?? currentProf;
                                                        handleSaveProfileOptimistic(
                                                          {
                                                            ...persisted,
                                                            targets: persisted.targets.filter(
                                                              (x) => x.id !== tgtId,
                                                            ),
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
                                              </Show>
                                              <Show when={!isMirrorTarget()}>
                                                <Button
                                                  disabled={Boolean(busy().scan)}
                                                  onClick={() =>
                                                    runBusy("scan", async () => {
                                                      setDryRunScan(
                                                        await kuraApi.profile.dryRunScan(
                                                          prof().id,
                                                          tgtId,
                                                        ),
                                                      );
                                                    })
                                                  }
                                                >
                                                  {busy().scan
                                                    ? ui("確認中…", "Scanning…")
                                                    : t("profiles.dry_run_scan")}
                                                </Button>
                                                <Button
                                                  disabled={Boolean(busy().forget)}
                                                  onClick={() =>
                                                    runBusy("forget", async () => {
                                                      setDryRunForget(
                                                        await kuraApi.profile.dryRunForget(
                                                          prof().id,
                                                          tgtId,
                                                        ),
                                                      );
                                                    })
                                                  }
                                                >
                                                  {busy().forget
                                                    ? ui("確認中…", "Checking…")
                                                    : t("profiles.dry_run_forget")}
                                                </Button>
                                              </Show>
                                            </div>
                                          </div>

                                          <Show when={!tgt().primary}>
                                            <div class="setting-list">
                                              <SettingSwitchRow
                                                title={ui(
                                                  "この予備の保存先を有効にする",
                                                  "Enable this destination",
                                                )}
                                                description={ui(
                                                  "オンにすると即時反映され、自動バックアップの対象に含まれます。",
                                                  "Takes effect immediately and includes this destination in scheduled backups.",
                                                )}
                                                checked={tgt().enabled}
                                                onCheckedChange={(checked) =>
                                                  handleToggleTargetOptimistic(
                                                    prof(),
                                                    tgtId,
                                                    (x) => ({
                                                      ...x,
                                                      enabled: checked,
                                                    }),
                                                  )
                                                }
                                              />
                                              <Show when={!isMirrorTarget()}>
                                                <SettingSwitchRow
                                                  title={t("profiles.inherit_selection")}
                                                  description={ui(
                                                    "オフにすると、この保存先だけの対象フォルダーや除外ルールを個別に編集できます。",
                                                    "Turn off to edit separate folders and exclusions for this destination.",
                                                  )}
                                                  checked={tgt().inheritSelection ?? true}
                                                  onCheckedChange={(checked) =>
                                                    handleToggleTargetOptimistic(
                                                      prof(),
                                                      tgtId,
                                                      (x, p) =>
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
                                                    )
                                                  }
                                                />
                                                <SettingSwitchRow
                                                  title={t("profiles.inherit_retention")}
                                                  description={ui(
                                                    "オフにすると、この保存先だけの世代数（日次・週次・月次）を個別に設定できます。",
                                                    "Turn off to configure separate daily, weekly, and monthly counts.",
                                                  )}
                                                  checked={tgt().inheritRetention ?? true}
                                                  onCheckedChange={(checked) =>
                                                    handleToggleTargetOptimistic(
                                                      prof(),
                                                      tgtId,
                                                      (x, p) =>
                                                        !checked && p
                                                          ? {
                                                              ...x,
                                                              inheritRetention: false,
                                                              retention: { ...p.retention },
                                                            }
                                                          : { ...x, inheritRetention: checked },
                                                    )
                                                  }
                                                />
                                              </Show>
                                            </div>
                                          </Show>

                                          <Collapsible>
                                            <div class="row-between disclosure-bar">
                                              <CollapsibleTrigger class="disclosure-trigger">
                                                <ChevronRightIcon />
                                                <span>
                                                  {ui("詳細設定を編集", "Edit settings")} ·{" "}
                                                  {ui("自動実行", "Schedule")}:{" "}
                                                  {formatSchedule(tgt().schedule, store().lang)}
                                                </span>
                                              </CollapsibleTrigger>
                                              <Show when={!isMirrorTarget()}>
                                                <span class="disclosure-retention">
                                                  {ui("保存期間", "Retention")}:{" "}
                                                  <RetentionPopover
                                                    retention={effectiveRetention()}
                                                    lang={store().lang}
                                                  />
                                                </span>
                                              </Show>
                                            </div>
                                            <CollapsiblePanel>
                                              <TargetEditor
                                                target={tgt()}
                                                onSaveDefaultExclude={
                                                  saveStoreDefaultExcludePatterns
                                                }
                                                primary={primaryTarget()}
                                                lang={store().lang}
                                                isDirty={
                                                  hasUnsavedChanges() && dirtyTargetIds().has(tgtId)
                                                }
                                                onChange={(nextTarget) => {
                                                  const current = prof();
                                                  setDraftProfile({
                                                    ...current,
                                                    targets: current.targets.map((x) =>
                                                      x.id === tgtId ? nextTarget : x,
                                                    ),
                                                  });
                                                  setDirtyTargetIds((prev) =>
                                                    new Set(prev).add(tgtId),
                                                  );
                                                }}
                                                onSave={() =>
                                                  handleSaveProfileOptimistic(
                                                    prof(),
                                                    "",
                                                    false,
                                                    true,
                                                  )
                                                }
                                                onReset={() => {
                                                  const savedTarget =
                                                    selectedProfile()?.targets.find(
                                                      (x) => x.id === tgtId,
                                                    );
                                                  if (!savedTarget) {
                                                    return;
                                                  }
                                                  const nextDirty = new Set(dirtyTargetIds());
                                                  nextDirty.delete(tgtId);
                                                  setDirtyTargetIds(nextDirty);
                                                  if (nextDirty.size === 0) {
                                                    setDraftProfile(null);
                                                  } else {
                                                    const current = prof();
                                                    setDraftProfile({
                                                      ...current,
                                                      targets: current.targets.map((x) =>
                                                        x.id === tgtId ? savedTarget : x,
                                                      ),
                                                    });
                                                  }
                                                }}
                                              />
                                            </CollapsiblePanel>
                                          </Collapsible>
                                        </div>
                                      );
                                    }}
                                  </Show>
                                );
                              }}
                            </For>

                            <Show when={!hasLocal() || !hasGDrive()}>
                              <div class="row-compact">
                                <Show when={!hasLocal()}>
                                  <Button onClick={() => addTarget("local")}>
                                    <PlusIcon />{" "}
                                    {ui(
                                      "パソコン・外付けドライブを追加",
                                      "Add Local / External Drive",
                                    )}
                                  </Button>
                                </Show>
                                <Show when={!hasGDrive()}>
                                  <Button onClick={() => addTarget("gdrive")}>
                                    <PlusIcon /> {ui("Google ドライブを追加", "Add Google Drive")}
                                  </Button>
                                </Show>
                              </div>
                            </Show>

                            <Show when={dryRunScan()}>
                              {(scan) => (
                                <div class="card-nested pre-box">
                                  {ui(
                                    `対象: ${scan().includedFiles.length}件 (${formatBytes(scan().totalBytes)}) | 除外: ${scan().excludedCount}件 | スキップ: ${scan().skippedPaths.length}件`,
                                    `Included: ${scan().includedFiles.length} (${formatBytes(scan().totalBytes)}) | Excluded: ${scan().excludedCount} | Skipped: ${scan().skippedPaths.length}`,
                                  )}
                                </div>
                              )}
                            </Show>
                            <Show when={dryRunForget()}>
                              {(forget) => (
                                <div class="card-nested pre-box">
                                  {ui(
                                    `保持: ${forget().keptSnapshots.length}件 | 削除予定: ${forget().removedSnapshots.length}件 | 安全ガード: ${forget().guardTriggered ? "発動" : "待機"}`,
                                    `Keep: ${forget().keptSnapshots.length} | Remove: ${forget().removedSnapshots.length} | Guard: ${String(forget().guardTriggered)}`,
                                  )}
                                </div>
                              )}
                            </Show>
                          </div>
                        </div>
                      </div>
                    );
                  }}
                </Show>
              </section>
            </div>
          </TabsPanel>

          <TabsPanel value="diagnostics">
            <Tabs
              class="flex-col diag-subtabs"
              value={diag().subTab}
              onValueChange={(next) => {
                if (next === "history" || next === "environment") {
                  patchDiag({ subTab: next });
                }
              }}
            >
              <TabsList class="diag-subtabs-list" aria-label={t("nav.diagnostics")}>
                <TabsTab value="history">
                  <span class="row-compact tab-label">
                    <span>{t("diagnostics.tab.history")}</span>
                  </span>
                </TabsTab>
                <TabsTab value="environment">
                  <span class="row-compact tab-label">
                    <span>{t("diagnostics.tab.environment")}</span>
                    <Show when={hasEnvIssue()}>
                      <span
                        class={`badge ${!store().health?.healthy || store().serviceErrors.health ? "err" : "warn"}`}
                        data-testid="diag-env-warning-badge"
                      >
                        !
                      </span>
                    </Show>
                  </span>
                </TabsTab>
              </TabsList>

              <TabsPanel value="history" class="diag-subtabs-panel">
                <RunHistoryPanel
                  runs={backupViewState().normalizedRuns}
                  profiles={optimisticProfiles()}
                  lang={store().lang}
                  t={t}
                  startedAtFilter={diag().startedAtFilter}
                  finishedAtFilter={diag().finishedAtFilter}
                  profileFilter={diag().profileFilter}
                  opFilter={diag().opFilter}
                  statusFilter={diag().statusFilter}
                  selectedRunId={diag().expandedRunId}
                  onStartedAtFilterChange={(startedAtFilter) => patchDiag({ startedAtFilter })}
                  onFinishedAtFilterChange={(finishedAtFilter) => patchDiag({ finishedAtFilter })}
                  onProfileFilterChange={(profileFilter) => patchDiag({ profileFilter })}
                  onOpFilterChange={(opFilter) => patchDiag({ opFilter })}
                  onStatusFilterChange={(statusFilter) => patchDiag({ statusFilter })}
                  onResetFilters={() =>
                    patchDiag({
                      startedAtFilter: null,
                      finishedAtFilter: null,
                      profileFilter: "",
                      opFilter: "",
                      statusFilter: "",
                    })
                  }
                  onSelectRun={(expandedRunId) => patchDiag({ expandedRunId })}
                  onDeleteRuns={deleteRuns}
                  resolveProfileName={resolveProfileName}
                  resolveTargetLabel={resolveTargetLabel}
                  formatRunErrorDetail={formatRunErrorDetail}
                  statusLabel={statusLabel}
                  opLabel={opLabel}
                  formatBytes={formatBytes}
                />
              </TabsPanel>

              <TabsPanel value="environment" class="diag-subtabs-panel scroll-y">
                <div class="grid-2" style={{ "flex-shrink": 0 }}>
                  <div class="card" style={{ "margin-bottom": 0 }}>
                    <h3 style={{ "margin-top": 0 }}>{t("diagnostics.env_health")}</h3>
                    <Switch fallback={<EnvTableSkeleton />}>
                      <Match when={envRows().length > 0}>
                        <div class="table-scroll">
                          <table class="kv-table">
                            <tbody>
                              <For each={envRows()}>
                                {([k, renderValue]) => (
                                  <tr>
                                    <td>{k}</td>
                                    <td>{renderValue()}</td>
                                  </tr>
                                )}
                              </For>
                            </tbody>
                          </table>
                        </div>
                      </Match>
                      <Match when={store().serviceErrors.health}>
                        <p class="field-hint" style={{ margin: 0 }}>
                          {ui(
                            "動作環境情報を取得できませんでした。上の「再試行」から再取得してください。",
                            "Unable to load environment health. Use Retry above to try again.",
                          )}
                        </p>
                      </Match>
                    </Switch>
                  </div>

                  <div class="card stack" style={{ "margin-bottom": 0 }}>
                    <div class="row-compact field-label-row">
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
                        maxlength={INPUT_LIMITS.pathMaxLen}
                        value={diag().outPath}
                        onInput={(e) => patchDiag({ outPath: e.currentTarget.value })}
                        onChange={(e) => patchDiag({ outPath: e.currentTarget.value })}
                        placeholder={ui("例：~/kura-diag.zip", "e.g. ~/kura-diag.zip")}
                      />
                    </LabeledField>
                    <CheckRow
                      checked={diag().anonymizePaths}
                      onChange={(anonymizePaths) => patchDiag({ anonymizePaths })}
                    >
                      <span>{t("diagnostics.anonymize_paths")}</span>
                    </CheckRow>
                    <div class="row">
                      <Button
                        data-variant="solid"
                        disabled={
                          diag().outPath.trim().length === 0 ||
                          Boolean(busy().diag) ||
                          (store().health === null && !store().serviceErrors.health)
                        }
                        onClick={() =>
                          runBusy("diag", async () => {
                            const out = diag().outPath.trim();
                            await kuraApi.system.exportDiagnosticZip(out, diag().anonymizePaths);
                            pushNotification(
                              ui(`${out} へ保存しました`, `Exported ${out}`),
                              "success",
                            );
                          })
                        }
                      >
                        {busy().diag ? ui("保存中…", "Exporting…") : t("diagnostics.export_zip")}
                      </Button>
                      <Show when={selectedProfile()}>
                        {(sel) => (
                          <Button
                            disabled={Boolean(busy().recovery)}
                            onClick={() =>
                              runBusy("recovery", async () => {
                                patchDiag({
                                  recoverySheet: await kuraApi.system.getRecoverySheet(
                                    sel().id,
                                    sel().targets[0]?.id ?? "local",
                                  ),
                                });
                              })
                            }
                          >
                            {busy().recovery
                              ? ui("生成中…", "Loading…")
                              : t("diagnostics.recovery_sheet")}
                          </Button>
                        )}
                      </Show>
                    </div>
                    <Show when={diag().recoverySheet}>
                      {(sheet) => <div class="card-nested pre-box">{sheet().markdown}</div>}
                    </Show>
                  </div>
                </div>
              </TabsPanel>
            </Tabs>
          </TabsPanel>
        </div>
      </main>

      <footer class="row-between status-bar">
        <div class="row">
          <span class="row-compact" style={{ color: "var(--text-secondary)" }}>
            <StatusIndicator
              state={
                store().health === null && store().revalidating
                  ? "running"
                  : store().health?.healthy
                    ? "ok"
                    : "warn"
              }
              size={14}
            />
            {store().health === null && store().revalidating
              ? ui("確認中…", "Checking…")
              : store().health?.healthy
                ? t("status.healthy")
                : t("status.attention")}
          </span>
          <Show when={store().revalidating}>
            <span style={{ color: "var(--accent)" }} aria-live="polite">
              {ui("同期中…", "Syncing…")}
            </span>
          </Show>
        </div>

        <div class="row">
          <span class="row-compact" style={{ gap: "6px" }} title={footerBackupSummary().title}>
            <Show when={footerBackupSummary().hasActive}>
              <StatusIndicator state="running" size={12} />
            </Show>
            <span>{footerBackupSummary().text}</span>
          </span>
          <Show when={optimisticMounts().length > 0}>
            <span>{t("status.active_mounts", { count: optimisticMounts().length })}</span>
            <Button
              onClick={() =>
                runOptimistic(
                  () => setOptimisticMountsOverride([]),
                  () => setOptimisticMountsOverride(null),
                  async () => {
                    await kuraApi.restore.unmountAll();
                    setStoreMounts([]);
                  },
                )
              }
            >
              {t("status.unmount_all")}
            </Button>
          </Show>
        </div>

        <div class="row">
          <Show
            when={
              optimisticUpdateStatus()?.available && optimisticUpdateStatus()?.release
                ? optimisticUpdateStatus()
                : undefined
            }
          >
            {(status) => {
              const release = () => status().release;
              return (
                <Popover open={updateOpen()} onOpenChange={setUpdateOpen}>
                  <PopoverTrigger>
                    {t("update.badge", { version: release()?.version ?? "" })}
                  </PopoverTrigger>
                  <PopoverContent class="update-popover">
                    <PopoverTitle>{release()?.version}</PopoverTitle>
                    <Show when={release()?.releaseNotes}>
                      {(notes) => (
                        <div class="card-nested pre-box" style={{ "max-height": "160px" }}>
                          {notes()}
                        </div>
                      )}
                    </Show>
                    <Show when={store().updateProgress}>
                      {(progress) => (
                        <div class="muted" data-testid="update-progress">
                          {progress().stage === "installing"
                            ? ui("インストールして再起動中...", "Installing and restarting...")
                            : ui(
                                `ダウンロード中... ${Math.round(progress().percent)}%`,
                                `Downloading... ${Math.round(progress().percent)}%`,
                              )}
                        </div>
                      )}
                    </Show>
                    <div class="row">
                      <Show
                        when={status().canSelfUpgrade === false && release()?.releaseUrl}
                        fallback={
                          <Button
                            data-variant="solid"
                            disabled={Boolean(busy().upgrade)}
                            onClick={() =>
                              !busy().upgrade &&
                              runBusy("upgrade", async () => {
                                try {
                                  await kuraApi.update.applyUpgrade();
                                } finally {
                                  clearUpdateProgress();
                                }
                              })
                            }
                          >
                            {busy().upgrade
                              ? ui("更新中...", "Updating...")
                              : t("update.upgrade_now")}
                          </Button>
                        }
                      >
                        {(url) => (
                          <Button data-variant="solid" onClick={() => void openExternalUrl(url())}>
                            {ui("リリースページを開く", "Open Release Page")}
                          </Button>
                        )}
                      </Show>
                      <PopoverClose onClick={() => handleUpdateDismissOptimistic("skip")}>
                        {t("update.skip_version")}
                      </PopoverClose>
                      <PopoverClose onClick={() => handleUpdateDismissOptimistic("disable")}>
                        {t("update.disable_checks")}
                      </PopoverClose>
                    </div>
                  </PopoverContent>
                </Popover>
              );
            }}
          </Show>
          <Show when={!optimisticUpdateStatus()?.available}>
            <Button
              type="button"
              class="status-update-btn"
              disabled={Boolean(busy().updateCheck)}
              aria-busy={busy().updateCheck ? "true" : undefined}
              onClick={handleCheckForUpdates}
            >
              <Show when={busy().updateCheck}>
                <StatusIndicator state="running" size={12} />
              </Show>
              {busy().updateCheck ? t("updates.checking") : t("updates.check_now")}
            </Button>
          </Show>
          <Show when={updateCheckResult() === "up_to_date" && !optimisticUpdateStatus()?.available}>
            <span class="status-update-note" role="status">
              {t("updates.up_to_date")}
            </span>
          </Show>
          <Show when={displayVersion()}>
            {(ver) => (
              <span class="mono" data-testid="status-app-version">
                {ver()}
              </span>
            )}
          </Show>
          <a
            class="status-repo-link"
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
          <NotificationCenterButton lang={store().lang} notifications={store().notifications} />
        </div>
      </footer>

      <ConfirmDialog
        open={confirmSpec() !== null}
        onOpenChange={(open) => {
          if (!open) {
            setConfirmSpec(null);
          }
        }}
        title={confirmSpec()?.title ?? ""}
        description={confirmSpec()?.description ?? ""}
        cancelLabel={t("dashboard.cancel")}
        confirmLabel={confirmSpec()?.confirmLabel ?? ""}
        onConfirm={() => {
          confirmSpec()?.onConfirm();
          setConfirmSpec(null);
        }}
      />

      <FirstRunWizardDialog
        open={showFirstRunWizard()}
        presetFolders={store().presetFolders}
        defaultExcludePatterns={store().defaultExcludePatterns}
        onSaveDefaultExclude={saveStoreDefaultExcludePatterns}
        onOpenChange={setShowFirstRunWizard}
        lang={store().lang}
        t={t}
        onComplete={(profile, password) => {
          setShowFirstRunWizard(false);
          handleSaveProfileOptimistic(profile, password, true);
        }}
      />

      <ConnectExistingDialog
        open={showConnectWizard()}
        onOpenChange={setShowConnectWizard}
        lang={store().lang}
        t={t}
        onComplete={(id, name, target, password) => {
          setShowConnectWizard(false);
          void runSafe(async () => {
            await kuraApi.profile.connectExisting(id, name, target, password);
            await refreshKuraData();
          });
        }}
      />
      <KuraToastRegion lang={store().lang} />
    </Tabs>
  );
}
