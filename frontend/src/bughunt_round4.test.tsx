import { createSignal } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { App } from "./App";
import { createDefaultProfile, embeddedCatalogs, kuraApi } from "./api/kura";
import { ConnectExistingDialog } from "./components/SetupWizards";
import {
  buildHealthIssueKey,
  countEnvWarnings,
  getInitialLoadPromise,
  getKuraSnapshot,
  refreshKuraData,
  resetKuraStoreForTest,
  subscribeKuraStore,
} from "./state/kuraStore";
import { act, cleanup, fireEvent, render, screen } from "./testUtils";
import type { EnvHealth, Profile, RunRecord, SnapshotInfo } from "./types/kura";

afterEach(() => {
  vi.restoreAllMocks();
  cleanup();
  resetKuraStoreForTest();
});

const tJa = (key: string) => embeddedCatalogs.ja[key] ?? key;

async function renderApp(): Promise<void> {
  await act(async () => {
    render(() => <App />);
  });
}

function makeHealth(overrides: Partial<EnvHealth> = {}): EnvHealth {
  return {
    healthy: true,
    os: "linux",
    arch: "amd64",
    appVersion: "0.1.0",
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
    schedulerOk: true,
    schedulerNote: "systemd --user",
    checkedAt: "2026-12-30T00:00:00.000Z",
    ...overrides,
  };
}

