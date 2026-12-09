import { describe, expect, it } from "vite-plus/test";
import { createDefaultProfile, embeddedCatalogs } from "../api/kura";
import type { Progress, RunRecord } from "../types/kura";
import {
  STALE_RUNNING_THRESHOLD_MS,
  buildTargetViewContext,
  selectActiveJobs,
  selectDashboardSummary,
  selectFooterBackupSummary,
  selectGDriveUploadEstimate,
  selectNormalizedRuns,
  selectTargetView,
} from "./kuraSelectors";
import type { TargetViewSnapshotInput } from "./kuraSelectors";

const BASE_NOW_MS = Date.parse("2026-12-07T12:00:00.000Z");

function tJa(key: string, params?: Record<string, string | number>): string {
  let msg = embeddedCatalogs.ja[key] ?? key;
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      msg = msg.replaceAll(`{${k}}`, String(v));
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
    triggerSource: "schedule",
    status: "success",
    startedAt: "2026-12-07T11:30:00.000Z",
    finishedAt: "2026-12-07T11:32:00.000Z",
    filesNew: 1,
    filesChanged: 0,
    filesUnmodified: 10,
    bytesAdded: 100,
    bytesProcessed: 2048,
    skippedCount: 0,
    ...overrides,
  };
}

function makeProgress(overrides: Partial<Progress> = {}): Progress {
  return {
    runId: "run-live-1",
    profileId: "work",
    targetId: "local",
    percent: 45,
    bytesDone: 450,
    bytesTotal: 1000,
    currentFile: "notes.md",
    speedBps: 1024,
    ...overrides,
  };
}

function makeSnapshotInput(
  overrides: Partial<TargetViewSnapshotInput> = {},
): TargetViewSnapshotInput {
  return {
    lang: "ja",
    dict: embeddedCatalogs.ja,
    runs: [],
    activeProgress: {},
    cancelingRunIds: [],
    ...overrides,
  };
}

