import { fireEvent as rawFireEvent } from "@solidjs/testing-library";
import { createSignal } from "solid-js";
import { act, cleanup, fireEvent, flush, render, screen } from "./testUtils";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { App } from "./App";
import { createDefaultProfile, kuraApi } from "./api/kura";
import { ErrorBoundary } from "./components/ErrorBoundary";
import { VirtualList } from "./components/VirtualList";
import {
  refreshKuraData,
  resetKuraStoreForTest,
  setStoreProfiles,
  setStoreUpdateStatus,
} from "./state/kuraStore";

afterEach(() => {
  vi.restoreAllMocks();
  cleanup();
  resetKuraStoreForTest();
});

async function renderApp(): Promise<void> {
  await act(async () => {
    render(() => <App />);
  });
}

async function selectOption(ariaLabel: string, optionLabel: string | RegExp): Promise<void> {
  await act(async () => {
    fireEvent.click(screen.getByRole("combobox", { name: ariaLabel }));
  });
  await act(async () => {
    fireEvent.click(screen.getByRole("option", { name: optionLabel }));
  });
}

function spyValueWrites(input: HTMLInputElement): Array<string> {
  const desc = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value");
  if (!desc?.get || !desc.set) {
    throw new Error("HTMLInputElement.prototype.value descriptor unavailable");
  }
  const writes: Array<string> = [];
  Object.defineProperty(input, "value", {
    configurable: true,
    get: (): string => {
      const value: unknown = desc.get?.call(input);
      return typeof value === "string" ? value : "";
    },
    set: (v: string) => {
      writes.push(v);
      desc.set?.call(input, v);
    },
  });
  return writes;
}

