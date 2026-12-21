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
): NormalizedRunRecord {
  const startedAt = "2026-12-20T10:00:00.000Z";
  return {
    id: "run-live-1",
    profileId: "work",
    targetId: "local",
    operation: "backup",
    triggerSource: "manual",
    status: effectiveStatus === "running" ? "running" : "success",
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
  };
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
        t={(key) => embeddedCatalogs.en[key] ?? key}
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