describe("kuraSelectors run normalization & active job unification", () => {
  it("classifies in_process, fresh external_active, expired stale_running, and superseded running records accurately", () => {
    // Arrange
    const runs: Array<RunRecord> = [
      makeRun({
        id: "run-live-1",
        profileId: "work",
        targetId: "local",
        status: "running",
        startedAt: "2026-12-07T11:55:00.000Z",
        finishedAt: undefined,
      }),
      makeRun({
        id: "run-ext-1",
        profileId: "work",
        targetId: "gdrive",
        status: "running",
        startedAt: "2026-12-07T11:50:00.000Z",
        finishedAt: undefined,
      }),
      makeRun({
        id: "run-old-stale",
        profileId: "personal",
        targetId: "local",
        status: "running",
        startedAt: new Date(BASE_NOW_MS - STALE_RUNNING_THRESHOLD_MS - 60_000).toISOString(),
        finishedAt: undefined,
      }),
      makeRun({
        id: "run-newer-ok",
        profileId: "archive",
        targetId: "local",
        status: "success",
        startedAt: "2026-12-07T11:40:00.000Z",
        finishedAt: "2026-12-07T11:45:00.000Z",
      }),
      makeRun({
        id: "run-superseded",
        profileId: "archive",
        targetId: "local",
        status: "running",
        startedAt: "2026-12-07T11:00:00.000Z",
        finishedAt: undefined,
      }),
    ];
    const activeProgress = {
      "work:local": makeProgress({ runId: "run-live-1", profileId: "work", targetId: "local" }),
    };

    // Act
    const normalized = selectNormalizedRuns(runs, activeProgress, BASE_NOW_MS);
    const activeJobs = selectActiveJobs(runs, activeProgress, BASE_NOW_MS);

    // Assert
    expect(normalized.map((r) => [r.id, r.effectiveStatus, r.isActive])).toEqual([
      ["run-live-1", "running", true],
      ["run-ext-1", "running", true],
      ["run-old-stale", "stale_running", false],
      ["run-newer-ok", "success", false],
      ["run-superseded", "stale_running", false],
    ]);

    expect(Object.keys(activeJobs).sort()).toEqual(["work:gdrive", "work:local"]);
    expect(activeJobs["work:local"]?.kind).toBe("in_process");
    expect(activeJobs["work:local"]?.canCancel).toBe(true);
    expect(activeJobs["work:gdrive"]?.kind).toBe("external_active");
    expect(activeJobs["work:gdrive"]?.canCancel).toBe(false);
    expect(activeJobs["personal:local"]).toBeUndefined();
    expect(activeJobs["archive:local"]).toBeUndefined();
  });

  it("derives TargetView consistently for in_process, external_active, and stale_running states", () => {
    // Arrange
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const localTarget = profile.targets[0];
    if (!localTarget) {
      throw new Error("Expected primary target");
    }

    const staleRun = makeRun({
      id: "run-stale",
      status: "running",
      startedAt: new Date(BASE_NOW_MS - STALE_RUNNING_THRESHOLD_MS - 5000).toISOString(),
      finishedAt: undefined,
    });
    const priorOkRun = makeRun({
      id: "run-ok",
      status: "success",
      startedAt: "2026-12-06T10:00:00.000Z",
      finishedAt: "2026-12-06T10:05:00.000Z",
    });

    // Act: stale running record should NOT disable Run Now and should fall back to lastCompletedRun
    const staleView = selectTargetView(
      profile,
      localTarget,
      makeSnapshotInput({ runs: [staleRun, priorOkRun] }),
      BASE_NOW_MS,
    );

    // Assert
    expect(staleView.isRunning).toBe(false);
    expect(staleView.canRunNow).toBe(true);
    expect(staleView.activeJob).toBeNull();
    expect(staleView.statusIndicator).toBe("ok");
    expect(staleView.statusLabel).toBe("成功");
    expect(staleView.lastCompletedRun?.id).toBe("run-ok");

    // Act: external_active disables Run Now and shows running badge with non-cancelable external job
    const extRun = makeRun({
      id: "run-ext",
      status: "running",
      startedAt: "2026-12-07T11:58:00.000Z",
      finishedAt: undefined,
    });
    const extView = selectTargetView(
      profile,
      localTarget,
      makeSnapshotInput({ runs: [extRun, priorOkRun] }),
      BASE_NOW_MS,
    );

    // Assert
    expect(extView.isRunning).toBe(true);
    expect(extView.canRunNow).toBe(false);
    expect(extView.activeJob?.kind).toBe("external_active");
    expect(extView.activeJob?.canCancel).toBe(false);
    expect(extView.statusIndicator).toBe("running");
    expect(extView.statusLabel).toBe("バックアップ中");

    // Act: in_process job tracks canceling state from cancelingRunIds
    const liveView = selectTargetView(
      profile,
      localTarget,
      makeSnapshotInput({
        activeProgress: { "work:local": makeProgress({ runId: "run-live-1" }) },
        cancelingRunIds: ["run-live-1"],
      }),
      BASE_NOW_MS,
    );

    // Assert
    expect(liveView.isRunning).toBe(true);
    expect(liveView.canRunNow).toBe(false);
    expect(liveView.activeJob?.kind).toBe("in_process");
    expect(liveView.activeJob?.canCancel).toBe(true);
    expect(liveView.isCanceling).toBe(true);
  });

  it("derives footer summary and dashboard summary consistently from unified active jobs and normalized runs", () => {
    // Arrange
    const work = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const cloud = createDefaultProfile("cloud", "クラウド", ["~/Pics"], "", "", ".kura-target", {
      primaryType: "gdrive",
    });
    const profiles = [work, cloud];

    // Act: idle
    const idleFooter = selectFooterBackupSummary(profiles, {}, "ja", tJa);

    // Assert
    expect(idleFooter).toEqual({
      activeCount: 0,
      hasActive: false,
      text: "バックアップ: 待機中",
      title: undefined,
    });

    // Act: single external_active job
    const extJobs = selectActiveJobs(
      [
        makeRun({
          id: "ext-1",
          profileId: "work",
          targetId: "local",
          status: "running",
          startedAt: "2026-12-07T11:55:00.000Z",
          finishedAt: undefined,
        }),
      ],
      {},
      BASE_NOW_MS,
    );
    const singleExtFooter = selectFooterBackupSummary(profiles, extJobs, "ja", tJa);

    // Assert
    expect(singleExtFooter).toEqual({
      activeCount: 1,
      hasActive: true,
      text: "バックアップ実行中: 仕事用",
      title: undefined,
    });

    // Act: mixed in_process + external_active jobs
    const mixedJobs = selectActiveJobs(
      [
        makeRun({
          id: "ext-2",
          profileId: "cloud",
          targetId: "gdrive",
          status: "running",
          startedAt: "2026-12-07T11:55:00.000Z",
          finishedAt: undefined,
        }),
      ],
      { "work:local": makeProgress({ profileId: "work", targetId: "local", percent: 62 }) },
      BASE_NOW_MS,
    );
    const multiFooter = selectFooterBackupSummary(profiles, mixedJobs, "ja", tJa);

    // Assert
    expect(multiFooter.activeCount).toBe(2);
    expect(multiFooter.hasActive).toBe(true);
    expect(multiFooter.text).toBe("バックアップ実行中: 仕事用 ほか1件");
    expect(multiFooter.title).toBe("仕事用 (62%), クラウド (バックグラウンド)");

    // Act: dashboard summary reflects normalized stale_running latest run
    const normalized = selectNormalizedRuns(
      [
        makeRun({
          id: "stale-latest",
          status: "running",
          startedAt: new Date(BASE_NOW_MS - STALE_RUNNING_THRESHOLD_MS - 10_000).toISOString(),
          finishedAt: undefined,
          bytesProcessed: 512,
        }),
        makeRun({
          id: "older-fail",
          status: "failed",
          bytesProcessed: 4096,
        }),
      ],
      {},
      BASE_NOW_MS,
    );
    const summary = selectDashboardSummary(profiles, normalized);

    // Assert
    expect(summary.totalTargets).toBe(3);
    expect(summary.maxBytesProcessed).toBe(4096);
    expect(summary.failedCount).toBe(1);
    expect(summary.latestRun?.id).toBe("stale-latest");
    expect(summary.latestRun?.effectiveStatus).toBe("stale_running");
  });

  it("classifies Progress with external=true as external_active with progress preserved and canCancel=false", () => {
    // Arrange
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const extProg = makeProgress({
      runId: "ext-live-1",
      profileId: "work",
      targetId: "local",
      percent: 73,
      currentFile: "video.mp4",
      external: true,
    });

    // Act
    const jobs = selectActiveJobs([], { "work:local": extProg }, BASE_NOW_MS);
    const footer = selectFooterBackupSummary([profile], jobs, "ja", tJa);

    // Assert
    expect(jobs["work:local"]).toEqual({
      key: "work:local",
      kind: "external_active",
      runId: "ext-live-1",
      profileId: "work",
      targetId: "local",
      progress: extProg,
      canCancel: false,
    });
    expect(footer.text).toBe("バックアップ実行中: 仕事用 (73%)");
  });

  it("does not resurrect an expired stale_running record while pending: optimistic progress is active", () => {
    // Arrange
    const expiredRun = makeRun({
      id: "old-orphan-1",
      status: "running",
      startedAt: new Date(BASE_NOW_MS - STALE_RUNNING_THRESHOLD_MS - 60_000).toISOString(),
      finishedAt: undefined,
    });
    const pendingProgress = makeProgress({
      runId: "pending:work:local",
      profileId: "work",
      targetId: "local",
      percent: 0,
    });

    // Act
    const normalized = selectNormalizedRuns(
      [expiredRun],
      { "work:local": pendingProgress },
      BASE_NOW_MS,
    );

    // Assert
    expect(normalized[0]?.effectiveStatus).toBe("stale_running");
    expect(normalized[0]?.isActive).toBe(false);
  });

  it("matches standalone selectTargetView when given precomputed TargetViewDerivedContext", () => {
    // Arrange
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const localTarget = profile.targets[0];
    if (!localTarget) {
      throw new Error("Expected primary target");
    }
    const snap = makeSnapshotInput({
      runs: [
        makeRun({
          id: "run-stale",
          status: "running",
          startedAt: new Date(BASE_NOW_MS - STALE_RUNNING_THRESHOLD_MS - 10_000).toISOString(),
          finishedAt: undefined,
        }),
        makeRun({
          id: "run-ok",
          status: "success",
          startedAt: "2026-12-06T00:00:00.000Z",
          finishedAt: "2026-12-06T00:05:00.000Z",
        }),
      ],
      activeProgress: { "work:local": makeProgress({ runId: "run-live", external: true }) },
    });

    // Act
    const normalized = selectNormalizedRuns(snap.runs, snap.activeProgress, BASE_NOW_MS);
    const jobs = selectActiveJobs(snap.runs, snap.activeProgress, BASE_NOW_MS, normalized);
    const ctx = buildTargetViewContext(normalized, jobs);
    const fastView = selectTargetView(profile, localTarget, snap, BASE_NOW_MS, ctx);
    const standaloneView = selectTargetView(profile, localTarget, snap, BASE_NOW_MS);

    // Assert
    expect(fastView).toEqual(standaloneView);
    expect(fastView.activeJob?.kind).toBe("external_active");
    expect(fastView.activeJob?.canCancel).toBe(false);
    expect(fastView.lastCompletedRun?.id).toBe("run-ok");
  });
});

