import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { createDefaultProfile, kuraApi } from "../api/kura";
import {
  changeStoreTheme,
  getInitialLoadPromise,
  getKuraSnapshot,
  refreshKuraData,
  resetKuraStoreForTest,
  setStoreProfiles,
} from "./kuraStore";

afterEach(() => {
  vi.restoreAllMocks();
  resetKuraStoreForTest();
});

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