describe("Kura App (SolidJS v2, ui-sdk)", () => {
  it("renders empty state with 3-step onboarding guide and clear Japanese CTAs", async () => {
    // Arrange & Act
    await renderApp();

    // Assert
    expect(screen.getByText("まだバックアップ設定がありません")).toBeTruthy();
    expect(screen.getByText("バックアップ対象を選ぶ")).toBeTruthy();
    expect(screen.getByRole("button", { name: /バックアップの設定/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /既存のバックアップを読み込む/ })).toBeTruthy();
  });

  it("switches language and theme via top-nav selects without reload", async () => {
    // Arrange
    await renderApp();
    expect(screen.getByText("ホーム")).toBeTruthy();

    // Act
    await selectOption("テーマ", "ダーク");
    expect(document.documentElement.dataset.theme).toBe("dark");

    await selectOption("テーマ", "ライト");
    expect(document.documentElement.dataset.theme).toBe("light");

    await selectOption("テーマ", "システム（既定）");
    expect(["light", "dark"]).toContain(document.documentElement.dataset.theme);

    await selectOption("言語", "English");

    // Assert
    expect(screen.getByText("Dashboard")).toBeTruthy();
    expect(screen.getByText("Restore & Diff")).toBeTruthy();
  });

  it("walks through the Timeshift-style horizontal stepper wizard with selectable folders and field help", async () => {
    // Arrange
    await renderApp();
    fireEvent.click(screen.getByRole("button", { name: /バックアップの設定/ }));

    // Assert Step 1 (Name) + Help popover
    expect(screen.getByRole("dialog")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "バックアップの設定" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "設定の名前のヘルプ" }));
    expect(screen.getByText("設定の名前とは")).toBeTruthy();

    // Act: Move to Step 2
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    expect(screen.getByText("よく使われるフォルダーから選択")).toBeTruthy();
    expect(
      screen.getAllByText("ドキュメント").some((el) => el.closest('[role="dialog"]') !== null),
    ).toBe(true);
    expect(screen.getByText("写真")).toBeTruthy();
    expect(screen.getByPlaceholderText("例：~/Work や ~/.gitconfig")).toBeTruthy();
    expect(screen.getByText(/glob パターン不可・# 始まりはコメント/)).toBeTruthy();
    expect(screen.getByText(/除外パターンを入力/)).toBeTruthy();
    expect(screen.getByText(".gitignore のルールに従う")).toBeTruthy();

    // Act: Move to Step 3
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    expect(screen.getByText("バックアップの保存先フォルダーパスを入力")).toBeTruthy();
    expect(screen.getByText(/接続確認パス/)).toBeTruthy();
  });

  it("always shows History & Diagnostics filters and displays localized error summary and copyable detail log in expanded run rows", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "run-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "manual",
        status: "failed",
        startedAt: "2026-12-06T01:00:00Z",
        filesNew: 3,
        filesChanged: 2,
        filesUnmodified: 10,
        bytesAdded: 2048,
        bytesProcessed: 4096,
        skippedCount: 1,
        errorCode: "error.engine.failed",
        detailLog: "disk full on /mnt/backup",
      },
    ]);
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));

    // Assert
    expect(screen.getByRole("button", { name: "結果" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "作業" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "絞り込みを解除" })).toBeNull();

    // Act
    fireEvent.click(screen.getByRole("button", { name: "結果" }));
    fireEvent.click(screen.getByRole("radio", { name: "失敗" }));
    expect(screen.getByRole("button", { name: "絞り込みを解除" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "絞り込みを解除" }));
    expect(screen.queryByRole("button", { name: "絞り込みを解除" })).toBeNull();

    const rowBtn = screen.getByRole("button", { name: /仕事用 \/ パソコン・外付けドライブ/ });
    fireEvent.click(rowBtn);

    // Assert
    expect(
      screen.getByText("バックアップ処理の実行に失敗しました: disk full on /mnt/backup"),
    ).toBeTruthy();
    expect(screen.getByText("error.engine.failed")).toBeTruthy();
    expect(screen.getByText("disk full on /mnt/backup")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /詳細ログを隠す|詳細ログを表示/ })).toBeNull();
    const copyBtn = screen.getByRole("button", { name: "詳細ログをコピー" });
    expect(copyBtn.textContent).toContain("詳細ログをコピー");
    expect(screen.getByRole("tab", { name: "テキスト" }).getAttribute("aria-selected")).toBe(
      "true",
    );
    expect(screen.getByRole("list", { name: "テキストログ" }).textContent).toContain(
      "disk full on /mnt/backup",
    );
    fireEvent.click(screen.getByRole("tab", { name: "表" }));
    expect(screen.getByRole("list", { name: "詳細ログ一覧" }).textContent).toContain(
      "disk full on /mnt/backup",
    );
    fireEvent.click(screen.getByRole("tab", { name: "JSONL" }));
    expect(screen.getByRole("list", { name: "JSONLログ" }).textContent).toContain(
      "disk full on /mnt/backup",
    );
  });

  it("shows target status badges on Home, disables Run Now while backing up, and guards double invocation", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    let resolveRun: ((rec: Awaited<ReturnType<typeof kuraApi.backup.runNow>>) => void) | undefined;
    const runSpy = vi.spyOn(kuraApi.backup, "runNow").mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveRun = resolve;
        }),
    );
    await renderApp();

    // Assert
    expect(screen.getByText("待機中")).toBeTruthy();

    // Act
    const runBtn = screen.getByRole("button", { name: "今すぐバックアップ" });
    await act(async () => {
      fireEvent.click(runBtn);
    });

    // Assert
    const runningBtn = screen.getByRole("button", { name: /バックアップ中…/ });
    expect(runningBtn.hasAttribute("disabled")).toBe(true);
    expect(runningBtn.getAttribute("aria-busy")).toBe("true");
    expect(screen.getByText("バックアップ中")).toBeTruthy();

    // Act
    fireEvent.click(runningBtn);
    expect(runSpy).toHaveBeenCalledTimes(1);

    await act(async () => {
      resolveRun?.({
        id: "run-ok-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "manual",
        status: "success",
        startedAt: "2026-12-06T02:00:00Z",
        finishedAt: "2026-12-06T02:01:00Z",
        filesNew: 2,
        filesChanged: 0,
        filesUnmodified: 5,
        bytesAdded: 512,
        bytesProcessed: 1024,
        skippedCount: 0,
      });
    });

    // Assert
    expect(screen.getByRole("button", { name: "今すぐバックアップ" })).toBeTruthy();
  });

  it("manages History & Diagnostics unread badge and keeps newly arriving events read while viewing diagnostics", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    let completedCb: ((rec: Awaited<ReturnType<typeof kuraApi.backup.runNow>>) => void) | undefined;
    vi.spyOn(kuraApi.events, "onBackupCompleted").mockImplementation((cb) => {
      completedCb = cb;
      return () => {};
    });
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "run-fail-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "failed",
        startedAt: "2026-12-06T01:00:00Z",
        finishedAt: "2026-12-06T01:01:00Z",
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
    ]);
    await renderApp();

    // Assert
    expect(screen.getByTestId("diagnostics-unread-badge").textContent).toBe("1");

    // Act
    await act(async () => {
      fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));
    });

    // Assert
    expect(screen.queryByTestId("diagnostics-unread-badge")).toBeNull();

    // Act
    await act(async () => {
      completedCb?.({
        id: "run-fail-2",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "failed",
        startedAt: "2026-12-06T02:00:00Z",
        finishedAt: "2026-12-06T02:01:00Z",
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      });
    });

    // Assert
    expect(screen.queryByTestId("diagnostics-unread-badge")).toBeNull();
  });

  it("supports manual update checks for up-to-date, available update, and structured error details", async () => {
    // Arrange
    let resolveCheck:
      | ((status: Awaited<ReturnType<typeof kuraApi.update.checkNow>>) => void)
      | undefined;
    const checkSpy = vi
      .spyOn(kuraApi.update, "checkNow")
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveCheck = resolve;
          }),
      )
      .mockRejectedValueOnce(
        new Error(
          JSON.stringify({
            code: "error.operation.timeout",
            detail: "GET https://api.github.com/releases/latest: i/o timeout",
          }),
        ),
      );
    await renderApp();

    // Act
    const checkBtn = screen.getByRole("button", { name: "アップデートを確認" });
    await act(async () => {
      fireEvent.click(checkBtn);
    });

    // Assert
    const checkingBtn = screen.getByRole("button", { name: /確認中…/ });
    expect(checkingBtn.hasAttribute("disabled")).toBe(true);

    // Act
    await act(async () => {
      resolveCheck?.({
        currentVersion: "0.2.1",
        available: false,
        skipped: false,
        checkEnabled: true,
        canSelfUpgrade: true,
        installMode: "user_binary",
      });
    });

    // Assert
    expect(checkSpy).toHaveBeenCalledTimes(1);
    expect(screen.getAllByText("最新バージョンです").length).toBeGreaterThan(0);

    // Act
    await selectOption("言語", "English");
    expect(screen.getByText("Up to date")).toBeTruthy();
    await selectOption("Language", "日本語");

    // Act
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "アップデートを確認" }));
    });

    // Assert
    const errToast = document.querySelector('[data-slot="toast"][data-type="error"]');
    expect(errToast?.textContent).toContain("アップデートの確認に失敗しました");
    fireEvent.click(screen.getByTestId("notification-center-trigger"));
    const detailTrigger = screen.getByRole("button", { name: "詳細" });
    expect(detailTrigger.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(detailTrigger);
    expect(detailTrigger.getAttribute("aria-expanded")).toBe("true");
    const detailText = screen.getByText("GET https://api.github.com/releases/latest: i/o timeout");
    expect(detailText).toBeTruthy();
    const detailBox = detailText.closest(".notif-detail-box");
    expect(detailBox?.querySelector('[role="tablist"]')).not.toBeNull();
    expect(detailBox?.querySelector("button.notif-detail-copy")).not.toBeNull();
  });

  it("highlights PQ-TLS not-ready status in error color with remediation help popover", async () => {
    // Arrange
    vi.spyOn(kuraApi.system, "healthCheck").mockResolvedValue({
      healthy: true,
      os: "linux",
      arch: "amd64",
      appVersion: "0.2.3",
      restic: { available: true, path: "/usr/bin/restic", version: "restic 0.17.3" },
      rclone: {
        available: true,
        path: "/usr/bin/rclone",
        version: "rclone v1.68.1",
        goVersion: "go1.23.2",
        pqTlsReady: false,
        configPath: "~/.config/kura/rclone.conf",
      },
      fuse: { supported: true, available: true, binary: "fusermount3" },
      schedulerOk: true,
      schedulerNote: "systemd --user (active)",
      checkedAt: "2026-12-06T00:00:00Z",
    });
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));
    expect(screen.getByTestId("diag-env-warning-badge")).toBeTruthy();
    fireEvent.click(screen.getByRole("tab", { name: /動作環境・診断/ }));
    const notReadyText = screen.getByText("耐量子暗号通信に未対応 (go1.23.2)");
    const helpBtn = screen.getByRole("button", { name: "耐量子暗号通信（PQ-TLS）への対応方法" });
    fireEvent.click(helpBtn);

    // Assert
    expect(notReadyText.closest(".env-status-error")).not.toBeNull();
    expect(helpBtn.className).toContain("help-trigger-error");
    expect(screen.getByText("耐量子暗号通信（PQ-TLS）に対応するには")).toBeTruthy();
    expect(screen.getByText(/sudo rclone selfupdate/)).toBeTruthy();
  });

  it("displays app version and opens GitHub repository link via Wails Browser.OpenURL", async () => {
    const openUrl = vi.fn().mockResolvedValue(undefined);
    const prevWails = window.wails;
    window.wails = { ...prevWails, Browser: { OpenURL: openUrl } };
    try {
      await renderApp();
      expect(screen.getByText("バックアップ: 待機中")).toBeTruthy();
      const versionEl = screen.getByTestId("status-app-version");
      expect(versionEl.textContent).toMatch(/^v/);
      expect(versionEl.closest(".top-nav-utilities")).not.toBeNull();
      const repoLink = screen.getByRole("link", { name: /GitHub/i });
      expect(repoLink.closest(".top-nav-utilities")).not.toBeNull();
      expect(
        versionEl.compareDocumentPosition(repoLink) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(repoLink.getAttribute("href")).toBe("https://github.com/tai-kun/kura");
      expect(repoLink.getAttribute("target")).toBe("_blank");
      expect(repoLink.getAttribute("rel")).toContain("noopener");
      fireEvent.click(repoLink);
      expect(openUrl).toHaveBeenCalledWith("https://github.com/tai-kun/kura");
    } finally {
      window.wails = prevWails;
    }
  });

  it("renders documentation link at the far right of header tabs and opens it via Wails Browser.OpenURL", async () => {
    // Arrange
    const openUrl = vi.fn().mockResolvedValue(undefined);
    const prevWails = window.wails;
    window.wails = { ...prevWails, Browser: { OpenURL: openUrl } };
    try {
      await renderApp();

      const diagnosticsTab = screen.getByRole("tab", { name: /履歴・診断/ });
      const docsLink = screen.getByRole("link", { name: "ドキュメントをブラウザーで開く" });

      // Assert
      expect(docsLink.closest(".top-nav")).not.toBeNull();
      expect(docsLink.closest(".top-nav-tabs")).not.toBeNull();
      expect(docsLink.textContent).toContain("ドキュメント");
      expect(
        diagnosticsTab.compareDocumentPosition(docsLink) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(docsLink.getAttribute("href")).toBe("https://tai-kun.github.io/kura/");
      expect(docsLink.getAttribute("target")).toBe("_blank");
      expect(docsLink.getAttribute("rel")).toBe("noopener noreferrer");

      // Act
      fireEvent.click(docsLink);

      // Assert
      expect(openUrl).toHaveBeenCalledWith("https://tai-kun.github.io/kura/");
      expect(screen.getByRole("tab", { name: /ホーム/ }).getAttribute("aria-selected")).toBe(
        "true",
      );

      // Act
      await selectOption("言語", "English");

      // Assert
      const enDocsLink = screen.getByRole("link", { name: "Open Docs in browser" });
      expect(enDocsLink.textContent).toContain("Docs");
    } finally {
      window.wails = prevWails;
    }
  });
});

function Explode(): never {
  throw new Error("Simulated render crash");
}

describe("Graceful Degradation & ErrorBoundary", () => {
  it("shows error with Retry instead of onboarding when profile.list fails on empty state", async () => {
    // Arrange
    vi.spyOn(kuraApi.profile, "list").mockRejectedValueOnce(new Error("RPC unreachable"));

    // Act
    await renderApp();

    // Assert
    expect(
      screen
        .getAllByRole("alert")
        .some((el) => el.textContent?.includes("バックアップ設定を読み込めませんでした")),
    ).toBe(true);
    expect(screen.queryByText("まだバックアップ設定がありません")).toBeNull();
    expect(screen.getByRole("button", { name: "再試行" })).toBeTruthy();
  });

  it("renders ErrorBoundary fallback with offline emergency recovery guide on crash", () => {
    // Arrange
    const consoleSpy = vi.spyOn(console, "error").mockImplementation(() => {});

    // Act
    render(() => (
      <ErrorBoundary onReset={() => {}}>
        <Explode />
      </ErrorBoundary>
    ));

    // Assert
    expect(
      screen.getAllByRole("alert").some((el) => el.textContent?.includes("Simulated render crash")),
    ).toBe(true);
    expect(screen.getByText("オフライン緊急復元ガイド")).toBeTruthy();
    expect(screen.getByRole("button", { name: "再読み込み" })).toBeTruthy();
    consoleSpy.mockRestore();
  });
});