describe("selectGDriveUploadEstimate", () => {
  it("sums bytesAdded from local backups completed after the last successful Google Drive sync", () => {
    // Arrange
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const gdriveTarget = profile.targets.find((t) => t.type === "gdrive");
    if (!gdriveTarget) {
      throw new Error("Expected gdrive target");
    }
    const runs = selectNormalizedRuns(
      [
        makeRun({
          id: "local-before",
          targetId: "local",
          operation: "backup",
          status: "success",
          startedAt: "2026-12-07T08:00:00.000Z",
          finishedAt: "2026-12-07T08:05:00.000Z",
          bytesAdded: 50_000,
        }),
        makeRun({
          id: "sync-ok",
          targetId: "gdrive",
          operation: "sync",
          status: "success",
          startedAt: "2026-12-07T09:00:00.000Z",
          finishedAt: "2026-12-07T09:05:00.000Z",
          bytesAdded: 50_000,
        }),
        makeRun({
          id: "local-after-1",
          targetId: "local",
          operation: "backup",
          status: "success",
          startedAt: "2026-12-07T10:00:00.000Z",
          finishedAt: "2026-12-07T10:02:00.000Z",
          bytesAdded: 12_000,
        }),
        makeRun({
          id: "sync-failed",
          targetId: "gdrive",
          operation: "sync",
          status: "failed",
          startedAt: "2026-12-07T10:30:00.000Z",
          finishedAt: "2026-12-07T10:31:00.000Z",
          bytesAdded: 0,
        }),
        makeRun({
          id: "pull-ok",
          targetId: "gdrive",
          operation: "pull",
          status: "success",
          startedAt: "2026-12-07T10:40:00.000Z",
          finishedAt: "2026-12-07T10:41:00.000Z",
          bytesAdded: 62_000,
        }),
        makeRun({
          id: "local-after-2",
          targetId: "local",
          operation: "backup",
          status: "warning",
          startedAt: "2026-12-07T11:00:00.000Z",
          finishedAt: "2026-12-07T11:02:00.000Z",
          bytesAdded: 8000,
        }),
        makeRun({
          id: "local-failed",
          targetId: "local",
          operation: "backup",
          status: "failed",
          startedAt: "2026-12-07T11:10:00.000Z",
          finishedAt: "2026-12-07T11:11:00.000Z",
          bytesAdded: 99_000,
        }),
      ],
      {},
      BASE_NOW_MS,
    );

    // Act
    const est = selectGDriveUploadEstimate(profile, gdriveTarget, runs);

    // Assert
    expect(est).toEqual({
      estimatedBytes: 20_000,
      pendingBackupCount: 2,
      hasPreviousSync: true,
    });
  });

  it("sums all completed local backups when no Google Drive sync has succeeded yet", () => {
    // Arrange
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const gdriveTarget = profile.targets.find((t) => t.type === "gdrive");
    if (!gdriveTarget) {
      throw new Error("Expected gdrive target");
    }
    const runs = selectNormalizedRuns(
      [
        makeRun({
          id: "local-1",
          targetId: "local",
          operation: "backup",
          status: "success",
          startedAt: "2026-12-07T08:00:00.000Z",
          finishedAt: "2026-12-07T08:05:00.000Z",
          bytesAdded: 1024,
        }),
        makeRun({
          id: "local-2",
          targetId: "local",
          operation: "backup",
          status: "success",
          startedAt: "2026-12-07T09:00:00.000Z",
          finishedAt: "2026-12-07T09:05:00.000Z",
          bytesAdded: 2048,
        }),
      ],
      {},
      BASE_NOW_MS,
    );

    // Act
    const est = selectGDriveUploadEstimate(profile, gdriveTarget, runs);

    // Assert
    expect(est).toEqual({
      estimatedBytes: 3072,
      pendingBackupCount: 2,
      hasPreviousSync: false,
    });
  });

  it("returns 0 bytes when up to date and null for local or restore-only targets", () => {
    // Arrange
    const profile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const localTarget = profile.targets.find((t) => t.type === "local");
    const gdriveTarget = profile.targets.find((t) => t.type === "gdrive");
    if (!localTarget || !gdriveTarget) {
      throw new Error("Expected local and gdrive targets");
    }
    const runs = selectNormalizedRuns(
      [
        makeRun({
          id: "local-1",
          targetId: "local",
          operation: "backup",
          status: "success",
          startedAt: "2026-12-07T08:00:00.000Z",
          finishedAt: "2026-12-07T08:05:00.000Z",
          bytesAdded: 4096,
        }),
        makeRun({
          id: "sync-1",
          targetId: "gdrive",
          operation: "sync",
          status: "success",
          startedAt: "2026-12-07T09:00:00.000Z",
          finishedAt: "2026-12-07T09:05:00.000Z",
          bytesAdded: 4096,
        }),
      ],
      {},
      BASE_NOW_MS,
    );

    // Act & Assert
    expect(selectGDriveUploadEstimate(profile, gdriveTarget, runs)).toEqual({
      estimatedBytes: 0,
      pendingBackupCount: 0,
      hasPreviousSync: true,
    });
    expect(selectGDriveUploadEstimate(profile, localTarget, runs)).toBeNull();
    expect(
      selectGDriveUploadEstimate(profile, { ...gdriveTarget, mode: "restore_only" }, runs),
    ).toBeNull();
  });
});
