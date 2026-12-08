import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { App } from "./App";
import { createDefaultProfile, kuraApi } from "./api/kura";
import { TargetEditor } from "./components/TargetEditor";
import { isSameOrSubpath } from "./lib/passwordGenerator";
import {
  getInitialLoadPromise,
  getKuraSnapshot,
  refreshKuraData,
  resetKuraStoreForTest,
} from "./state/kuraStore";
import type { DiffEntry, EnvHealth, RunRecord, TargetConfig } from "./types/kura";

afterEach(() => {
  vi.restoreAllMocks();
  cleanup();
  resetKuraStoreForTest();
});

async function renderApp(): Promise<void> {
  await act(async () => {
    render(<App />);
  });
}

async function selectOption(
  ariaLabel: string,
  optionLabel: string | RegExp,
  index = 0,
): Promise<void> {
  await act(async () => {
    fireEvent.click(screen.getByRole("combobox", { name: ariaLabel }));
  });
  await act(async () => {
    const options = screen.getAllByRole("option", { name: optionLabel });
    const target = options[index];
    if (!target) {
      throw new Error(`Option not found at index ${index}`);
    }
    fireEvent.click(target);
  });
}

function makeHealth(appVersion: string, healthy: boolean): EnvHealth {
  return {
    healthy,
    os: "linux",
    arch: "amd64",
    appVersion,
    restic: { available: true, path: "/usr/bin/restic", version: "0.18.0" },
    rclone: {
      available: true,
      path: "/usr/bin/rclone",
      version: "1.69.0",
      goVersion: "go1.25",
      pqTlsReady: true,
      configPath: "~/.config/kura/rclone.conf",
    },
    fuse: { supported: true, available: true, binary: "fusermount3" },
    schedulerOk: healthy,
    schedulerNote: "systemd --user",
    checkedAt: new Date().toISOString(),
  };
}

function makeRun(id: string): RunRecord {
  const now = "2026-12-06T01:00:00Z";
  return {
    id,
    profileId: "work",
    targetId: "local",
    operation: "backup",
    triggerSource: "manual",
    status: "success",
    startedAt: now,
    finishedAt: now,
    filesNew: 1,
    filesChanged: 0,
    filesUnmodified: 0,
    bytesAdded: 128,
    bytesProcessed: 128,
    skippedCount: 0,
  };
}