describe("Optimistic UI rollback & Restore SWR cache", () => {
  it("preserves draftProfile edits when saving a profile fails", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.profile, "save").mockRejectedValueOnce(new Error("save failed"));
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    const editTriggers = screen.getAllByRole("button", { name: /詳細設定を編集/ });
    const firstTrigger = editTriggers[0];
    if (!firstTrigger) {
      throw new Error("Expected edit settings trigger");
    }
    fireEvent.click(firstTrigger);
    const repoInput = screen.getByDisplayValue("~/Backups/work");
    fireEvent.change(repoInput, { target: { value: "~/Backups/work-edited" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "この保存先の設定を保存" }));
    });

    // Assert: draft is preserved and error toast is shown
    const saveToast = document.querySelector('[data-slot="toast"][data-type="error"]');
    expect(saveToast?.textContent).toContain("save failed");
    expect(screen.getByDisplayValue("~/Backups/work-edited")).toBeTruthy();
  });

  it("hides update badge optimistically on SkipVersion and rolls back on failure", async () => {
    // Arrange
    await renderApp();
    await act(async () => {
      setStoreUpdateStatus({
        currentVersion: "0.1.0",
        available: true,
        skipped: false,
        checkEnabled: true,
        canSelfUpgrade: true,
        installMode: "user_binary",
        release: {
          version: "v0.9.0",
          releaseUrl: "https://github.com/tai-kun/kura/releases/tag/v0.9.0",
          releaseNotes: "notes",
          publishedAt: "2026-12-06T00:00:00Z",
        },
      });
    });
    vi.spyOn(kuraApi.update, "skipVersion").mockRejectedValueOnce(new Error("skip failed"));

    // Act
    fireEvent.click(screen.getByRole("button", { name: /v0.9.0/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "このバージョンをスキップ" }));
    });

    // Assert: error toast shown and badge rolled back
    const skipToast = document.querySelector('[data-slot="toast"][data-type="error"]');
    expect(skipToast?.textContent).toContain("skip failed");
    expect(screen.getByRole("button", { name: /v0.9.0/ })).toBeTruthy();
  });

  it("rolls back optimistic profile deletion when profile.remove fails", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.profile, "remove").mockRejectedValueOnce(new Error("delete failed"));
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    fireEvent.click(screen.getByRole("button", { name: "設定を削除" }));
    const dialog = screen.getByRole("alertdialog");
    const confirmBtn = Array.from(dialog.querySelectorAll("button")).at(-1);
    if (!confirmBtn) {
      throw new Error("Expected confirm delete button");
    }
    await act(async () => {
      fireEvent.click(confirmBtn);
    });

    // Assert: error toast shown and deleted profile restored
    const delToast = document.querySelector('[data-slot="toast"][data-type="error"]');
    expect(delToast?.textContent).toContain("delete failed");
    expect(screen.getAllByText("仕事用").length).toBeGreaterThan(0);
  });

  it("rolls back optimistic destination toggle when profile.save fails", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.profile, "save").mockRejectedValueOnce(new Error("toggle failed"));
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    const switches = screen.getAllByRole("switch");
    const enableSwitch = switches[0];
    if (!enableSwitch) {
      throw new Error("Expected destination enable switch");
    }
    expect(enableSwitch.getAttribute("aria-checked")).toBe("false");
    await act(async () => {
      fireEvent.click(enableSwitch);
    });

    // Assert: error toast shown and switch rolled back to false
    const toggleToast = document.querySelector('[data-slot="toast"][data-type="error"]');
    expect(toggleToast?.textContent).toContain("toggle failed");
    expect(screen.getAllByRole("switch")[0]?.getAttribute("aria-checked")).toBe("false");
  });

  it("shows backup warning as a warning toast (not error) and records it in the bottom-right notification center", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "runNow").mockResolvedValueOnce({
      id: "run-warn-1",
      profileId: "work",
      targetId: "local",
      operation: "backup",
      triggerSource: "manual",
      status: "warning",
      startedAt: "2026-12-06T01:00:00Z",
      finishedAt: "2026-12-06T01:04:00Z",
      filesNew: 3,
      filesChanged: 0,
      filesUnmodified: 10,
      bytesAdded: 2048,
      bytesProcessed: 4096,
      skippedCount: 0,
      errorCode: "error.lock.too_fresh",
      errorParams: { age_minutes: 4, threshold_minutes: 30 },
    });
    await renderApp();

    // Act: run backup
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "今すぐバックアップ" }));
    });

    // Assert: warning toast (not error) is rendered with localized detail
    const warnToast = document.querySelector('[data-slot="toast"][data-type="warning"]');
    expect(warnToast).not.toBeNull();
    expect(document.querySelector('[data-slot="toast"][data-type="error"]')).toBeNull();
    expect(warnToast?.textContent).toContain("ロック開始から 4 分しか経過していないため");

    // Assert: unread badge appears on the far-right Notifications button and clears when opened
    const trigger = screen.getByTestId("notification-center-trigger");
    expect(screen.getByTestId("notification-unread-badge").textContent).toBe("1");

    fireEvent.click(trigger);
    const popover = screen.getByTestId("notification-center-popover");
    expect(popover.textContent).toContain("ロック開始から 4 分しか経過していないため");
    expect(screen.queryByTestId("notification-unread-badge")).toBeNull();
  });

  it("passes an idempotency key when starting a manual backup", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    const runSpy = vi.spyOn(kuraApi.backup, "runNow").mockResolvedValueOnce({
      id: "run-idem-1",
      profileId: "work",
      targetId: "local",
      operation: "backup",
      triggerSource: "manual",
      status: "success",
      startedAt: "2026-12-06T01:00:00Z",
      filesNew: 1,
      filesChanged: 0,
      filesUnmodified: 0,
      bytesAdded: 128,
      bytesProcessed: 128,
      skippedCount: 0,
    });
    await renderApp();

    // Act
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /今すぐバックアップ/ }));
    });

    // Assert
    expect(runSpy).toHaveBeenCalledTimes(1);
    const [profileId, targetId, idempotencyKey] = runSpy.mock.calls[0] ?? [];
    expect(profileId).toBe("work");
    expect(targetId).toBe("local");
    expect(typeof idempotencyKey).toBe("string");
    expect(idempotencyKey?.startsWith("backup:work:local:")).toBe(true);
  });

  it("caches snapshots in memory and reveals Restore diff and overwrite options via progressive disclosure", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    setStoreProfiles([prof]);
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    const listSnaps = vi.spyOn(kuraApi.restore, "listSnapshots").mockResolvedValue([
      {
        id: "snap-1",
        shortId: "aaaa1111",
        time: "2026-12-06T00:00:00Z",
        hostname: "devbox",
        username: "user",
        paths: ["~/Docs"],
        tags: [],
        size: 1024,
      },
    ]);
    await renderApp();
    await act(async () => {
      await refreshKuraData();
    });

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /復元・比較/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /過去の履歴を読み込む/ }));
    });

    // Assert
    expect(listSnaps).toHaveBeenCalledTimes(1);
    expect(screen.getByText("aaaa1111")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /拡張子フィルタ/ })).toBeNull();
    expect(screen.getByRole("combobox", { name: /絞り込み方法/ })).toBeTruthy();
    const compareCb = screen.getByRole("checkbox", { name: /比較対象として選択: aaaa1111/ });
    fireEvent.click(compareCb);
    expect(compareCb.textContent?.trim()).toBe("1");
    expect(screen.getByText("2件中1件選択")).toBeTruthy();
    const diffBtn = screen.getByRole("button", { name: "差分を表示する" });
    expect(diffBtn.hasAttribute("disabled")).toBe(true);
    const advTrigger = screen.getByRole("button", { name: /高度な復元オプション/ });
    expect(advTrigger.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(advTrigger);
    expect(screen.getByText("元の場所へ上書き復元")).toBeTruthy();
  });

  it("supports numbered 2-snapshot comparison checkboxes, fixed footer, diff dialog, and 3-mode file filtering", async () => {
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    setStoreProfiles([prof]);
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.restore, "listSnapshots").mockResolvedValue([
      {
        id: "snap-1",
        shortId: "aaaa1111",
        time: "2026-12-06T00:00:00Z",
        hostname: "devbox",
        username: "user",
        paths: ["~/Docs"],
        tags: [],
        size: 1024,
      },
      {
        id: "snap-2",
        shortId: "bbbb2222",
        time: "2026-12-05T00:00:00Z",
        hostname: "devbox",
        username: "user",
        paths: ["~/Docs"],
        tags: [],
        size: 1024,
      },
      {
        id: "snap-3",
        shortId: "cccc3333",
        time: "2026-12-04T00:00:00Z",
        hostname: "devbox",
        username: "user",
        paths: ["~/Docs"],
        tags: [],
        size: 1024,
      },
    ]);
    vi.spyOn(kuraApi.restore, "listFiles").mockResolvedValue([
      {
        name: "notes.md",
        path: "~/Documents/notes.md",
        type: "file",
        size: 100,
        mtime: "2026-12-06T00:00:00Z",
        mode: 0o644,
      },
      {
        name: "tax.pdf",
        path: "~/Documents/tax.pdf",
        type: "file",
        size: 200,
        mtime: "2026-12-06T00:00:00Z",
        mode: 0o644,
      },
      {
        name: "spec.md",
        path: "~/Projects/docs/spec.md",
        type: "file",
        size: 300,
        mtime: "2026-12-06T00:00:00Z",
        mode: 0o644,
      },
    ]);
    const diffSpy = vi
      .spyOn(kuraApi.restore, "diff")
      .mockResolvedValue([{ modifier: "+", path: "~/Documents/notes.md" }]);

    await renderApp();
    await act(async () => {
      await refreshKuraData();
    });

    fireEvent.click(screen.getByRole("tab", { name: /復元・比較/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /過去の履歴を読み込む/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByText("aaaa1111"));
    });

    // 3-mode filter: name -> ext -> glob
    const filterInput = screen.getByLabelText("ファイル名で絞り込み");
    fireEvent.change(filterInput, { target: { value: "tax" } });
    expect(screen.getByText(/tax\.pdf/)).toBeTruthy();
    expect(screen.queryByText(/notes\.md/)).toBeNull();

    // Switch to ext mode
    fireEvent.click(screen.getByRole("combobox", { name: /絞り込み方法/ }));
    fireEvent.click(screen.getByRole("option", { name: "拡張子" }));
    fireEvent.change(screen.getByLabelText("拡張子で絞り込み"), { target: { value: "md" } });
    expect(screen.getByText(/notes\.md/)).toBeTruthy();
    expect(screen.getByText(/spec\.md/)).toBeTruthy();
    expect(screen.queryByText(/tax\.pdf/)).toBeNull();

    // Switch to glob mode
    fireEvent.click(screen.getByRole("combobox", { name: /絞り込み方法/ }));
    fireEvent.click(screen.getByRole("option", { name: "globパターン" }));
    fireEvent.change(screen.getByLabelText("globパターンで絞り込み"), {
      target: { value: "**/docs/*.md" },
    });
    expect(screen.getByText(/spec\.md/)).toBeTruthy();
    expect(screen.queryByText(/notes\.md/)).toBeNull();

    // Numbered compare checkboxes: 1 -> 2 -> 3rd disabled -> Show diff
    const cb1 = screen.getByRole("checkbox", { name: /比較対象として選択: aaaa1111/ });
    const cb2 = screen.getByRole("checkbox", { name: /比較対象として選択: bbbb2222/ });
    const cb3 = screen.getByRole("checkbox", { name: /比較対象として選択: cccc3333/ });

    expect(screen.queryByText(/2件中/)).toBeNull();
    fireEvent.click(cb1);
    expect(cb1.textContent?.trim()).toBe("1");
    expect(screen.getByText("2件中1件選択")).toBeTruthy();
    expect(screen.getByRole("button", { name: "差分を表示する" }).hasAttribute("disabled")).toBe(
      true,
    );
    expect(cb3.getAttribute("aria-disabled")).not.toBe("true");

    fireEvent.click(cb2);
    expect(cb1.textContent?.trim()).toBe("1");
    expect(cb2.textContent?.trim()).toBe("2");
    expect(cb3.getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByText("2件中2件選択")).toBeTruthy();
    const diffBtn = screen.getByRole("button", { name: "差分を表示する" });
    expect(diffBtn.hasAttribute("disabled")).toBe(false);

    await act(async () => {
      fireEvent.click(diffBtn);
    });
    expect(diffSpy).toHaveBeenCalledWith("work", "local", "snap-1", "snap-2");
    expect(screen.getByText("1 件の変更")).toBeTruthy();
    expect(screen.getByRole("tree", { name: "差分ツリー" })).toBeTruthy();
    expect(screen.getByTitle("~/Documents/notes.md")).toBeTruthy();
    expect(screen.getByTitle("追加: 1").textContent?.trim()).toBe("1");
    expect(screen.getByRole("button", { name: /追加/ })).toBeTruthy();
  });

  it("sorts Restore snapshots newest-first by default and toggles between descending and ascending via the Time header", async () => {
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    setStoreProfiles([prof]);
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.restore, "listSnapshots").mockResolvedValue([
      {
        id: "snap-mid",
        shortId: "bbbb2222",
        time: "2026-12-05T12:00:00Z",
        hostname: "devbox",
        username: "user",
        paths: ["~/Docs"],
        tags: [],
        size: 1024,
      },
      {
        id: "snap-old",
        shortId: "cccc3333",
        time: "2026-12-04T09:00:00Z",
        hostname: "devbox",
        username: "user",
        paths: ["~/Docs"],
        tags: [],
        size: 512,
      },
      {
        id: "snap-new",
        shortId: "aaaa1111",
        time: "2026-12-06T18:30:00Z",
        hostname: "devbox",
        username: "user",
        paths: ["~/Docs"],
        tags: [],
        size: 2048,
      },
    ]);

    await renderApp();
    await act(async () => {
      await refreshKuraData();
    });

    fireEvent.click(screen.getByRole("tab", { name: /復元・比較/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /過去の履歴を読み込む/ }));
    });

    const tableSelector = ".restore-snapshot-table tbody tr td code";
    const getRenderedIds = () =>
      Array.from(document.querySelectorAll(tableSelector)).map((el) => el.textContent?.trim());

    // Default: newest first (descending)
    const sortBtnDesc = screen.getByRole("button", { name: "日時（新しい順）" });
    expect(sortBtnDesc.closest("th")?.getAttribute("aria-sort")).toBe("descending");
    expect(getRenderedIds()).toEqual(["aaaa1111", "bbbb2222", "cccc3333"]);

    // Toggle to ascending (oldest first)
    fireEvent.click(sortBtnDesc);
    const sortBtnAsc = screen.getByRole("button", { name: "日時（古い順）" });
    expect(sortBtnAsc.closest("th")?.getAttribute("aria-sort")).toBe("ascending");
    expect(getRenderedIds()).toEqual(["cccc3333", "bbbb2222", "aaaa1111"]);

    // Toggle back to descending (newest first)
    fireEvent.click(sortBtnAsc);
    expect(
      screen
        .getByRole("button", { name: "日時（新しい順）" })
        .closest("th")
        ?.getAttribute("aria-sort"),
    ).toBe("descending");
    expect(getRenderedIds()).toEqual(["aaaa1111", "bbbb2222", "cccc3333"]);
  });
});

