import { createSignal } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { act, cleanup, fireEvent, render, screen } from "../testUtils";
import type { NotificationItem } from "../types/kura";
import { NotificationCenterButton } from "./NotificationCenter";
import { RunDetailLog } from "./RunDetailLog";

afterEach(() => {
  vi.restoreAllMocks();
  cleanup();
});

const SAMPLE_JSONL = [
  JSON.stringify({
    time: "2026-12-10T03:04:05.120Z",
    level: "info",
    source: "kura",
    msg: "backup started",
    event: "run.start",
    attrs: { files: 10 },
  }),
  JSON.stringify({
    time: "2026-12-10T03:04:06Z",
    level: "warn",
    source: "restic",
    msg: "retrying chunk",
  }),
  JSON.stringify({
    time: "2026-12-10T03:04:07Z",
    level: "error",
    source: "restic",
    msg: "disk full on /mnt/backup",
    error_code: "error.engine.failed",
  }),
].join("\n");

describe("RunDetailLog", () => {
  it("renders table view by default, switches to JSONL view via click and keyboard, and unmounts inactive panels", () => {
    // Arrange
    render(() => <RunDetailLog runId="run-1" detail={SAMPLE_JSONL} lang="ja" />);

    // Assert
    const tablist = screen.getByRole("tablist", { name: "詳細ログの表示形式" });
    expect(tablist).toBeTruthy();
    const tableTab = screen.getByRole("tab", { name: "表形式" });
    const rawTab = screen.getByRole("tab", { name: "JSONL形式" });
    expect(tableTab.getAttribute("aria-selected")).toBe("true");
    expect(rawTab.getAttribute("aria-selected")).toBe("false");
    expect(screen.getByTestId("detail-log-count").textContent).toBe("3 行");
    expect(screen.getByRole("list", { name: "詳細ログ一覧" })).toBeTruthy();
    expect(screen.queryByRole("list", { name: "JSONL形式ログ" })).toBeNull();
    expect(screen.getByText("backup started")).toBeTruthy();
    expect(screen.getByText("+2")).toBeTruthy();
    expect(screen.getAllByRole("listitem")[0].style.height).toBe("22px");

    // Act (click to JSONL)
    fireEvent.click(rawTab);

    // Assert
    expect(rawTab.getAttribute("aria-selected")).toBe("true");
    expect(tableTab.getAttribute("aria-selected")).toBe("false");
    expect(screen.getByRole("list", { name: "JSONL形式ログ" })).toBeTruthy();
    expect(screen.queryByRole("list", { name: "詳細ログ一覧" })).toBeNull();
    expect(screen.getByText(/"msg":"disk full on \/mnt\/backup"/)).toBeTruthy();

    // Act (keyboard ArrowLeft back to Table)
    rawTab.focus();
    fireEvent.keyDown(rawTab, { key: "ArrowLeft" });

    // Assert
    expect(tableTab.getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("list", { name: "詳細ログ一覧" })).toBeTruthy();
  });

  it("opens and closes the pinned row inspector with aria-controls and Escape, limits each row to 2 buttons, and resets copy/selection state on runId change", async () => {
    // Arrange
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    const [runId, setRunId] = createSignal("run-1");
    render(() => <RunDetailLog runId={runId()} detail={SAMPLE_JSONL} lang="ja" />);

    const firstRowItem = screen.getAllByRole("listitem")[0];
    expect(firstRowItem.querySelectorAll("button")).toHaveLength(2);
    const firstRowToggle = firstRowItem.querySelector("button.history-detail-log-row-main");
    expect(firstRowToggle?.getAttribute("aria-controls")).toBeNull();

    // Act (open inspector by clicking row)
    fireEvent.click(screen.getByText("backup started"));

    // Assert
    const inspector = screen.getByTestId("detail-log-inspector");
    expect(inspector.getAttribute("id")).toBe("detail-log-inspector-run-1");
    expect(inspector.getAttribute("role")).toBe("region");
    expect(inspector.getAttribute("aria-label")).toBe("ログ行 #1 の詳細");
    expect(firstRowToggle?.getAttribute("aria-expanded")).toBe("true");
    expect(firstRowToggle?.getAttribute("aria-controls")).toBe("detail-log-inspector-run-1");
    expect(inspector.textContent).toContain("2026-12-10T03:04:05.120Z");
    expect(inspector.textContent).toContain("run.start");
    expect(inspector.textContent).toContain("files");
    expect(inspector.textContent).toContain("10");

    // Act (copy full log and verify dynamic accessible name + live status)
    fireEvent.click(screen.getByRole("button", { name: "詳細ログをコピー" }));
    expect(writeText).toHaveBeenCalledWith(SAMPLE_JSONL);
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByRole("button", { name: "コピー済み" })).toBeTruthy();
    expect(screen.getByTestId("detail-log-copy-status").textContent).toBe("コピーしました");

    // Act (copy selected line from inspector)
    const inspectorCopyBtn = screen.getByRole("button", { name: "行をコピー" });
    fireEvent.click(inspectorCopyBtn);
    expect(writeText).toHaveBeenLastCalledWith(SAMPLE_JSONL.split("\n")[0]);
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByRole("button", { name: "コピー済み (#1)" })).toBeTruthy();

    // Act (change runId resets selected row and copiedAll state)
    await act(() => {
      setRunId("run-2");
    });
    expect(screen.queryByTestId("detail-log-inspector")).toBeNull();
    expect(screen.getByRole("button", { name: "詳細ログをコピー" })).toBeTruthy();
    expect(screen.getByTestId("detail-log-copy-status").textContent).toBe("");

    // Act (re-open and close via Escape key)
    fireEvent.click(screen.getByText("retrying chunk"));
    const secondInspector = screen.getByTestId("detail-log-inspector");
    expect(secondInspector.getAttribute("id")).toBe("detail-log-inspector-run-2");
    fireEvent.keyDown(secondInspector, { key: "Escape" });
    expect(screen.queryByTestId("detail-log-inspector")).toBeNull();

    // Act (re-open and close via close button)
    fireEvent.click(screen.getByText("retrying chunk"));
    expect(screen.getByTestId("detail-log-inspector")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "閉じる" }));
    expect(screen.queryByTestId("detail-log-inspector")).toBeNull();
  });

  it("ignores stale clipboard promise resolution after runId switches", async () => {
    // Arrange
    let resolveCopy!: () => void;
    const writeText = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolveCopy = resolve;
        }),
    );
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    const [runId, setRunId] = createSignal("run-a");
    render(() => <RunDetailLog runId={runId()} detail={SAMPLE_JSONL} lang="ja" />);

    // Act
    fireEvent.click(screen.getByRole("button", { name: "詳細ログをコピー" }));
    await act(() => {
      setRunId("run-b");
    });
    resolveCopy();
    await act(async () => {
      await Promise.resolve();
    });

    // Assert
    expect(screen.getByRole("button", { name: "詳細ログをコピー" })).toBeTruthy();
    expect(screen.getByTestId("detail-log-copy-status").textContent).toBe("");
  });

  it("virtualizes 10,000 log lines with formatted line count and 5-digit dynamic gutter width", () => {
    // Arrange
    const lines: Array<string> = [];
    for (let i = 0; i < 10_000; i += 1) {
      lines.push(
        JSON.stringify({
          time: "2026-12-10T00:00:00Z",
          level: "info",
          source: "kura",
          msg: `line-${i}`,
        }),
      );
    }
    const largeLog = lines.join("\n");

    // Act
    render(() => <RunDetailLog runId="run-large" detail={largeLog} lang="en" />);

    // Assert (table tab)
    expect(screen.getByTestId("detail-log-count").textContent).toBe("10,000 lines");
    const tableItems = screen.getAllByRole("listitem");
    expect(tableItems.length).toBeGreaterThan(0);
    expect(tableItems.length).toBeLessThan(50);

    // Act (switch to raw tab)
    fireEvent.click(screen.getByRole("tab", { name: "JSONL" }));

    // Assert (raw tab & 5-digit gutter width)
    const rawViewport = screen.getByTestId("detail-log-raw-viewport");
    expect(rawViewport.style.getPropertyValue("--log-gutter-width")).toBe("calc(5ch + 18px)");
    const rawItems = screen.getAllByRole("listitem");
    expect(rawItems.length).toBeGreaterThan(0);
    expect(rawItems.length).toBeLessThan(50);
  });

  it("renders Chinese inspector aria-labels without duplicate ordinal prefix", () => {
    // Arrange & Act (zh-CN)
    const { unmount } = render(() => (
      <RunDetailLog runId="run-cn" detail={SAMPLE_JSONL} lang="zh-CN" />
    ));
    fireEvent.click(screen.getByText("backup started"));

    // Assert (zh-CN)
    expect(screen.getByTestId("detail-log-inspector").getAttribute("aria-label")).toBe(
      "日志第 1 行详情",
    );
    unmount();

    // Arrange & Act (zh-TW)
    render(() => <RunDetailLog runId="run-tw" detail={SAMPLE_JSONL} lang="zh-TW" />);
    fireEvent.click(screen.getByText("backup started"));

    // Assert (zh-TW)
    expect(screen.getByTestId("detail-log-inspector").getAttribute("aria-label")).toBe(
      "紀錄第 1 行詳細資訊",
    );
  });

  it("renders malformed JSON and plain-text lines with PLAIN badge fallback", () => {
    // Arrange
    const plainLog = "{invalid json\ndisk full on /mnt/backup";

    // Act
    render(() => <RunDetailLog runId="run-plain" detail={plainLog} lang="ja" />);

    // Assert
    expect(screen.getAllByText("テキスト")).toHaveLength(2);
    expect(screen.getByText("{invalid json")).toBeTruthy();
    expect(screen.getByText("disk full on /mnt/backup")).toBeTruthy();
  });

  it("renders compact mode with streamlined columns and inspector details", () => {
    // Arrange & Act
    const { container } = render(() => (
      <RunDetailLog runId="run-compact" detail={SAMPLE_JSONL} lang="ja" variant="compact" />
    ));

    // Assert
    expect(container.querySelector(".history-detail-log-compact")).not.toBeNull();
    expect(container.querySelector(".history-detail-log-cell-time")).toBeNull();
    expect(container.querySelector(".history-detail-log-cell-source")).toBeNull();
    expect(screen.getByRole("button", { name: "コピー" })).toBeTruthy();
    expect(screen.getAllByRole("listitem")[0].style.height).toBe("20px");

    // Act (row click reveals full time, source, and extra fields in inspector)
    fireEvent.click(screen.getByText("backup started"));

    // Assert
    const inspector = screen.getByTestId("detail-log-inspector");
    expect(inspector.textContent).toContain("kura");
    expect(inspector.textContent).toContain("2026-12-10T03:04:05.120Z");
    expect(inspector.textContent).toContain("run.start");
  });

  it("supports tabbed log view, copy, and Escape non-propagation inside NotificationCenter popover", async () => {
    // Arrange
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    const notifications: ReadonlyArray<NotificationItem> = [
      {
        id: "n-1",
        severity: "warning",
        title: "仕事用ドキュメント (Google ドライブ) : 警告",
        description: "ロック開始から 4 分しか経過していません。",
        detail: SAMPLE_JSONL,
        createdAt: "2026-12-11T15:09:00+09:00",
        read: false,
      },
    ];
    render(() => <NotificationCenterButton lang="ja" notifications={notifications} />);

    // Act (open popover and expand detail)
    fireEvent.click(screen.getByTestId("notification-center-trigger"));
    fireEvent.click(screen.getByRole("button", { name: "詳細" }));

    // Assert (table tab active by default)
    expect(screen.getByTestId("notification-center-popover")).toBeTruthy();
    expect(screen.getByRole("tab", { name: "表形式" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByText("backup started")).toBeTruthy();

    // Act (open inspector and press Escape; popover must stay open)
    fireEvent.click(screen.getByText("backup started"));
    const inspector = screen.getByTestId("detail-log-inspector");
    expect(inspector).toBeTruthy();
    fireEvent.keyDown(inspector, { key: "Escape" });

    // Assert (inspector closed, popover still open)
    expect(screen.queryByTestId("detail-log-inspector")).toBeNull();
    expect(screen.getByTestId("notification-center-popover")).toBeTruthy();

    // Act (switch to JSONL tab and copy full log)
    fireEvent.click(screen.getByRole("tab", { name: "JSONL形式" }));
    expect(screen.getByRole("list", { name: "JSONL形式ログ" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "コピー" }));
    await act(async () => {
      await Promise.resolve();
    });

    // Assert
    expect(writeText).toHaveBeenCalledWith(SAMPLE_JSONL);
    expect(screen.getByRole("button", { name: "コピー済み" })).toBeTruthy();
  });
});
