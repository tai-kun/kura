import {
  Suspense,
  use,
  useCallback,
  useMemo,
  useOptimistic,
  useState,
  useSyncExternalStore,
  useTransition,
} from "react";
import {
  AlertDialog,
  AlertDialogBackdrop,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
} from "@ui-sdk/react/alert-dialog";
import { Button } from "@ui-sdk/react/button";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/react/checkbox";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/react/collapsible";

import { Field, FieldLabel } from "@ui-sdk/react/field";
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
import { Switch, SwitchThumb } from "@ui-sdk/react/switch";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/react/tabs";

import { createSecondaryTarget, embeddedCatalogs, kuraApi, openExternalUrl } from "./api/kura";
import { RetentionPopover } from "./components/RetentionPopover";
import { TargetEditor } from "./components/TargetEditor";
import { formatDateTime, formatSchedule } from "./lib/formatters";
import { INPUT_LIMITS } from "./lib/limits";
import { FieldHelp } from "./components/FieldHelp";
import { ConnectExistingDialog, FirstRunWizardDialog } from "./components/SetupWizards";
import {
  ChevronIcon,
  DashboardIcon,
  DiagnosticsIcon,
  EmptyBoxIcon,
  KuraMarkIcon,
  LinkIcon,
  PlayIcon,
  PlusIcon,
  ProfilesIcon,
  RestoreIcon,
} from "./components/Icons";
import { VirtualList } from "./components/VirtualList";
import {
  changeStoreLanguage,
  changeStoreTheme,
  getInitialLoadPromise,
  getKuraSnapshot,
  clearUpdateProgress,
  refreshKuraData,
  saveStoreDefaultExcludePatterns,
  setStoreBanner,
  setStoreMounts,
  setStoreProfiles,
  subscribeKuraStore,
} from "./state/kuraStore";
import type {
  DiffEntry,
  DryRunScanResult,
  FileEntry,
  ForgetResult,
  NavTab,
  Profile,
  RecoverySheet,
  SnapshotInfo,
} from "./types/kura";

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) {
    return "0 B";
  }
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  const idx = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / Math.pow(1024, idx)).toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export function App() {
  return (
    <Suspense fallback={<AppSkeleton />}>
      <AppWorkspace initialLoad={getInitialLoadPromise()} />
    </Suspense>
  );
}