describe("VirtualList (virtualization & layout thrashing prevention)", () => {
  it("renders only visible window DOM nodes for 5,000 log rows and cancels rAF on unmount", () => {
    // Arrange
    const cancelSpy = vi.spyOn(globalThis, "cancelAnimationFrame");
    const rafSpy = vi.spyOn(globalThis, "requestAnimationFrame").mockReturnValue(42);
    const items = Array.from({ length: 5000 }, (_, i) => ({ id: `row-${i}`, label: `Log #${i}` }));

    // Act
    const { unmount } = render(() => (
      <VirtualList
        items={items}
        itemHeight={32}
        viewportHeight={320}
        overscan={2}
        ariaLabel="Large log list"
        getKey={(item) => item.id}
        renderItem={(item) => <span>{item.label}</span>}
      />
    ));
    const rendered = screen.getAllByRole("listitem");
    fireEvent.scroll(screen.getByRole("list", { name: "Large log list" }));
    unmount();

    // Assert
    expect(rendered.length).toBeGreaterThan(0);
    expect(rendered.length).toBeLessThan(25);
    expect(rafSpy).toHaveBeenCalledTimes(1);
    expect(cancelSpy).toHaveBeenCalledWith(42);
  });

  it("keeps ref callback stable across re-renders without canceling pending rAF until unmount", () => {
    // Arrange
    const cancelSpy = vi.spyOn(globalThis, "cancelAnimationFrame");
    vi.spyOn(globalThis, "requestAnimationFrame").mockReturnValue(77);
    const items = Array.from({ length: 100 }, (_, i) => ({ id: `r-${i}`, label: `Row ${i}` }));

    // Act
    const [listItems, setListItems] = createSignal(items);
    const { unmount } = render(() => (
      <VirtualList
        items={listItems()}
        itemHeight={32}
        viewportHeight={160}
        ariaLabel="Stable ref list"
        getKey={(item) => item.id}
        renderItem={(item) => <span>{item.label}</span>}
      />
    ));
    fireEvent.scroll(screen.getByRole("list", { name: "Stable ref list" }));
    setListItems(items.slice(0, 80));
    flush();

    // Assert: re-render does not cancel rAF; unmount does
    expect(cancelSpy).not.toHaveBeenCalled();
    unmount();
    expect(cancelSpy).toHaveBeenCalledWith(77);
  });
});

