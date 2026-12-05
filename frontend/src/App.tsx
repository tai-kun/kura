import { useCallback, useEffect, useMemo, useState } from "react";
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
import type {
  ActiveMount,
  DiffEntry,
  DryRunScanResult,
  EnvHealth,
  FileEntry,
  ForgetResult,
  Language,
  NavTab,
  Profile,
  Progress,
  RecoverySheet,
  RunRecord,
  SnapshotInfo,
  TargetMode,
  UpdateStatus,
} from "./types/kura";

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  const idx = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / Math.pow(1024, idx)).toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export function App() {
  const [lang, setLang] = useState<Language>("ja");
  const [dict, setDict] = useState<Record<string, string>>(embeddedCatalogs.ja);
  const [tab, setTab] = useState<NavTab>("dashboard");
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [runs, setRuns] = useState<RunRecord[]>([]);
  const [health, setHealth] = useState<EnvHealth | null>(null);
  const [mounts, setMounts] = useState<ActiveMount[]>([]);
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [updateOpen, setUpdateOpen] = useState(false);
  const [activeProgress, setActiveProgress] = useState<Record<string, Progress>>({});

  const [showFirstRunWizard, setShowFirstRunWizard] = useState(false);
  const [showConnectWizard, setShowConnectWizard] = useState(false);
  const [confirmOverwriteOpen, setConfirmOverwriteOpen] = useState(false);

  const [selectedProfileId, setSelectedProfileId] = useState<string>("");
  const [dryRunScan, setDryRunScan] = useState<DryRunScanResult | null>(null);
  const [dryRunForget, setDryRunForget] = useState<ForgetResult | null>(null);

  const [restoreProfileId, setRestoreProfileId] = useState("");
  const [restoreTargetId, setRestoreTargetId] = useState("local");
  const [snapshots, setSnapshots] = useState<SnapshotInfo[]>([]);
  const [selectedSnapshotId, setSelectedSnapshotId] = useState("");
  const [compareSnapshotId, setCompareSnapshotId] = useState("");
  const [snapshotFiles, setSnapshotFiles] = useState<FileEntry[]>([]);
  const [selectedPaths, setSelectedPaths] = useState<string[]>([]);
  const [fileFilter, setFileFilter] = useState("");
  const [restoreDestDir, setRestoreDestDir] = useState("/tmp/kura-restore");
  const [overwriteMode, setOverwriteMode] = useState(false);
  const [diffEntries, setDiffEntries] = useState<DiffEntry[]>([]);

  const [logStatusFilter, setLogStatusFilter] = useState("");
  const [recoverySheet, setRecoverySheet] = useState<RecoverySheet | null>(null);
  const [diagOutPath, setDiagOutPath] = useState("/tmp/kura-diag.zip");
  const [anonymizePaths, setAnonymizePaths] = useState(true);
  const [banner, setBanner] = useState<string>("");

  const t = useCallback(
    (key: string, params?: Record<string, string | number>) => {
      let msg = dict[key] ?? embeddedCatalogs.en[key] ?? key;
      if (params) {
        for (const [k, v] of Object.entries(params)) {
          msg = msg.replaceAll(`{${k}}`, String(v));
        }
      }
      return msg;
    },
    [dict]
  );

  const formatActionError = useCallback(
    (err: unknown): string => {
      if (err && typeof err === "object" && "code" in err) {
        const ce = err as { code?: string; params?: Record<string, string | number> };
        if (ce.code) return t(ce.code, ce.params);
      }
      return err instanceof Error ? err.message : String(err);
    },
    [t]
  );

  const runSafe = useCallback(
    async (action: () => Promise<void>) => {
      try {
        await action();
      } catch (err) {
        setBanner(formatActionError(err));
      }
    },
    [formatActionError]
  );

  const refreshAll = useCallback(async () => {
    await runSafe(async () => {
      const [p, r, h, m, u] = await Promise.all([
        kuraApi.profile.list(),
        kuraApi.backup.listRuns({ limit: 100 }),
        kuraApi.system.healthCheck(),
        kuraApi.restore.listMounts(),
        kuraApi.update.getStatus(),
      ]);
      setProfiles(p);
      setRuns(r);
      setHealth(h);
      setMounts(m);
      setUpdateStatus(u);
      if (p.length > 0) {
        setSelectedProfileId((prev) => prev || p[0].id);
        setRestoreProfileId((prev) => prev || p[0].id);
      }
    });
  }, [runSafe]);

  useEffect(() => {
    void refreshAll();
  }, [refreshAll]);

  useEffect(() => {
    void kuraApi.system.getTranslations(lang).then((catalog) => {
      setDict({ ...embeddedCatalogs[lang], ...catalog });
    });
  }, [lang]);

  useEffect(() => {
    const offProgress = kuraApi.events.onBackupProgress((p) => {
      setActiveProgress((prev) => ({ ...prev, [`${p.profileId}:${p.targetId}`]: p }));
    });
    const offCompleted = kuraApi.events.onBackupCompleted((rec) => {
      setActiveProgress((prev) => {
        const next = { ...prev };
        delete next[`${rec.profileId}:${rec.targetId}`];
        return next;
      });
      setRuns((prev) => [rec, ...prev]);
    });
    const offMounts = kuraApi.events.onMountChanged((nextMounts) => setMounts(nextMounts));
    const offUpdate = kuraApi.events.onUpdateAvailable((rel) => {
      setUpdateStatus((prev) =>
        prev ? { ...prev, available: true, release: rel } : null
      );
    });
    return () => {
      offProgress();
      offCompleted();
      offMounts();
      offUpdate();
    };
  }, []);

  const selectedProfile = useMemo(
    () => profiles.find((p) => p.id === selectedProfileId) ?? profiles[0] ?? null,
    [profiles, selectedProfileId]
  );

  const filteredFiles = useMemo(() => {
    const q = fileFilter.trim().toLowerCase();
    if (!q) return snapshotFiles;
    return snapshotFiles.filter((f) => f.path.toLowerCase().includes(q));
  }, [snapshotFiles, fileFilter]);

  const filteredRuns = useMemo(() => {
    if (!logStatusFilter) return runs;
    return runs.filter((r) => r.status === logStatusFilter);
  }, [runs, logStatusFilter]);

  const handleToggleInheritance = (
    profile: Profile,
    targetId: string,
    field: "inheritSelection" | "inheritRetention",
    nextValue: boolean
  ) => {
    const primary = profile.targets.find((tgt) => tgt.primary);
    const updatedTargets = profile.targets.map((tgt) => {
      if (tgt.id !== targetId) return tgt;
      const copy = { ...tgt, [field]: nextValue };
      if (!nextValue && primary) {
        if (field === "inheritSelection") {
          copy.selection = {
            ...primary.selection,
            paths: [...primary.selection.paths],
            include: [...primary.selection.include],
            exclude: [...primary.selection.exclude],
          };
        } else {
          copy.retention = { ...primary.retention };
        }
      }
      return copy;
    });
    const updated = { ...profile, targets: updatedTargets };
    setProfiles((prev) => prev.map((p) => (p.id === updated.id ? updated : p)));
  };

  const executeRestore = async () => {
    await runSafe(async () => {
      const out = await kuraApi.restore.restoreFiles(
        restoreProfileId,
        restoreTargetId,
        selectedSnapshotId,
        restoreDestDir,
        selectedPaths,
        overwriteMode
      );
      setBanner(`Restored to ${out}`);
    });
  };

  const activeJobCount = Object.keys(activeProgress).length;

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
          <span className="brand">{t("app.name")}</span>
          <TabsList aria-label={t("app.name")}>
            <TabsTab value="dashboard">{t("nav.dashboard")}</TabsTab>
            <TabsTab value="restore">{t("nav.restore")}</TabsTab>
            <TabsTab value="profiles">{t("nav.profiles")}</TabsTab>
            <TabsTab value="diagnostics">{t("nav.diagnostics")}</TabsTab>
          </TabsList>
        </div>

        <SegmentedControl
          aria-label="Language"
          value={lang}
          onValueChange={(val) => {
            if (val === "ja" || val === "en") setLang(val);
          }}
        >
          <SegmentedControlIndicator />
          <SegmentedControlItem value="ja">日本語</SegmentedControlItem>
          <SegmentedControlItem value="en">EN</SegmentedControlItem>
        </SegmentedControl>
      </header>

      <main className="main-content">
        {banner && (
          <div className="card row-between">
            <span>{banner}</span>
            <Button onClick={() => setBanner("")}>×</Button>
          </div>
        )}

        <TabsPanel value="dashboard">
          {profiles.length === 0 ? (
            <div className="card stack">
              <p>{t("dashboard.no_profiles")}</p>
              <div className="row">
                <Button data-variant="solid" onClick={() => setShowFirstRunWizard(true)}>
                  {t("dashboard.setup_wizard")}
                </Button>
                <Button onClick={() => setShowConnectWizard(true)}>
                  {t("profiles.connect_existing")}
                </Button>
              </div>
            </div>
          ) : (
            <div className="grid-2">
              {profiles.map((profile) => {
                const visibleTargets = profile.targets.filter((tgt) => tgt.primary || tgt.enabled);
                return (
                  <div key={profile.id} className="card">
                    <div className="row-between">
                      <strong>{profile.name}</strong>
                      <span className="badge">{profile.id}</span>
                    </div>
                    {visibleTargets.map((tgt) => {
                      const key = `${profile.id}:${tgt.id}`;
                      const prog = activeProgress[key];
                      const lastRun = runs.find((r) => r.profileId === profile.id && r.targetId === tgt.id);
                      return (
                        <div key={tgt.id} style={{ marginTop: 12, paddingTop: 12, borderTop: "1px solid var(--border)" }}>
                          <div className="row-between">
                            <div className="row">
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
                                  setBanner(`${profile.name} (${tgt.id}): ${rec.status}`);
                                  await refreshAll();
                                })
                              }
                            >
                              {t("dashboard.run_now")}
                            </Button>
                          </div>
                          <div className="row" style={{ marginTop: 6, fontSize: 12, color: "var(--text-muted)" }}>
                            <span>{t("dashboard.last_run")}: {lastRun ? lastRun.startedAt : t("dashboard.never")}</span>
                            <span>{t("dashboard.next_run")}: {tgt.schedule || "-"}</span>
                          </div>
                          {prog && (
                            <div style={{ marginTop: 10 }}>
                              <SdkProgress value={Math.min(100, Math.round(prog.percent))}>
                                <ProgressTrack>
                                  <ProgressIndicator />
                                </ProgressTrack>
                                <ProgressValue />
                              </SdkProgress>
                              <div className="row-between" style={{ fontSize: 12, marginTop: 4 }}>
                                <span>{prog.currentFile} ({formatBytes(prog.speedBps)}/s)</span>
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
          )}
        </TabsPanel>

        <TabsPanel value="restore">
          <div className="card">
            <div className="row" style={{ marginBottom: 14 }}>
              <select
                className="native-select"
                value={restoreProfileId}
                onChange={(e) => setRestoreProfileId(e.target.value)}
              >
                {profiles.map((p) => (
                  <option key={p.id} value={p.id}>{p.name}</option>
                ))}
              </select>
              <select
                className="native-select"
                value={restoreTargetId}
                onChange={(e) => setRestoreTargetId(e.target.value)}
              >
                {(profiles.find((p) => p.id === restoreProfileId)?.targets ?? []).map((tgt) => (
                  <option key={tgt.id} value={tgt.id}>{tgt.id} ({tgt.type})</option>
                ))}
              </select>
              <Button
                data-variant="solid"
                onClick={() =>
                  void runSafe(async () => {
                    if (!restoreProfileId) return;
                    setSnapshots(await kuraApi.restore.listSnapshots(restoreProfileId, restoreTargetId));
                  })
                }
              >
                {t("restore.select_snapshot")}
              </Button>
              {health?.fuse.supported && (
                <Button
                  disabled={!health.fuse.available || !restoreProfileId}
                  onClick={() =>
                    void runSafe(async () => {
                      const m = await kuraApi.restore.mount(restoreProfileId, restoreTargetId);
                      setBanner(`${t("restore.mount")}: ${m.mountDir}`);
                      setMounts(await kuraApi.restore.listMounts());
                    })
                  }
                >
                  {t("restore.mount")}
                </Button>
              )}
            </div>

            {snapshots.length > 0 && (
              <div className="grid-2">
                <div className="stack">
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
                          style={{ cursor: "pointer", background: selectedSnapshotId === s.id ? "var(--surface-alt)" : undefined }}
                          onClick={() =>
                            void runSafe(async () => {
                              setSelectedSnapshotId(s.id);
                              setSnapshotFiles(await kuraApi.restore.listFiles(restoreProfileId, restoreTargetId, s.id));
                            })
                          }
                        >
                          <td><code>{s.shortId}</code></td>
                          <td>{s.time}</td>
                          <td>{s.hostname}</td>
                          <td>{formatBytes(s.size ?? 0)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  <div className="row">
                    <select
                      className="native-select"
                      value={compareSnapshotId}
                      onChange={(e) => setCompareSnapshotId(e.target.value)}
                    >
                      <option value="">--</option>
                      {snapshots.map((s) => (
                        <option key={s.id} value={s.id}>{s.shortId} ({s.time})</option>
                      ))}
                    </select>
                    <Button
                      disabled={!selectedSnapshotId || !compareSnapshotId}
                      onClick={() =>
                        void runSafe(async () => {
                          setDiffEntries(
                            await kuraApi.restore.diff(restoreProfileId, restoreTargetId, compareSnapshotId, selectedSnapshotId)
                          );
                        })
                      }
                    >
                      {t("restore.diff")}
                    </Button>
                  </div>
                  {diffEntries.length > 0 && (
                    <div className="pre-box" style={{ maxHeight: 180 }}>
                      {diffEntries.map((d, idx) => `${d.modifier}  ${d.path}${idx < diffEntries.length - 1 ? "\n" : ""}`)}
                    </div>
                  )}
                </div>

                <div className="stack">
                  <Input
                    placeholder="Filter files..."
                    value={fileFilter}
                    onChange={(e) => setFileFilter(e.target.value)}
                  />
                  <div className="pre-box stack" style={{ maxHeight: 220 }}>
                    {filteredFiles.map((f) => {
                      const isChecked = selectedPaths.includes(f.path);
                      return (
                        <label key={f.path} className="toggle-label">
                          <Checkbox
                            checked={isChecked}
                            onCheckedChange={(checked) => {
                              setSelectedPaths((prev) =>
                                checked === true ? [...prev, f.path] : prev.filter((x) => x !== f.path)
                              );
                            }}
                          >
                            <CheckboxIndicator aria-hidden="true">✓</CheckboxIndicator>
                          </Checkbox>
                          <span>{f.path} ({formatBytes(f.size)})</span>
                        </label>
                      );
                    })}
                  </div>
                  <Field>
                    <FieldLabel>{t("restore.to_folder")}</FieldLabel>
                    <Input value={restoreDestDir} onChange={(e) => setRestoreDestDir(e.target.value)} />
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
                  {t("profiles.new")}
                </Button>
                <Button onClick={() => setShowConnectWizard(true)}>
                  {t("profiles.connect_existing")}
                </Button>
              </div>
              {profiles.map((p) => (
                <div
                  key={p.id}
                  className="row-between"
                  style={{
                    padding: "8px 10px",
                    borderRadius: 6,
                    cursor: "pointer",
                    background: selectedProfile?.id === p.id ? "var(--surface-alt)" : "transparent",
                  }}
                  onClick={() => setSelectedProfileId(p.id)}
                >
                  <span>{p.name}</span>
                  <span className="badge">{p.targets.length}</span>
                </div>
              ))}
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
                            setBanner(toml.slice(0, 160));
                          })
                        }
                      >
                        {t("profiles.import_export")}
                      </Button>
                      <Button
                        data-variant="solid"
                        onClick={() =>
                          void runSafe(async () => {
                            await kuraApi.profile.save(selectedProfile, "", false);
                            setBanner(`Saved ${selectedProfile.name}`);
                          })
                        }
                      >
                        {t("profiles.save")}
                      </Button>
                      <Button
                        onClick={() =>
                          void runSafe(async () => {
                            await kuraApi.profile.remove(selectedProfile.id);
                            await refreshAll();
                          })
                        }
                      >
                        {t("profiles.delete")}
                      </Button>
                    </div>
                  </div>

                  {selectedProfile.targets.map((tgt) => (
                    <div key={tgt.id} className="card" style={{ background: "var(--surface-alt)", marginBottom: 0 }}>
                      <div className="row-between">
                        <strong>
                          {tgt.primary ? t("profiles.local_baseline") : t("profiles.additional_destinations")} — {t(`provider.${tgt.type}.name`)}
                        </strong>
                        <div className="row">
                          <Button
                            onClick={() =>
                              void runSafe(async () => {
                                setDryRunScan(await kuraApi.profile.dryRunScan(selectedProfile.id, tgt.id));
                              })
                            }
                          >
                            {t("profiles.dry_run_scan")}
                          </Button>
                          <Button
                            onClick={() =>
                              void runSafe(async () => {
                                setDryRunForget(await kuraApi.profile.dryRunForget(selectedProfile.id, tgt.id));
                              })
                            }
                          >
                            {t("profiles.dry_run_forget")}
                          </Button>
                        </div>
                      </div>

                      {!tgt.primary && (
                        <div className="row" style={{ marginTop: 12 }}>
                          <label className="toggle-label">
                            <Switch
                              checked={tgt.enabled}
                              onCheckedChange={(checked) => {
                                const updated = {
                                  ...selectedProfile,
                                  targets: selectedProfile.targets.map((x) =>
                                    x.id === tgt.id ? { ...x, enabled: checked } : x
                                  ),
                                };
                                setProfiles((prev) => prev.map((p) => (p.id === updated.id ? updated : p)));
                              }}
                            >
                              <SwitchThumb />
                            </Switch>
                            <span>Enabled</span>
                          </label>
                          <label className="toggle-label">
                            <Switch
                              checked={tgt.inheritSelection ?? true}
                              onCheckedChange={(checked) =>
                                handleToggleInheritance(selectedProfile, tgt.id, "inheritSelection", checked)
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
                                handleToggleInheritance(selectedProfile, tgt.id, "inheritRetention", checked)
                              }
                            >
                              <SwitchThumb />
                            </Switch>
                            <span>{t("profiles.inherit_retention")}</span>
                          </label>
                        </div>
                      )}
                    </div>
                  ))}

                  {dryRunScan && (
                    <div className="pre-box">
                      Included: {dryRunScan.includedFiles.length} ({formatBytes(dryRunScan.totalBytes)}) | Excluded: {dryRunScan.excludedCount} | Skipped: {dryRunScan.skippedPaths.length}
                    </div>
                  )}
                  {dryRunForget && (
                    <div className="pre-box">
                      Keep: {dryRunForget.keptSnapshots.length} | Remove: {dryRunForget.removedSnapshots.length} | Guard: {String(dryRunForget.guardTriggered)}
                    </div>
                  )}
                </div>
              ) : (
                <div className="card">{t("dashboard.no_profiles")}</div>
              )}
            </section>
          </div>
        </TabsPanel>

        <TabsPanel value="diagnostics">
          <div className="grid-2">
            <div className="card">
              <h3 style={{ marginTop: 0 }}>{t("diagnostics.env_health")}</h3>
              {health && (
                <table>
                  <tbody>
                    <tr><td>restic</td><td>{health.restic.available ? health.restic.version : "Missing"}</td></tr>
                    <tr>
                      <td>rclone / PQ-TLS</td>
                      <td>
                        {health.rclone.available
                          ? t(health.rclone.pqTlsReady ? "diagnostics.pq_tls_ready" : "diagnostics.pq_tls_not_ready", {
                              go_version: health.rclone.goVersion || "unknown",
                            })
                          : "Missing"}
                      </td>
                    </tr>
                    <tr><td>FUSE</td><td>{health.fuse.supported ? (health.fuse.available ? health.fuse.binary : "Not installed") : "Unsupported"}</td></tr>
                    <tr><td>Scheduler</td><td>{health.schedulerOk ? health.schedulerNote : "Unavailable"}</td></tr>
                  </tbody>
                </table>
              )}
            </div>

            <div className="card stack">
              <h3 style={{ margin: 0 }}>{t("diagnostics.export_zip")}</h3>
              <Input value={diagOutPath} onChange={(e) => setDiagOutPath(e.target.value)} />
              <label className="toggle-label">
                <Checkbox checked={anonymizePaths} onCheckedChange={(c) => setAnonymizePaths(c === true)}>
                  <CheckboxIndicator aria-hidden="true">✓</CheckboxIndicator>
                </Checkbox>
                <span>{t("diagnostics.anonymize_paths")}</span>
              </label>
              <div className="row">
                <Button
                  data-variant="solid"
                  onClick={() =>
                    void runSafe(async () => {
                      await kuraApi.system.exportDiagnosticZip(diagOutPath, anonymizePaths);
                      setBanner(`Exported ${diagOutPath}`);
                    })
                  }
                >
                  {t("diagnostics.export_zip")}
                </Button>
                {selectedProfile && (
                  <Button
                    onClick={() =>
                      void runSafe(async () => {
                        setRecoverySheet(await kuraApi.system.getRecoverySheet(selectedProfile.id, "local"));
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

          <div className="card">
            <div className="row-between" style={{ marginBottom: 10 }}>
              <h3 style={{ margin: 0 }}>{t("diagnostics.history")}</h3>
              <select
                className="native-select"
                value={logStatusFilter}
                onChange={(e) => setLogStatusFilter(e.target.value)}
              >
                <option value="">All</option>
                <option value="success">success</option>
                <option value="warning">warning</option>
                <option value="failed">failed</option>
                <option value="skipped">skipped</option>
              </select>
            </div>
            <table>
              <thead>
                <tr>
                  <th>Time</th>
                  <th>Profile / Target</th>
                  <th>Op</th>
                  <th>Status</th>
                  <th>Skipped</th>
                </tr>
              </thead>
              <tbody>
                {filteredRuns.map((r) => (
                  <tr key={r.id}>
                    <td>{r.startedAt}</td>
                    <td>{r.profileId} / {r.targetId}</td>
                    <td>{r.operation}</td>
                    <td><span className={`badge ${r.status === "success" ? "ok" : r.status === "failed" ? "err" : "warn"}`}>{r.status}</span></td>
                    <td>{r.skippedCount}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </TabsPanel>
      </main>

      <footer className="status-bar">
        <div className="status-group">
          <span>
            <span className={`dot ${health?.healthy ? "ok" : "warn"}`} />
            {health?.healthy ? t("status.healthy") : t("status.attention")}
          </span>
        </div>

        <div className="status-group">
          <span>{t("status.active_jobs", { count: activeJobCount })}</span>
          {mounts.length > 0 && (
            <>
              <span>{t("status.active_mounts", { count: mounts.length })}</span>
              <Button onClick={() => void runSafe(() => kuraApi.restore.unmountAll())}>
                {t("status.unmount_all")}
              </Button>
            </>
          )}
        </div>

        <div className="status-group">
          {updateStatus?.available && updateStatus.release && (
            <Popover open={updateOpen} onOpenChange={setUpdateOpen}>
              <PopoverTrigger>
                {t("update.badge", { version: updateStatus.release.version })}
              </PopoverTrigger>
              <PopoverContent className="update-popover">
                <PopoverTitle>{updateStatus.release.version}</PopoverTitle>
                <div className="pre-box" style={{ margin: "8px 0", maxHeight: 160 }}>
                  {updateStatus.release.releaseNotes}
                </div>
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
                        await kuraApi.update.skipVersion(updateStatus.release!.version);
                        await refreshAll();
                      })
                    }
                  >
                    {t("update.skip_version")}
                  </PopoverClose>
                  <PopoverClose
                    onClick={() =>
                      void runSafe(async () => {
                        await kuraApi.update.disableChecks();
                        await refreshAll();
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
        onComplete={async (profile, password) => {
          await runSafe(async () => {
            await kuraApi.profile.save(profile, password, true);
            setShowFirstRunWizard(false);
            await refreshAll();
          });
        }}
      />

      <ConnectExistingDialog
        open={showConnectWizard}
        onOpenChange={setShowConnectWizard}
        t={t}
        onComplete={async (id, name, target, password) => {
          await runSafe(async () => {
            await kuraApi.profile.connectExisting(id, name, target, password);
            setShowConnectWizard(false);
            await refreshAll();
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
  onComplete: (profile: Profile, password: string) => Promise<void>;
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
            <Input value={repoPath} onChange={(e) => setRepoPath(e.target.value)} placeholder="Repo path" />
            <Input value={mountPoint} onChange={(e) => setMountPoint(e.target.value)} placeholder="Mount point" />
          </Field>
          <Field>
            <FieldLabel>{props.t("wizard.first_run.step3")}</FieldLabel>
            <PasswordInput value={password} onValueChange={setPassword}>
              <PasswordInputControl />
              <PasswordInputToggle aria-label="Show password">
                {(state) => (state.visible ? "Hide" : "Show")}
              </PasswordInputToggle>
            </PasswordInput>
          </Field>
          <label className="toggle-label">
            <Checkbox checked={confirmed} onCheckedChange={(c) => setConfirmed(c === true)}>
              <CheckboxIndicator aria-hidden="true">✓</CheckboxIndicator>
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
                const paths = pathsText.split("\n").map((s) => s.trim()).filter(Boolean);
                void props.onComplete(createDefaultProfile(id, name, paths, repoPath, mountPoint), password);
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
  onComplete: (id: string, name: string, target: Profile["targets"][0], password: string) => Promise<void>;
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
              <PasswordInputToggle aria-label="Show password">
                {(state) => (state.visible ? "Hide" : "Show")}
              </PasswordInputToggle>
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
                void props.onComplete(id, name, base, password);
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
