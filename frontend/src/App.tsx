import { useCallback, useEffect, useMemo, useState } from "react";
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

  const handleToggleInheritance = (profile: Profile, targetId: string, field: "inheritSelection" | "inheritRetention", nextValue: boolean) => {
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

  const activeJobCount = Object.keys(activeProgress).length;

  return (
    <div className="app-shell">
      <header className="top-nav">
        <div className="row">
          <span className="brand">{t("app.name")}</span>
          <nav className="nav-tabs">
            {(["dashboard", "restore", "profiles", "diagnostics"] as NavTab[]).map((id) => (
              <button
                key={id}
                className={`nav-tab ${tab === id ? "active" : ""}`}
                onClick={() => setTab(id)}
              >
                {t(`nav.${id}`)}
              </button>
            ))}
          </nav>
        </div>
        <div className="row">
          <button
            className="btn"
            onClick={() => setLang((prev) => (prev === "ja" ? "en" : "ja"))}
          >
            {lang === "ja" ? "EN" : "日本語"}
          </button>
        </div>
      </header>

      <main className="main-content">
        {banner && (
          <div className="card row-between">
            <span>{banner}</span>
            <button className="btn" onClick={() => setBanner("")}>×</button>
          </div>
        )}

        {tab === "dashboard" && (
          <div>
            {profiles.length === 0 ? (
              <div className="card">
                <p>{t("dashboard.no_profiles")}</p>
                <div className="row">
                  <button className="btn primary" onClick={() => setShowFirstRunWizard(true)}>
                    {t("dashboard.setup_wizard")}
                  </button>
                  <button className="btn" onClick={() => setShowConnectWizard(true)}>
                    {t("profiles.connect_existing")}
                  </button>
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
                              <button
                                className="btn primary"
                                disabled={tgt.mode === "restore_only" || Boolean(prog)}
                                onClick={async () => {
                                  const rec = await kuraApi.backup.runNow(profile.id, tgt.id);
                                  setBanner(`${profile.name} (${tgt.id}): ${rec.status}`);
                                  await refreshAll();
                                }}
                              >
                                {t("dashboard.run_now")}
                              </button>
                            </div>
                            <div className="row" style={{ marginTop: 6, fontSize: 12, color: "var(--text-muted)" }}>
                              <span>{t("dashboard.last_run")}: {lastRun ? lastRun.startedAt : t("dashboard.never")}</span>
                              <span>{t("dashboard.next_run")}: {tgt.schedule || "-"}</span>
                            </div>
                            {prog && (
                              <div style={{ marginTop: 8 }}>
                                <div className="progress-track">
                                  <div className="progress-fill" style={{ width: `${Math.min(100, prog.percent)}%` }} />
                                </div>
                                <div className="row-between" style={{ fontSize: 12 }}>
                                  <span>{prog.currentFile} ({formatBytes(prog.speedBps)}/s)</span>
                                  <button className="btn danger" onClick={() => void kuraApi.backup.cancel(prog.runId)}>
                                    {t("dashboard.cancel")}
                                  </button>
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
          </div>
        )}

        {tab === "restore" && (
          <div className="card">
            <div className="row" style={{ marginBottom: 14 }}>
              <select value={restoreProfileId} onChange={(e) => setRestoreProfileId(e.target.value)}>
                {profiles.map((p) => (
                  <option key={p.id} value={p.id}>{p.name}</option>
                ))}
              </select>
              <select value={restoreTargetId} onChange={(e) => setRestoreTargetId(e.target.value)}>
                {(profiles.find((p) => p.id === restoreProfileId)?.targets ?? []).map((tgt) => (
                  <option key={tgt.id} value={tgt.id}>{tgt.id} ({tgt.type})</option>
                ))}
              </select>
              <button
                className="btn primary"
                onClick={async () => {
                  if (!restoreProfileId) return;
                  const list = await kuraApi.restore.listSnapshots(restoreProfileId, restoreTargetId);
                  setSnapshots(list);
                }}
              >
                {t("restore.select_snapshot")}
              </button>
              {health?.fuse.supported && (
                <button
                  className="btn"
                  disabled={!health.fuse.available || !restoreProfileId}
                  onClick={async () => {
                    const m = await kuraApi.restore.mount(restoreProfileId, restoreTargetId);
                    setBanner(`${t("restore.mount")}: ${m.mountDir}`);
                    setMounts(await kuraApi.restore.listMounts());
                  }}
                >
                  {t("restore.mount")}
                </button>
              )}
            </div>

            {snapshots.length > 0 && (
              <div className="grid-2">
                <div>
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
                          onClick={async () => {
                            setSelectedSnapshotId(s.id);
                            setSnapshotFiles(await kuraApi.restore.listFiles(restoreProfileId, restoreTargetId, s.id));
                          }}
                        >
                          <td><code>{s.shortId}</code></td>
                          <td>{s.time}</td>
                          <td>{s.hostname}</td>
                          <td>{formatBytes(s.size ?? 0)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  <div className="row" style={{ marginTop: 10 }}>
                    <select value={compareSnapshotId} onChange={(e) => setCompareSnapshotId(e.target.value)}>
                      <option value="">--</option>
                      {snapshots.map((s) => (
                        <option key={s.id} value={s.id}>{s.shortId} ({s.time})</option>
                      ))}
                    </select>
                    <button
                      className="btn"
                      disabled={!selectedSnapshotId || !compareSnapshotId}
                      onClick={async () => {
                        setDiffEntries(await kuraApi.restore.diff(restoreProfileId, restoreTargetId, compareSnapshotId, selectedSnapshotId));
                      }}
                    >
                      {t("restore.diff")}
                    </button>
                  </div>
                  {diffEntries.length > 0 && (
                    <div className="pre-box" style={{ marginTop: 10, maxHeight: 180 }}>
                      {diffEntries.map((d, idx) => `${d.modifier}  ${d.path}${idx < diffEntries.length - 1 ? "\n" : ""}`)}
                    </div>
                  )}
                </div>

                <div>
                  <div className="field">
                    <input
                      placeholder="Filter files..."
                      value={fileFilter}
                      onChange={(e) => setFileFilter(e.target.value)}
                    />
                  </div>
                  <div className="pre-box" style={{ maxHeight: 220 }}>
                    {filteredFiles.map((f) => (
                      <label key={f.path} style={{ display: "block" }}>
                        <input
                          type="checkbox"
                          checked={selectedPaths.includes(f.path)}
                          onChange={(e) => {
                            setSelectedPaths((prev) =>
                              e.target.checked ? [...prev, f.path] : prev.filter((x) => x !== f.path)
                            );
                          }}
                        />{" "}
                        {f.path} ({formatBytes(f.size)})
                      </label>
                    ))}
                  </div>
                  <div className="field" style={{ marginTop: 10 }}>
                    <label>{t("restore.to_folder")}</label>
                    <input value={restoreDestDir} onChange={(e) => setRestoreDestDir(e.target.value)} />
                  </div>
                  <label className="row" style={{ marginBottom: 10 }}>
                    <input
                      type="checkbox"
                      checked={overwriteMode}
                      onChange={(e) => setOverwriteMode(e.target.checked)}
                    />
                    <span>{t("restore.overwrite")}</span>
                  </label>
                  <button
                    className="btn primary"
                    disabled={!selectedSnapshotId}
                    onClick={async () => {
                      if (overwriteMode && !window.confirm(t("restore.overwrite_confirm"))) {
                        return;
                      }
                      const out = await kuraApi.restore.restoreFiles(
                        restoreProfileId,
                        restoreTargetId,
                        selectedSnapshotId,
                        restoreDestDir,
                        selectedPaths,
                        overwriteMode
                      );
                      setBanner(`Restored to ${out}`);
                    }}
                  >
                    {overwriteMode ? t("restore.overwrite") : t("restore.to_folder")}
                  </button>
                </div>
              </div>
            )}
          </div>
        )}

        {tab === "profiles" && (
          <div className="split-pane">
            <aside className="card">
              <div className="row" style={{ marginBottom: 12 }}>
                <button className="btn primary" onClick={() => setShowFirstRunWizard(true)}>
                  {t("profiles.new")}
                </button>
                <button className="btn" onClick={() => setShowConnectWizard(true)}>
                  {t("profiles.connect_existing")}
                </button>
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
                <div className="card">
                  <div className="row-between" style={{ marginBottom: 12 }}>
                    <h3>{selectedProfile.name}</h3>
                    <div className="row">
                      <button
                        className="btn"
                        onClick={async () => {
                          const toml = await kuraApi.profile.exportToml(selectedProfile.id);
                          setBanner(toml.slice(0, 160));
                        }}
                      >
                        {t("profiles.import_export")}
                      </button>
                      <button
                        className="btn primary"
                        onClick={async () => {
                          await kuraApi.profile.save(selectedProfile, "", false);
                          setBanner(`Saved ${selectedProfile.name}`);
                        }}
                      >
                        {t("profiles.save")}
                      </button>
                      <button
                        className="btn danger"
                        onClick={async () => {
                          await kuraApi.profile.remove(selectedProfile.id);
                          await refreshAll();
                        }}
                      >
                        {t("profiles.delete")}
                      </button>
                    </div>
                  </div>

                  {selectedProfile.targets.map((tgt) => (
                    <div key={tgt.id} className="card" style={{ background: "var(--surface-alt)" }}>
                      <div className="row-between">
                        <strong>
                          {tgt.primary ? t("profiles.local_baseline") : t("profiles.additional_destinations")} — {t(`provider.${tgt.type}.name`)}
                        </strong>
                        <div className="row">
                          <button
                            className="btn"
                            onClick={async () => setDryRunScan(await kuraApi.profile.dryRunScan(selectedProfile.id, tgt.id))}
                          >
                            {t("profiles.dry_run_scan")}
                          </button>
                          <button
                            className="btn"
                            onClick={async () => setDryRunForget(await kuraApi.profile.dryRunForget(selectedProfile.id, tgt.id))}
                          >
                            {t("profiles.dry_run_forget")}
                          </button>
                        </div>
                      </div>

                      {!tgt.primary && (
                        <div className="row" style={{ marginTop: 10 }}>
                          <label className="row">
                            <input
                              type="checkbox"
                              checked={tgt.enabled}
                              onChange={(e) => {
                                const updated = {
                                  ...selectedProfile,
                                  targets: selectedProfile.targets.map((x) =>
                                    x.id === tgt.id ? { ...x, enabled: e.target.checked } : x
                                  ),
                                };
                                setProfiles((prev) => prev.map((p) => (p.id === updated.id ? updated : p)));
                              }}
                            />
                            <span>Enabled</span>
                          </label>
                          <label className="row">
                            <input
                              type="checkbox"
                              checked={tgt.inheritSelection ?? true}
                              onChange={(e) =>
                                handleToggleInheritance(selectedProfile, tgt.id, "inheritSelection", e.target.checked)
                              }
                            />
                            <span>{t("profiles.inherit_selection")}</span>
                          </label>
                          <label className="row">
                            <input
                              type="checkbox"
                              checked={tgt.inheritRetention ?? true}
                              onChange={(e) =>
                                handleToggleInheritance(selectedProfile, tgt.id, "inheritRetention", e.target.checked)
                              }
                            />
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
                    <div className="pre-box" style={{ marginTop: 8 }}>
                      Keep: {dryRunForget.keptSnapshots.length} | Remove: {dryRunForget.removedSnapshots.length} | Guard: {String(dryRunForget.guardTriggered)}
                    </div>
                  )}
                </div>
              ) : (
                <div className="card">{t("dashboard.no_profiles")}</div>
              )}
            </section>
          </div>
        )}

        {tab === "diagnostics" && (
          <div>
            <div className="grid-2">
              <div className="card">
                <h3>{t("diagnostics.env_health")}</h3>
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

              <div className="card">
                <h3>{t("diagnostics.export_zip")}</h3>
                <div className="field">
                  <input value={diagOutPath} onChange={(e) => setDiagOutPath(e.target.value)} />
                </div>
                <label className="row" style={{ marginBottom: 10 }}>
                  <input
                    type="checkbox"
                    checked={anonymizePaths}
                    onChange={(e) => setAnonymizePaths(e.target.checked)}
                  />
                  <span>{t("diagnostics.anonymize_paths")}</span>
                </label>
                <div className="row">
                  <button
                    className="btn primary"
                    onClick={async () => {
                      await kuraApi.system.exportDiagnosticZip(diagOutPath, anonymizePaths);
                      setBanner(`Exported ${diagOutPath}`);
                    }}
                  >
                    {t("diagnostics.export_zip")}
                  </button>
                  {selectedProfile && (
                    <button
                      className="btn"
                      onClick={async () => {
                        setRecoverySheet(await kuraApi.system.getRecoverySheet(selectedProfile.id, "local"));
                      }}
                    >
                      {t("diagnostics.recovery_sheet")}
                    </button>
                  )}
                </div>
                {recoverySheet && <div className="pre-box" style={{ marginTop: 10 }}>{recoverySheet.markdown}</div>}
              </div>
            </div>

            <div className="card">
              <div className="row-between" style={{ marginBottom: 10 }}>
                <h3>{t("diagnostics.history")}</h3>
                <select value={logStatusFilter} onChange={(e) => setLogStatusFilter(e.target.value)}>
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
          </div>
        )}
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
              <button className="btn" style={{ padding: "2px 8px", fontSize: 11 }} onClick={() => void kuraApi.restore.unmountAll()}>
                {t("status.unmount_all")}
              </button>
            </>
          )}
        </div>

        <div className="status-group">
          {updateStatus?.available && updateStatus.release && (
            <button className="update-badge" onClick={() => setUpdateOpen((v) => !v)}>
              {t("update.badge", { version: updateStatus.release.version })}
            </button>
          )}
        </div>

        {updateOpen && updateStatus?.release && (
          <div className="popover">
            <strong>{updateStatus.release.version}</strong>
            <div className="pre-box" style={{ margin: "8px 0", maxHeight: 160 }}>
              {updateStatus.release.releaseNotes}
            </div>
            <div className="row">
              <button className="btn primary" onClick={() => void kuraApi.update.applyUpgrade()}>
                {t("update.upgrade_now")}
              </button>
              <button
                className="btn"
                onClick={async () => {
                  await kuraApi.update.skipVersion(updateStatus.release!.version);
                  setUpdateOpen(false);
                  await refreshAll();
                }}
              >
                {t("update.skip_version")}
              </button>
              <button
                className="btn"
                onClick={async () => {
                  await kuraApi.update.disableChecks();
                  setUpdateOpen(false);
                  await refreshAll();
                }}
              >
                {t("update.disable_checks")}
              </button>
            </div>
          </div>
        )}
      </footer>

      {showFirstRunWizard && (
        <FirstRunWizardModal
          t={t}
          onClose={() => setShowFirstRunWizard(false)}
          onComplete={async (profile, password) => {
            await kuraApi.profile.save(profile, password, true);
            setShowFirstRunWizard(false);
            await refreshAll();
          }}
        />
      )}

      {showConnectWizard && (
        <ConnectExistingModal
          t={t}
          onClose={() => setShowConnectWizard(false)}
          onComplete={async (id, name, target, password) => {
            await kuraApi.profile.connectExisting(id, name, target, password);
            setShowConnectWizard(false);
            await refreshAll();
          }}
        />
      )}
    </div>
  );
}

function FirstRunWizardModal(props: {
  t: (k: string) => string;
  onClose: () => void;
  onComplete: (profile: Profile, password: string) => Promise<void>;
}) {
  const [name, setName] = useState("Personal Backup");
  const [pathsText, setPathsText] = useState("/home/user/Documents");
  const [repoPath, setRepoPath] = useState("/mnt/backup/kura/personal");
  const [mountPoint, setMountPoint] = useState("/mnt/backup");
  const [password, setPassword] = useState("");
  const [confirmed, setConfirmed] = useState(false);

  return (
    <div className="modal-backdrop">
      <div className="modal">
        <h3>{props.t("wizard.first_run.title")}</h3>
        <div className="field">
          <label>Profile Name</label>
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="field">
          <label>{props.t("wizard.first_run.step1")}</label>
          <textarea rows={2} value={pathsText} onChange={(e) => setPathsText(e.target.value)} />
        </div>
        <div className="field">
          <label>{props.t("wizard.first_run.step2")}</label>
          <input value={repoPath} onChange={(e) => setRepoPath(e.target.value)} placeholder="Repo path" />
          <input value={mountPoint} onChange={(e) => setMountPoint(e.target.value)} placeholder="Mount point" />
        </div>
        <div className="field">
          <label>{props.t("wizard.first_run.step3")}</label>
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </div>
        <label className="row" style={{ marginBottom: 14 }}>
          <input type="checkbox" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} />
          <span>{props.t("wizard.first_run.confirm_backup")}</span>
        </label>
        <div className="row-between">
          <button className="btn" onClick={props.onClose}>Cancel</button>
          <button
            className="btn primary"
            disabled={!confirmed || password.length < 4}
            onClick={() => {
              const id = name.toLowerCase().replace(/[^a-z0-9]+/g, "-") || "default";
              const paths = pathsText.split("\n").map((s) => s.trim()).filter(Boolean);
              void props.onComplete(createDefaultProfile(id, name, paths, repoPath, mountPoint), password);
            }}
          >
            {props.t("profiles.save")}
          </button>
        </div>
      </div>
    </div>
  );
}

function ConnectExistingModal(props: {
  t: (k: string) => string;
  onClose: () => void;
  onComplete: (id: string, name: string, target: Profile["targets"][0], password: string) => Promise<void>;
}) {
  const [name, setName] = useState("Migrated Repo");
  const [provider, setProvider] = useState<"local" | "gdrive">("local");
  const [repoLocation, setRepoLocation] = useState("/mnt/backup/kura/old");
  const [password, setPassword] = useState("");
  const [mode, setMode] = useState<TargetMode>("restore_only");

  return (
    <div className="modal-backdrop">
      <div className="modal">
        <h3>{props.t("wizard.connect.title")}</h3>
        <div className="field">
          <label>Name</label>
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="field">
          <label>{props.t("wizard.connect.step1")}</label>
          <select value={provider} onChange={(e) => setProvider(e.target.value as "local" | "gdrive")}>
            <option value="local">{props.t("provider.local.name")}</option>
            <option value="gdrive">{props.t("provider.gdrive.name")}</option>
          </select>
          <input value={repoLocation} onChange={(e) => setRepoLocation(e.target.value)} />
        </div>
        <div className="field">
          <label>{props.t("wizard.connect.step2")}</label>
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </div>
        <div className="field">
          <label>{props.t("wizard.connect.step3")}</label>
          <select value={mode} onChange={(e) => setMode(e.target.value as TargetMode)}>
            <option value="restore_only">{props.t("profiles.mode.restore_only")}</option>
            <option value="read_write">{props.t("profiles.mode.read_write")}</option>
          </select>
        </div>
        <div className="row-between">
          <button className="btn" onClick={props.onClose}>Cancel</button>
          <button
            className="btn primary"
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
          </button>
        </div>
      </div>
    </div>
  );
}
