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
import {
  Dialog,
  DialogBackdrop,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@ui-sdk/react/dialog";
import { Field, FieldLabel } from "@ui-sdk/react/field";
import { Input } from "@ui-sdk/react/input";
import {
  PasswordInput,
  PasswordInputControl,
  PasswordInputToggle,
} from "@ui-sdk/react/password-input";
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
import {
  SegmentedControl,
  SegmentedControlIndicator,
  SegmentedControlItem,
} from "@ui-sdk/react/segmented-control";
import { Switch, SwitchThumb } from "@ui-sdk/react/switch";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/react/tabs";
import { Textarea } from "@ui-sdk/react/textarea";
import { createDefaultProfile, embeddedCatalogs, kuraApi } from "./api/kura";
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
  getInitialLoadPromise,
  getKuraSnapshot,
  refreshKuraData,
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
  TargetMode,
} from "./types/kura";

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B";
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
  const [isPending, startTransition] = useTransition();

  const [optimisticProfiles, applyOptimisticProfiles] = useOptimistic(
    store.profiles,
    (_current: Profile[], next: Profile[]) => next,
  );
  const [optimisticMounts, applyOptimisticMounts] = useOptimistic(
    store.mounts,
    (_current, next: typeof store.mounts) => next,
  );

  const [showFirstRunWizard, setShowFirstRunWizard] = useState(false);
  const [showConnectWizard, setShowConnectWizard] = useState(false);
  const [confirmOverwriteOpen, setConfirmOverwriteOpen] = useState(false);

  const [selectedProfileId, setSelectedProfileId] = useState<string>("");
  const [dryRunScan, setDryRunScan] = useState<DryRunScanResult | null>(null);
  const [dryRunForget, setDryRunForget] = useState<ForgetResult | null>(null);

  const [restoreProfileId, setRestoreProfileId] = useState("");
  const [restoreTargetId, setRestoreTargetId] = useState("local");
  const [snapshots, setSnapshots] = useState<SnapshotInfo[]>([]);
  const [loadingSnapshots, setLoadingSnapshots] = useState(false);
  const [selectedSnapshotId, setSelectedSnapshotId] = useState("");
  const [compareSnapshotId, setCompareSnapshotId] = useState("");
  const [snapshotFiles, setSnapshotFiles] = useState<FileEntry[]>([]);
  const [selectedPaths, setSelectedPaths] = useState<string[]>([]);
  const [fileFilter, setFileFilter] = useState("");
  const [restoreDestDir, setRestoreDestDir] = useState("/tmp/kura-restore");
  const [overwriteMode, setOverwriteMode] = useState(false);
  const [diffEntries, setDiffEntries] = useState<DiffEntry[]>([]);

  const [logStatusFilter, setLogStatusFilter] = useState("");
  const [logOpFilter, setLogOpFilter] = useState("");
  const [recoverySheet, setRecoverySheet] = useState<RecoverySheet | null>(null);
  const [diagOutPath, setDiagOutPath] = useState("/tmp/kura-diag.zip");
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
      if (err && typeof err === "object" && "code" in err) {
        const ce = err as { code?: string; params?: Record<string, string | number> };
        if (ce.code) return t(ce.code, ce.params);
      }
      return err instanceof Error ? err.message : String(err);
    },
    [t],
  );

  const runSafe = useCallback(
    async (action: () => Promise<void>) => {
      try {
        await action();
      } catch (err) {
        setStoreBanner(formatActionError(err));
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

  const filteredFiles = useMemo(() => {
    const q = fileFilter.trim().toLowerCase();
    if (!q) return snapshotFiles;
    return snapshotFiles.filter((f) => f.path.toLowerCase().includes(q));
  }, [snapshotFiles, fileFilter]);

  const filteredRuns = useMemo(
    () =>
      store.runs.filter((r) => {
        if (logStatusFilter && r.status !== logStatusFilter) return false;
        if (logOpFilter && r.operation !== logOpFilter) return false;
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
      } catch (err) {
        setStoreBanner(formatActionError(err));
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
      } catch (err) {
        setStoreBanner(formatActionError(err));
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
    const primary = profile.targets.find((tgt) => tgt.primary);
    const updatedProfile: Profile = {
      ...profile,
      targets: profile.targets.map((tgt) => (tgt.id === targetId ? mutate(tgt, primary) : tgt)),
    };
    const nextList = store.profiles.map((p) => (p.id === updatedProfile.id ? updatedProfile : p));
    startTransition(async () => {
      applyOptimisticProfiles(nextList);
      try {
        await kuraApi.profile.save(updatedProfile, "", false);
        setStoreProfiles(nextList);
      } catch (err) {
        setStoreBanner(formatActionError(err));
      }
    });
  };

  const handleUnmountAllOptimistic = () => {
    startTransition(async () => {
      applyOptimisticMounts([]);
      try {
        await kuraApi.restore.unmountAll();
        setStoreMounts([]);
      } catch (err) {
        setStoreBanner(formatActionError(err));
      }
    });
  };

  const executeRestore = async () => {
    await runSafe(async () => {
      const out = await kuraApi.restore.restoreFiles(
        effectiveRestoreProfileId,
        restoreTargetId,
        selectedSnapshotId,
        restoreDestDir,
        selectedPaths,
        overwriteMode,
      );
      setStoreBanner(`Restored to ${out}`);
    });
  };

  const activeJobCount = Object.keys(store.activeProgress).length;

  return (
    <Tabs
      className="app-shell"
      value={tab}
      onValueChange={(next) => {
        if (next) setTab(next as NavTab);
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

        <SegmentedControl
          aria-label="Language"
          value={store.lang}
          onValueChange={(val) => {
            if (val === "ja" || val === "en") changeStoreLanguage(val);
          }}
        >
          <SegmentedControlIndicator />
          <SegmentedControlItem value="ja">日本語</SegmentedControlItem>
          <SegmentedControlItem value="en">EN</SegmentedControlItem>
        </SegmentedControl>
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
            {optimisticProfiles.length === 0 ? (
              <div className="card empty-state">
                <EmptyBoxIcon />
                <h3>{t("dashboard.no_profiles")}</h3>
                <p>{t("app.tagline")}</p>
                <div className="row">
                  <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                    <PlusIcon /> {t("dashboard.setup_wizard")}
                  </Button>
                  <Button onClick={() => setShowConnectWizard(true)}>
                    <LinkIcon /> {t("profiles.connect_existing")}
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
                    <span className="stat-meta mono">{store.runs[0]?.startedAt ?? "—"}</span>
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
                              <div className="row-between">
                                <div className="row-compact">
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
                                  <span>{t(`provider.${tgt.type}.name`)}</span>
                                  <span className="badge">{t(`profiles.mode.${tgt.mode}`)}</span>
                                  {lastRun?.errorCode === "error.target.unmounted" && (
                                    <span className="badge warn">{t("dashboard.unmounted")}</span>
                                  )}
                                </div>
                                <Button
                                  data-variant="solid"
                                  disabled={tgt.mode === "restore_only" || Boolean(prog)}
                                  onClick={() =>
                                    void runSafe(async () => {
                                      const rec = await kuraApi.backup.runNow(profile.id, tgt.id);
                                      setStoreBanner(`${profile.name} (${tgt.id}): ${rec.status}`);
                                      await refreshKuraData();
                                    })
                                  }
                                >
                                  <PlayIcon /> {t("dashboard.run_now")}
                                </Button>
                              </div>
                              <div className="target-meta">
                                <span>
                                  {t("dashboard.last_run")}:{" "}
                                  {lastRun ? lastRun.startedAt : t("dashboard.never")}
                                </span>
                                <span>
                                  {t("dashboard.next_run")}: {tgt.schedule || "-"}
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
                                    <Button onClick={() => void kuraApi.backup.cancel(prog.runId)}>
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
          </TabsPanel>

          <TabsPanel value="restore">
            <div className="card">
              <div className="row" style={{ marginBottom: 14 }}>
                <select
                  className="native-select"
                  aria-label="Restore profile"
                  value={effectiveRestoreProfileId}
                  onChange={(e) => setRestoreProfileId(e.target.value)}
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
                      if (!effectiveRestoreProfileId) return;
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
                  <RestoreIcon /> {t("restore.select_snapshot")}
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

              {loadingSnapshots ? (
                <div className="stack" aria-busy="true">
                  <div className="skeleton-line skeleton-title" />
                  <div className="skeleton-line" />
                  <div className="skeleton-line skeleton-short" />
                </div>
              ) : snapshots.length === 0 ? (
                <div className="empty-state">
                  <EmptyBoxIcon />
                  <h3>{t("restore.select_snapshot")}</h3>
                  <p>{t("nav.restore")}</p>
                </div>
              ) : (
                <div className="grid-2">
                  <div className="stack">
                    <div className="table-scroll">
                      <table>
                        <thead>
                          <tr>
                            <th>ID</th>
                            <th>Time</th>
                            <th>Host</th>
                            <th>Size</th>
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
                              <td>{s.time}</td>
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
                        <option value="">--</option>
                        {snapshots.map((s) => (
                          <option key={s.id} value={s.id}>
                            {s.shortId} ({s.time})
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
                      placeholder="Filter files"
                      value={fileFilter}
                      onChange={(e) => setFileFilter(e.target.value)}
                    />
                    {filteredFiles.length === 0 ? (
                      <div className="empty-state" style={{ padding: "20px 12px" }}>
                        <p>0 files</p>
                        {fileFilter && (
                          <Button onClick={() => setFileFilter("")}>Clear filter</Button>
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
                      <FieldLabel>{t("restore.to_folder")}</FieldLabel>
                      <Input
                        value={restoreDestDir}
                        onChange={(e) => setRestoreDestDir(e.target.value)}
                      />
                    </Field>
                    <label className="toggle-label">
                      <Switch checked={overwriteMode} onCheckedChange={setOverwriteMode}>
                        <SwitchThumb />
                      </Switch>
                      <span>{t("restore.overwrite")}</span>
                    </label>
                    <Button
                      data-variant="solid"
                      disabled={!selectedSnapshotId}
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
          </TabsPanel>

          <TabsPanel value="profiles">
            <div className="split-pane">
              <aside className="card stack">
                <div className="row">
                  <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                    <PlusIcon /> {t("profiles.new")}
                  </Button>
                  <Button onClick={() => setShowConnectWizard(true)}>
                    <LinkIcon /> {t("profiles.connect_existing")}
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

              <section>
                {selectedProfile ? (
                  <div className="card stack">
                    <div className="row-between">
                      <h3 style={{ margin: 0 }}>{selectedProfile.name}</h3>
                      <div className="row">
                        <Button
                          onClick={() =>
                            void runSafe(async () => {
                              const toml = await kuraApi.profile.exportToml(selectedProfile.id);
                              setStoreBanner(toml.slice(0, 160));
                            })
                          }
                        >
                          {t("profiles.import_export")}
                        </Button>
                        <Button
                          data-variant="solid"
                          onClick={() => handleSaveProfileOptimistic(selectedProfile, "", false)}
                        >
                          {t("profiles.save")}
                        </Button>
                        <Button onClick={() => handleDeleteProfileOptimistic(selectedProfile.id)}>
                          {t("profiles.delete")}
                        </Button>
                      </div>
                    </div>

                    {selectedProfile.targets.map((tgt) => (
                      <div key={tgt.id} className="card-nested stack">
                        <div className="row-between">
                          <strong>
                            {tgt.primary
                              ? t("profiles.local_baseline")
                              : t("profiles.additional_destinations")}{" "}
                            — {t(`provider.${tgt.type}.name`)}
                          </strong>
                          <div className="row">
                            <Button
                              onClick={() =>
                                void runSafe(async () => {
                                  setDryRunScan(
                                    await kuraApi.profile.dryRunScan(selectedProfile.id, tgt.id),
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
                                    await kuraApi.profile.dryRunForget(selectedProfile.id, tgt.id),
                                  );
                                })
                              }
                            >
                              {t("profiles.dry_run_forget")}
                            </Button>
                          </div>
                        </div>

                        {!tgt.primary && (
                          <div className="row">
                            <label className="toggle-label">
                              <Switch
                                checked={tgt.enabled}
                                onCheckedChange={(checked) =>
                                  handleToggleTargetOptimistic(selectedProfile, tgt.id, (x) => ({
                                    ...x,
                                    enabled: checked,
                                  }))
                                }
                              >
                                <SwitchThumb />
                              </Switch>
                              <span>Enabled</span>
                            </label>
                            <label className="toggle-label">
                              <Switch
                                checked={tgt.inheritSelection ?? true}
                                onCheckedChange={(checked) =>
                                  handleToggleTargetOptimistic(
                                    selectedProfile,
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
                              <span>{t("profiles.inherit_selection")}</span>
                            </label>
                            <label className="toggle-label">
                              <Switch
                                checked={tgt.inheritRetention ?? true}
                                onCheckedChange={(checked) =>
                                  handleToggleTargetOptimistic(
                                    selectedProfile,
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
                              <span>{t("profiles.inherit_retention")}</span>
                            </label>
                          </div>
                        )}

                        <Collapsible>
                          <CollapsibleTrigger className="disclosure-trigger">
                            <span>
                              Schedule: {tgt.schedule || "-"} · Retention: {tgt.retention.keepLast}/
                              {tgt.retention.keepDaily}/{tgt.retention.keepWeekly}/
                              {tgt.retention.keepMonthly}
                            </span>
                            <ChevronIcon />
                          </CollapsibleTrigger>
                          <CollapsiblePanel>
                            <div className="pre-box" style={{ marginTop: 8 }}>
                              Paths: {tgt.selection.paths.join(", ") || "(inherited)"}
                              {"\n"}
                              Maintenance: prune={tgt.maintenance.pruneSchedule}, check=
                              {tgt.maintenance.checkSchedule} ({tgt.maintenance.checkReadDataSubset}
                              ){"\n"}
                              Upload Cap: {tgt.recovery.uploadLimitKiB} KiB/s
                            </div>
                          </CollapsiblePanel>
                        </Collapsible>
                      </div>
                    ))}

                    {dryRunScan && (
                      <div className="pre-box">
                        Included: {dryRunScan.includedFiles.length} (
                        {formatBytes(dryRunScan.totalBytes)}) | Excluded: {dryRunScan.excludedCount}{" "}
                        | Skipped: {dryRunScan.skippedPaths.length}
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
                ) : (
                  <div className="card empty-state">
                    <EmptyBoxIcon />
                    <h3>{t("dashboard.no_profiles")}</h3>
                    <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                      <PlusIcon /> {t("dashboard.setup_wizard")}
                    </Button>
                  </div>
                )}
              </section>
            </div>
          </TabsPanel>

          <TabsPanel value="diagnostics">
            <div className="grid-2">
              <div className="card">
                <h3 style={{ marginTop: 0 }}>{t("diagnostics.env_health")}</h3>
                {store.health && (
                  <div className="table-scroll">
                    <table>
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
                          <td>Scheduler</td>
                          <td>
                            {store.health.schedulerOk ? store.health.schedulerNote : "Unavailable"}
                          </td>
                        </tr>
                      </tbody>
                    </table>
                  </div>
                )}
              </div>

              <div className="card stack">
                <h3 style={{ margin: 0 }}>{t("diagnostics.export_zip")}</h3>
                <Input value={diagOutPath} onChange={(e) => setDiagOutPath(e.target.value)} />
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
                    onClick={() =>
                      void runSafe(async () => {
                        await kuraApi.system.exportDiagnosticZip(diagOutPath, anonymizePaths);
                        setStoreBanner(`Exported ${diagOutPath}`);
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

            <div className="card stack">
              <Collapsible>
                <div className="row-between">
                  <h3 style={{ margin: 0 }}>{t("diagnostics.history")}</h3>
                  <CollapsibleTrigger className="filters-trigger">
                    <span>Filters</span>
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
                      <option value="">All statuses</option>
                      <option value="success">success</option>
                      <option value="warning">warning</option>
                      <option value="failed">failed</option>
                      <option value="skipped">skipped</option>
                    </select>
                    <select
                      className="native-select"
                      aria-label="Filter operation"
                      value={logOpFilter}
                      onChange={(e) => setLogOpFilter(e.target.value)}
                    >
                      <option value="">All operations</option>
                      <option value="backup">backup</option>
                      <option value="prune">prune</option>
                      <option value="check">check</option>
                      <option value="restore">restore</option>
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
                      Reset filters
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
                      <span className="truncate-text" title={r.startedAt}>
                        {r.startedAt}
                      </span>
                      <span
                        className="truncate-text"
                        title={`${r.profileId} / ${r.targetId} (${r.operation})`}
                      >
                        {r.profileId} / {r.targetId} ({r.operation})
                      </span>
                      <span
                        className={`badge ${r.status === "success" ? "ok" : r.status === "failed" ? "err" : "warn"}`}
                      >
                        {r.status}
                      </span>
                      <span style={{ whiteSpace: "nowrap" }}>skipped: {r.skippedCount}</span>
                    </div>
                  )}
                />
              )}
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
          <span>{t("status.active_jobs", { count: activeJobCount })}</span>
          {optimisticMounts.length > 0 && (
            <>
              <span>{t("status.active_mounts", { count: optimisticMounts.length })}</span>
              <Button onClick={handleUnmountAllOptimistic}>{t("status.unmount_all")}</Button>
            </>
          )}
        </div>

        <div className="status-group">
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
                <div className="row">
                  <Button
                    data-variant="solid"
                    onClick={() => void runSafe(() => kuraApi.update.applyUpgrade())}
                  >
                    {t("update.upgrade_now")}
                  </Button>
                  <PopoverClose
                    onClick={() =>
                      void runSafe(async () => {
                        await kuraApi.update.skipVersion(store.updateStatus!.release!.version);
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
        </div>
      </footer>

      <AlertDialog open={confirmOverwriteOpen} onOpenChange={setConfirmOverwriteOpen}>
        <AlertDialogBackdrop />
        <AlertDialogContent>
          <AlertDialogTitle>{t("restore.overwrite")}</AlertDialogTitle>
          <AlertDialogDescription>{t("restore.overwrite_confirm")}</AlertDialogDescription>
          <div className="row" style={{ marginTop: 14 }}>
            <AlertDialogClose>{t("dashboard.cancel")}</AlertDialogClose>
            <AlertDialogClose
              data-variant="solid"
              value="confirm"
              onClick={() => void executeRestore()}
            >
              {t("restore.overwrite")}
            </AlertDialogClose>
          </div>
        </AlertDialogContent>
      </AlertDialog>

      <FirstRunWizardDialog
        open={showFirstRunWizard}
        onOpenChange={setShowFirstRunWizard}
        t={t}
        onComplete={(profile, password) => {
          setShowFirstRunWizard(false);
          handleSaveProfileOptimistic(profile, password, true);
        }}
      />

      <ConnectExistingDialog
        open={showConnectWizard}
        onOpenChange={setShowConnectWizard}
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

function FirstRunWizardDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  t: (k: string) => string;
  onComplete: (profile: Profile, password: string) => void;
}) {
  const [name, setName] = useState("Personal Backup");
  const [pathsText, setPathsText] = useState("/home/user/Documents");
  const [repoPath, setRepoPath] = useState("/mnt/backup/kura/personal");
  const [mountPoint, setMountPoint] = useState("/mnt/backup");
  const [password, setPassword] = useState("");
  const [confirmed, setConfirmed] = useState(false);

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogBackdrop />
      <DialogContent className="wizard-content">
        <DialogTitle>{props.t("wizard.first_run.title")}</DialogTitle>
        <DialogDescription>{props.t("app.tagline")}</DialogDescription>
        <div className="stack" style={{ marginTop: 12 }}>
          <Field>
            <FieldLabel>Profile Name</FieldLabel>
            <Input value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field>
            <FieldLabel>{props.t("wizard.first_run.step1")}</FieldLabel>
            <Textarea rows={2} value={pathsText} onChange={(e) => setPathsText(e.target.value)} />
          </Field>
          <Field>
            <FieldLabel>{props.t("wizard.first_run.step2")}</FieldLabel>
            <Input
              value={repoPath}
              onChange={(e) => setRepoPath(e.target.value)}
              placeholder="Repo path"
            />
            <Input
              value={mountPoint}
              onChange={(e) => setMountPoint(e.target.value)}
              placeholder="Mount point"
            />
          </Field>
          <Field>
            <FieldLabel>{props.t("wizard.first_run.step3")}</FieldLabel>
            <PasswordInput value={password} onValueChange={setPassword}>
              <PasswordInputControl />
              <PasswordInputToggle aria-label="Show password" />
            </PasswordInput>
          </Field>
          <label className="toggle-label">
            <Checkbox checked={confirmed} onCheckedChange={(c) => setConfirmed(c === true)}>
              <CheckboxIndicator />
            </Checkbox>
            <span>{props.t("wizard.first_run.confirm_backup")}</span>
          </label>
          <div className="row-between">
            <DialogClose>{props.t("dashboard.cancel")}</DialogClose>
            <Button
              data-variant="solid"
              disabled={!confirmed || password.length < 4}
              onClick={() => {
                const id = name.toLowerCase().replace(/[^a-z0-9]+/g, "-") || "default";
                const paths = pathsText
                  .split("\n")
                  .map((s) => s.trim())
                  .filter(Boolean);
                props.onComplete(
                  createDefaultProfile(id, name, paths, repoPath, mountPoint),
                  password,
                );
              }}
            >
              {props.t("profiles.save")}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function ConnectExistingDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  t: (k: string) => string;
  onComplete: (id: string, name: string, target: Profile["targets"][0], password: string) => void;
}) {
  const [name, setName] = useState("Migrated Repo");
  const [provider, setProvider] = useState<"local" | "gdrive">("local");
  const [repoLocation, setRepoLocation] = useState("/mnt/backup/kura/old");
  const [password, setPassword] = useState("");
  const [mode, setMode] = useState<TargetMode>("restore_only");

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogBackdrop />
      <DialogContent className="wizard-content">
        <DialogTitle>{props.t("wizard.connect.title")}</DialogTitle>
        <DialogDescription>{props.t("wizard.connect.step1")}</DialogDescription>
        <div className="stack" style={{ marginTop: 12 }}>
          <Field>
            <FieldLabel>Name</FieldLabel>
            <Input value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field>
            <FieldLabel>{props.t("wizard.connect.step1")}</FieldLabel>
            <select
              className="native-select"
              value={provider}
              onChange={(e) => setProvider(e.target.value as "local" | "gdrive")}
            >
              <option value="local">{props.t("provider.local.name")}</option>
              <option value="gdrive">{props.t("provider.gdrive.name")}</option>
            </select>
            <Input value={repoLocation} onChange={(e) => setRepoLocation(e.target.value)} />
          </Field>
          <Field>
            <FieldLabel>{props.t("wizard.connect.step2")}</FieldLabel>
            <PasswordInput value={password} onValueChange={setPassword}>
              <PasswordInputControl />
              <PasswordInputToggle aria-label="Show password" />
            </PasswordInput>
          </Field>
          <Field>
            <FieldLabel>{props.t("wizard.connect.step3")}</FieldLabel>
            <select
              className="native-select"
              value={mode}
              onChange={(e) => setMode(e.target.value as TargetMode)}
            >
              <option value="restore_only">{props.t("profiles.mode.restore_only")}</option>
              <option value="read_write">{props.t("profiles.mode.read_write")}</option>
            </select>
          </Field>
          <div className="row-between">
            <DialogClose>{props.t("dashboard.cancel")}</DialogClose>
            <Button
              data-variant="solid"
              disabled={!password}
              onClick={() => {
                const id = name.toLowerCase().replace(/[^a-z0-9]+/g, "-") || "migrated";
                const base = createDefaultProfile(id, name, [], repoLocation).targets[0];
                base.type = provider;
                base.mode = mode;
                if (provider === "gdrive") {
                  base.options = { rclone_remote: "kura-gdrive", repo_subpath: repoLocation };
                }
                props.onComplete(id, name, base, password);
              }}
            >
              {props.t("profiles.connect_existing")}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
