import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import {
  createDefaultProfile,
  createSecondaryTarget,
  embeddedCatalogs,
  kuraApi,
  parseKuraError,
} from "../api/kura";
import type { EnvHealth, Progress, RunRecord } from "../types/kura";
import {
  DIAGNOSTICS_READ_STORAGE_KEY,
  FAST_SYNC_INTERVAL_MS,
  FOCUS_SYNC_THROTTLE_MS,
  LOW_SEVERITY_HISTORY_TTL_MS,
  TOAST_AUTO_DISMISS_MS,
  buildHealthIssueKey,
  cancelBackupRun,
  changeStoreLanguage,
  changeStoreTheme,
  clearNotifications,
  computeUnreadDiagnostics,
  countEnvWarnings,
  dismissNotification,
  getInitialLoadPromise,
  getKuraSnapshot,
  kuraToaster,
  markAllNotificationsRead,
  markDiagnosticsRead,
  notifyProfileMutated,
  pushNotification,
  refreshKuraData,
  resetKuraStoreForTest,
  runBackupTarget,
  setOptimisticProgress,
  setStoreProfiles,
  subscribeKuraStore,
  syncActiveBackupState,
} from "./kuraStore";

afterEach(() => {
  vi.restoreAllMocks();
  resetKuraStoreForTest();
});

function tJa(key: string, params?: Record<string, string>): string {
  let msg = embeddedCatalogs.ja[key] ?? key;
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      msg = msg.replaceAll(`{${k}}`, v);
    }
  }
  return msg;
}

function makeRun(overrides: Partial<RunRecord> = {}): RunRecord {
  return {
    id: "run-1",
    profileId: "work",
    targetId: "local",
    operation: "backup",
    triggerSource: "manual",
    status: "success",
    startedAt: "2026-12-07T01:00:00.000Z",
    finishedAt: "2026-12-07T01:05:00.000Z",
    filesNew: 0,
    filesChanged: 0,
    filesUnmodified: 0,
    bytesAdded: 0,
    bytesProcessed: 0,
    skippedCount: 0,
    ...overrides,
  };
}

function makeHealth(overrides: Partial<EnvHealth> = {}): EnvHealth {
  return {
    healthy: true,
    os: "linux",
    arch: "amd64",
    appVersion: "0.1.0",
    restic: { available: true, path: "/usr/bin/restic", version: "0.17.0" },
    rclone: {
      available: true,
      path: "/usr/bin/rclone",
      version: "1.68.0",
      goVersion: "go1.25",
      pqTlsReady: true,
      configPath: "/home/secret-user/.config/kura/rclone.conf",
    },
    fuse: { supported: true, available: true, binary: "fusermount3" },
    schedulerOk: true,
    schedulerNote: "systemd --user",
    checkedAt: "2026-12-07T01:00:00.000Z",
    ...overrides,
  };
}