describe("Bug hunt round 3 — convergence sweep regressions", () => {
  it("does not let an older in-flight fetchAndMerge(false) overwrite newer data from fetchAndMerge(true)", async () => {
    let resolveStaleRuns: ((runs: Array<RunRecord>) => void) | undefined;
    let rejectStaleHealth: ((err: Error) => void) | undefined;

    vi.spyOn(kuraApi.backup, "listRuns")
      .mockImplementationOnce(
        () =>
          new Promise<Array<RunRecord>>((resolve) => {
            resolveStaleRuns = resolve;
          }),
      )
      .mockResolvedValueOnce([makeRun("run-fresh")]);

    vi.spyOn(kuraApi.system, "healthCheck")
      .mockImplementationOnce(
        () =>
          new Promise<EnvHealth>((_resolve, reject) => {
            rejectStaleHealth = reject;
          }),
      )
      .mockResolvedValueOnce(makeHealth("0.9.0-fresh", true));

    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([
      createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work"),
    ]);

    // Starts initial critical load + background fetchAndMerge(false) (#1).
    await getInitialLoadPromise();

    // Newer fetchAndMerge(true) (#2) starts and finishes first with fresh data.
    await refreshKuraData();
    expect(getKuraSnapshot().runs.map((r) => r.id)).toEqual(["run-fresh"]);
    expect(getKuraSnapshot().health?.appVersion).toBe("0.9.0-fresh");
    expect(getKuraSnapshot().serviceErrors.health).toBeUndefined();

    // Older fetchAndMerge(false) (#1) now resolves late with stale runs and a stale health error.
    resolveStaleRuns?.([makeRun("run-stale")]);
    rejectStaleHealth?.(new Error("stale transient health error"));
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    // Fresh data and cleared errors from #2 must not be overwritten by #1.
    expect(getKuraSnapshot().runs.map((r) => r.id)).toEqual(["run-fresh"]);
    expect(getKuraSnapshot().health?.appVersion).toBe("0.9.0-fresh");
    expect(getKuraSnapshot().serviceErrors.health).toBeUndefined();
  });

  it("clears selectedPaths when switching to a different snapshot on the Restore tab", async () => {
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.restore, "listSnapshots").mockResolvedValue([
      {
        id: "snap-1111",
        shortId: "snap1111",
        time: "2026-12-05T01:00:00Z",
        hostname: "devbox",
        username: "alice",
        paths: ["~/Docs"],
        tags: ["kura"],
        size: 1024,
      },
      {
        id: "snap-2222",
        shortId: "snap2222",
        time: "2026-12-06T01:00:00Z",
        hostname: "devbox",
        username: "alice",
        paths: ["~/Docs"],
        tags: ["kura"],
        size: 2048,
      },
    ]);
    vi.spyOn(kuraApi.restore, "listFiles").mockImplementation(async (_p, _t, snapId) =>
      snapId === "snap-1111"
        ? [
            {
              name: "old-v1.txt",
              type: "file",
              path: "/home/alice/Docs/old-v1.txt",
              size: 100,
              mtime: "2026-12-05T01:00:00Z",
              mode: 0o644,
            },
          ]
        : [
            {
              name: "new-v2.txt",
              type: "file",
              path: "/home/alice/Docs/new-v2.txt",
              size: 200,
              mtime: "2026-12-06T01:00:00Z",
              mode: 0o644,
            },
          ],
    );
    const restoreSpy = vi
      .spyOn(kuraApi.restore, "restoreFiles")
      .mockResolvedValue("~/kura-restore");

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /復元・比較/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /過去の履歴を読み込む/ }));
    });

    // Select snapshot 1 and check its file.
    await act(async () => {
      fireEvent.click(screen.getByText("snap1111"));
    });
    const oldFileCheckbox = screen
      .getByText(/old-v1\.txt/)
      .closest("label")
      ?.querySelector('[role="checkbox"]');
    if (!oldFileCheckbox) {
      throw new Error("Expected checkbox for old-v1.txt");
    }
    fireEvent.click(oldFileCheckbox);

    // Switch to snapshot 2 (whose file list does not contain old-v1.txt).
    await act(async () => {
      fireEvent.click(screen.getByText("snap2222"));
    });
    expect(screen.getByText(/new-v2\.txt/)).toBeTruthy();

    // Restore snapshot 2 without checking any files in snapshot 2.
    fireEvent.change(screen.getByPlaceholderText("例：~/kura-restore"), {
      target: { value: "~/kura-restore" },
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "別のフォルダーへ復元" }));
    });

    expect(restoreSpy).toHaveBeenCalledTimes(1);
    const includePaths = restoreSpy.mock.calls[0]?.[4];
    expect(includePaths).toEqual([]);
  });

  it("ignores stale diff responses that resolve after switching Restore target", async () => {
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const usb = {
      ...prof.targets[0],
      id: "local-usb",
      primary: false,
      options: { repo_path: "/mnt/usb/work" },
    };
    prof.targets.push(usb);
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.restore, "listSnapshots").mockResolvedValue([
      {
        id: "snap-aaaa",
        shortId: "aaaa1111",
        time: "2026-12-05T01:00:00Z",
        hostname: "devbox",
        username: "alice",
        paths: ["~/Docs"],
        tags: ["kura"],
        size: 1024,
      },
      {
        id: "snap-bbbb",
        shortId: "bbbb2222",
        time: "2026-12-06T01:00:00Z",
        hostname: "devbox",
        username: "alice",
        paths: ["~/Docs"],
        tags: ["kura"],
        size: 2048,
      },
    ]);
    vi.spyOn(kuraApi.restore, "listFiles").mockResolvedValue([]);

    let resolveStaleDiff: ((entries: Array<DiffEntry>) => void) | undefined;
    vi.spyOn(kuraApi.restore, "diff").mockImplementation(
      () =>
        new Promise<Array<DiffEntry>>((resolve) => {
          resolveStaleDiff = resolve;
        }),
    );

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /復元・比較/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /過去の履歴を読み込む/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByText("aaaa1111"));
    });

    fireEvent.click(screen.getByRole("checkbox", { name: /比較対象として選択: aaaa1111/ }));
    fireEvent.click(screen.getByRole("checkbox", { name: /比較対象として選択: bbbb2222/ }));
    fireEvent.click(screen.getByRole("button", { name: "差分を表示する" }));

    // Close the diff dialog and switch target while the stale diff request is still in flight.
    fireEvent.click(screen.getByRole("button", { name: "閉じる" }));
    await selectOption("Restore target", "パソコン・外付けドライブ", 1);

    // Now the stale 'local' diff resolves.
    await act(async () => {
      resolveStaleDiff?.([{ modifier: "+", path: "/stale/local-only-diff.txt" }]);
    });

    // Re-load snapshots for gdrive and verify stale diff is absent.
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /過去の履歴を読み込む/ }));
    });
    expect(screen.queryByText(/local-only-diff\.txt/)).toBeNull();
  });

  it("does not leak dirtyTargetIds from a previously edited profile into another profile", async () => {
    const profA = createDefaultProfile("alpha", "Alpha", ["~/WorkAlpha"], "~/Backups/alpha");
    const profB = createDefaultProfile("beta", "Beta", ["~/PhotosBeta"], "~/Backups/beta");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([profA, profB]);

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));

    // Edit Alpha's secondary target ('gdrive') so dirtyTargetIds contains 'gdrive'.
    const alphaTriggers = screen.getAllByRole("button", { name: /詳細設定を編集/ });
    const alphaGDriveTrigger = alphaTriggers[1];
    if (!alphaGDriveTrigger) {
      throw new Error("Expected secondary target trigger on Alpha");
    }
    fireEvent.click(alphaGDriveTrigger);
    const alphaSubpath = screen.getByDisplayValue("KuraBackups/alpha");
    fireEvent.change(alphaSubpath, { target: { value: "KuraBackups/alpha-edited" } });
    expect(screen.getByText("未保存の編集あり")).toBeTruthy();

    // Switch to Beta and edit Beta's primary target ('local'), then discard Beta's 'local' edit.
    fireEvent.click(screen.getByRole("button", { name: /Beta/ }));
    const betaTriggers = screen.getAllByRole("button", { name: /詳細設定を編集/ });
    const betaLocalTrigger = betaTriggers[0];
    if (!betaLocalTrigger) {
      throw new Error("Expected primary target trigger on Beta");
    }
    fireEvent.click(betaLocalTrigger);
    const betaPaths = screen.getByLabelText("local 対象のフォルダー");
    fireEvent.change(betaPaths, { target: { value: "~/PhotosBeta\n~/ExtraBeta" } });

    const discardButtons = screen.getAllByRole("button", { name: "変更を破棄" });
    const betaLocalDiscard = discardButtons[0];
    if (!betaLocalDiscard) {
      throw new Error("Expected discard button for Beta local target");
    }
    fireEvent.click(betaLocalDiscard);

    // Beta has no remaining unsaved edits; Alpha's 'gdrive' dirty ID must not leak into Beta.
    expect(screen.queryByText("未保存の編集あり")).toBeNull();
  });

  it("keeps TargetEditor in custom schedule mode when clearing the custom schedule input to type a new expression", () => {
    const baseProfile = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const initialTarget = baseProfile.targets[0];
    if (!initialTarget) {
      throw new Error("Expected primary target");
    }

    let currentTarget: TargetConfig = { ...initialTarget, schedule: "*-*-01 03:00:00" };
    const { rerender } = render(
      <TargetEditor
        target={currentTarget}
        primary={currentTarget}
        lang="en"
        isDirty
        onChange={(next) => {
          currentTarget = next;
        }}
      />,
    );

    const scheduleSelect = screen.getByRole("combobox", { name: "local Backup schedule" });
    expect(scheduleSelect.textContent).toContain("Custom");

    const customInput = screen.getByPlaceholderText("e.g. *-*-* 03:00:00");
    fireEvent.change(customInput, { target: { value: "" } });

    rerender(
      <TargetEditor
        target={currentTarget}
        primary={currentTarget}
        lang="en"
        isDirty
        onChange={(next) => {
          currentTarget = next;
        }}
      />,
    );

    expect(screen.getByRole("combobox", { name: "local Backup schedule" }).textContent).toContain(
      "Custom",
    );
    expect(screen.queryByPlaceholderText("e.g. *-*-* 03:00:00")).not.toBeNull();
  });

  it("detects circular backup destinations under root path '/' in isSameOrSubpath", () => {
    expect(isSameOrSubpath("/", "/mnt/backup/repo")).toBe(true);
    expect(isSameOrSubpath("/", "/")).toBe(true);
  });
});