function makeRun(id: string): RunRecord {
  const now = "2026-12-30T01:00:00.000Z";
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

function makeSnapshot(id: string): SnapshotInfo {
  return {
    id,
    shortId: id,
    time: "2026-12-30T00:00:00.000Z",
    hostname: "host",
    username: "user",
    paths: ["~/Documents"],
    tags: [],
  };
}

describe("Bug hunt round 4 — fail-before regression tests", () => {
  it("BUG-07: assigns a unique non-colliding ID when creating a second profile with a non-ASCII name", async () => {
    // Arrange
    const existing = createDefaultProfile(
      "default",
      "既存プロファイル",
      ["~/Documents"],
      "~/Backups/default",
    );
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([existing]);
    const saveSpy = vi
      .spyOn(kuraApi.profile, "save")
      .mockImplementation(async (profile: Profile) => profile);
    await renderApp();

    // Act
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "バックアップの設定" }));
    });
    await act(async () => {
      fireEvent.change(screen.getByLabelText("設定の名前を入力"), { target: { value: "個人用" } });
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.change(screen.getByLabelText("暗号化パスワード"), {
        target: { value: "super-secret-password-123" },
      });
      fireEvent.click(screen.getByRole("checkbox", { name: /パスワードマネージャー/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));
    });

    // Assert
    expect(saveSpy).toHaveBeenCalledTimes(1);
    const savedProfile = saveSpy.mock.calls[0]?.[0];
    expect(savedProfile?.name).toBe("個人用");
    expect(savedProfile?.id).not.toBe("default");
  });

  it("BUG-08a: returns a non-null health issue key when rclone pqTlsReady is false even if healthy is true", () => {
    // Arrange
    const health = makeHealth({
      healthy: true,
      rclone: {
        available: true,
        path: "/usr/bin/rclone",
        version: "1.65.0",
        goVersion: "go1.22",
        pqTlsReady: false,
        configPath: "~/.config/kura/rclone.conf",
      },
    });

    // Act
    const warnings = countEnvWarnings(health);
    const issueKey = buildHealthIssueKey(health);

    // Assert
    expect(warnings).toBe(1);
    expect(issueKey).not.toBeNull();
  });

  it("BUG-08b: keeps FirstRunWizardDialog open and preserves password when profile.save rejects", async () => {
    // Arrange
    const secret = "keep-this-password-1234";
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([]);
    vi.spyOn(kuraApi.profile, "save").mockRejectedValue(new Error("save failed"));
    await renderApp();

    // Act
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getAllByRole("button", { name: "バックアップの設定" })[0]);
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.change(screen.getByLabelText("暗号化パスワード"), { target: { value: secret } });
      fireEvent.click(screen.getByRole("checkbox", { name: /パスワードマネージャー/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));
    });

    // Assert
    expect(screen.queryByRole("dialog")).not.toBeNull();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /戻る/ }));
    });
    const pwInput = screen.getByLabelText<HTMLTextAreaElement>("暗号化パスワード");
    expect(pwInput.value).toBe(secret);
  });

  it("BUG-08b: keeps ConnectExistingDialog open and preserves password when connectExisting rejects", async () => {
    // Arrange
    const secret = "connect-secret-1234";
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([]);
    vi.spyOn(kuraApi.profile, "connectExisting").mockRejectedValue(new Error("connect failed"));
    await renderApp();

    // Act
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: "バックアップ設定" }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "既存のバックアップを読み込む" }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.change(screen.getByLabelText("暗号化パスワードを入力"), {
        target: { value: secret },
      });
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /このバックアップを読み込む/ }));
    });

    // Assert
    expect(screen.queryByRole("dialog")).not.toBeNull();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /戻る/ }));
    });
    const pwInput = screen.getByLabelText<HTMLTextAreaElement>("暗号化パスワードを入力");
    expect(pwInput.value).toBe(secret);
  });

  it("BUG-08b: resets name and repoLocation when ConnectExistingDialog is closed and reopened", async () => {
    // Arrange
    const [open, setOpen] = createSignal(true);
    render(() => (
      <ConnectExistingDialog
        open={open()}
        onOpenChange={setOpen}
        lang="ja"
        t={tJa}
        onComplete={() => {}}
      />
    ));

    // Act
    await act(async () => {
      fireEvent.change(screen.getByLabelText("設定の名前を入力"), {
        target: { value: "カスタム名" },
      });
      fireEvent.change(screen.getByLabelText("保存先フォルダーのパスを入力"), {
        target: { value: "~/Backups/custom" },
      });
    });
    await act(async () => {
      setOpen(false);
    });
    await act(async () => {
      setOpen(true);
    });

    // Assert
    const nameInput = screen.getByLabelText<HTMLInputElement>("設定の名前を入力");
    const repoInput = screen.getByLabelText<HTMLInputElement>("保存先フォルダーのパスを入力");
    expect(nameInput.value).toBe("引き継ぎバックアップ");
    expect(repoInput.value).toBe("~/Backups/kura/old");
  });

  it("BUG-08c: clears dryRunScan, dryRunForget, and recoverySheet when switching profiles", async () => {
    // Arrange
    const profA = createDefaultProfile("work", "仕事用", ["~/Documents"], "~/Backups/work");
    const profB = createDefaultProfile("home", "自宅用", ["~/Pictures"], "~/Backups/home");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([profA, profB]);
    vi.spyOn(kuraApi.profile, "dryRunScan").mockResolvedValue({
      includedFiles: ["a.txt", "b.txt", "c.txt"],
      totalBytes: 2048,
      excludedCount: 1,
      skippedPaths: [],
      tree: [],
    });
    vi.spyOn(kuraApi.profile, "dryRunForget").mockResolvedValue({
      keptSnapshots: [makeSnapshot("s1"), makeSnapshot("s2")],
      removedSnapshots: [makeSnapshot("s0")],
      guardTriggered: false,
    });
    vi.spyOn(kuraApi.system, "getRecoverySheet").mockResolvedValue({
      profileId: profA.id,
      profileName: profA.name,
      targetId: profA.targets[0].id,
      targetType: profA.targets[0].type,
      repoUri: "~/Backups/work",
      commands: ["restic snapshots"],
      markdown: "RECOVERY_SHEET_FOR_WORK",
    });
    await renderApp();

    // Act — trigger dry-run scan/forget on profile A
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "対象ファイルを事前確認" }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "古い履歴の削除予定を確認" }));
    });
    expect(screen.getByText(/対象: 3件/)).toBeTruthy();
    expect(screen.getByText(/保持: 2件/)).toBeTruthy();

    // Act — generate recovery sheet on Diagnostics tab
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /動作環境・診断/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "緊急時の復元手順書" }));
    });
    expect(screen.getByText(/RECOVERY_SHEET_FOR_WORK/)).toBeTruthy();

    // Act — switch to profile B
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /自宅用/ }));
    });

    // Assert — dryRunScan and dryRunForget cleared
    expect(screen.queryByText(/対象: 3件/)).toBeNull();
    expect(screen.queryByText(/保持: 2件/)).toBeNull();

    // Assert — recoverySheet cleared
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /動作環境・診断/ }));
    });
    expect(screen.queryByText(/RECOVERY_SHEET_FOR_WORK/)).toBeNull();
  });

  it("BUG-08d: preserves more than 500 run records when onBackupCompleted fires", async () => {
    // Arrange
    const initialRuns = Array.from({ length: 600 }, (_, i) => makeRun(`run-${i}`));
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue(initialRuns);
    let completedCb: ((rec: RunRecord) => void) | undefined;
    vi.spyOn(kuraApi.events, "onBackupCompleted").mockImplementation((cb) => {
      completedCb = cb;
      return () => {};
    });

    await getInitialLoadPromise();
    const unsubscribe = subscribeKuraStore(() => {});
    try {
      await refreshKuraData();
      expect(getKuraSnapshot().runs.length).toBe(600);

      // Act
      expect(completedCb).toBeDefined();
      completedCb?.(makeRun("run-600"));

      // Assert
      expect(getKuraSnapshot().runs.length).toBe(601);
    } finally {
      unsubscribe();
    }
  });
});
