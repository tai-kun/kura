import { createSignal } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { embeddedCatalogs } from "../api/kura";
import type { NormalizedRunRecord } from "../state/kuraSelectors";
import { act, cleanup, fireEvent, flush, render, screen } from "../testUtils";
import { RunHistoryPanel } from "./RunHistoryPanel";

afterEach(() => {
  vi.restoreAllMocks();
  cleanup();
});

function makeNormalizedRun(
  effectiveStatus: NormalizedRunRecord["effectiveStatus"],
  overrides: Partial<NormalizedRunRecord> = {},
): NormalizedRunRecord {
  const startedAt = "2026-12-20T10:00:00.000Z";
  return {
    id: "run-live-1",
    profileId: "work",
    targetId: "local",
    operation: "backup",
    triggerSource: "manual",
    status: effectiveStatus === "stale_running" ? "running" : effectiveStatus,
    effectiveStatus,
    isActive: effectiveStatus === "running",
    startedAt,
    finishedAt: effectiveStatus === "running" ? undefined : "2026-12-20T10:05:00.000Z",
    filesNew: 1,
    filesChanged: 0,
    filesUnmodified: 0,
    bytesAdded: 128,
    bytesProcessed: 128,
    skippedCount: 0,
    ...overrides,
  };
}

function translate(
  lang: "en" | "ja",
  key: string,
  params?: Record<string, string | number>,
): string {
  const template = embeddedCatalogs[lang][key] ?? key;
  if (!params) {
    return template;
  }
  return template.replaceAll(/\{(\w+)\}/g, (_, k: string) => String(params[k] ?? `{${k}}`));
}

describe("RunHistoryPanel reactive row status", () => {
  it("unlocks a mounted row checkbox when effectiveStatus transitions from running to success", async () => {
    // Arrange
    const [runs, setRuns] = createSignal<ReadonlyArray<NormalizedRunRecord>>([
      makeNormalizedRun("running"),
    ]);
    render(() => (
      <RunHistoryPanel
        runs={runs()}
        profiles={[]}
        lang="en"
        t={(key, params) => translate("en", key, params)}
        startedAtFilter={null}
        finishedAtFilter={null}
        profileFilter=""
        opFilter=""
        statusFilter=""
        selectedRunId={null}
        onStartedAtFilterChange={() => {}}
        onFinishedAtFilterChange={() => {}}
        onProfileFilterChange={() => {}}
        onOpFilterChange={() => {}}
        onStatusFilterChange={() => {}}
        onResetFilters={() => {}}
        onSelectRun={() => {}}
        onDeleteRuns={async () => 0}
        resolveProfileName={() => "Work"}
        resolveTargetLabel={() => "Local"}
        formatRunErrorDetail={() => undefined}
        statusLabel={(status) => status}
        opLabel={(op) => op}
        formatBytes={(bytes) => `${bytes} B`}
      />
    ));
    const initialCheckbox = screen.getByRole("checkbox", {
      name: /Select this run: Work \/ Local/,
    });
    expect(initialCheckbox.getAttribute("aria-disabled")).toBe("true");

    // Act
    await act(async () => {
      setRuns([makeNormalizedRun("success")]);
      flush();
    });

    // Assert
    const updatedCheckbox = screen.getByRole("checkbox", {
      name: /Select this run: Work \/ Local/,
    });
    expect(updatedCheckbox.getAttribute("aria-disabled")).not.toBe("true");
    expect(updatedCheckbox.hasAttribute("disabled")).toBe(false);

    // Act
    fireEvent.click(updatedCheckbox);

    // Assert
    expect(updatedCheckbox.getAttribute("aria-checked")).toBe("true");
  });
});

