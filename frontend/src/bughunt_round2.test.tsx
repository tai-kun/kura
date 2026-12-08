import { act, cleanup, fireEvent, render, screen } from "./testUtils";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { App } from "./App";
import { createDefaultProfile, embeddedCatalogs, kuraApi } from "./api/kura";
import { FirstRunWizardDialog } from "./components/SetupWizards";
import {
  getInitialLoadPromise,
  getKuraSnapshot,
  refreshKuraData,
  resetKuraStoreForTest,
  setStoreProfiles,
} from "./state/kuraStore";
import type { Profile } from "./types/kura";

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

describe("Bug hunt round 2 — frontend & Wails contract regressions", () => {
  it("uses the profile's actual primary target ID instead of hardcoded 'local' on Restore tab", async () => {
    const gdriveOnly = createDefaultProfile(
      "cloud",
      "クラウド専用",
      ["~/Docs"],
      "",
      "",
      ".kura-target",
      {
        primaryType: "gdrive",
        rcloneRemote: "kura-gdrive",
        repoSubpath: "KuraBackups/cloud",
      },
    );
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([gdriveOnly]);
    const listSnapshotsSpy = vi.spyOn(kuraApi.restore, "listSnapshots").mockResolvedValue([]);

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /復元・比較/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /過去の履歴を読み込む/ }));
    });

    expect(listSnapshotsSpy).toHaveBeenCalledWith("cloud", "gdrive");
  });

  it("clears loaded snapshots and file selection when switching Restore target", async () => {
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
        id: "aaaa1111bbbb2222",
        shortId: "aaaa1111",
        time: "2026-12-06T01:00:00Z",
        hostname: "devbox",
        username: "alice",
        paths: ["~/Docs"],
        tags: ["kura"],
        size: 1024,
      },
    ]);
    vi.spyOn(kuraApi.restore, "listFiles").mockResolvedValue([
      {
        name: "report.pdf",
        type: "file",
        path: "/home/alice/Docs/report.pdf",
        size: 512,
        mtime: "2026-12-06T01:00:00Z",
        mode: 0o644,
      },
    ]);

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /復元・比較/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /過去の履歴を読み込む/ }));
    });
    expect(screen.getByText("aaaa1111")).toBeTruthy();

    await act(async () => {
      fireEvent.click(screen.getByText("aaaa1111"));
    });
    expect(screen.getByText(/report\.pdf/)).toBeTruthy();

    await selectOption("Restore target", "パソコン・外付けドライブ", 1);

    expect(screen.queryByText("aaaa1111")).toBeNull();
    expect(screen.queryByText(/report\.pdf/)).toBeNull();
  });

  it("syncs TargetEditor textareas when switching between profiles that share target ID 'local'", async () => {
    const profA = createDefaultProfile("alpha", "Alpha", ["~/WorkAlpha"], "~/Backups/alpha");
    const profB = createDefaultProfile("beta", "Beta", ["~/PhotosBeta"], "~/Backups/beta");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([profA, profB]);

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    const editTriggers = screen.getAllByRole("button", { name: /詳細設定を編集/ });
    const firstTrigger = editTriggers[0];
    if (!firstTrigger) {
      throw new Error("Expected edit settings trigger");
    }
    fireEvent.click(firstTrigger);

    const pathsInput = screen.getByLabelText<HTMLTextAreaElement>("local 対象のフォルダー");
    expect(pathsInput.value).toBe("~/WorkAlpha");

    fireEvent.click(screen.getByRole("button", { name: /Beta/ }));

    const nextPathsInput = screen.getByLabelText<HTMLTextAreaElement>("local 対象のフォルダー");
    expect(nextPathsInput.value).toBe("~/PhotosBeta");
  });

  it("syncs secondary TargetEditor textareas after disabling selection inheritance", async () => {
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs", "~/Projects"], "~/Backups/work");
    const usb = {
      ...prof.targets[0],
      id: "local-usb",
      primary: false,
      inheritSelection: true,
      inheritRetention: true,
      options: { repo_path: "/mnt/usb/work" },
    };
    prof.targets = [prof.targets[0], usb];
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);
    vi.spyOn(kuraApi.profile, "save").mockImplementation(async (p) => p);

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    const editTriggers = screen.getAllByRole("button", { name: /詳細設定を編集/ });
    const gdriveTrigger = editTriggers[1];
    if (!gdriveTrigger) {
      throw new Error("Expected secondary target edit trigger");
    }
    fireEvent.click(gdriveTrigger);

    const inheritSwitch = screen.getByRole("switch", {
      name: /基本と同じフォルダーを対象にする/,
    });
    await act(async () => {
      fireEvent.click(inheritSwitch);
    });

    const gdrivePathsInput = screen.getByLabelText<HTMLTextAreaElement>(
      "local-usb 対象のフォルダー",
    );
    expect(gdrivePathsInput.value).toBe("~/Docs\n~/Projects");
  });

  it("clears the 'Unsaved edits' badge after discarding the only edited target", async () => {
    const prof = createDefaultProfile("work", "仕事用", ["~/Docs"], "~/Backups/work");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([prof]);

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    const editTriggers = screen.getAllByRole("button", { name: /詳細設定を編集/ });
    const firstTrigger = editTriggers[0];
    if (!firstTrigger) {
      throw new Error("Expected edit settings trigger");
    }
    fireEvent.click(firstTrigger);

    const pathsInput = screen.getByLabelText("local 対象のフォルダー");
    fireEvent.change(pathsInput, { target: { value: "~/Docs\n~/Extra" } });
    expect(screen.getByText("未保存の編集あり")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "変更を破棄" }));

    expect(screen.queryByText("未保存の編集あり")).toBeNull();
  });

  it("refreshKuraData fetches profiles even while initial non-critical fetchAndMerge(false) is still in flight", async () => {
    let resolveHealth: (() => void) | undefined;
    vi.spyOn(kuraApi.system, "healthCheck").mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveHealth = () =>
            resolve({
              healthy: true,
              os: "linux",
              arch: "amd64",
              appVersion: "0.2.0",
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
              checkedAt: new Date().toISOString(),
            });
        }),
    );

    const recoveredProfile = createDefaultProfile(
      "recovered",
      "Recovered",
      ["~/Docs"],
      "~/Backups",
    );
    const listSpy = vi
      .spyOn(kuraApi.profile, "list")
      .mockRejectedValueOnce(new Error("temporary outage"))
      .mockResolvedValueOnce([recoveredProfile]);

    await getInitialLoadPromise();
    expect(getKuraSnapshot().serviceErrors.profiles).toBe("temporary outage");

    const refreshPromise = refreshKuraData();
    resolveHealth?.();
    await refreshPromise;

    expect(listSpy).toHaveBeenCalledTimes(2);
    expect(getKuraSnapshot().profiles.map((p) => p.id)).toEqual(["recovered"]);
    expect(getKuraSnapshot().serviceErrors.profiles).toBeUndefined();
  });

  it("does not overwrite newer store profiles when an earlier target toggle save resolves", async () => {
    const profA = createDefaultProfile("alpha", "Alpha", ["~/Docs"], "~/Backups/alpha");
    const profB = createDefaultProfile("beta", "Beta", ["~/Pics"], "~/Backups/beta");
    vi.spyOn(kuraApi.profile, "list").mockResolvedValue([profA]);

    let resolveSave: ((p: Profile) => void) | undefined;
    vi.spyOn(kuraApi.profile, "save").mockImplementation(
      () =>
        new Promise<Profile>((resolve) => {
          resolveSave = resolve;
        }),
    );

    await renderApp();

    fireEvent.click(screen.getByRole("tab", { name: /バックアップ設定/ }));
    const enableSwitch = screen.getByRole("switch", { name: /この予備の保存先を有効にする/ });
    await act(async () => {
      fireEvent.click(enableSwitch);
    });

    // Another profile is added to the store before the in-flight save finishes.
    await act(async () => {
      setStoreProfiles([profA, profB]);
    });

    await act(async () => {
      resolveSave?.({
        ...profA,
        targets: profA.targets.map((t) => (t.id === "gdrive" ? { ...t, enabled: true } : t)),
      });
    });

    expect(getKuraSnapshot().profiles.map((p) => p.id)).toEqual(["alpha", "beta"]);
  });

  it("caps generated profile.id to <= 64 chars to satisfy Go domain.ParseProfileID contract", () => {
    const onComplete = vi.fn<(profile: Profile, password: string) => void>();
    const longAsciiName = "a".repeat(80);
    const goProfileIdRe = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/;

    render(() => (
      <FirstRunWizardDialog
        open
        onOpenChange={() => {}}
        lang="en"
        t={(k) => embeddedCatalogs.en[k] ?? k}
        onComplete={onComplete}
      />
    ));

    const nameInput = screen.getByPlaceholderText("e.g. Work Documents");
    fireEvent.change(nameInput, { target: { value: longAsciiName } });
    // Step 0 -> 1 -> 2 -> 3 -> 4
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));

    fireEvent.change(screen.getByLabelText("Encryption password"), {
      target: { value: "strong-passphrase-1234" },
    });
    fireEvent.click(screen.getByRole("checkbox"));
    // Step 4 -> 5
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));
    fireEvent.click(screen.getByRole("button", { name: "Create backup plan" }));

    expect(onComplete).toHaveBeenCalledTimes(1);
    const createdProfile = onComplete.mock.calls[0]?.[0];
    expect(createdProfile).toBeDefined();
    expect(createdProfile?.id.length).toBeLessThanOrEqual(64);
    expect(createdProfile?.id).toMatch(goProfileIdRe);
  });
});