describe("Declarative backup status & external/stale run reconciliation", () => {
  it("reflects backup:progress events on Home, footer, and tab badge without clicking Run Now", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    let progressCb:
      | ((p: {
          runId: string;
          profileId: string;
          targetId: string;
          percent: number;
          bytesDone: number;
          bytesTotal: number;
          currentFile: string;
          speedBps: number;
        }) => void)
      | undefined;
    let completedCb: ((rec: Awaited<ReturnType<typeof kuraApi.backup.runNow>>) => void) | undefined;
    vi.spyOn(kuraApi.events, "onBackupProgress").mockImplementation((cb) => {
      progressCb = cb;
      return () => {};
    });
    vi.spyOn(kuraApi.events, "onBackupCompleted").mockImplementation((cb) => {
      completedCb = cb;
      return () => {};
    });
    await renderApp();

    // Act: backend emits progress without user clicking Run Now
    await act(async () => {
      progressCb?.({
        runId: "auto-run-1",
        profileId: "work",
        targetId: "local",
        percent: 48,
        bytesDone: 480,
        bytesTotal: 1000,
        currentFile: "report.pdf",
        speedBps: 2048,
      });
    });

    // Assert: Home button disabled, progress bar & footer updated declaratively
    const runningBtn = screen.getByRole("button", { name: /バックアップ中…/ });
    expect(runningBtn.hasAttribute("disabled")).toBe(true);
    expect(screen.getByText(/report\.pdf/)).toBeTruthy();
    expect(screen.getByText("バックアップ実行中: 仕事用 (48%)")).toBeTruthy();

    // Act: completion event finishes the run
    await act(async () => {
      completedCb?.({
        id: "auto-run-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "success",
        startedAt: new Date().toISOString(),
        finishedAt: new Date().toISOString(),
        filesNew: 1,
        filesChanged: 0,
        filesUnmodified: 5,
        bytesAdded: 128,
        bytesProcessed: 1024,
        skippedCount: 0,
      });
    });

    // Assert: UI returns to idle/succeeded state
    expect(screen.getByRole("button", { name: "今すぐバックアップ" })).toBeTruthy();
    expect(screen.getByText("バックアップ: 待機中")).toBeTruthy();
  });

  it("shows indeterminate progress and disables Run Now when an external process is actively running", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "cli-run-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "running",
        startedAt: new Date().toISOString(),
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
    ]);

    // Act
    await renderApp();

    // Assert
    const runningBtn = screen.getByRole("button", { name: /バックアップ中…/ });
    expect(runningBtn.hasAttribute("disabled")).toBe(true);
    expect(screen.getByText("バックグラウンドで実行中…")).toBeTruthy();
    expect(screen.getByText("外部プロセスのためキャンセル不可")).toBeTruthy();
    expect(screen.getByText("バックアップ実行中: 仕事用")).toBeTruthy();
  });

  it("does not disable Run Now for stale orphaned running history records and renders them as Interrupted in Diagnostics", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "orphan-run-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "running",
        startedAt: "2025-01-01T00:00:00.000Z",
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
    ]);

    // Act
    await renderApp();

    // Assert: Home button stays enabled and footer is idle
    const runBtn = screen.getByRole("button", { name: "今すぐバックアップ" });
    expect(runBtn.hasAttribute("disabled")).toBe(false);
    expect(screen.getByText("バックアップ: 待機中")).toBeTruthy();

    // Act: open Diagnostics tab
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));

    // Assert: orphaned running record is shown as 中断 (Interrupted), not 実行中
    expect(screen.getAllByText("中断").length).toBeGreaterThan(0);
  });

  it("renders determinate progress and non-cancelable notice when an external process reports Progress with external=true", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listActiveProgress").mockResolvedValue([
      {
        runId: "ext-prog-1",
        profileId: "work",
        targetId: "local",
        percent: 48,
        bytesDone: 480,
        bytesTotal: 1000,
        currentFile: "archive.tar",
        speedBps: 2048,
        external: true,
      },
    ]);

    // Act
    await renderApp();

    // Assert
    const runningBtn = screen.getByRole("button", { name: /バックアップ中…/ });
    expect(runningBtn.hasAttribute("disabled")).toBe(true);
    expect(screen.getByText(/archive\.tar/)).toBeTruthy();
    expect(screen.getByText("バックアップ実行中: 仕事用 (48%)")).toBeTruthy();
    expect(screen.getByText("外部プロセスのためキャンセル不可")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "中止" })).toBeNull();
  });
});