describe("kuraStore localStorage isolation & theme resolution", () => {
  it("does not persist profiles, runs, health, or mounts to localStorage and purges legacy cache", async () => {
    // Arrange
    localStorage.setItem(
      "kura:swr:v1",
      JSON.stringify({ profiles: [], runs: [{ id: "r1", detailLog: "secret-path" }] }),
    );
    resetKuraStoreForTest();

    // Act
    setStoreProfiles([
      createDefaultProfile("work", "Work", ["/home/user/Secret"], "/var/backups/work"),
    ]);
    await refreshKuraData();
    changeStoreTheme("dark");

    // Assert
    expect(localStorage.getItem("kura:swr:v1")).toBeNull();
    expect(localStorage.getItem("kura:theme:v1")).toBe("dark");
    expect(getKuraSnapshot().theme).toBe("dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
    for (let i = 0; i < localStorage.length; i += 1) {
      const key = localStorage.key(i);
      const val = key ? (localStorage.getItem(key) ?? "") : "";
      expect(val).not.toContain("/home/user/Secret");
      expect(val).not.toContain("detailLog");
    }
  });

  it("always resolves data-theme to light or dark even when system theme is selected", () => {
    // Act
    changeStoreTheme("system");

    // Assert
    expect(["light", "dark"]).toContain(document.documentElement.dataset.theme);
  });
});

describe("kuraStore graceful degradation", () => {
  it("preserves last-known profiles and records per-service errors on partial backend failure", async () => {
    // Arrange
    const existing = createDefaultProfile("docs", "Docs", ["~/Documents"], "~/Backups/docs");
    setStoreProfiles([existing]);
    vi.spyOn(kuraApi.profile, "list").mockRejectedValueOnce(new Error("profile backend down"));
    vi.spyOn(kuraApi.backup, "listRuns").mockRejectedValueOnce(new Error("runs backend down"));

    // Act
    await refreshKuraData();
    const snap = getKuraSnapshot();

    // Assert
    expect(snap.profiles).toHaveLength(1);
    expect(snap.profiles[0]?.id).toBe("docs");
    expect(snap.serviceErrors.profiles).toBe("profile backend down");
    expect(snap.serviceErrors.runs).toBe("runs backend down");
    expect(snap.serviceErrors.health).toBeUndefined();
    expect(snap.lastSyncedAt).not.toBeNull();
  });

  it("loads release version status on the initial critical path before slow secondary checks", async () => {
    // Arrange
    vi.spyOn(kuraApi.system, "healthCheck").mockImplementation(() => new Promise(() => {}));
    vi.spyOn(kuraApi.update, "getStatus").mockResolvedValueOnce({
      currentVersion: "0.9.9-test",
      available: false,
      skipped: false,
      checkEnabled: true,
      canSelfUpgrade: false,
      installMode: "user_binary",
    });

    // Act
    await getInitialLoadPromise();
    const snap = getKuraSnapshot();

    // Assert
    expect(snap.initialized).toBe(true);
    expect(snap.updateStatus?.currentVersion).toBe("0.9.9-test");
  });
});

describe("kuraStore notifications & low-severity auto-expiration", () => {
  it("auto-expires low-severity (info/success) notifications while retaining warning and error", () => {
    // Arrange
    vi.useFakeTimers();
    vi.spyOn(kuraToaster, "info").mockReturnValue("mock-info");
    vi.spyOn(kuraToaster, "success").mockReturnValue("mock-success");
    vi.spyOn(kuraToaster, "warning").mockReturnValue("mock-warning");
    vi.spyOn(kuraToaster, "error").mockReturnValue("mock-error");
    try {
      pushNotification("Saved", "success");
      pushNotification("Heads up", "info");
      pushNotification({
        title: "Lock warning",
        description: "Lock is too fresh",
        detail: "stderr: lock age 2m",
        errorCode: "error.lock.too_fresh",
        severity: "warning",
      });
      pushNotification("Disk full", "error");

      expect(getKuraSnapshot().notifications).toHaveLength(4);

      // Act
      vi.advanceTimersByTime(LOW_SEVERITY_HISTORY_TTL_MS + 100);

      // Assert
      const remaining = getKuraSnapshot().notifications;
      expect(remaining.map((n) => n.severity)).toEqual(["error", "warning"]);
      expect(remaining[1]?.detail).toBe("stderr: lock age 2m");
      expect(remaining[1]?.errorCode).toBe("error.lock.too_fresh");

      markAllNotificationsRead();
      expect(getKuraSnapshot().notifications.every((n) => n.read)).toBe(true);

      const firstId = remaining[0]?.id ?? "";
      dismissNotification(firstId);
      expect(getKuraSnapshot().notifications).toHaveLength(1);

      clearNotifications();
      expect(getKuraSnapshot().notifications).toHaveLength(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("adds Notification Center guidance to toast description when detail is set without description", () => {
    // Arrange
    const errorSpy = vi.spyOn(kuraToaster, "error").mockReturnValue("mock-err");

    // Act
    pushNotification({
      title: "バックアップに失敗しました",
      detail: "restic exit 1\ndisk full",
      errorCode: "error.engine.failed",
      severity: "error",
    });

    // Assert
    expect(errorSpy).toHaveBeenCalledWith(
      "バックアップに失敗しました",
      expect.objectContaining({
        description: "詳細は通知センターで確認できます",
      }),
    );
    expect(getKuraSnapshot().notifications[0]?.description).toBeUndefined();
    expect(getKuraSnapshot().notifications[0]?.detail).toBe("restic exit 1\ndisk full");
  });
});

describe("kuraStore diagnostics read/unread tracking & persistence", () => {
  it("counts unread failed/warning runs and health issues, marks them read, persists safely without secrets, and tracks new events", async () => {
    // Arrange
    const runs: Array<RunRecord> = [
      makeRun({
        id: "r-ok",
        status: "success",
        finishedAt: "2026-12-07T02:00:00.000Z",
      }),
      makeRun({
        id: "r-fail-1",
        status: "failed",
        startedAt: "2026-12-07T01:00:00.000Z",
        finishedAt: "2026-12-07T02:10:00.000Z",
        detailLog: "/home/secret-user/private.key failed",
      }),
      makeRun({
        id: "r-warn-1",
        status: "warning",
        startedAt: "2026-12-07T02:20:00.000Z",
        finishedAt: undefined,
      }),
    ];
    const unhealthy = makeHealth({
      healthy: false,
      restic: {
        available: false,
        path: "/home/secret-user/bin/restic",
        version: "",
        error: "permission denied on /home/secret-user",
      },
    });
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValueOnce(runs);
    vi.spyOn(kuraApi.system, "healthCheck").mockResolvedValueOnce(unhealthy);

    // Act
    await refreshKuraData();
    const beforeRead = computeUnreadDiagnostics(
      getKuraSnapshot().runs,
      getKuraSnapshot().health,
      getKuraSnapshot().diagnosticsRead,
    );

    // Assert
    expect(buildHealthIssueKey(unhealthy)).toBe("restic");
    expect(beforeRead).toEqual({
      unreadFailedCount: 1,
      unreadWarningCount: 1,
      hasUnreadHealthIssue: true,
      total: 3,
    });

    // Act
    markDiagnosticsRead();
    const afterRead = computeUnreadDiagnostics(
      getKuraSnapshot().runs,
      getKuraSnapshot().health,
      getKuraSnapshot().diagnosticsRead,
    );
    const storedRaw = localStorage.getItem(DIAGNOSTICS_READ_STORAGE_KEY);

    // Assert
    expect(afterRead.total).toBe(0);
    expect(storedRaw).not.toBeNull();
    expect(storedRaw).not.toContain("secret-user");
    expect(storedRaw).not.toContain("private.key");
    expect(storedRaw).not.toContain("permission denied");
    expect(JSON.parse(storedRaw ?? "{}")).toEqual({
      lastSeenRunAt: "2026-12-07T02:20:00.000Z",
      lastSeenRunIds: ["r-warn-1"],
      seenHealthIssueKey: "restic",
    });

    // Act
    const newerRun = makeRun({
      id: "r-fail-2",
      status: "failed",
      startedAt: "2026-12-07T03:00:00.000Z",
      finishedAt: "2026-12-07T03:01:00.000Z",
    });
    const worseHealth = makeHealth({
      healthy: false,
      restic: { available: false, path: "", version: "" },
      schedulerOk: false,
    });
    const afterNewEvents = computeUnreadDiagnostics(
      [newerRun, ...runs],
      worseHealth,
      getKuraSnapshot().diagnosticsRead,
    );

    // Assert
    expect(afterNewEvents).toEqual({
      unreadFailedCount: 1,
      unreadWarningCount: 0,
      hasUnreadHealthIssue: true,
      total: 2,
    });

    // Act
    resetKuraStoreForTest();

    // Assert
    expect(localStorage.getItem(DIAGNOSTICS_READ_STORAGE_KEY)).toBeNull();
  });

  it("resets seenHealthIssueKey when health recovers so a recurring identical issue becomes unread again", async () => {
    // Arrange
    const unhealthy = makeHealth({
      healthy: false,
      restic: { available: false, path: "", version: "" },
    });
    const healthy = makeHealth({ healthy: true });
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([]);
    vi.spyOn(kuraApi.system, "healthCheck")
      .mockResolvedValueOnce(unhealthy)
      .mockResolvedValueOnce(healthy)
      .mockResolvedValueOnce(unhealthy);

    // Act
    await refreshKuraData();
    expect(
      computeUnreadDiagnostics(
        getKuraSnapshot().runs,
        getKuraSnapshot().health,
        getKuraSnapshot().diagnosticsRead,
      ).hasUnreadHealthIssue,
    ).toBe(true);

    markDiagnosticsRead();
    expect(getKuraSnapshot().diagnosticsRead.seenHealthIssueKey).toBe("restic");

    await refreshKuraData();

    // Assert
    expect(getKuraSnapshot().diagnosticsRead.seenHealthIssueKey).toBeNull();
    const persisted = JSON.parse(localStorage.getItem(DIAGNOSTICS_READ_STORAGE_KEY) ?? "{}");
    expect(persisted.seenHealthIssueKey).toBeNull();

    // Act
    await refreshKuraData();

    // Assert
    expect(
      computeUnreadDiagnostics(
        getKuraSnapshot().runs,
        getKuraSnapshot().health,
        getKuraSnapshot().diagnosticsRead,
      ).hasUnreadHealthIssue,
    ).toBe(true);
  });

  it("skips localStorage writes and subscriber notifications when markDiagnosticsRead is already up to date", async () => {
    // Arrange
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      makeRun({
        id: "r-fail-1",
        status: "failed",
        startedAt: "2026-12-07T01:00:00.000Z",
        finishedAt: "2026-12-07T01:05:00.000Z",
      }),
    ]);
    vi.spyOn(kuraApi.system, "healthCheck").mockResolvedValue(makeHealth({ healthy: true }));
    await refreshKuraData();
    markDiagnosticsRead();

    const setItemSpy = vi.spyOn(Storage.prototype, "setItem");
    const listener = vi.fn();
    const unsubscribe = subscribeKuraStore(listener);

    // Act
    markDiagnosticsRead();
    unsubscribe();

    // Assert
    expect(setItemSpy).not.toHaveBeenCalled();
    expect(listener).not.toHaveBeenCalled();
  });
});

describe("kuraStore activeProgress merge", () => {
  it("merges server active progress with local pending entries and drops stale server entries", async () => {
    // Arrange
    const localPending: Progress = {
      runId: "pending:p1:local",
      profileId: "p1",
      targetId: "local",
      percent: 0,
      bytesDone: 0,
      bytesTotal: 0,
      currentFile: "Preparing...",
      speedBps: 0,
    };
    const localPendingOverridden: Progress = {
      runId: "pending:p2:gdrive",
      profileId: "p2",
      targetId: "gdrive",
      percent: 0,
      bytesDone: 0,
      bytesTotal: 0,
      currentFile: "Preparing...",
      speedBps: 0,
    };
    const staleServer: Progress = {
      runId: "run-old",
      profileId: "p3",
      targetId: "local",
      percent: 80,
      bytesDone: 800,
      bytesTotal: 1000,
      currentFile: "old.txt",
      speedBps: 100,
    };
    setOptimisticProgress("p1:local", localPending);
    setOptimisticProgress("p2:gdrive", localPendingOverridden);
    setOptimisticProgress("p3:local", staleServer);

    const serverProgress: Progress = {
      runId: "run-live-2",
      profileId: "p2",
      targetId: "gdrive",
      percent: 42,
      bytesDone: 420,
      bytesTotal: 1000,
      currentFile: "photo.jpg",
      speedBps: 500,
    };
    vi.spyOn(kuraApi.backup, "listActiveProgress").mockResolvedValueOnce([serverProgress]);

    // Act
    await refreshKuraData();
    const active = getKuraSnapshot().activeProgress;

    // Assert
    expect(active["p1:local"]?.runId).toBe("pending:p1:local");
    expect(active["p2:gdrive"]?.runId).toBe("run-live-2");
    expect(active["p2:gdrive"]?.percent).toBe(42);
    expect(active["p3:local"]).toBeUndefined();
  });
});

describe("kuraApi parseKuraError & target upload limit defaults", () => {
  it("parses Wails JSON strings, Error messages containing JSON, objects, and plain Errors", () => {
    // Act
    const fromJson = parseKuraError(
      JSON.stringify({
        code: "error.engine.failed",
        params: { detail: "line 1\nline 2" },
      }),
      tJa,
      "fallback",
    );
    const fromWrappedError = parseKuraError(
      new Error('rpc error: {"code":"error.engine.repo_locked","detail":"lock held by host-a"}'),
      tJa,
      "fallback",
    );
    const fromObject = parseKuraError(
      { code: "error.lock.too_fresh", params: { age_minutes: 3, threshold_minutes: 30 } },
      tJa,
      "fallback",
    );
    const fromPlainError = parseKuraError(new Error("plain error message"), tJa, "fallback");

    // Assert
    expect(fromJson.code).toBe("error.engine.failed");
    expect(fromJson.summary).toBe("バックアップ処理の実行に失敗しました: line 1");
    expect(fromJson.detail).toBe("line 1\nline 2");

    expect(fromWrappedError.code).toBe("error.engine.repo_locked");
    expect(fromWrappedError.summary).toBe("保存先が別の処理によってロックされています。");
    expect(fromWrappedError.detail).toBe("lock held by host-a");

    expect(fromObject.code).toBe("error.lock.too_fresh");
    expect(fromObject.summary).toContain("3 分");
    expect(fromObject.summary).toContain("30 分");

    expect(fromPlainError.summary).toBe("plain error message");
    expect(fromPlainError.detail).toBeUndefined();
  });

  it("sets default 10 Mbps (1220 KiB) upload limit for Google Drive targets and 0 KiB for local targets", () => {
    // Act
    const localProfile = createDefaultProfile("work", "Work", ["~/Docs"], "~/Backups/work");
    const gdriveProfile = createDefaultProfile(
      "cloud",
      "Cloud",
      ["~/Docs"],
      "",
      "",
      ".kura-target",
      {
        primaryType: "gdrive",
      },
    );
    const secondaryGDrive = createSecondaryTarget("work", "gdrive", ["local"]);

    // Assert
    expect(localProfile.targets[0]?.recovery.uploadLimitKiB).toBe(0);
    expect(localProfile.targets[0]?.recovery.uploadLimitValue).toBe(0);
    expect(localProfile.targets[0]?.recovery.uploadLimitUnit).toBe("KiB");

    expect(gdriveProfile.targets[0]?.recovery.uploadLimitKiB).toBe(1220);
    expect(gdriveProfile.targets[0]?.recovery.uploadLimitValue).toBe(10);
    expect(gdriveProfile.targets[0]?.recovery.uploadLimitUnit).toBe("Mbps");

    expect(secondaryGDrive.recovery.uploadLimitKiB).toBe(1220);
    expect(secondaryGDrive.recovery.uploadLimitValue).toBe(10);
    expect(secondaryGDrive.recovery.uploadLimitUnit).toBe("Mbps");
  });
});

describe("kuraStore declarative backup actions, deduplicated notifications & adaptive sync", () => {
  it("runs and cancels backups via store actions, deduplicates completion notifications across event and RPC", async () => {
    // Arrange
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    setStoreProfiles([profile]);
    let completedCb: ((rec: RunRecord) => void) | undefined;
    vi.spyOn(kuraApi.events, "onBackupCompleted").mockImplementation((cb) => {
      completedCb = cb;
      return () => {};
    });
    const unsubscribe = subscribeKuraStore(() => {});
    try {
      const completedRec = makeRun({
        id: "run-dedup-1",
        profileId: "work",
        targetId: "local",
        status: "success",
      });
      let resolveRun: ((rec: RunRecord) => void) | undefined;
      const runSpy = vi.spyOn(kuraApi.backup, "runNow").mockImplementation(
        () =>
          new Promise((resolve) => {
            resolveRun = resolve;
          }),
      );
      vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([completedRec]);

      // Act
      const firstPromise = runBackupTarget("work", "local");
      const duplicateResult = await runBackupTarget("work", "local");

      // Assert
      expect(duplicateResult).toBeNull();
      expect(runSpy).toHaveBeenCalledTimes(1);
      expect(getKuraSnapshot().activeProgress["work:local"]?.runId).toBe("pending:work:local");

      // Act
      completedCb?.(completedRec);
      resolveRun?.(completedRec);
      await firstPromise;

      // Assert
      expect(getKuraSnapshot().notifications).toHaveLength(1);
      expect(getKuraSnapshot().notifications[0]?.title).toContain("仕事用");
      expect(getKuraSnapshot().activeProgress["work:local"]).toBeUndefined();

      // Act
      await syncActiveBackupState();
      const cancelSpy = vi.spyOn(kuraApi.backup, "cancel").mockResolvedValueOnce(true);
      const liveCancelProgress: Progress = {
        runId: "run-live-cancel",
        profileId: "work",
        targetId: "local",
        percent: 25,
        bytesDone: 250,
        bytesTotal: 1000,
        currentFile: "a.txt",
        speedBps: 500,
      };
      vi.spyOn(kuraApi.backup, "listActiveProgress").mockResolvedValue([liveCancelProgress]);
      setOptimisticProgress("work:local", liveCancelProgress);
      const canceled = await cancelBackupRun("run-live-cancel");

      // Assert
      expect(canceled).toBe(true);
      expect(cancelSpy).toHaveBeenCalledWith("run-live-cancel");
      expect(getKuraSnapshot().cancelingRunIds).toContain("run-live-cancel");
    } finally {
      unsubscribe();
    }
  });

  it("polls rapidly after notifyProfileMutated, detects external running-to-completed transitions, and throttles focus sync", async () => {
    // Arrange
    vi.useFakeTimers();
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    setStoreProfiles([profile]);
    const nowIso = new Date().toISOString();
    const runningRec = makeRun({
      id: "ext-run-1",
      profileId: "work",
      targetId: "local",
      status: "running",
      startedAt: nowIso,
      finishedAt: undefined,
    });
    const finishedRec = makeRun({
      id: "ext-run-1",
      profileId: "work",
      targetId: "local",
      status: "success",
      startedAt: nowIso,
      finishedAt: nowIso,
    });
    const listRunsSpy = vi
      .spyOn(kuraApi.backup, "listRuns")
      .mockResolvedValueOnce([runningRec])
      .mockResolvedValue([finishedRec]);
    vi.spyOn(kuraApi.backup, "listActiveProgress").mockResolvedValue([]);

    const unsubscribe = subscribeKuraStore(() => {});
    try {
      // Act
      notifyProfileMutated();
      await vi.advanceTimersByTimeAsync(0);

      // Assert
      expect(getKuraSnapshot().runs[0]?.status).toBe("running");

      // Act
      await vi.advanceTimersByTimeAsync(FAST_SYNC_INTERVAL_MS);

      // Assert
      expect(getKuraSnapshot().runs[0]?.status).toBe("success");
      expect(getKuraSnapshot().notifications).toHaveLength(1);

      // Act
      const callsBeforeFocus = listRunsSpy.mock.calls.length;
      window.dispatchEvent(new Event("focus"));
      await vi.advanceTimersByTimeAsync(0);
      expect(listRunsSpy.mock.calls.length).toBe(callsBeforeFocus);

      await vi.advanceTimersByTimeAsync(FOCUS_SYNC_THROTTLE_MS);
      window.dispatchEvent(new Event("focus"));
      await vi.advanceTimersByTimeAsync(0);
      expect(listRunsSpy.mock.calls.length).toBeGreaterThan(callsBeforeFocus);

      await syncActiveBackupState();
    } finally {
      unsubscribe();
      vi.useRealTimers();
    }
  });

  it("notifies completion when a run was tracked only in activeProgress and discards stale sync results after reset", async () => {
    // Arrange
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    setStoreProfiles([profile]);
    setOptimisticProgress("work:local", {
      runId: "live-only-1",
      profileId: "work",
      targetId: "local",
      percent: 60,
      bytesDone: 600,
      bytesTotal: 1000,
      currentFile: "doc.pdf",
      speedBps: 500,
      external: true,
    });
    const completedRec = makeRun({
      id: "live-only-1",
      profileId: "work",
      targetId: "local",
      status: "success",
    });
    vi.spyOn(kuraApi.backup, "listActiveProgress").mockResolvedValueOnce([]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValueOnce([completedRec]);

    // Act
    await syncActiveBackupState();

    // Assert
    expect(getKuraSnapshot().notifications).toHaveLength(1);
    expect(getKuraSnapshot().notifications[0]?.title).toContain("仕事用");

    // Arrange: start an in-flight sync, then reset store before it resolves
    let resolveRuns: ((runs: Array<RunRecord>) => void) | undefined;
    vi.spyOn(kuraApi.backup, "listActiveProgress").mockResolvedValueOnce([]);
    vi.spyOn(kuraApi.backup, "listRuns").mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveRuns = resolve;
        }),
    );

    // Act
    const staleSync = syncActiveBackupState();
    resetKuraStoreForTest();
    resolveRuns?.([makeRun({ id: "stale-after-reset", status: "failed" })]);
    await staleSync;

    // Assert
    expect(getKuraSnapshot().runs).toHaveLength(0);
    expect(getKuraSnapshot().notifications).toHaveLength(0);
  });

  it("auto-dismisses toasts after 5 seconds for all severities without deleting them from notification history", () => {
    vi.useFakeTimers();
    try {
      expect(TOAST_AUTO_DISMISS_MS).toBe(5000);
      const spy = vi.spyOn(kuraToaster, "error");
      const id = pushNotification({
        title: "Fatal error",
        severity: "error",
        description: "Disk full",
      });
      expect(spy).toHaveBeenCalledWith(
        "Fatal error",
        expect.objectContaining({ id, duration: 5000 }),
      );
      vi.advanceTimersByTime(5000);
      // Notification remains in the notification center list after the toast retracts
      expect(getKuraSnapshot().notifications.some((n) => n.id === id)).toBe(true);
      spy.mockRestore();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("countEnvWarnings", () => {
  it("counts active environment diagnostics warnings accurately", () => {
    const clean: EnvHealth = {
      healthy: true,
      os: "linux",
      arch: "amd64",
      appVersion: "1.0.0",
      restic: {
        available: true,
        version: "restic 0.18.0",
        path: "/usr/bin/restic",
      },
      rclone: {
        available: true,
        version: "rclone v1.73.0",
        path: "/usr/bin/rclone",
        goVersion: "go1.24.0",
        pqTlsReady: true,
        configPath: "/home/user/.config/rclone/rclone.conf",
      },
      fuse: { supported: true, available: true, binary: "fusermount3" },
      schedulerOk: true,
      checkedAt: "2026-04-12T00:00:00Z",
    };
    expect(countEnvWarnings(clean)).toBe(0);
    expect(
      countEnvWarnings({
        ...clean,
        rclone: { ...clean.rclone, pqTlsReady: false },
      }),
    ).toBe(1);
    expect(
      countEnvWarnings({
        ...clean,
        restic: { ...clean.restic, available: false },
        rclone: { ...clean.rclone, available: false, pqTlsReady: false },
        fuse: { ...clean.fuse, available: false },
        schedulerOk: false,
        healthy: false,
      }),
    ).toBe(4);
    expect(countEnvWarnings(clean, "failed to probe")).toBe(1);
    expect(countEnvWarnings(null, "failed to probe")).toBe(1);
  });
});

describe("kuraStore stale response guards", () => {
  it("does not overwrite newer setStoreProfiles state when an out-of-order initial load resolves", async () => {
    // Arrange
    const staleProfile = createDefaultProfile("stale", "Stale", ["~/Docs"], "~/Backups/stale");
    const newerProfile = createDefaultProfile("newer", "Newer", ["~/Docs"], "~/Backups/newer");
    let resolveProfiles: ((profiles: Array<typeof staleProfile>) => void) | undefined;
    vi.spyOn(kuraApi.profile, "list").mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveProfiles = resolve;
        }),
    );

    // Act
    const initPromise = getInitialLoadPromise();
    setStoreProfiles([newerProfile]);
    resolveProfiles?.([staleProfile]);
    await initPromise;

    // Assert
    const snap = getKuraSnapshot();
    expect(snap.initialized).toBe(true);
    expect(snap.profiles.map((p) => p.id)).toEqual(["newer"]);
  });

  it("does not revert a concurrent setStoreProfiles mutation when an in-flight refreshKuraData resolves", async () => {
    // Arrange
    const staleProfile = createDefaultProfile("stale", "Stale", ["~/Docs"], "~/Backups/stale");
    const newerProfile = createDefaultProfile("newer", "Newer", ["~/Docs"], "~/Backups/newer");
    let resolveProfiles: ((profiles: Array<typeof staleProfile>) => void) | undefined;
    vi.spyOn(kuraApi.profile, "list").mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveProfiles = resolve;
        }),
    );

    // Act
    const refreshPromise = refreshKuraData();
    setStoreProfiles([newerProfile]);
    resolveProfiles?.([staleProfile]);
    await refreshPromise;

    // Assert
    expect(getKuraSnapshot().profiles.map((p) => p.id)).toEqual(["newer"]);
  });

  it("does not overwrite newer translations when out-of-order changeStoreLanguage responses resolve", async () => {
    // Arrange
    let resolveFirst: ((catalog: Record<string, string>) => void) | undefined;
    let resolveSecond: ((catalog: Record<string, string>) => void) | undefined;
    vi.spyOn(kuraApi.system, "getTranslations")
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveFirst = resolve;
          }),
      )
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveSecond = resolve;
          }),
      );

    // Act
    changeStoreLanguage("en");
    changeStoreLanguage("en");
    resolveSecond?.({ "nav.home": "Fresh Home" });
    await Promise.resolve();
    await Promise.resolve();

    // Assert
    expect(getKuraSnapshot().dict["nav.home"]).toBe("Fresh Home");

    // Act
    resolveFirst?.({ "nav.home": "Stale Home" });
    await Promise.resolve();
    await Promise.resolve();

    // Assert
    expect(getKuraSnapshot().dict["nav.home"]).toBe("Fresh Home");
  });
});