function AppSkeleton() {
  return (
    <div className="app-shell" aria-busy="true" aria-label="Loading Kura">
      <header className="top-nav">
        <div className="row">
          <span className="brand">Kura</span>
          <div className="skeleton-line" style={{ width: 320 }} />
        </div>
        <div className="skeleton-line" style={{ width: 96 }} />
      </header>
      <main className="main-content">
        <div className="grid-2">
          {[0, 1].map((idx) => (
            <div key={idx} className="card stack">
              <div className="skeleton-line skeleton-title" />
              <div className="skeleton-line" />
              <div className="skeleton-line skeleton-short" />
            </div>
          ))}
        </div>
      </main>
      <footer className="status-bar">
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
  const [upgrading, setUpgrading] = useState(false);
  const [isPending, startTransition] = useTransition();

  const [optimisticProfiles, applyOptimisticProfiles] = useOptimistic(
    store.profiles,
    (_current: Array<Profile>, next: Array<Profile>) => next,
  );
  const [optimisticMounts, applyOptimisticMounts] = useOptimistic(
    store.mounts,
    (_current, next: typeof store.mounts) => next,
  );

  const [showFirstRunWizard, setShowFirstRunWizard] = useState(false);
  const [showConnectWizard, setShowConnectWizard] = useState(false);
  const [confirmOverwriteOpen, setConfirmOverwriteOpen] = useState(false);
  const [confirmDeleteProfile, setConfirmDeleteProfile] = useState<Profile | null>(null);
  const [confirmDeleteTarget, setConfirmDeleteTarget] = useState<{
    profile: Profile;
    targetId: string;
    label: string;
  } | null>(null);

  const [selectedProfileId, setSelectedProfileId] = useState<string>("");
  const [draftProfile, setDraftProfile] = useState<Profile | null>(null);
  const [dryRunScan, setDryRunScan] = useState<DryRunScanResult | null>(null);
  const [dryRunForget, setDryRunForget] = useState<ForgetResult | null>(null);

  const [restoreProfileId, setRestoreProfileId] = useState("");
  const [restoreTargetId, setRestoreTargetId] = useState("local");
  const [snapshots, setSnapshots] = useState<Array<SnapshotInfo>>([]);
  const [loadingSnapshots, setLoadingSnapshots] = useState(false);
  const [selectedSnapshotId, setSelectedSnapshotId] = useState("");
  const [compareSnapshotId, setCompareSnapshotId] = useState("");
  const [snapshotFiles, setSnapshotFiles] = useState<Array<FileEntry>>([]);
  const [selectedPaths, setSelectedPaths] = useState<Array<string>>([]);
  const [fileFilter, setFileFilter] = useState("");
  const [restoreDestDir, setRestoreDestDir] = useState("");
  const [overwriteMode, setOverwriteMode] = useState(false);
  const [diffEntries, setDiffEntries] = useState<Array<DiffEntry>>([]);

  const [logStatusFilter, setLogStatusFilter] = useState("");
  const [logOpFilter, setLogOpFilter] = useState("");
  const [recoverySheet, setRecoverySheet] = useState<RecoverySheet | null>(null);
  const [diagOutPath, setDiagOutPath] = useState("");
  const [anonymizePaths, setAnonymizePaths] = useState(true);

  const t = useCallback(
    (key: string, params?: Record<string, string | number>) => {
      let msg = store.dict[key] ?? embeddedCatalogs.en[key] ?? key;
      if (params) {
        for (const [k, v] of Object.entries(params)) {
          msg = msg.replaceAll(`{${k}}`, String(v));
        }
      }
      return msg;
    },
    [store.dict],
  );

  const formatActionError = useCallback(
    (err: unknown): string => {
      const candidate =
        err &&
        typeof err === "object" &&
        "cause" in err &&
        err.cause &&
        typeof err.cause === "object"
          ? err.cause
          : err;
      if (
        candidate &&
        typeof candidate === "object" &&
        "code" in candidate &&
        typeof candidate.code === "string"
      ) {
        let params: Record<string, string | number> | undefined;
        if ("params" in candidate && candidate.params && typeof candidate.params === "object") {
          const collected: Record<string, string | number> = {};
          for (const [k, v] of Object.entries(candidate.params)) {
            if (typeof v === "string" || typeof v === "number") {
              collected[k] = v;
            }
          }
          params = collected;
        }
        return t(candidate.code, params);
      }
      if (err instanceof Error) {
        return err.message in store.dict ? t(err.message) : err.message;
      }
      return String(err);
    },
    [store.dict, t],
  );

  const runSafe = useCallback(
    async (action: () => Promise<void>) => {
      try {
        await action();
      } catch (error) {
        setStoreBanner(formatActionError(error));
      }
    },
    [formatActionError],
  );

  const effectiveSelectedProfileId = selectedProfileId || optimisticProfiles[0]?.id || "";
  const effectiveRestoreProfileId = restoreProfileId || optimisticProfiles[0]?.id || "";

  const selectedProfile = useMemo(
    () =>
      optimisticProfiles.find((p) => p.id === effectiveSelectedProfileId) ??
      optimisticProfiles[0] ??
      null,
    [optimisticProfiles, effectiveSelectedProfileId],
  );
  const activeProfile =
    draftProfile && selectedProfile && draftProfile.id === selectedProfile.id
      ? draftProfile
      : selectedProfile;
  const hasUnsavedChanges = Boolean(
    draftProfile && selectedProfile && draftProfile.id === selectedProfile.id,
  );

  const filteredFiles = useMemo(() => {
    const q = fileFilter.trim().toLowerCase();
    if (!q) {
      return snapshotFiles;
    }
    return snapshotFiles.filter((f) => f.path.toLowerCase().includes(q));
  }, [snapshotFiles, fileFilter]);

  const filteredRuns = useMemo(
    () =>
      store.runs.filter((r) => {
        if (logStatusFilter && r.status !== logStatusFilter) {
          return false;
        }
        if (logOpFilter && r.operation !== logOpFilter) {
          return false;
        }
        return true;
      }),
    [store.runs, logStatusFilter, logOpFilter],
  );

  const handleSaveProfileOptimistic = (
    profile: Profile,
    initialPassword: string,
    initRepo: boolean,
  ) => {
    const exists = store.profiles.some((p) => p.id === profile.id);
    const nextList = exists
      ? store.profiles.map((p) => (p.id === profile.id ? profile : p))
      : [...store.profiles, profile];

    startTransition(async () => {
      applyOptimisticProfiles(nextList);
      try {
        await kuraApi.profile.save(profile, initialPassword, initRepo);
        setStoreProfiles(nextList);
        setSelectedProfileId(profile.id);
        setStoreBanner(`${profile.name} — ${t("profiles.save")}`);
      } catch (error) {
        setStoreBanner(formatActionError(error));
      }
    });
  };

  const handleDeleteProfileOptimistic = (profileId: string) => {
    const nextList = store.profiles.filter((p) => p.id !== profileId);
    startTransition(async () => {
      applyOptimisticProfiles(nextList);
      try {
        await kuraApi.profile.remove(profileId);
        setStoreProfiles(nextList);
      } catch (error) {
        setStoreBanner(formatActionError(error));
      }
    });
  };

  const handleToggleTargetOptimistic = (
    profile: Profile,
    targetId: string,
    mutate: (
      target: Profile["targets"][0],
      primary?: Profile["targets"][0],
    ) => Profile["targets"][0],
  ) => {
    const persisted = store.profiles.find((p) => p.id === profile.id) ?? profile;
    const primary = persisted.targets.find((tgt) => tgt.primary);
    const updatedPersisted: Profile = {
      ...persisted,
      targets: persisted.targets.map((tgt) => (tgt.id === targetId ? mutate(tgt, primary) : tgt)),
    };
    const nextList = store.profiles.map((p) =>
      p.id === updatedPersisted.id ? updatedPersisted : p,
    );
    if (draftProfile && draftProfile.id === updatedPersisted.id) {
      const draftPrimary = draftProfile.targets.find((tgt) => tgt.primary);
      setDraftProfile({
        ...draftProfile,
        targets: draftProfile.targets.map((tgt) =>
          tgt.id === targetId ? mutate(tgt, draftPrimary) : tgt,
        ),
      });
    }
    startTransition(async () => {
      applyOptimisticProfiles(nextList);
      try {
        await kuraApi.profile.save(updatedPersisted, "", false);
        setStoreProfiles(nextList);
      } catch (error) {
        setStoreBanner(formatActionError(error));
      }
    });
  };

  const handleUnmountAllOptimistic = () => {
    startTransition(async () => {
      applyOptimisticMounts([]);
      try {
        await kuraApi.restore.unmountAll();
        setStoreMounts([]);
      } catch (error) {
        setStoreBanner(formatActionError(error));
      }
    });
  };

  const executeRestore = async () => {
    await runSafe(async () => {
      const out = await kuraApi.restore.restoreFiles(
        effectiveRestoreProfileId,
        restoreTargetId,
        selectedSnapshotId,
        restoreDestDir.trim(),
        selectedPaths,
        overwriteMode,
      );
      setStoreBanner(`Restored to ${out}`);
    });
  };

  const isJa = store.lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);
  const statusLabel = (st: string) => {
    if (!isJa) {
      return st;
    }
    if (st === "success") {
      return "成功";
    }
    if (st === "warning") {
      return "警告";
    }
    if (st === "failed") {
      return "失敗";
    }
    if (st === "skipped") {
      return "スキップ";
    }
    return st;
  };
  const opLabel = (op: string) => {
    if (!isJa) {
      return op;
    }
    if (op === "backup") {
      return "バックアップ";
    }
    if (op === "prune") {
      return "古い履歴の整理";
    }
    if (op === "check") {
      return "整合性チェック";
    }
    if (op === "restore") {
      return "復元";
    }
    return op;
  };
  const activeProgressList = Object.values(store.activeProgress);
  const activeJobCount = activeProgressList.length;
  const resolveActiveProfileName = (profileId: string) =>
    optimisticProfiles.find((p) => p.id === profileId)?.name || profileId;
  let activeBackupText = t("status.backups_idle");
  let activeBackupTitle: string | undefined;
  const firstActiveProgress = activeProgressList[0];
  if (firstActiveProgress) {
    const firstName = resolveActiveProfileName(firstActiveProgress.profileId);
    if (activeProgressList.length === 1) {
      activeBackupText = t("status.active_backup_single", {
        name: firstName,
        percent: Math.round(firstActiveProgress.percent),
      });
    } else {
      activeBackupText = t("status.active_backup_multi", {
        name: firstName,
        others: activeProgressList.length - 1,
      });
      activeBackupTitle = activeProgressList
        .map((p) => `${resolveActiveProfileName(p.profileId)} (${Math.round(p.percent)}%)`)
        .join(", ");
    }
  }

  return (
    <Tabs
      className="app-shell"
      value={tab}
      onValueChange={(next) => {
        if (next) {
          setTab(next);
        }
      }}
    >
      <header className="top-nav">
        <div className="row">
          <span className="brand">
            <KuraMarkIcon />
            <span>{t("app.name")}</span>
          </span>
          <TabsList aria-label={t("app.name")}>
            <TabsTab value="dashboard">
              <span className="tab-label">
                <DashboardIcon />
                <span>{t("nav.dashboard")}</span>
                {activeJobCount > 0 && <span className="badge ok">{activeJobCount}</span>}
              </span>
            </TabsTab>
            <TabsTab value="restore">
              <span className="tab-label">
                <RestoreIcon />
                <span>{t("nav.restore")}</span>
              </span>
            </TabsTab>
            <TabsTab value="profiles">
              <span className="tab-label">
                <ProfilesIcon />
                <span>{t("nav.profiles")}</span>
                <span className="badge">{optimisticProfiles.length}</span>
              </span>
            </TabsTab>
            <TabsTab value="diagnostics">
              <span className="tab-label">
                <DiagnosticsIcon />
                <span>{t("nav.diagnostics")}</span>
              </span>
            </TabsTab>
          </TabsList>
        </div>

        <div className="top-nav-controls">
          <select
            className="native-select"
            aria-label={ui("テーマ", "Theme")}
            value={store.theme}
            onChange={(e) => {
              const val = e.target.value;
              if (val === "system" || val === "light" || val === "dark") {
                changeStoreTheme(val);
              }
            }}
          >
            <option value="system">{ui("システム（既定）", "System (Default)")}</option>
            <option value="light">{ui("ライト", "Light")}</option>
            <option value="dark">{ui("ダーク", "Dark")}</option>
          </select>
          <select
            className="native-select"
            aria-label={ui("言語", "Language")}
            value={store.lang}
            onChange={(e) => {
              const val = e.target.value;
              if (val === "ja" || val === "en") {
                changeStoreLanguage(val);
              }
            }}
          >
            <option value="ja">日本語</option>
            <option value="en">English</option>
          </select>
        </div>
      </header>

      <main className="main-content" aria-busy={isPending}>
        <div className="page-frame">
          {store.banner && (
            <div className="card row-between" role="status">
              <span className="banner-text">{store.banner}</span>
              <Button aria-label="Dismiss" onClick={() => setStoreBanner("")}>
                ×
              </Button>
            </div>
          )}

          <TabsPanel value="dashboard">
            <div className="dashboard-scroll">
              {optimisticProfiles.length === 0 ? (
                <div className="card empty-state">
                  <EmptyBoxIcon />
                  <h3>{t("dashboard.no_profiles")}</h3>
                  <p>{t("app.tagline")}</p>
                  <div className="onboarding-steps">
                    <div className="onboarding-step">
                      <span className="onboarding-step-num">STEP 1</span>
                      <strong>{ui("対象のフォルダーを選ぶ", "Pick folders to back up")}</strong>
                      <span>
                        {ui(
                          "ドキュメントや写真など、大切なフォルダーをチェックで選びます。",
                          "Select Documents, Pictures, or any custom folder you want to protect.",
                        )}
                      </span>
                    </div>
                    <div className="onboarding-step">
                      <span className="onboarding-step-num">STEP 2</span>
                      <strong>
                        {ui("保存先とパスワードを決める", "Choose destination & password")}
                      </strong>
                      <span>
                        {ui(
                          "パソコン内の別フォルダーや外付けドライブ、クラウドなどを指定し、暗号化パスワードを設定します。",
                          "Pick an external drive or cloud storage and set your encryption password.",
                        )}
                      </span>
                    </div>
                    <div className="onboarding-step">
                      <span className="onboarding-step-num">STEP 3</span>
                      <strong>{ui("あとは自動でおまかせ", "Automatic encrypted backups")}</strong>
                      <span>
                        {ui(
                          "ホームからワンクリックで実行でき、過去の履歴からいつでも復元できます。",
                          "Run anytime from Home and restore individual files whenever needed.",
                        )}
                      </span>
                    </div>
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
                </div>
              ) : (
                <>
                  <div className="vault-summary" aria-label={t("nav.dashboard")}>
                    <div className="stat-card">
                      <span className="stat-label">{t("nav.profiles")}</span>
                      <span className="stat-value accent">{optimisticProfiles.length}</span>
                      <span className="stat-meta">
                        {optimisticProfiles.reduce((acc, p) => acc + p.targets.length, 0)}{" "}
                        {store.lang === "ja" ? "保存先" : "destinations"}
                      </span>
                    </div>
                    <div className="stat-card">
                      <span className="stat-label">
                        {store.lang === "ja" ? "保護データ量" : "Protected data"}
                      </span>
                      <span className="stat-value">
                        {formatBytes(
                          store.runs.reduce((max, r) => Math.max(max, r.bytesProcessed), 0),
                        )}
                      </span>
                      <span className="stat-meta">
                        +{formatBytes(store.runs[0]?.bytesAdded ?? 0)}{" "}
                        {store.lang === "ja" ? "直近増分" : "latest delta"}
                      </span>
                    </div>
                    <div className="stat-card">
                      <span className="stat-label">
                        {store.lang === "ja" ? "直近の実行" : "Latest run"}
                      </span>
                      <span className="stat-value">
                        {store.runs[0]
                          ? store.runs[0].status === "success"
                            ? store.lang === "ja"
                              ? "正常"
                              : "Healthy"
                            : store.runs[0].status
                          : t("dashboard.never")}
                      </span>
                      <span className="stat-meta">
                        {formatDateTime(store.runs[0]?.startedAt, store.lang)}
                      </span>
                    </div>
                    <div className="stat-card">
                      <span className="stat-label">
                        {store.lang === "ja" ? "耐量子 TLS" : "Post-quantum TLS"}
                      </span>
                      <span className="stat-value">
                        {store.health?.rclone.pqTlsReady
                          ? store.lang === "ja"
                            ? "対応"
                            : "Ready"
                          : "—"}
                      </span>
                      <span className="stat-meta mono">
                        {store.health?.rclone.goVersion || "rclone"}
                      </span>
                    </div>
                  </div>
                  <div className="grid-2">
                    {optimisticProfiles.map((profile) => {
                      const visibleTargets = profile.targets.filter(
                        (tgt) => tgt.primary || tgt.enabled,
                      );
                      return (
                        <div key={profile.id} className="card">
                          <div className="row-between">
                            <strong>{profile.name}</strong>
                            <span className="badge mono">{profile.id}</span>
                          </div>
                          {visibleTargets.map((tgt) => {
                            const key = `${profile.id}:${tgt.id}`;
                            const prog = store.activeProgress[key];
                            const lastRun = store.runs.find(
                              (r) => r.profileId === profile.id && r.targetId === tgt.id,
                            );
                            return (
                              <div key={tgt.id} className="target-row">
                                <div className="target-row-header">
                                  <div className="target-row-info">
                                    <span
                                      className={`dot ${
                                        tgt.mode === "restore_only"
                                          ? "muted"
                                          : lastRun?.status === "failed"
                                            ? "err"
                                            : lastRun?.status === "warning"
                                              ? "warn"
                                              : "ok"
                                      }`}
                                    />
                                    <div className="target-row-labels">
                                      <span>{t(`provider.${tgt.type}.name`)}</span>
                                      <span className="badge">
                                        {t(`profiles.mode.${tgt.mode}`)}
                                      </span>
                                      {lastRun?.errorCode === "error.target.unmounted" && (
                                        <span className="badge warn">
                                          {t("dashboard.unmounted")}
                                        </span>
                                      )}
                                    </div>
                                  </div>
                                  <Button
                                    className="target-row-action"
                                    data-variant="solid"
                                    disabled={tgt.mode === "restore_only" || Boolean(prog)}
                                    onClick={() =>
                                      void runSafe(async () => {
                                        const rec = await kuraApi.backup.runNow(profile.id, tgt.id);
                                        setStoreBanner(
                                          `${profile.name} (${tgt.id}): ${rec.status}`,
                                        );
                                        await refreshKuraData();
                                      })
                                    }
                                  >
                                    <PlayIcon />
                                    {t("dashboard.run_now")}
                                  </Button>
                                </div>
                                <div className="target-meta">
                                  <span>
                                    {t("dashboard.last_run")}:{" "}
                                    {lastRun
                                      ? formatDateTime(lastRun.startedAt, store.lang)
                                      : t("dashboard.never")}
                                  </span>
                                  <span>
                                    {t("dashboard.next_run")}:{" "}
                                    {formatSchedule(tgt.schedule, store.lang)}
                                  </span>
                                </div>
                                {prog && (
                                  <div style={{ marginTop: 10 }}>
                                    <SdkProgress value={Math.min(100, Math.round(prog.percent))}>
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
                                        onClick={() => void kuraApi.backup.cancel(prog.runId)}
                                      >
                                        {t("dashboard.cancel")}
                                      </Button>
                                    </div>
                                  </div>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      );
                    })}
                  </div>
                </>
              )}
            </div>
          </TabsPanel>

          <TabsPanel value="restore">
            <div className="card restore-card">
              <div className="guide-strip">
                <span className="guide-step">
                  <span className="guide-num">1</span>
                  <span>{ui("設定と保存先を選ぶ", "Choose plan & destination")}</span>
                </span>
                <span aria-hidden="true">→</span>
                <span className="guide-step">
                  <span className="guide-num">2</span>
                  <span>{ui("「過去の履歴を読み込む」を押す", "Click Load history")}</span>
                </span>
                <span aria-hidden="true">→</span>
                <span className="guide-step">
                  <span className="guide-num">3</span>
                  <span>{ui("復元したいファイルを選んで実行", "Select files and restore")}</span>
                </span>
              </div>
              <div className="row" style={{ marginBottom: 14 }}>
                <select
                  className="native-select"
                  aria-label="Restore profile"
                  value={effectiveRestoreProfileId}
                  onChange={(e) => {
                    const nextProfileId = e.target.value;
                    setRestoreProfileId(nextProfileId);
                    const nextProf = optimisticProfiles.find((p) => p.id === nextProfileId);
                    setRestoreTargetId(nextProf?.targets[0]?.id ?? "local");
                    setSnapshots([]);
                    setSelectedSnapshotId("");
                    setCompareSnapshotId("");
                    setSnapshotFiles([]);
                    setSelectedPaths([]);
                    setDiffEntries([]);
                  }}
                >
                  {optimisticProfiles.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
                <select
                  className="native-select"
                  aria-label="Restore target"
                  value={restoreTargetId}
                  onChange={(e) => setRestoreTargetId(e.target.value)}
                >
                  {(
                    optimisticProfiles.find((p) => p.id === effectiveRestoreProfileId)?.targets ??
                    []
                  ).map((tgt) => (
                    <option key={tgt.id} value={tgt.id}>
                      {tgt.id} ({tgt.type})
                    </option>
                  ))}
                </select>
                <Button
                  data-variant="solid"
                  disabled={!effectiveRestoreProfileId || loadingSnapshots}
                  onClick={() =>
                    void runSafe(async () => {
                      if (!effectiveRestoreProfileId) {
                        return;
                      }
                      setLoadingSnapshots(true);
                      try {
                        setSnapshots(
                          await kuraApi.restore.listSnapshots(
                            effectiveRestoreProfileId,
                            restoreTargetId,
                          ),
                        );
                      } finally {
                        setLoadingSnapshots(false);
                      }
                    })
                  }
                >
                  <RestoreIcon />
                  {t("restore.select_snapshot")}
                </Button>
                {store.health?.fuse.supported && (
                  <Button
                    disabled={!store.health.fuse.available || !effectiveRestoreProfileId}
                    onClick={() =>
                      void runSafe(async () => {
                        const m = await kuraApi.restore.mount(
                          effectiveRestoreProfileId,
                          restoreTargetId,
                        );
                        setStoreBanner(`${t("restore.mount")}: ${m.mountDir}`);
                        setStoreMounts(await kuraApi.restore.listMounts());
                      })
                    }
                  >
                    {t("restore.mount")}
                  </Button>
                )}
              </div>

              <div className="restore-body">
                {loadingSnapshots ? (
                  <div className="stack" aria-busy="true">
                    <div className="skeleton-line skeleton-title" />
                    <div className="skeleton-line" />
                    <div className="skeleton-line skeleton-short" />
                  </div>
                ) : snapshots.length === 0 ? (
                  <div className="empty-state">
                    <EmptyBoxIcon />
                    <h3>{ui("まだ履歴を読み込んでいません", "No backup history loaded yet")}</h3>
                    <p>
                      {ui(
                        "上のプルダウンで設定と保存先を選び、「過去の履歴を読み込む」ボタンを押してください。",
                        "Choose your backup plan and destination above, then click Load history.",
                      )}
                    </p>
                  </div>
                ) : (
                  <div className="grid-2">
                    <div className="stack">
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
                            {snapshots.map((s) => (
                              <tr
                                key={s.id}
                                className="snapshot-row"
                                tabIndex={0}
                                aria-selected={selectedSnapshotId === s.id}
                                onKeyDown={(e) => {
                                  if (e.key === "Enter" || e.key === " ") {
                                    e.preventDefault();
                                    e.currentTarget.click();
                                  }
                                }}
                                onClick={() =>
                                  void runSafe(async () => {
                                    setSelectedSnapshotId(s.id);
                                    setSnapshotFiles(
                                      await kuraApi.restore.listFiles(
                                        effectiveRestoreProfileId,
                                        restoreTargetId,
                                        s.id,
                                      ),
                                    );
                                  })
                                }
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
                      <div className="row">
                        <select
                          className="native-select"
                          aria-label="Compare snapshot"
                          value={compareSnapshotId}
                          onChange={(e) => setCompareSnapshotId(e.target.value)}
                        >
                          <option value="">
                            {ui("比較する履歴を選択", "Select snapshot to compare")}
                          </option>
                          {snapshots.map((s) => (
                            <option key={s.id} value={s.id}>
                              {s.shortId} ({formatDateTime(s.time, store.lang)})
                            </option>
                          ))}
                        </select>
                        <Button
                          disabled={!selectedSnapshotId || !compareSnapshotId}
                          onClick={() =>
                            void runSafe(async () => {
                              setDiffEntries(
                                await kuraApi.restore.diff(
                                  effectiveRestoreProfileId,
                                  restoreTargetId,
                                  compareSnapshotId,
                                  selectedSnapshotId,
                                ),
                              );
                            })
                          }
                        >
                          {t("restore.diff")}
                        </Button>
                      </div>
                      {diffEntries.length > 0 && (
                        <div className="pre-box" style={{ maxHeight: 180 }}>
                          {diffEntries.map(
                            (d, idx) =>
                              `${d.modifier}  ${d.path}${idx < diffEntries.length - 1 ? "\n" : ""}`,
                          )}
                        </div>
                      )}
                    </div>

                    <div className="stack">
                      <Input
                        aria-label={ui("ファイル名で絞り込み", "Filter files")}
                        maxLength={INPUT_LIMITS.patternMaxLen}
                        placeholder={ui("ファイル名で絞り込み", "Filter files")}
                        value={fileFilter}
                        onChange={(e) => setFileFilter(e.target.value)}
                      />
                      {filteredFiles.length === 0 ? (
                        <div className="empty-state" style={{ padding: "20px 12px" }}>
                          <p>{ui("表示するファイルがありません", "No files to display")}</p>
                          {fileFilter && (
                            <Button onClick={() => setFileFilter("")}>
                              {ui("絞り込みを解除", "Clear filter")}
                            </Button>
                          )}
                        </div>
                      ) : (
                        <VirtualList
                          items={filteredFiles}
                          itemHeight={32}
                          viewportHeight={224}
                          ariaLabel="Snapshot files"
                          getKey={(f) => f.path}
                          renderItem={(f) => {
                            const isChecked = selectedPaths.includes(f.path);
                            return (
                              <label className="toggle-label file-row-label">
                                <Checkbox
                                  checked={isChecked}
                                  onCheckedChange={(checked) => {
                                    setSelectedPaths((prev) =>
                                      checked === true
                                        ? [...prev, f.path]
                                        : prev.filter((x) => x !== f.path),
                                    );
                                  }}
                                >
                                  <CheckboxIndicator />
                                </Checkbox>
                                <span className="truncate-text" title={f.path}>
                                  {f.path} ({formatBytes(f.size)})
                                </span>
                              </label>
                            );
                          }}
                        />
                      )}
                      <Field>
                        <span className="field-label-row">
                          <FieldLabel>
                            {ui("復元先フォルダーのパスを入力", "Destination folder path")}
                          </FieldLabel>
                          <FieldHelp
                            buttonLabel={ui("復元先フォルダーのヘルプ", "Help for restore folder")}
                            title={ui(
                              "安全な別フォルダーへの復元",
                              "Restoring to a separate folder",
                            )}
                            body={ui(
                              "現在のファイルを壊さないよう、まずは別のフォルダーへ取り出して中身を確認するのがおすすめです。",
                              "Restoring to a separate folder lets you inspect recovered files safely without touching current files.",
                            )}
                            example="~/kura-restore"
                          />
                        </span>
                        <Input
                          disabled={overwriteMode}
                          value={restoreDestDir}
                          onChange={(e) => setRestoreDestDir(e.target.value)}
                          placeholder={ui("例：~/kura-restore", "e.g. ~/kura-restore")}
                        />
                      </Field>
                      <div className="row-compact">
                        <label className="toggle-label">
                          <Checkbox
                            checked={overwriteMode}
                            onCheckedChange={(c) => setOverwriteMode(c === true)}
                          >
                            <CheckboxIndicator />
                          </Checkbox>
                          <span>{t("restore.overwrite")}</span>
                        </label>
                        <FieldHelp
                          buttonLabel={ui("上書き復元のヘルプ", "Help for overwrite restore")}
                          title={ui("元の場所へ上書き復元とは", "Overwrite original files")}
                          body={ui(
                            "チェックを入れると、復元先フォルダーではなく元の場所に直接戻します。現在のファイルは置き換わるため実行前に確認画面が出ます。",
                            "When checked, files are restored directly to their original paths after a confirmation prompt.",
                          )}
                        />
                      </div>
                      <Button
                        data-variant="solid"
                        className={overwriteMode ? "btn-danger-solid" : undefined}
                        disabled={
                          !selectedSnapshotId ||
                          (!overwriteMode && restoreDestDir.trim().length === 0)
                        }
                        onClick={() => {
                          if (overwriteMode) {
                            setConfirmOverwriteOpen(true);
                          } else {
                            void executeRestore();
                          }
                        }}
                      >
                        {overwriteMode ? t("restore.overwrite") : t("restore.to_folder")}
                      </Button>
                    </div>
                  </div>
                )}
              </div>
            </div>
          </TabsPanel>

          <TabsPanel value="profiles">
            <div className="split-pane">
              <aside className="card stack sidebar-pane">
                <div className="sidebar-actions">
                  <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                    <PlusIcon />
                    {t("profiles.new")}
                  </Button>
                  <Button onClick={() => setShowConnectWizard(true)}>
                    <LinkIcon />
                    {t("profiles.connect_existing")}
                  </Button>
                </div>
                {optimisticProfiles.length === 0 ? (
                  <div className="empty-state" style={{ padding: "20px 8px" }}>
                    <p>{t("dashboard.no_profiles")}</p>
                  </div>
                ) : (
                  optimisticProfiles.map((p) => (
                    <button
                      key={p.id}
                      type="button"
                      className="profile-nav-item"
                      aria-current={selectedProfile?.id === p.id ? "true" : undefined}
                      onClick={() => setSelectedProfileId(p.id)}
                    >
                      <span className="truncate-text">{p.name}</span>
                      <span className="badge mono">{p.targets.length}</span>
                    </button>
                  ))
                )}
              </aside>

              <section className="profile-detail-pane">
                {activeProfile ? (
                  (() => {
                    const primaryTarget = activeProfile.targets.find((tgt) => tgt.primary);
                    const hasLocal = activeProfile.targets.some((tgt) => tgt.type === "local");
                    const hasGDrive = activeProfile.targets.some((tgt) => tgt.type === "gdrive");

                    return (
                      <div className="card profile-detail-card">
                        <div className="row-between profile-detail-header">
                          <div className="row-compact">
                            <h3 style={{ margin: 0 }}>{activeProfile.name}</h3>
                            {hasUnsavedChanges && (
                              <span className="badge warn">
                                {ui("未保存の編集あり", "Unsaved edits")}
                              </span>
                            )}
                          </div>
                          <div className="row-compact">
                            <Button
                              className="btn-danger"
                              onClick={() => setConfirmDeleteProfile(activeProfile)}
                            >
                              {t("profiles.delete")}
                            </Button>
                            <Button
                              onClick={() =>
                                void runSafe(async () => {
                                  const toml = await kuraApi.profile.exportToml(activeProfile.id);
                                  setStoreBanner(toml.slice(0, 160));
                                })
                              }
                            >
                              {t("profiles.import_export")}
                            </Button>
                          </div>
                        </div>

                        <div className="profile-detail-scroll">
                          <div className="stack" style={{ paddingTop: 12 }}>
                            {activeProfile.targets.map((tgt) => {
                              const savedTarget = selectedProfile?.targets.find(
                                (x) => x.id === tgt.id,
                              );
                              const targetDirty =
                                hasUnsavedChanges &&
                                JSON.stringify(tgt) !== JSON.stringify(savedTarget);
                              const effectiveRetention =
                                !tgt.primary && (tgt.inheritRetention ?? true) && primaryTarget
                                  ? primaryTarget.retention
                                  : tgt.retention;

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
                                          onClick={() =>
                                            setConfirmDeleteTarget({
                                              profile: activeProfile,
                                              targetId: tgt.id,
                                              label: t(`provider.${tgt.type}.name`),
                                            })
                                          }
                                        >
                                          {ui("この保存先を削除", "Remove")}
                                        </Button>
                                      )}
                                      <Button
                                        onClick={() =>
                                          void runSafe(async () => {
                                            setDryRunScan(
                                              await kuraApi.profile.dryRunScan(
                                                activeProfile.id,
                                                tgt.id,
                                              ),
                                            );
                                          })
                                        }
                                      >
                                        {t("profiles.dry_run_scan")}
                                      </Button>
                                      <Button
                                        onClick={() =>
                                          void runSafe(async () => {
                                            setDryRunForget(
                                              await kuraApi.profile.dryRunForget(
                                                activeProfile.id,
                                                tgt.id,
                                              ),
                                            );
                                          })
                                        }
                                      >
                                        {t("profiles.dry_run_forget")}
                                      </Button>
                                    </div>
                                  </div>

                                  {!tgt.primary && (
                                    <div className="setting-list">
                                      <label className="setting-row">
                                        <span className="setting-row-text">
                                          <span className="setting-row-title">
                                            {ui(
                                              "この予備の保存先を有効にする",
                                              "Enable this destination",
                                            )}
                                          </span>
                                          <span className="setting-row-desc">
                                            {ui(
                                              "オンにすると即時反映され、自動バックアップの対象に含まれます。",
                                              "Takes effect immediately and includes this destination in scheduled backups.",
                                            )}
                                          </span>
                                        </span>
                                        <Switch
                                          checked={tgt.enabled}
                                          onCheckedChange={(checked) =>
                                            handleToggleTargetOptimistic(
                                              activeProfile,
                                              tgt.id,
                                              (x) => ({
                                                ...x,
                                                enabled: checked,
                                              }),
                                            )
                                          }
                                        >
                                          <SwitchThumb />
                                        </Switch>
                                      </label>
                                      <label className="setting-row">
                                        <span className="setting-row-text">
                                          <span className="setting-row-title">
                                            {t("profiles.inherit_selection")}
                                          </span>
                                          <span className="setting-row-desc">
                                            {ui(
                                              "オフにすると、この保存先だけの対象フォルダーや除外ルールを個別に編集できます。",
                                              "Turn off to edit separate folders and exclusions for this destination.",
                                            )}
                                          </span>
                                        </span>
                                        <Switch
                                          checked={tgt.inheritSelection ?? true}
                                          onCheckedChange={(checked) =>
                                            handleToggleTargetOptimistic(
                                              activeProfile,
                                              tgt.id,
                                              (x, primary) => {
                                                if (!checked && primary) {
                                                  return {
                                                    ...x,
                                                    inheritSelection: false,
                                                    selection: {
                                                      ...primary.selection,
                                                      paths: [...primary.selection.paths],
                                                      include: [...primary.selection.include],
                                                      exclude: [...primary.selection.exclude],
                                                    },
                                                  };
                                                }
                                                return { ...x, inheritSelection: checked };
                                              },
                                            )
                                          }
                                        >
                                          <SwitchThumb />
                                        </Switch>
                                      </label>
                                      <label className="setting-row">
                                        <span className="setting-row-text">
                                          <span className="setting-row-title">
                                            {t("profiles.inherit_retention")}
                                          </span>
                                          <span className="setting-row-desc">
                                            {ui(
                                              "オフにすると、この保存先だけの世代数（日次・週次・月次）を個別に設定できます。",
                                              "Turn off to configure separate daily, weekly, and monthly counts.",
                                            )}
                                          </span>
                                        </span>
                                        <Switch
                                          checked={tgt.inheritRetention ?? true}
                                          onCheckedChange={(checked) =>
                                            handleToggleTargetOptimistic(
                                              activeProfile,
                                              tgt.id,
                                              (x, primary) => {
                                                if (!checked && primary) {
                                                  return {
                                                    ...x,
                                                    inheritRetention: false,
                                                    retention: { ...primary.retention },
                                                  };
                                                }
                                                return { ...x, inheritRetention: checked };
                                              },
                                            )
                                          }
                                        >
                                          <SwitchThumb />
                                        </Switch>
                                      </label>
                                    </div>
                                  )}

                                  <Collapsible>
                                    <div className="disclosure-bar">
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
                                        <RetentionPopover
                                          retention={effectiveRetention}
                                          lang={store.lang}
                                        />
                                      </span>
                                    </div>
                                    <CollapsiblePanel>
                                      <TargetEditor
                                        target={tgt}
                                        onSaveDefaultExclude={saveStoreDefaultExcludePatterns}
                                        primary={primaryTarget}
                                        lang={store.lang}
                                        isDirty={targetDirty}
                                        onChange={(nextTarget) => {
                                          setDraftProfile({
                                            ...activeProfile,
                                            targets: activeProfile.targets.map((x) =>
                                              x.id === tgt.id ? nextTarget : x,
                                            ),
                                          });
                                        }}
                                        onSave={() => {
                                          handleSaveProfileOptimistic(activeProfile, "", false);
                                          setDraftProfile(null);
                                        }}
                                        onReset={() => {
                                          if (savedTarget) {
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
                                  <Button
                                    onClick={() => {
                                      const newTarget = createSecondaryTarget(
                                        activeProfile.id,
                                        "local",
                                        activeProfile.targets.map((x) => x.id),
                                      );
                                      handleSaveProfileOptimistic(
                                        {
                                          ...activeProfile,
                                          targets: [...activeProfile.targets, newTarget],
                                        },
                                        "",
                                        false,
                                      );
                                      setDraftProfile(null);
                                    }}
                                  >
                                    <PlusIcon />{" "}
                                    {ui(
                                      "パソコン・外付けドライブを追加",
                                      "Add Local / External Drive",
                                    )}
                                  </Button>
                                )}
                                {!hasGDrive && (
                                  <Button
                                    onClick={() => {
                                      const newTarget = createSecondaryTarget(
                                        activeProfile.id,
                                        "gdrive",
                                        activeProfile.targets.map((x) => x.id),
                                      );
                                      handleSaveProfileOptimistic(
                                        {
                                          ...activeProfile,
                                          targets: [...activeProfile.targets, newTarget],
                                        },
                                        "",
                                        false,
                                      );
                                      setDraftProfile(null);
                                    }}
                                  >
                                    <PlusIcon />
                                    {ui("Google ドライブを追加", "Add Google Drive")}
                                  </Button>
                                )}
                              </div>
                            )}

                            {dryRunScan && (
                              <div className="pre-box">
                                Included: {dryRunScan.includedFiles.length} (
                                {formatBytes(dryRunScan.totalBytes)}) | Excluded:{" "}
                                {dryRunScan.excludedCount} | Skipped:{" "}
                                {dryRunScan.skippedPaths.length}
                              </div>
                            )}
                            {dryRunForget && (
                              <div className="pre-box">
                                Keep: {dryRunForget.keptSnapshots.length} | Remove:{" "}
                                {dryRunForget.removedSnapshots.length} | Guard:{" "}
                                {String(dryRunForget.guardTriggered)}
                              </div>
                            )}
                          </div>
                        </div>
                      </div>
                    );
                  })()
                ) : (
                  <div className="card empty-state">
                    <EmptyBoxIcon />
                    <h3>{t("dashboard.no_profiles")}</h3>
                    <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                      <PlusIcon />
                      {t("dashboard.setup_wizard")}
                    </Button>
                  </div>
                )}
              </section>
            </div>
          </TabsPanel>

          <TabsPanel value="diagnostics">
            <div className="diagnostics-layout">
              <div className="grid-2 diagnostics-top">
                <div className="card">
                  <h3 style={{ marginTop: 0 }}>{t("diagnostics.env_health")}</h3>
                  {store.health && (
                    <div className="table-scroll">
                      <table className="kv-table">
                        <tbody>
                          <tr>
                            <td>restic</td>
                            <td>
                              {store.health.restic.available
                                ? store.health.restic.version
                                : "Missing"}
                            </td>
                          </tr>
                          <tr>
                            <td>rclone / PQ-TLS</td>
                            <td>
                              {store.health.rclone.available
                                ? t(
                                    store.health.rclone.pqTlsReady
                                      ? "diagnostics.pq_tls_ready"
                                      : "diagnostics.pq_tls_not_ready",
                                    { go_version: store.health.rclone.goVersion || "unknown" },
                                  )
                                : "Missing"}
                            </td>
                          </tr>
                          <tr>
                            <td>FUSE</td>
                            <td>
                              {store.health.fuse.supported
                                ? store.health.fuse.available
                                  ? store.health.fuse.binary
                                  : "Not installed"
                                : "Unsupported"}
                            </td>
                          </tr>
                          <tr>
                            <td>{ui("自動実行（スケジューラー）", "Scheduler")}</td>
                            <td>
                              {store.health.schedulerOk
                                ? store.health.schedulerNote
                                : "Unavailable"}
                            </td>
                          </tr>
                        </tbody>
                      </table>
                    </div>
                  )}
                </div>

                <div className="card stack">
                  <span className="field-label-row">
                    <h3 style={{ margin: 0 }}>{t("diagnostics.export_zip")}</h3>
                    <FieldHelp
                      buttonLabel={ui("不具合報告用データのヘルプ", "Help for diagnostic export")}
                      title={ui("不具合報告用データとは", "What is included in diagnostic ZIP?")}
                      body={ui(
                        "動作環境や実行ログを 1 つの ZIP にまとめます。暗号化パスワードは一切含まれません。下のチェックを入れるとユーザー名やフォルダー名も伏せ字になります。",
                        "Bundles environment info and logs into a single ZIP without any passwords. Enable anonymization to mask usernames and local paths.",
                      )}
                      example="~/kura-diag.zip"
                    />
                  </span>
                  <Field>
                    <FieldLabel>{ui("保存先のファイルパス", "Output ZIP path")}</FieldLabel>
                    <Input
                      maxLength={INPUT_LIMITS.pathMaxLen}
                      value={diagOutPath}
                      onChange={(e) => setDiagOutPath(e.target.value)}
                      placeholder={ui("例：~/kura-diag.zip", "e.g. ~/kura-diag.zip")}
                    />
                  </Field>
                  <label className="toggle-label">
                    <Checkbox
                      checked={anonymizePaths}
                      onCheckedChange={(c) => setAnonymizePaths(c === true)}
                    >
                      <CheckboxIndicator />
                    </Checkbox>
                    <span>{t("diagnostics.anonymize_paths")}</span>
                  </label>
                  <div className="row">
                    <Button
                      data-variant="solid"
                      disabled={diagOutPath.trim().length === 0}
                      onClick={() =>
                        void runSafe(async () => {
                          const targetPath = diagOutPath.trim();
                          await kuraApi.system.exportDiagnosticZip(targetPath, anonymizePaths);
                          setStoreBanner(`Exported ${targetPath}`);
                        })
                      }
                    >
                      {t("diagnostics.export_zip")}
                    </Button>
                    {selectedProfile && (
                      <Button
                        onClick={() =>
                          void runSafe(async () => {
                            setRecoverySheet(
                              await kuraApi.system.getRecoverySheet(
                                selectedProfile.id,
                                selectedProfile.targets[0]?.id ?? "local",
                              ),
                            );
                          })
                        }
                      >
                        {t("diagnostics.recovery_sheet")}
                      </Button>
                    )}
                  </div>
                  {recoverySheet && <div className="pre-box">{recoverySheet.markdown}</div>}
                </div>
              </div>

              <div className="card stack diagnostics-history-card">
                <Collapsible>
                  <div className="row-between">
                    <h3 style={{ margin: 0 }}>{t("diagnostics.history")}</h3>
                    <CollapsibleTrigger className="filters-trigger">
                      <span>{ui("絞り込み", "Filters")}</span>
                      {(logStatusFilter || logOpFilter) && (
                        <span className="badge ok">
                          {Number(Boolean(logStatusFilter)) + Number(Boolean(logOpFilter))}
                        </span>
                      )}
                      <ChevronIcon />
                    </CollapsibleTrigger>
                  </div>
                  <CollapsiblePanel>
                    <div className="row" style={{ marginTop: 10 }}>
                      <select
                        className="native-select"
                        aria-label="Filter status"
                        value={logStatusFilter}
                        onChange={(e) => setLogStatusFilter(e.target.value)}
                      >
                        <option value="">{ui("すべての結果", "All statuses")}</option>
                        <option value="success">{ui("成功", "success")}</option>
                        <option value="warning">{ui("警告", "warning")}</option>
                        <option value="failed">{ui("失敗", "failed")}</option>
                        <option value="skipped">{ui("スキップ", "skipped")}</option>
                      </select>
                      <select
                        className="native-select"
                        aria-label="Filter operation"
                        value={logOpFilter}
                        onChange={(e) => setLogOpFilter(e.target.value)}
                      >
                        <option value="">{ui("すべての作業", "All operations")}</option>
                        <option value="backup">{ui("バックアップ", "backup")}</option>
                        <option value="prune">{ui("古い履歴の整理", "prune")}</option>
                        <option value="check">{ui("整合性チェック", "check")}</option>
                        <option value="restore">{ui("復元", "restore")}</option>
                      </select>
                    </div>
                  </CollapsiblePanel>
                </Collapsible>

                {filteredRuns.length === 0 ? (
                  <div className="empty-state">
                    <EmptyBoxIcon />
                    <h3>{t("diagnostics.history")}</h3>
                    <p>{t("dashboard.never")}</p>
                    {(logStatusFilter || logOpFilter) && (
                      <Button
                        onClick={() => {
                          setLogStatusFilter("");
                          setLogOpFilter("");
                        }}
                      >
                        {ui("絞り込みを解除", "Reset filters")}
                      </Button>
                    )}
                  </div>
                ) : (
                  <VirtualList
                    items={filteredRuns}
                    itemHeight={40}
                    viewportHeight={340}
                    ariaLabel="Run history"
                    getKey={(r) => r.id}
                    renderItem={(r) => (
                      <div className="history-row">
                        <span
                          className="truncate-text"
                          title={formatDateTime(r.startedAt, store.lang)}
                        >
                          {formatDateTime(r.startedAt, store.lang)}
                        </span>
                        <span
                          className="truncate-text"
                          title={`${r.profileId} / ${r.targetId} (${opLabel(r.operation)})`}
                        >
                          {r.profileId} / {r.targetId}（{opLabel(r.operation)}）
                        </span>
                        <span
                          className={`badge ${r.status === "success" ? "ok" : r.status === "failed" ? "err" : "warn"}`}
                        >
                          {statusLabel(r.status)}
                        </span>
                        <span style={{ whiteSpace: "nowrap" }}>
                          {ui("スキップ", "skipped")}: {r.skippedCount}
                        </span>
                      </div>
                    )}
                  />
                )}
              </div>
            </div>
          </TabsPanel>
        </div>
      </main>

      <footer className="status-bar">
        <div className="status-group">
          <span className="status-indicator">
            <span className={`dot ${store.health?.healthy ? "ok" : "warn"}`} />
            {store.health?.healthy ? t("status.healthy") : t("status.attention")}
          </span>
        </div>

        <div className="status-group">
          <span title={activeBackupTitle}>{activeBackupText}</span>
          {optimisticMounts.length > 0 && (
            <>
              <span>{t("status.active_mounts", { count: optimisticMounts.length })}</span>
              <Button onClick={handleUnmountAllOptimistic}>{t("status.unmount_all")}</Button>
            </>
          )}
        </div>

        <div className="status-group status-meta">
          {store.updateStatus?.available && store.updateStatus.release && (
            <Popover open={updateOpen} onOpenChange={setUpdateOpen}>
              <PopoverTrigger>
                {t("update.badge", { version: store.updateStatus.release.version })}
              </PopoverTrigger>
              <PopoverContent className="update-popover">
                <PopoverTitle>{store.updateStatus.release.version}</PopoverTitle>
                {store.updateStatus.release.releaseNotes && (
                  <div className="pre-box" style={{ margin: "8px 0", maxHeight: 160 }}>
                    {store.updateStatus.release.releaseNotes}
                  </div>
                )}
                {store.updateProgress && (
                  <div className="muted" data-testid="update-progress" style={{ margin: "8px 0" }}>
                    {store.updateProgress.stage === "installing"
                      ? ui("インストールして再起動中...", "Installing and restarting...")
                      : ui(
                          `ダウンロード中... ${Math.round(store.updateProgress.percent)}%`,
                          `Downloading... ${Math.round(store.updateProgress.percent)}%`,
                        )}
                  </div>
                )}
                <div className="row">
                  {store.updateStatus.canSelfUpgrade === false &&
                  store.updateStatus.release.releaseUrl ? (
                    <Button
                      data-variant="solid"
                      onClick={() => {
                        const releaseUrl = store.updateStatus?.release?.releaseUrl;
                        if (releaseUrl) {
                          void openExternalUrl(releaseUrl);
                        }
                      }}
                    >
                      {ui("リリースページを開く", "Open Release Page")}
                    </Button>
                  ) : (
                    <Button
                      data-variant="solid"
                      disabled={upgrading}
                      onClick={() => {
                        if (upgrading) {
                          return;
                        }
                        setUpgrading(true);
                        void runSafe(() => kuraApi.update.applyUpgrade()).finally(() => {
                          setUpgrading(false);
                          clearUpdateProgress();
                        });
                      }}
                    >
                      {upgrading ? ui("更新中...", "Updating...") : t("update.upgrade_now")}
                    </Button>
                  )}
                  <PopoverClose
                    onClick={() =>
                      void runSafe(async () => {
                        const releaseVersion = store.updateStatus?.release?.version;
                        if (releaseVersion) {
                          await kuraApi.update.skipVersion(releaseVersion);
                        }
                        await refreshKuraData();
                      })
                    }
                  >
                    {t("update.skip_version")}
                  </PopoverClose>
                  <PopoverClose
                    onClick={() =>
                      void runSafe(async () => {
                        await kuraApi.update.disableChecks();
                        await refreshKuraData();
                      })
                    }
                  >
                    {t("update.disable_checks")}
                  </PopoverClose>
                </div>
              </PopoverContent>
            </Popover>
          )}
          {(store.health?.appVersion || store.updateStatus?.currentVersion) && (
            <span className="status-version" data-testid="status-app-version">
              {(() => {
                const raw = (
                  store.health?.appVersion ||
                  store.updateStatus?.currentVersion ||
                  ""
                ).trim();
                return raw.startsWith("v") || raw === "dev" ? raw : `v${raw}`;
              })()}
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
        </div>
      </footer>

      <AlertDialog open={confirmOverwriteOpen} onOpenChange={setConfirmOverwriteOpen}>
        <AlertDialogBackdrop />
        <AlertDialogContent>
          <AlertDialogTitle>{t("restore.overwrite")}</AlertDialogTitle>
          <AlertDialogDescription>{t("restore.overwrite_confirm")}</AlertDialogDescription>
          <div className="dialog-actions">
            <AlertDialogClose>{t("dashboard.cancel")}</AlertDialogClose>
            <AlertDialogClose
              data-variant="solid"
              className="btn-danger-solid"
              value="confirm"
              onClick={() => void executeRestore()}
            >
              {t("restore.overwrite")}
            </AlertDialogClose>
          </div>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={confirmDeleteProfile !== null}
        onOpenChange={(open) => {
          if (!open) {
            setConfirmDeleteProfile(null);
          }
        }}
      >
        <AlertDialogBackdrop />
        <AlertDialogContent>
          <AlertDialogTitle>{t("profiles.delete")}</AlertDialogTitle>
          <AlertDialogDescription>
            {confirmDeleteProfile
              ? ui(
                  `設定「${confirmDeleteProfile.name}」を削除しますか？（保存先にあるバックアップデータ自体は消去されません）`,
                  `Delete backup plan "${confirmDeleteProfile.name}"? Existing backup data at the destination will not be erased.`,
                )
              : ""}
          </AlertDialogDescription>
          <div className="dialog-actions">
            <AlertDialogClose>{t("dashboard.cancel")}</AlertDialogClose>
            <AlertDialogClose
              data-variant="solid"
              className="btn-danger-solid"
              value="confirm"
              onClick={() => {
                if (confirmDeleteProfile) {
                  handleDeleteProfileOptimistic(confirmDeleteProfile.id);
                  setConfirmDeleteProfile(null);
                }
              }}
            >
              {t("profiles.delete")}
            </AlertDialogClose>
          </div>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={confirmDeleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setConfirmDeleteTarget(null);
          }
        }}
      >
        <AlertDialogBackdrop />
        <AlertDialogContent>
          <AlertDialogTitle>{ui("予備の保存先を削除", "Remove destination")}</AlertDialogTitle>
          <AlertDialogDescription>
            {confirmDeleteTarget
              ? ui(
                  `保存先「${confirmDeleteTarget.label}」をこの設定から削除しますか？（保存先にあるバックアップデータ自体は消去されません）`,
                  `Remove destination "${confirmDeleteTarget.label}" from this plan? Existing backup data will not be erased.`,
                )
              : ""}
          </AlertDialogDescription>
          <div className="dialog-actions">
            <AlertDialogClose>{t("dashboard.cancel")}</AlertDialogClose>
            <AlertDialogClose
              data-variant="solid"
              className="btn-danger-solid"
              value="confirm"
              onClick={() => {
                if (confirmDeleteTarget) {
                  const persisted =
                    store.profiles.find((p) => p.id === confirmDeleteTarget.profile.id) ??
                    confirmDeleteTarget.profile;
                  handleSaveProfileOptimistic(
                    {
                      ...persisted,
                      targets: persisted.targets.filter(
                        (x) => x.id !== confirmDeleteTarget.targetId,
                      ),
                    },
                    "",
                    false,
                  );
                  setDraftProfile(null);
                  setConfirmDeleteTarget(null);
                }
              }}
            >
              {ui("この保存先を削除", "Remove")}
            </AlertDialogClose>
          </div>
        </AlertDialogContent>
      </AlertDialog>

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
    </Tabs>
  );
}