describe("Diagnostics sub-tabs & RunHistoryPanel resizable table", () => {
  it("shows Run History sub-tab by default and switches to Environment & Diagnostics sub-tab", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));

    // Assert: Run History sub-tab is active by default
    const historyTab = screen.getByRole("tab", { name: /実行履歴/ });
    const envTab = screen.getByRole("tab", { name: /動作環境・診断/ });
    expect(historyTab.getAttribute("aria-selected")).toBe("true");
    expect(envTab.getAttribute("aria-selected")).toBe("false");
    expect(
      screen.getByRole("separator", { name: "実行履歴一覧と詳細ペインのサイズ変更" }),
    ).toBeTruthy();

    // Act: switch to Environment & Diagnostics sub-tab
    fireEvent.click(envTab);

    // Assert
    expect(envTab.getAttribute("aria-selected")).toBe("true");
    expect(screen.getByText("動作環境の確認")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "不具合報告用データを保存" })).toBeTruthy();
  });

  it("renders sticky 6-column headers, filters via column header popovers, and resets filters", async () => {
    // Arrange
    const work = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const photos = createDefaultProfile("photos", "写真", ["~/Pictures"], "~/Backups/photos");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([work, photos]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "r-ok",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "success",
        startedAt: "2026-12-06T01:00:00Z",
        finishedAt: "2026-12-06T01:01:30Z",
        filesNew: 2,
        filesChanged: 1,
        filesUnmodified: 10,
        bytesAdded: 1024,
        bytesProcessed: 2048,
        skippedCount: 0,
      },
      {
        id: "r-check-fail",
        profileId: "photos",
        targetId: "local",
        operation: "check",
        triggerSource: "manual",
        status: "failed",
        startedAt: "2026-12-06T02:00:00Z",
        finishedAt: "2026-12-06T02:02:00Z",
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 3,
      },
    ]);
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));

    // Assert: all 6 sticky column headers are visible
    const stickyHeader = document.querySelector(".virtual-list-sticky-header");
    expect(stickyHeader).not.toBeNull();
    expect(stickyHeader?.textContent).toContain("開始時刻");
    expect(stickyHeader?.textContent).toContain("終了時刻");
    expect(stickyHeader?.textContent).toContain("設定・保存先");
    expect(stickyHeader?.textContent).toContain("作業");
    expect(stickyHeader?.textContent).toContain("結果");
    expect(stickyHeader?.textContent).toContain("スキップ");
    expect(screen.getByTestId("history-count").textContent).toBe("2 / 2 件");

    // Act: filter by profile via column header popover
    fireEvent.click(screen.getByRole("button", { name: "設定・保存先" }));
    fireEvent.click(screen.getByRole("radio", { name: "写真" }));

    // Assert
    expect(screen.getByTestId("history-count").textContent).toBe("1 / 2 件");
    expect(screen.getByRole("button", { name: "設定・保存先: 写真" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /仕事用/ })).toBeNull();

    // Act: filter by operation via column header popover (results in 0 matches)
    fireEvent.click(screen.getByRole("button", { name: "作業" }));
    fireEvent.click(screen.getByRole("radio", { name: "バックアップ" }));

    // Assert
    expect(screen.getByTestId("history-count").textContent).toBe("0 / 2 件");
    expect(screen.getByText("条件に一致する履歴がありません")).toBeTruthy();

    // Act: reset filters
    const resetButtons = screen.getAllByRole("button", { name: "絞り込みを解除" });
    const firstReset = resetButtons[0];
    if (!firstReset) {
      throw new Error("Expected reset filters button");
    }
    fireEvent.click(firstReset);

    // Assert
    expect(screen.getByTestId("history-count").textContent).toBe("2 / 2 件");
    expect(screen.queryByRole("button", { name: "絞り込みを解除" })).toBeNull();
  });

  it("displays finishedAt in list and persistent resizable detail pane for completed, running, and missing finishedAt runs", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const nowIso = new Date().toISOString();
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "r-done",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "manual",
        status: "success",
        startedAt: "2026-12-06T03:00:00Z",
        finishedAt: "2026-12-06T03:01:12Z",
        filesNew: 4,
        filesChanged: 1,
        filesUnmodified: 20,
        bytesAdded: 1024,
        bytesProcessed: 8192,
        skippedCount: 0,
      },
      {
        id: "r-running",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "running",
        startedAt: nowIso,
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
      {
        id: "r-no-finish",
        profileId: "work",
        targetId: "local",
        operation: "prune",
        triggerSource: "manual",
        status: "failed",
        startedAt: "2026-12-05T03:00:00Z",
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 2,
      },
    ]);
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));

    // Assert: persistent detail pane shows empty prompt and resize handle exists before any selection
    expect(
      screen.getByRole("separator", { name: "実行履歴一覧と詳細ペインのサイズ変更" }),
    ).toBeTruthy();
    expect(screen.getByTestId("history-detail-empty").textContent).toContain(
      "一覧から履歴を選択すると詳細が表示されます",
    );

    const rows = document.querySelectorAll<HTMLButtonElement>(".history-row-btn");
    expect(rows.length).toBe(3);
    // Completed run shows formatted finishedAt, running shows 実行中…, missing finishedAt shows —
    expect(rows[1]?.textContent).toContain("実行中…");
    expect(rows[2]?.textContent).toContain("—");

    // Act: click completed run row
    if (!rows[0]) {
      throw new Error("Expected completed row");
    }
    fireEvent.click(rows[0]);

    // Assert: detail pane shows start, finish, and duration
    const detailPane = document.querySelector(".history-detail-pane");
    expect(detailPane?.textContent).toContain("開始時刻");
    expect(detailPane?.textContent).toContain("終了時刻");
    expect(detailPane?.textContent).toContain("1分12秒");

    // Act: switch to running row
    if (!rows[1]) {
      throw new Error("Expected running row");
    }
    fireEvent.click(rows[1]);
    expect(detailPane?.textContent).toContain("実行中…");

    // Act: click selected row again to deselect back to empty state
    fireEvent.click(rows[1]);
    expect(screen.getByTestId("history-detail-empty")).toBeTruthy();
  });

  it("distinguishes active running from stale_running (interrupted) in the Result column filter", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const nowIso = new Date().toISOString();
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "r-live-running",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "running",
        startedAt: nowIso,
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
      {
        id: "r-stale-orphan",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "running",
        startedAt: "2025-01-01T00:00:00.000Z",
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
    ]);
    await renderApp();

    // Act: open Diagnostics -> Run History and filter Result = 実行中
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));
    expect(screen.getByTestId("history-count").textContent).toBe("2 / 2 件");

    fireEvent.click(screen.getByRole("button", { name: "結果" }));
    fireEvent.click(screen.getByRole("radio", { name: "実行中" }));

    // Assert: only active running record is shown (stale_running is excluded)
    expect(screen.getByTestId("history-count").textContent).toBe("1 / 2 件");
    const runningRows = document.querySelectorAll<HTMLButtonElement>(".history-row-btn");
    expect(runningRows.length).toBe(1);
    expect(runningRows[0]?.textContent).toContain("実行中…");
    expect(runningRows[0]?.textContent).not.toContain("中断");

    // Act: switch Result filter to 中断 (stale_running)
    fireEvent.click(screen.getByRole("button", { name: "結果: 実行中" }));
    fireEvent.click(screen.getByRole("radio", { name: "中断" }));

    // Assert: only stale_running record is shown
    expect(screen.getByTestId("history-count").textContent).toBe("1 / 2 件");
    const staleRows = document.querySelectorAll<HTMLButtonElement>(".history-row-btn");
    expect(staleRows.length).toBe(1);
    expect(staleRows[0]?.textContent).toContain("中断");
  });

  it("supports row checkboxes, header select-all/indeterminate, disabled running row, sticky bottom footer, and deleteRuns confirmation", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const nowIso = new Date().toISOString();
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "r-del-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "manual",
        status: "success",
        startedAt: "2026-12-06T01:00:00Z",
        finishedAt: "2026-12-06T01:01:00Z",
        filesNew: 1,
        filesChanged: 0,
        filesUnmodified: 10,
        bytesAdded: 128,
        bytesProcessed: 1024,
        skippedCount: 0,
      },
      {
        id: "r-del-2",
        profileId: "work",
        targetId: "local",
        operation: "check",
        triggerSource: "schedule",
        status: "failed",
        startedAt: "2026-12-05T01:00:00Z",
        finishedAt: "2026-12-05T01:02:00Z",
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 1,
      },
      {
        id: "r-active-now",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "running",
        startedAt: nowIso,
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
    ]);
    const deleteSpy = vi.spyOn(kuraApi.backup, "deleteRuns").mockResolvedValue(2);
    await renderApp();

    // Act: open Diagnostics -> Run History
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));

    // Assert: footer hidden initially, running row checkbox is disabled
    expect(screen.queryByTestId("history-selection-footer")).toBeNull();
    const checkboxes = screen.getAllByRole("checkbox");
    const selectAllCb = checkboxes[0];
    const row1Cb = checkboxes[1];
    const row2Cb = checkboxes[2];
    const runningCb = checkboxes[3];
    if (!selectAllCb || !row1Cb || !row2Cb || !runningCb) {
      throw new Error("Expected header + 3 row checkboxes");
    }
    expect(runningCb.getAttribute("aria-disabled")).toBe("true");

    // Act: check first row -> footer appears, header becomes indeterminate, detail stays empty
    fireEvent.click(row1Cb);
    expect(screen.getByTestId("history-selection-footer")).toBeTruthy();
    expect(screen.getByTestId("history-selection-count").textContent).toBe("1 件選択中");
    expect(selectAllCb.getAttribute("aria-checked")).toBe("mixed");
    expect(screen.getByTestId("history-detail-empty")).toBeTruthy();

    // Act: uncheck first row -> footer disappears
    fireEvent.click(row1Cb);
    expect(screen.queryByTestId("history-selection-footer")).toBeNull();

    // Act: click header select-all -> selects both deletable rows (not running)
    fireEvent.click(selectAllCb);
    expect(screen.getByTestId("history-selection-count").textContent).toBe("2 件選択中");
    expect(selectAllCb.getAttribute("aria-checked")).toBe("true");

    // Act: select first row in detail pane, then delete selected runs via confirmation dialog
    const rows = document.querySelectorAll<HTMLButtonElement>(".history-row-btn");
    if (!rows[0]) {
      throw new Error("Expected first row button");
    }
    fireEvent.click(rows[0]);
    expect(screen.queryByTestId("history-detail-empty")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "実行履歴を削除" }));
    expect(screen.getByText("実行履歴を削除しますか？")).toBeTruthy();
    const confirmBtns = screen.getAllByRole("button", { name: "実行履歴を削除" });
    const dialogConfirmBtn = confirmBtns.at(-1);
    if (!dialogConfirmBtn) {
      throw new Error("Expected confirm delete button");
    }
    await act(async () => {
      fireEvent.click(dialogConfirmBtn);
    });

    // Assert: API called with the 2 deletable IDs, list updated, selection & detail cleared
    expect(deleteSpy).toHaveBeenCalledWith(["r-del-1", "r-del-2"]);
    expect(screen.getByTestId("history-count").textContent).toBe("1 / 1 件");
    expect(screen.queryByTestId("history-selection-footer")).toBeNull();
    expect(screen.getByTestId("history-detail-empty")).toBeTruthy();
  });

  it("filters runs by startedAt and finishedAt date ranges via Calendar mode=range popovers and clears cleanly", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    const day1Start = new Date(2026, 11, 2, 10, 0, 0).toISOString();
    const day1End = new Date(2026, 11, 2, 10, 5, 0).toISOString();
    const day2Start = new Date(2026, 11, 5, 14, 0, 0).toISOString();
    const day2End = new Date(2026, 11, 5, 14, 10, 0).toISOString();
    const day3Start = new Date(2026, 11, 10, 9, 0, 0).toISOString();
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "r-dec10-nofinish",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "manual",
        status: "failed",
        startedAt: day3Start,
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
      {
        id: "r-dec05",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "success",
        startedAt: day2Start,
        finishedAt: day2End,
        filesNew: 1,
        filesChanged: 0,
        filesUnmodified: 5,
        bytesAdded: 100,
        bytesProcessed: 500,
        skippedCount: 0,
      },
      {
        id: "r-dec02",
        profileId: "work",
        targetId: "local",
        operation: "check",
        triggerSource: "schedule",
        status: "success",
        startedAt: day1Start,
        finishedAt: day1End,
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
    ]);
    await renderApp();

    // Act: open Diagnostics -> click 開始時刻 column header to open Calendar popover
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));
    expect(screen.getByTestId("history-count").textContent).toBe("3 / 3 件");

    fireEvent.click(screen.getByRole("button", { name: "開始時刻" }));
    const calGrids = screen.getAllByRole("grid");
    expect(calGrids).toHaveLength(2);
    const captions = Array.from(document.querySelectorAll(".history-calendar-caption")).map((el) =>
      el.textContent?.trim(),
    );
    expect(captions).toEqual(["2026年11月", "2026年12月"]);
    const prevBtn = screen.getByRole("button", { name: "前の月" });
    const nextBtn = screen.getByRole("button", { name: "次の月" });
    expect(prevBtn.querySelector("svg")).not.toBeNull();
    expect(nextBtn.querySelector("svg")).not.toBeNull();
    expect(prevBtn.textContent?.trim()).toBe("");
    expect(nextBtn.textContent?.trim()).toBe("");

    // Act: pick range Dec 2 -> Dec 5
    const dec2Cell = document.querySelector<HTMLElement>(
      '[data-slot="calendar-day"][data-value="2026-12-02"]:not([data-outside])',
    );
    const dec5Cell = document.querySelector<HTMLElement>(
      '[data-slot="calendar-day"][data-value="2026-12-05"]:not([data-outside])',
    );
    if (!dec2Cell || !dec5Cell) {
      throw new Error("Expected calendar day cells for 2026-12-02 and 2026-12-05");
    }
    expect(dec2Cell.textContent?.trim()).toBe("2");
    expect(dec5Cell.textContent?.trim()).toBe("5");
    fireEvent.click(dec2Cell);
    // Single-day selection immediately filters to Dec 2 only
    expect(screen.getByTestId("history-count").textContent).toBe("1 / 3 件");

    fireEvent.click(dec5Cell);
    // Range Dec 2 - Dec 5 matches 2 runs (excludes Dec 10)
    expect(screen.getByTestId("history-count").textContent).toBe("2 / 3 件");
    expect(screen.getByTestId("date-range-summary").textContent).toBe("2026-12-02 – 2026-12-05");

    // Act: clear via popover Clear button
    fireEvent.click(screen.getByRole("button", { name: "クリア" }));
    expect(screen.getByTestId("history-count").textContent).toBe("3 / 3 件");

    // Act: filter by 終了時刻 (Dec 5 only -> excludes r-dec10-nofinish and r-dec02)
    fireEvent.click(screen.getByRole("button", { name: "終了時刻" }));
    const endDec5Cell = document.querySelector<HTMLElement>(
      '[data-slot="calendar-day"][data-value="2026-12-05"]:not([data-outside])',
    );
    if (!endDec5Cell) {
      throw new Error("Expected calendar day cell for 2026-12-05 in finishedAt popover");
    }
    fireEvent.click(endDec5Cell);
    expect(screen.getByTestId("history-count").textContent).toBe("1 / 3 件");

    // Act: reset all filters via header reset button
    fireEvent.click(screen.getByRole("button", { name: "絞り込みを解除" }));
    expect(screen.getByTestId("history-count").textContent).toBe("3 / 3 件");
  });

  it("immediately removes deleted stale_running records from the list", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "r-stale-del-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "running",
        startedAt: "2025-01-01T00:00:00.000Z",
        filesNew: 0,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 0,
        bytesProcessed: 0,
        skippedCount: 0,
      },
    ]);
    const deleteSpy = vi.spyOn(kuraApi.backup, "deleteRuns").mockResolvedValue(1);
    await renderApp();

    // Act: open Diagnostics -> check stale_running row -> delete
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));
    expect(screen.getByTestId("history-count").textContent).toBe("1 / 1 件");
    const checkboxes = screen.getAllByRole("checkbox");
    const rowCb = checkboxes[1];
    if (!rowCb) {
      throw new Error("Expected stale_running row checkbox");
    }
    expect(rowCb.getAttribute("aria-disabled")).not.toBe("true");
    fireEvent.click(rowCb);
    fireEvent.click(screen.getByRole("button", { name: "実行履歴を削除" }));
    const confirmBtn = screen.getAllByRole("button", { name: "実行履歴を削除" }).at(-1);
    if (!confirmBtn) {
      throw new Error("Expected confirm delete button");
    }
    await act(async () => {
      fireEvent.click(confirmBtn);
    });

    // Assert: stale_running record is immediately removed from store and UI
    expect(deleteSpy).toHaveBeenCalledWith(["r-stale-del-1"]);
    expect(screen.getByTestId("history-count").textContent).toBe("0 / 0 件");
  });

  it("resets Calendar internal anchor on Clear so selecting another day does not form a range with the cleared day", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "r-d2",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "success",
        startedAt: new Date(2026, 11, 2, 10, 0, 0).toISOString(),
        finishedAt: new Date(2026, 11, 2, 10, 5, 0).toISOString(),
        filesNew: 1,
        filesChanged: 0,
        filesUnmodified: 1,
        bytesAdded: 10,
        bytesProcessed: 20,
        skippedCount: 0,
      },
      {
        id: "r-d5",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "schedule",
        status: "success",
        startedAt: new Date(2026, 11, 5, 10, 0, 0).toISOString(),
        finishedAt: new Date(2026, 11, 5, 10, 5, 0).toISOString(),
        filesNew: 1,
        filesChanged: 0,
        filesUnmodified: 1,
        bytesAdded: 10,
        bytesProcessed: 20,
        skippedCount: 0,
      },
    ]);
    await renderApp();

    // Act: open startedAt popover -> pick Dec 2 -> click Clear -> pick Dec 5
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));
    fireEvent.click(screen.getByRole("button", { name: "開始時刻" }));
    const dec2 = document.querySelector<HTMLElement>(
      '[data-slot="calendar-day"][data-value="2026-12-02"]:not([data-outside])',
    );
    if (!dec2) {
      throw new Error("Expected Dec 2 day cell");
    }
    fireEvent.click(dec2);
    expect(screen.getByTestId("date-range-summary").textContent).toBe("2026-12-02");

    fireEvent.click(screen.getByRole("button", { name: "クリア" }));
    expect(screen.getByTestId("history-count").textContent).toBe("2 / 2 件");

    const dec5 = document.querySelector<HTMLElement>(
      '[data-slot="calendar-day"][data-value="2026-12-05"]:not([data-outside])',
    );
    if (!dec5) {
      throw new Error("Expected Dec 5 day cell");
    }
    fireEvent.click(dec5);

    // Assert: Dec 5 is a fresh single-day selection, NOT 2026-12-02 – 2026-12-05
    expect(screen.getByTestId("date-range-summary").textContent).toBe("2026-12-05");
    expect(screen.getByTestId("history-count").textContent).toBe("1 / 2 件");
  });

  it("scrolls the checked bottom row into view when the selection footer first appears", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "r-bottom-1",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "manual",
        status: "success",
        startedAt: "2026-12-06T01:00:00Z",
        finishedAt: "2026-12-06T01:01:00Z",
        filesNew: 1,
        filesChanged: 0,
        filesUnmodified: 1,
        bytesAdded: 10,
        bytesProcessed: 20,
        skippedCount: 0,
      },
    ]);
    const rafCallbacks: Array<FrameRequestCallback> = [];
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
      rafCallbacks.push(cb);
      return rafCallbacks.length;
    });
    try {
      await renderApp();
      fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));

      const listEl = document.querySelector<HTMLElement>('.history-list-pane [role="list"]');
      const rowEl = document.querySelector<HTMLElement>('[data-run-id="r-bottom-1"]');
      if (!listEl || !rowEl) {
        throw new Error("Expected list and row elements");
      }
      vi.spyOn(listEl, "getBoundingClientRect").mockReturnValue({
        top: 0,
        left: 0,
        right: 600,
        bottom: 200,
        width: 600,
        height: 200,
        x: 0,
        y: 0,
        toJSON: () => ({}),
      });
      vi.spyOn(rowEl, "getBoundingClientRect").mockReturnValue({
        top: 185,
        left: 0,
        right: 600,
        bottom: 225,
        width: 600,
        height: 40,
        x: 0,
        y: 185,
        toJSON: () => ({}),
      });

      // Act: check the bottom row (0 -> 1 reveals footer and schedules scroll correction)
      const rowCb = screen.getAllByRole("checkbox")[1];
      if (!rowCb) {
        throw new Error("Expected row checkbox");
      }
      fireEvent.click(rowCb);
      for (const cb of rafCallbacks) {
        cb(16);
      }

      // Assert: listEl.scrollTop increased by the hidden overflow (225 - 200 = 25)
      expect(listEl.scrollTop).toBe(25);
    } finally {
      rafSpy.mockRestore();
    }
  });

  it("opens disaster-recovery pull dialog on Restore tab and calls pullFromMirror", async () => {
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    const pullSpy = vi
      .spyOn(kuraApi.restore, "pullFromMirror")
      .mockResolvedValue({ filesTransferred: 5, bytesTransferred: 2048 });

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /復元・比較/ }));
    fireEvent.click(screen.getByRole("button", { name: "Google ドライブから取得" }));

    const destInput = screen.getByLabelText<HTMLInputElement>("保存先ローカルフォルダー");
    expect(destInput.value).toBe("~/Backups/work");

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "取得を開始" }));
    });

    expect(pullSpy).toHaveBeenCalledWith("work", "gdrive", "~/Backups/work");
  });

  it("displays estimated upload size on Home Google Drive row based on local increments since last sync", async () => {
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const gdrive = prof.targets.find((t) => t.type === "gdrive");
    if (gdrive) {
      gdrive.enabled = true;
    }
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "local-after",
        profileId: "work",
        targetId: "local",
        operation: "backup",
        triggerSource: "manual",
        status: "success",
        startedAt: "2026-12-09T03:00:00.000Z",
        finishedAt: "2026-12-09T03:02:00.000Z",
        filesNew: 3,
        filesChanged: 1,
        filesUnmodified: 10,
        bytesAdded: 15 * 1024 * 1024,
        bytesProcessed: 50 * 1024 * 1024,
        skippedCount: 0,
      },
      {
        id: "sync-prev",
        profileId: "work",
        targetId: "gdrive",
        operation: "sync",
        triggerSource: "manual",
        status: "success",
        startedAt: "2026-12-09T02:00:00.000Z",
        finishedAt: "2026-12-09T02:05:00.000Z",
        filesNew: 5,
        filesChanged: 0,
        filesUnmodified: 0,
        bytesAdded: 40 * 1024 * 1024,
        bytesProcessed: 40 * 1024 * 1024,
        skippedCount: 0,
      },
    ]);

    await renderApp();

    const estimateEl = screen.getByText(/予定データ量:\s*約\s*15\.0 MiB/);
    expect(estimateEl).toBeTruthy();
    expect(estimateEl.getAttribute("title")).toContain("前回の同期以降のローカルバックアップ増分");
  });

  it("shows incremental-only bytes for Google Drive runs, lists all operations in filter, disables resize handle while date popover is open, and shows red env warning badges", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const baseTarget = prof.targets[0];
    prof.targets.push({
      ...baseTarget,
      id: "gdrive",
      type: "gdrive",
      primary: false,
      mode: "read_write",
      enabled: true,
      options: { remote: "gdrive", path: "kura-backup" },
    });
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.system, "healthCheck").mockResolvedValue({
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
        goVersion: "go1.23.0",
        pqTlsReady: false,
        configPath: "/home/user/.config/rclone/rclone.conf",
      },
      fuse: { supported: true, available: true, binary: "fusermount3" },
      schedulerOk: true,
      checkedAt: "2026-04-12T00:00:00Z",
    });
    vi.spyOn(kuraApi.backup, "listRuns").mockResolvedValue([
      {
        id: "run-gd",
        profileId: "work",
        targetId: "gdrive",
        operation: "sync",
        triggerSource: "manual",
        status: "success",
        startedAt: "2026-12-10T02:00:00Z",
        finishedAt: "2026-12-10T02:01:00Z",
        filesNew: 3,
        filesChanged: 1,
        filesUnmodified: 10,
        bytesAdded: 5 * 1024 * 1024,
        bytesProcessed: 5 * 1024 * 1024,
        skippedCount: 0,
      },
    ]);
    await renderApp();

    // Assert: red badge count on 履歴・診断 includes env warnings (pqTlsReady: false => 1)
    const diagTab = screen.getByRole("tab", { name: /履歴・診断/ });
    const diagBadge = diagTab.querySelector(".badge.err");
    expect(diagBadge?.textContent).toBe("1");

    // Act: open 履歴・診断
    fireEvent.click(diagTab);

    // Assert: 動作環境・診断 subtab has red warning count badge
    const envTab = screen.getByRole("tab", { name: /動作環境・診断/ });
    const envBadge = envTab.querySelector(".badge.err");
    expect(envBadge?.textContent).toBe("1");

    // Assert: operation filter lists all 7 valid operations including 同期 and ロック解除
    fireEvent.click(screen.getByRole("button", { name: "作業" }));
    const opRadios = screen.getAllByRole("radio").map((el) => el.textContent?.trim());
    expect(opRadios).toContain("同期");
    expect(opRadios).toContain("バックアップ");
    expect(opRadios).toContain("クラウド取得");
    expect(opRadios).toContain("古い履歴の整理");
    expect(opRadios).toContain("整合性チェック");
    expect(opRadios).toContain("復元");
    expect(opRadios).toContain("ロック解除");
    fireEvent.click(screen.getByRole("radio", { name: "すべて" }));

    // Assert: opening date popover disables the background ResizableHandle
    const resizeHandle = document.querySelector(".history-resize-handle");
    expect(resizeHandle?.hasAttribute("data-disabled")).toBe(false);
    fireEvent.click(screen.getByRole("button", { name: "開始時刻" }));
    expect(resizeHandle?.hasAttribute("data-disabled")).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "開始時刻" }));
    expect(resizeHandle?.hasAttribute("data-disabled")).toBe(false);

    // Assert: Google Drive run detail shows only 増分 (no 合計) and retains file breakdown
    const rowBtn = screen.getByRole("button", { name: /仕事用 \/ Google ドライブ/ });
    fireEvent.click(rowBtn);
    expect(screen.getByText("増分 5.0 MiB")).toBeTruthy();
    expect(screen.queryByText(/合計/)).toBeNull();
    expect(screen.getByText("新規 3 / 変更 1 / 未変更 10")).toBeTruthy();
  });
});

