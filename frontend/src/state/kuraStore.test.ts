import { afterEach, describe, expect, it } from "vite-plus/test";
import { createDefaultProfile } from "../api/kura";
import {
  changeStoreTheme,
  getKuraSnapshot,
  refreshKuraData,
  resetKuraStoreForTest,
  setStoreProfiles,
} from "./kuraStore";

afterEach(() => {
  resetKuraStoreForTest();
});

describe("kuraStore localStorage isolation", () => {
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
    for (let i = 0; i < localStorage.length; i += 1) {
      const key = localStorage.key(i);
      const val = key ? (localStorage.getItem(key) ?? "") : "";
      expect(val).not.toContain("/home/user/Secret");
      expect(val).not.toContain("detailLog");
    }
  });
});
