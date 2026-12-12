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
  it("renders text view by default as the leftmost tab, switches to table and JSONL views via click and keyboard, and unmounts inactive panels", () => {
    // Arrange
    render(() => <RunDetailLog runId="run-1" detail={SAMPLE_JSONL} lang="ja" />);

    // Assert
    const tablist = screen.getByRole("tablist", { name: "詳細ログの表示形式" });
    expect(tablist).toBeTruthy();
    const tabs = screen.getAllByRole("tab");
    expect(tabs.map((tab) => tab.textContent)).toEqual(["テキスト", "表", "JSONL"]);
    const textTab = screen.getByRole("tab", { name: "テキスト" });
    const tableTab = screen.getByRole("tab", { name: "表" });
    const rawTab = screen.getByRole("tab", { name: "JSONL" });
    expect(textTab.getAttribute("aria-selected")).toBe("true");
    expect(tableTab.getAttribute("aria-selected")).toBe("false");
    expect(rawTab.getAttribute("aria-selected")).toBe("false");
    expect(screen.getByTestId("detail-log-count").textContent).toBe("3 行");
    expect(screen.getByRole("list", { name: "テキストログ" })).toBeTruthy();
    expect(screen.queryByRole("list", { name: "詳細ログ一覧" })).toBeNull();
    expect(screen.queryByRole("list", { name: "JSONLログ" })).toBeNull();
    expect(screen.getByRole("list", { name: "テキストログ" }).textContent).toContain(
      "backup started",
    );

    // Act (click to Table)
    fireEvent.click(tableTab);

    // Assert
    expect(tableTab.getAttribute("aria-selected")).toBe("true");
    expect(textTab.getAttribute("aria-selected")).toBe("false");
    expect(screen.getByRole("list", { name: "詳細ログ一覧" })).toBeTruthy();
    expect(screen.queryByRole("list", { name: "テキストログ" })).toBeNull();
    expect(screen.getByText("backup started")).toBeTruthy();
    expect(screen.getByText("+2")).toBeTruthy();
    expect(screen.getAllByRole("listitem")[0].style.minHeight).toBe("24px");

    // Act (click to JSONL)
    fireEvent.click(rawTab);

    // Assert
    expect(rawTab.getAttribute("aria-selected")).toBe("true");
    expect(tableTab.getAttribute("aria-selected")).toBe("false");
    expect(screen.getByRole("list", { name: "JSONLログ" })).toBeTruthy();
    expect(screen.queryByRole("list", { name: "詳細ログ一覧" })).toBeNull();
    expect(screen.getByText(/"msg":"disk full on \/mnt\/backup"/)).toBeTruthy();

    // Act (keyboard ArrowLeft back to Table)
    rawTab.focus();
    fireEvent.keyDown(rawTab, { key: "ArrowLeft" });

    // Assert
    expect(tableTab.getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("list", { name: "詳細ログ一覧" })).toBeTruthy();
  });

  it("expands and collapses inline row details with aria-controls and Escape, limits each row to 2 buttons, and resets state on runId change", async () => {
    // Arrange
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    const [runId, setRunId] = createSignal("run-1");
    const [detailText, setDetailText] = createSignal(SAMPLE_JSONL);
    render(() => <RunDetailLog runId={runId()} detail={detailText()} lang="ja" />);
    fireEvent.click(screen.getByRole("tab", { name: "表" }));

    const firstRowItem = screen.getAllByRole("listitem")[0];
    expect(firstRowItem.querySelectorAll("button")).toHaveLength(2);
    const firstRowToggle = firstRowItem.querySelector("button.history-detail-log-row-main");
    expect(firstRowToggle?.getAttribute("aria-controls")).toBeNull();

    // Act (open inline detail by clicking row)
    fireEvent.click(screen.getByText("backup started"));

    // Assert
    const detail = screen.getByTestId("detail-log-row-detail-0");
    expect(detail.getAttribute("id")).toBe("detail-log-row-run-1-0");
    expect(detail.getAttribute("role")).toBe("region");
    expect(detail.getAttribute("aria-label")).toBe("ログ行 #1 の詳細");
    expect(firstRowToggle?.getAttribute("aria-expanded")).toBe("true");
    expect(firstRowToggle?.getAttribute("aria-controls")).toBe("detail-log-row-run-1-0");
    expect(detail.textContent).toContain("2026-12-10T03:04:05.120Z");
    expect(detail.textContent).toContain("run.start");
    expect(detail.textContent).toContain("files");
    expect(detail.textContent).toContain("10");

    // Act (copy full log and verify dynamic accessible name + live status)
    fireEvent.click(screen.getByRole("button", { name: "詳細ログをコピー" }));
    expect(writeText).toHaveBeenCalledWith(SAMPLE_JSONL);
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByRole("button", { name: "コピー済み" })).toBeTruthy();
    expect(screen.getByTestId("detail-log-copy-status").textContent).toBe("コピーしました");

    // Act (copy first line via row action button)
    fireEvent.click(screen.getByRole("button", { name: "行をコピー (#1)" }));
    expect(writeText).toHaveBeenLastCalledWith(SAMPLE_JSONL.split("\n")[0]);
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByRole("button", { name: "コピー済み (#1)" })).toBeTruthy();

    // Act (polling refresh with same runId must keep expanded row open)
    await act(() => {
      setDetailText(
        `${SAMPLE_JSONL}\n${JSON.stringify({ time: "2026-12-10T03:04:08Z", level: "info", source: "kura", msg: "still running" })}`,
      );
    });
    expect(screen.getByTestId("detail-log-row-detail-0")).toBeTruthy();

    // Act (change runId resets expanded rows and copiedAll state)
    await act(() => {
      setRunId("run-2");
    });
    expect(screen.queryByTestId("detail-log-row-detail-0")).toBeNull();
    expect(screen.getByRole("button", { name: "詳細ログをコピー" })).toBeTruthy();
    expect(screen.getByTestId("detail-log-copy-status").textContent).toBe("");

    // Act (re-open and close via Escape key)
    fireEvent.click(screen.getByText("retrying chunk"));
    const secondDetail = screen.getByTestId("detail-log-row-detail-1");
    expect(secondDetail.getAttribute("id")).toBe("detail-log-row-run-2-1");
    fireEvent.keyDown(secondDetail, { key: "Escape" });
    expect(screen.queryByTestId("detail-log-row-detail-1")).toBeNull();

    // Act (re-open and close by clicking row again)
    fireEvent.click(screen.getByText("retrying chunk"));
    expect(screen.getByTestId("detail-log-row-detail-1")).toBeTruthy();
    fireEvent.click(
      screen.getAllByRole("listitem")[1].querySelector("button.history-detail-log-row-main")!,
    );
    expect(screen.queryByTestId("detail-log-row-detail-1")).toBeNull();
  });

  it("toggles all rows open and closed from the Message column header button", () => {
    // Arrange
    render(() => <RunDetailLog runId="run-all" detail={SAMPLE_JSONL} lang="ja" />);
    fireEvent.click(screen.getByRole("tab", { name: "表" }));
    const toggleAllBtn = screen.getByTestId("detail-log-toggle-all");

    // Assert (initial collapsed state)
    expect(toggleAllBtn.getAttribute("aria-expanded")).toBe("false");
    expect(toggleAllBtn.getAttribute("aria-label")).toBe("すべての行を展開");
    expect(screen.queryByTestId("detail-log-row-detail-0")).toBeNull();

    // Act (expand one row, then click toggle-all to expand remaining)
    fireEvent.click(screen.getByText("backup started"));
    expect(screen.getByTestId("detail-log-row-detail-0")).toBeTruthy();
    expect(toggleAllBtn.getAttribute("aria-expanded")).toBe("false");

    fireEvent.click(toggleAllBtn);

    // Assert (all rows expanded)
    expect(toggleAllBtn.getAttribute("aria-expanded")).toBe("true");
    expect(toggleAllBtn.getAttribute("aria-label")).toBe("すべての行を折りたたむ");
    expect(screen.getByTestId("detail-log-row-detail-0")).toBeTruthy();
    expect(screen.getByTestId("detail-log-row-detail-1")).toBeTruthy();
    expect(screen.getByTestId("detail-log-row-detail-2")).toBeTruthy();

    // Act (collapse one row individually -> toggle-all becomes collapsed state again)
    fireEvent.click(
      screen.getAllByRole("listitem")[1].querySelector("button.history-detail-log-row-main")!,
    );
    expect(screen.queryByTestId("detail-log-row-detail-1")).toBeNull();
    expect(toggleAllBtn.getAttribute("aria-expanded")).toBe("false");

    // Act (expand all again, then collapse all)
    fireEvent.click(toggleAllBtn);
    expect(screen.getByTestId("detail-log-row-detail-1")).toBeTruthy();
    expect(toggleAllBtn.getAttribute("aria-expanded")).toBe("true");

    fireEvent.click(toggleAllBtn);

    // Assert (all rows collapsed)
    expect(toggleAllBtn.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByTestId("detail-log-row-detail-0")).toBeNull();
    expect(screen.queryByTestId("detail-log-row-detail-1")).toBeNull();
    expect(screen.queryByTestId("detail-log-row-detail-2")).toBeNull();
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

  it("virtualizes 10,000 log lines including expand-all with formatted line count and 5-digit dynamic gutter width", () => {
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

    // Assert (text tab default is virtualized)
    expect(screen.getByTestId("detail-log-count").textContent).toBe("10,000 lines");
    const textItems = screen.getAllByRole("listitem");
    expect(textItems.length).toBeGreaterThan(0);
    expect(textItems.length).toBeLessThan(50);

    // Act & Assert (table tab)
    fireEvent.click(screen.getByRole("tab", { name: "Table" }));
    const tableItems = screen.getAllByRole("listitem");
    expect(tableItems.length).toBeGreaterThan(0);
    expect(tableItems.length).toBeLessThan(50);

    // Act (expand all 10,000 lines remains virtualized)
    const toggleAllBtn = screen.getByTestId("detail-log-toggle-all");
    fireEvent.click(toggleAllBtn);
    expect(toggleAllBtn.getAttribute("aria-expanded")).toBe("true");
    const expandedItems = screen.getAllByRole("listitem");
    expect(expandedItems.length).toBeGreaterThan(0);
    expect(expandedItems.length).toBeLessThan(50);
    expect(screen.getByTestId("detail-log-row-detail-0")).toBeTruthy();

    // Act (switch to raw tab)
    fireEvent.click(screen.getByRole("tab", { name: "JSONL" }));

    // Assert (raw tab & 5-digit gutter width)
    const rawViewport = screen.getByTestId("detail-log-raw-viewport");
    expect(rawViewport.style.getPropertyValue("--log-gutter-width")).toBe("calc(5ch + 18px)");
    const rawItems = screen.getAllByRole("listitem");
    expect(rawItems.length).toBeGreaterThan(0);
    expect(rawItems.length).toBeLessThan(50);
  });

  it("renders Chinese inline detail aria-labels without duplicate ordinal prefix", () => {
    // Arrange & Act (zh-CN)
    const { unmount } = render(() => (
      <RunDetailLog runId="run-cn" detail={SAMPLE_JSONL} lang="zh-CN" />
    ));
    fireEvent.click(screen.getByRole("tab", { name: "表格" }));
    fireEvent.click(screen.getByText("backup started"));

    // Assert (zh-CN)
    expect(screen.getByTestId("detail-log-row-detail-0").getAttribute("aria-label")).toBe(
      "日志第 1 行详情",
    );
    unmount();

    // Arrange & Act (zh-TW)
    render(() => <RunDetailLog runId="run-tw" detail={SAMPLE_JSONL} lang="zh-TW" />);
    fireEvent.click(screen.getByRole("tab", { name: "表格" }));
    fireEvent.click(screen.getByText("backup started"));

    // Assert (zh-TW)
    expect(screen.getByTestId("detail-log-row-detail-0").getAttribute("aria-label")).toBe(
      "紀錄第 1 行詳細資訊",
    );
  });

  it("renders malformed JSON and plain-text lines with PLAIN badge fallback", () => {
    // Arrange
    const plainLog = "{invalid json\ndisk full on /mnt/backup";

    // Act
    render(() => <RunDetailLog runId="run-plain" detail={plainLog} lang="ja" />);
    fireEvent.click(screen.getByRole("tab", { name: "表" }));

    // Assert
    const list = screen.getByRole("list", { name: "詳細ログ一覧" });
    const plainBadges = [...list.querySelectorAll(".history-detail-log-badge")].filter(
      (el) => el.textContent === "テキスト",
    );
    expect(plainBadges).toHaveLength(2);
    expect(screen.getByText("{invalid json")).toBeTruthy();
    expect(screen.getByText("disk full on /mnt/backup")).toBeTruthy();
  });

  it("renders compact mode with streamlined columns and inline details", () => {
    // Arrange & Act
    const { container } = render(() => (
      <RunDetailLog runId="run-compact" detail={SAMPLE_JSONL} lang="ja" variant="compact" />
    ));
    fireEvent.click(screen.getByRole("tab", { name: "表" }));

    // Assert
    expect(container.querySelector(".history-detail-log-compact")).not.toBeNull();
    expect(container.querySelector(".history-detail-log-cell-time")).toBeNull();
    expect(container.querySelector(".history-detail-log-cell-source")).toBeNull();
    expect(screen.getByRole("button", { name: "コピー" })).toBeTruthy();
    expect(screen.getAllByRole("listitem")[0].style.minHeight).toBe("22px");

    // Act (row click reveals full time, source, and extra fields inline)
    fireEvent.click(screen.getByText("backup started"));

    // Assert
    const detail = screen.getByTestId("detail-log-row-detail-0");
    expect(detail.textContent).toContain("kura");
    expect(detail.textContent).toContain("2026-12-10T03:04:05.120Z");
    expect(detail.textContent).toContain("run.start");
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

    // Assert (text tab active by default)
    expect(screen.getByTestId("notification-center-popover")).toBeTruthy();
    expect(screen.getByRole("tab", { name: "テキスト" }).getAttribute("aria-selected")).toBe(
      "true",
    );

    // Act (switch to table tab, expand all rows and press Escape; popover must stay open)
    fireEvent.click(screen.getByRole("tab", { name: "表" }));
    expect(screen.getByText("backup started")).toBeTruthy();
    fireEvent.click(screen.getByTestId("detail-log-toggle-all"));
    const detail = screen.getByTestId("detail-log-row-detail-0");
    expect(detail).toBeTruthy();
    fireEvent.keyDown(detail, { key: "Escape" });

    // Assert (inline details collapsed, popover still open)
    expect(screen.queryByTestId("detail-log-row-detail-0")).toBeNull();
    expect(screen.getByTestId("notification-center-popover")).toBeTruthy();

    // Act (switch to JSONL tab and copy full log)
    fireEvent.click(screen.getByRole("tab", { name: "JSONL" }));
    expect(screen.getByRole("list", { name: "JSONLログ" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "コピー" }));
    await act(async () => {
      await Promise.resolve();
    });

    // Assert
    expect(writeText).toHaveBeenCalledWith(SAMPLE_JSONL);
    expect(screen.getByRole("button", { name: "コピー済み" })).toBeTruthy();
  });

  it("renders multiline JSONL messages as separate single-line rows in text view without overlapping text", () => {
    // Arrange
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    const multilineJsonl = [
      JSON.stringify({
        time: "2026-12-10T03:04:05Z",
        level: "info",
        source: "rclone",
        msg: "\nTransferred:   \t 0 B / 0 B\nChecks: 10 / 10\nElapsed time: 0.5s\n\n",
      }),
      JSON.stringify({
        time: "2026-12-10T03:04:06Z",
        level: "info",
        source: "kura",
        msg: "sync completed",
      }),
    ].join("\n");

    // Act
    render(() => <RunDetailLog runId="run-multiline" detail={multilineJsonl} lang="ja" />);

    // Assert
    expect(screen.getByTestId("detail-log-count").textContent).toBe("2 行");
    const items = screen.getAllByRole("listitem");
    expect(items).toHaveLength(4);
    const gutters = items.map(
      (item) => item.querySelector(".history-detail-log-gutter")?.textContent ?? "",
    );
    expect(gutters).toEqual(["1", "", "", "2"]);
    for (const item of items) {
      const text = item.querySelector(".history-detail-log-raw-text")?.textContent ?? "";
      expect(text).not.toMatch(/[\r\n\t]/);
    }
    expect(items[0].textContent).toContain("Transferred:");
    expect(items[1].textContent).toContain("Checks: 10 / 10");
    expect(items[2].textContent).toContain("Elapsed time: 0.5s");
    expect(items[3].textContent).toContain("sync completed");

    // Act (copy all in text tab copies formatted multi-line text)
    fireEvent.click(screen.getByRole("button", { name: "詳細ログをコピー" }));
    expect(writeText).toHaveBeenCalledTimes(1);
    const copied = String(writeText.mock.calls[0]?.[0] ?? "");
    expect(copied.split("\n")).toHaveLength(4);
  });

  it("filters text, table, and JSONL views with multi-select log levels", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });

    const detail = [
      JSON.stringify({
        time: "2026-12-12T03:00:00.000Z",
        level: "info",
        source: "kura",
        msg: "info line",
      }),
      JSON.stringify({
        time: "2026-12-12T03:00:01.000Z",
        level: "warn",
        source: "rclone",
        msg: "warn line",
      }),
      JSON.stringify({
        time: "2026-12-12T03:00:02.000Z",
        level: "error",
        source: "restic",
        msg: "error line",
      }),
      JSON.stringify({
        time: "2026-12-12T03:00:03.000Z",
        level: "debug",
        source: "kura",
        msg: "debug line",
      }),
    ].join("\n");

    render(() => <RunDetailLog runId="run-filter" detail={detail} lang="ja" />);

    expect(screen.getByTestId("detail-log-count").textContent).toBe("4 行");

    // Open level filter popover and select Error + Warning (multi-select)
    fireEvent.click(screen.getByTestId("detail-log-level-filter"));
    const group = screen.getByRole("group", { name: "レベルで絞り込み" });
    const checkboxes = [...group.querySelectorAll<HTMLElement>('[role="checkbox"]')];
    // Order: error, warn, info, debug
    fireEvent.click(checkboxes[0]);
    fireEvent.click(checkboxes[1]);

    expect(screen.getByTestId("detail-log-count").textContent).toBe("2 / 4 行");

    // Text tab shows only warn + error
    const textList = screen.getByRole("list", { name: "テキストログ" });
    expect(textList.textContent).toContain("warn line");
    expect(textList.textContent).toContain("error line");
    expect(textList.textContent).not.toContain("info line");
    expect(textList.textContent).not.toContain("debug line");

    // Copy in text tab copies only filtered lines
    fireEvent.click(screen.getByRole("button", { name: "詳細ログをコピー" }));
    await Promise.resolve();
    expect(writeText).toHaveBeenCalledTimes(1);
    expect(writeText.mock.calls[0]?.[0]).toContain("warn line");
    expect(writeText.mock.calls[0]?.[0]).toContain("error line");
    expect(writeText.mock.calls[0]?.[0]).not.toContain("info line");

    // Table tab also shows only warn + error
    fireEvent.click(screen.getByRole("tab", { name: "表" }));
    const tableList = screen.getByRole("list", { name: "詳細ログ一覧" });
    expect(tableList.textContent).toContain("warn line");
    expect(tableList.textContent).toContain("error line");
    expect(tableList.textContent).not.toContain("info line");

    // JSONL tab also shows only warn + error
    fireEvent.click(screen.getByRole("tab", { name: "JSONL" }));
    const rawList = screen.getByRole("list", { name: "JSONLログ" });
    expect(rawList.textContent).toContain("warn line");
    expect(rawList.textContent).toContain("error line");
    expect(rawList.textContent).not.toContain("info line");

    // Re-open level filter popover and clear to restore all 4 lines
    fireEvent.click(screen.getByTestId("detail-log-level-filter"));
    fireEvent.click(screen.getByRole("button", { name: "すべて表示" }));
    expect(screen.getByTestId("detail-log-count").textContent).toBe("4 行");
  });
});
