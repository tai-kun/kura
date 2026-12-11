import { createSignal } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { act, cleanup, fireEvent, render, screen } from "../testUtils";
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
  it("renders table view by default, switches to raw JSONL via click and keyboard, and unmounts inactive panels", () => {
    // Arrange
    render(() => <RunDetailLog runId="run-1" detail={SAMPLE_JSONL} lang="ja" />);

    // Assert
    const tablist = screen.getByRole("tablist", { name: "詳細ログの表示形式" });
    expect(tablist).toBeTruthy();
    const tableTab = screen.getByRole("tab", { name: "表形式" });
    const rawTab = screen.getByRole("tab", { name: "生 JSONL" });
    expect(tableTab.getAttribute("aria-selected")).toBe("true");
    expect(rawTab.getAttribute("aria-selected")).toBe("false");
    expect(screen.getByTestId("detail-log-count").textContent).toBe("3 行");
    expect(screen.getByRole("list", { name: "詳細ログ一覧" })).toBeTruthy();
    expect(screen.queryByRole("list", { name: "生 JSONL ログ" })).toBeNull();
    expect(screen.getByText("backup started")).toBeTruthy();
    expect(screen.getByText("+2")).toBeTruthy();

    // Act (click to Raw JSONL)
    fireEvent.click(rawTab);

    // Assert
    expect(rawTab.getAttribute("aria-selected")).toBe("true");
    expect(tableTab.getAttribute("aria-selected")).toBe("false");
    expect(screen.getByRole("list", { name: "生 JSONL ログ" })).toBeTruthy();
    expect(screen.queryByRole("list", { name: "詳細ログ一覧" })).toBeNull();
    expect(screen.getByText(/"msg":"disk full on \/mnt\/backup"/)).toBeTruthy();

    // Act (keyboard ArrowLeft back to Table)
    rawTab.focus();
    fireEvent.keyDown(rawTab, { key: "ArrowLeft" });

    // Assert
    expect(tableTab.getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("list", { name: "詳細ログ一覧" })).toBeTruthy();
  });

  it("opens and closes the pinned row inspector, resets selection on runId change, and copies full or single-line raw text", async () => {
    // Arrange
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    const [runId, setRunId] = createSignal("run-1");
    render(() => <RunDetailLog runId={runId()} detail={SAMPLE_JSONL} lang="ja" />);

    // Act (open inspector by clicking row)
    fireEvent.click(screen.getByText("backup started"));

    // Assert
    const inspector = screen.getByTestId("detail-log-inspector");
    expect(inspector.getAttribute("role")).toBe("region");
    expect(inspector.getAttribute("aria-label")).toBe("ログ行 #1 の詳細");
    expect(inspector.textContent).toContain("2026-12-10T03:04:05.120Z");
    expect(inspector.textContent).toContain("run.start");
    expect(inspector.textContent).toContain("files");
    expect(inspector.textContent).toContain("10");

    // Act (copy full log)
    fireEvent.click(screen.getByRole("button", { name: "詳細ログをコピー" }));
    expect(writeText).toHaveBeenCalledWith(SAMPLE_JSONL);

    // Act (copy selected line from inspector)
    const copyLineBtns = screen.getAllByRole("button", { name: "行をコピー" });
    const inspectorCopyBtn = copyLineBtns.at(-1);
    if (inspectorCopyBtn) {
      fireEvent.click(inspectorCopyBtn);
    }
    expect(writeText).toHaveBeenLastCalledWith(SAMPLE_JSONL.split("\n")[0]);

    // Act (change runId resets selected row)
    await act(() => {
      setRunId("run-2");
    });
    expect(screen.queryByTestId("detail-log-inspector")).toBeNull();

    // Act (re-open and close via close button)
    fireEvent.click(screen.getByText("retrying chunk"));
    expect(screen.getByTestId("detail-log-inspector")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "閉じる" }));
    expect(screen.queryByTestId("detail-log-inspector")).toBeNull();
  });

  it("virtualizes 10,000 log lines so DOM listitem count stays under 50 in both views", () => {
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
    expect(screen.getByTestId("detail-log-count").textContent).toBe("10000 lines");
    const tableItems = screen.getAllByRole("listitem");
    expect(tableItems.length).toBeGreaterThan(0);
    expect(tableItems.length).toBeLessThan(50);

    // Act (switch to raw tab)
    fireEvent.click(screen.getByRole("tab", { name: "Raw JSONL" }));

    // Assert (raw tab)
    const rawItems = screen.getAllByRole("listitem");
    expect(rawItems.length).toBeGreaterThan(0);
    expect(rawItems.length).toBeLessThan(50);
  });

  it("renders malformed JSON and plain-text lines with PLAIN badge fallback", () => {
    // Arrange
    const plainLog = "{invalid json\ndisk full on /mnt/backup";

    // Act
    render(() => <RunDetailLog runId="run-plain" detail={plainLog} lang="ja" />);

    // Assert
    expect(screen.getAllByText("PLAIN")).toHaveLength(2);
    expect(screen.getByText("{invalid json")).toBeTruthy();
    expect(screen.getByText("disk full on /mnt/backup")).toBeTruthy();
  });
});