describe("Profiles & Destination editing", () => {
  it("keeps incremental fireEvent.input edits on local destination fields through App memo state", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    const editButtons = screen.getAllByRole("button", { name: /詳細設定を編集/ });
    fireEvent.click(editButtons[0]);

    const repoInput = screen.getByLabelText<HTMLInputElement>("保存先フォルダーパス");
    fireEvent.click(screen.getByRole("button", { name: /高度な設定/ }));
    const mountInput = screen.getByLabelText<HTMLInputElement>("接続確認パス（任意）");
    const repoWrites = spyValueWrites(repoInput);
    const mountWrites = spyValueWrites(mountInput);

    for (const next of ["~/Backups/work-1", "~/Backups/work-12", "~/Backups/work-123"]) {
      const prev = repoInput.value;
      repoWrites.length = 0;
      rawFireEvent.input(repoInput, { target: { value: next } });
      await Promise.resolve();
      expect(repoWrites).not.toContain(prev);
      expect(repoInput.value).toBe(next);
      flush();
    }

    for (const next of ["/mnt/a", "/mnt/ab", "/mnt/abc"]) {
      const prev = mountInput.value;
      mountWrites.length = 0;
      rawFireEvent.input(mountInput, { target: { value: next } });
      await Promise.resolve();
      expect(mountWrites).not.toContain(prev);
      expect(mountInput.value).toBe(next);
      flush();
    }

    // Assert
    expect(repoInput.value).toBe("~/Backups/work-123");
    expect(mountInput.value).toBe("/mnt/abc");
  });

  it("keeps incremental fireEvent.input edits on gdrive destination fields through App memo state", async () => {
    // Arrange
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    const gdriveTarget = prof.targets.find((t) => t.type === "gdrive");
    if (gdriveTarget) {
      gdriveTarget.enabled = true;
      gdriveTarget.options = {
        ...gdriveTarget.options,
        rclone_remote: "kura-gdrive",
        repo_subpath: "KuraBackups/work",
      };
    }
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    await renderApp();

    // Act
    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    const editButtons = screen.getAllByRole("button", { name: /詳細設定を編集/ });
    fireEvent.click(editButtons[1]);

    const subpathInput = screen.getByLabelText<HTMLInputElement>(
      "Google ドライブ上の保存先フォルダー",
    );
    const remoteInput = screen.getByLabelText<HTMLInputElement>("rclone リモート名");
    const subpathWrites = spyValueWrites(subpathInput);
    const remoteWrites = spyValueWrites(remoteInput);

    for (const next of ["KuraBackups/work-1", "KuraBackups/work-12", "KuraBackups/work-123"]) {
      const prev = subpathInput.value;
      subpathWrites.length = 0;
      rawFireEvent.input(subpathInput, { target: { value: next } });
      await Promise.resolve();
      expect(subpathWrites).not.toContain(prev);
      expect(subpathInput.value).toBe(next);
      flush();
    }

    for (const next of ["kura-gdrive-1", "kura-gdrive-12", "kura-gdrive-123"]) {
      const prev = remoteInput.value;
      remoteWrites.length = 0;
      rawFireEvent.input(remoteInput, { target: { value: next } });
      await Promise.resolve();
      expect(remoteWrites).not.toContain(prev);
      expect(remoteInput.value).toBe(next);
      flush();
    }

    // Assert
    expect(subpathInput.value).toBe("KuraBackups/work-123");
    expect(remoteInput.value).toBe("kura-gdrive-123");
  });
});