describe("RunHistoryPanel warning details", () => {
  it("shows warning summary, warning code, skipped count, and detail log for warning runs", () => {
    // Arrange
    const run = makeNormalizedRun("warning", {
      id: "run-warn-1",
      skippedCount: 2,
      errorCode: "error.backup.partial_skipped",
      errorParams: { count: 2 },
      detailLog: JSON.stringify({
        time: "2026-12-20T10:01:00Z",
        level: "warn",
        source: "scanner",
        event: "scan_skipped",
        item: "/Users/alice/locked.txt",
        msg: "permission denied",
      }),
    });

    // Act
    render(() => (
      <RunHistoryPanel
        runs={[run]}
        profiles={[]}
        lang="ja"
        t={(key, params) => translate("ja", key, params)}
        startedAtFilter={null}
        finishedAtFilter={null}
        profileFilter=""
        opFilter=""
        statusFilter=""
        selectedRunId={run.id}
        onStartedAtFilterChange={() => {}}
        onFinishedAtFilterChange={() => {}}
        onProfileFilterChange={() => {}}
        onOpFilterChange={() => {}}
        onStatusFilterChange={() => {}}
        onResetFilters={() => {}}
        onSelectRun={() => {}}
        onDeleteRuns={async () => 0}
        resolveProfileName={() => "仕事"}
        resolveTargetLabel={() => "パソコン・外付けドライブ"}
        formatRunErrorDetail={() => translate("ja", "error.backup.partial_skipped", { count: 2 })}
        statusLabel={(status) => status}
        opLabel={(op) => op}
        formatBytes={(bytes) => `${bytes} B`}
      />
    ));

    // Assert
    expect(screen.getAllByText("スキップ").some((el) => el.tagName === "DT")).toBe(true);
    expect(screen.getByText("2 件")).toBeTruthy();
    expect(screen.getByText("警告内容")).toBeTruthy();
    expect(screen.getByText("警告コード")).toBeTruthy();
    expect(screen.getByText("error.backup.partial_skipped")).toBeTruthy();
    expect(
      screen.getByText(translate("ja", "error.backup.partial_skipped", { count: 2 })),
    ).toBeTruthy();
    expect(screen.getByText(/permission denied/)).toBeTruthy();
  });

  it("falls back to skipped count explanation for legacy warning runs without errorCode or detailLog", () => {
    // Arrange
    const run = makeNormalizedRun("warning", {
      id: "run-warn-legacy-skipped",
      skippedCount: 3,
      errorCode: undefined,
      detailLog: undefined,
    });

    // Act
    render(() => (
      <RunHistoryPanel
        runs={[run]}
        profiles={[]}
        lang="ja"
        t={(key, params) => translate("ja", key, params)}
        startedAtFilter={null}
        finishedAtFilter={null}
        profileFilter=""
        opFilter=""
        statusFilter=""
        selectedRunId={run.id}
        onStartedAtFilterChange={() => {}}
        onFinishedAtFilterChange={() => {}}
        onProfileFilterChange={() => {}}
        onOpFilterChange={() => {}}
        onStatusFilterChange={() => {}}
        onResetFilters={() => {}}
        onSelectRun={() => {}}
        onDeleteRuns={async () => 0}
        resolveProfileName={() => "仕事"}
        resolveTargetLabel={() => "パソコン・外付けドライブ"}
        formatRunErrorDetail={() => undefined}
        statusLabel={(status) => status}
        opLabel={(op) => op}
        formatBytes={(bytes) => `${bytes} B`}
      />
    ));

    // Assert
    expect(screen.getAllByText("スキップ").some((el) => el.tagName === "DT")).toBe(true);
    expect(screen.getByText("3 件")).toBeTruthy();
    expect(screen.getByText("警告内容")).toBeTruthy();
    expect(
      screen.getByText(translate("ja", "error.backup.partial_skipped", { count: 3 })),
    ).toBeTruthy();
  });

  it("shows fallback explanation for legacy warning runs without skippedCount, errorCode, or detailLog", () => {
    // Arrange
    const run = makeNormalizedRun("warning", {
      id: "run-warn-legacy-empty",
      skippedCount: 0,
      errorCode: undefined,
      detailLog: undefined,
    });

    // Act
    render(() => (
      <RunHistoryPanel
        runs={[run]}
        profiles={[]}
        lang="ja"
        t={(key, params) => translate("ja", key, params)}
        startedAtFilter={null}
        finishedAtFilter={null}
        profileFilter=""
        opFilter=""
        statusFilter=""
        selectedRunId={run.id}
        onStartedAtFilterChange={() => {}}
        onFinishedAtFilterChange={() => {}}
        onProfileFilterChange={() => {}}
        onOpFilterChange={() => {}}
        onStatusFilterChange={() => {}}
        onResetFilters={() => {}}
        onSelectRun={() => {}}
        onDeleteRuns={async () => 0}
        resolveProfileName={() => "仕事"}
        resolveTargetLabel={() => "パソコン・外付けドライブ"}
        formatRunErrorDetail={() => undefined}
        statusLabel={(status) => status}
        opLabel={(op) => op}
        formatBytes={(bytes) => `${bytes} B`}
      />
    ));

    // Assert
    expect(screen.getByText("警告内容")).toBeTruthy();
    expect(
      screen.getByText(embeddedCatalogs.ja["diagnostics.detail.warning_no_detail"]),
    ).toBeTruthy();
  });
});
