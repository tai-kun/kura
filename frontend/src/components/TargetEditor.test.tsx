import { createSignal } from "solid-js";
import { cleanup, fireEvent, flush, render, screen } from "../testUtils";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { createDefaultProfile, createSecondaryTarget } from "../api/kura";
import { getTargetValidationError, TargetEditor } from "./TargetEditor";

afterEach(() => {
  cleanup();
});

function requireTarget<T>(val: T | undefined, label: string): T {
  if (val === undefined) {
    throw new Error(`Expected ${label} target to be defined`);
  }
  return val;
}

function selectOption(ariaLabel: string, optionLabel: string | RegExp) {
  const trigger = screen.getByRole("combobox", { name: ariaLabel });
  fireEvent.click(trigger);
  fireEvent.click(screen.getByRole("option", { name: optionLabel }));
}

describe("TargetEditor per-destination customization & progressive disclosure", () => {
  it("allows editing target folders, exclusion patterns, and schedule independently when inheritance is disabled", () => {
    // Arrange
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/var/backups/kura/work",
    );
    const primary = requireTarget(profile.targets[0], "primary");
    const secondaryLocal = {
      ...primary,
      id: "local-usb",
      primary: false,
      enabled: true,
      inheritSelection: false,
      inheritRetention: false,
      selection: {
        ...primary.selection,
        paths: ["/home/user/Documents"],
        exclude: ["**/*.tmp"],
      },
    };
    const onChange = vi.fn();

    render(() => (
      <TargetEditor target={secondaryLocal} primary={primary} lang="ja" onChange={onChange} />
    ));

    // Act
    const foldersTextarea = screen.getByLabelText("local-usb バックアップ対象");
    fireEvent.change(foldersTextarea, { target: { value: "/home/user/Photos\n/home/user/Docs" } });

    // Assert
    expect(onChange).toHaveBeenCalledTimes(1);
    const updated = onChange.mock.calls[0]?.[0];
    expect(updated?.selection.paths).toEqual(["/home/user/Photos", "/home/user/Docs"]);
  });

  it("shows synced notice when secondary target inherits selection from primary", () => {
    // Arrange
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/var/backups/kura/work",
    );
    const primary = requireTarget(profile.targets[0], "primary");
    const secondaryLocal = {
      ...primary,
      id: "local-usb",
      primary: false,
      inheritSelection: true,
      inheritRetention: true,
    };

    // Act
    render(() => (
      <TargetEditor target={secondaryLocal} primary={primary} lang="ja" onChange={() => {}} />
    ));

    // Assert
    expect(screen.getByText(/基本の保存先と同期中です/)).toBeTruthy();
  });

  it("omits folder selection and retention sections on gdrive mirror targets", () => {
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/var/backups/kura/work",
    );
    const primary = requireTarget(profile.targets[0], "primary");
    const gdrive = requireTarget(profile.targets[1], "gdrive");

    render(() => <TargetEditor target={gdrive} primary={primary} lang="ja" onChange={() => {}} />);

    expect(screen.getByText("同期タイミング")).toBeTruthy();
    expect(screen.queryByText(/基本の保存先と同期中です/)).toBeNull();
    expect(screen.queryByLabelText(/バックアップ対象/)).toBeNull();
  });

  it("reveals mount check path, force-include patterns, and write speed limit with unit selector inside Advanced settings", () => {
    // Arrange
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/var/backups/kura/work",
    );
    const local = requireTarget(profile.targets[0], "local");

    render(() => <TargetEditor target={local} primary={local} lang="ja" onChange={() => {}} />);

    // Assert
    const advTrigger = screen.getByRole("button", { name: /高度な設定/ });
    expect(advTrigger.getAttribute("aria-expanded")).toBe("false");

    // Act
    fireEvent.click(advTrigger);

    // Assert
    expect(advTrigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("接続確認パス（任意）")).toBeTruthy();
    expect(screen.getByLabelText("local 強制対象パターン")).toBeTruthy();
    expect(screen.getByText("書き込み速度上限（0 で無制限）")).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "書き込み速度の単位" })).toBeTruthy();
  });

  it("synchronizes write speed limit value, unit, and KiB/s conversion and shows effective limit hint for Mbps/kbps", () => {
    // Arrange
    const gdrive = createSecondaryTarget("work", "gdrive", []);
    const onChange = vi.fn();
    render(() => <TargetEditor target={gdrive} lang="ja" onChange={onChange} />);

    // Act
    fireEvent.click(screen.getByRole("button", { name: /高度な設定/ }));

    // Assert
    expect(screen.getByText("実効上限: 約 1,220 KiB/s")).toBeTruthy();

    // Act
    const limitInput = screen.getByLabelText("書き込み速度上限");
    fireEvent.change(limitInput, { target: { value: "20" } });

    // Assert
    const afterValueChange = onChange.mock.calls[0]?.[0];
    expect(afterValueChange?.recovery.uploadLimitValue).toBe(20);
    expect(afterValueChange?.recovery.uploadLimitUnit).toBe("Mbps");
    expect(afterValueChange?.recovery.uploadLimitKiB).toBe(2441);

    // Act
    selectOption("書き込み速度の単位", "MiB");

    // Assert
    const afterUnitChange = onChange.mock.calls[1]?.[0];
    expect(afterUnitChange?.recovery.uploadLimitValue).toBe(10);
    expect(afterUnitChange?.recovery.uploadLimitUnit).toBe("MiB");
    expect(afterUnitChange?.recovery.uploadLimitKiB).toBe(10_240);
  });

  it("supports hourly minute, daily HH:MM, and weekly weekday + HH:MM schedule editing", () => {
    // Arrange
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/var/backups/kura/work",
    );
    const local = requireTarget(profile.targets[0], "local");
    const onChange = vi.fn();
    const [current, setCurrent] = createSignal(local);
    render(() => (
      <TargetEditor target={current()} primary={current()} lang="ja" onChange={onChange} />
    ));

    // Act
    selectOption("実行する分", "15");

    // Assert
    expect(onChange.mock.calls[0]?.[0]?.schedule).toBe("*-*-* *:15:00");

    // Act
    selectOption("local バックアップのタイミング", "毎日");

    // Assert
    const dailyTarget = onChange.mock.calls[1]?.[0];
    expect(dailyTarget?.schedule).toBe("*-*-* 03:00:00");

    // Act
    setCurrent(dailyTarget);
    flush();
    selectOption("実行する時", "05");

    // Assert
    expect(onChange.mock.calls[2]?.[0]?.schedule).toBe("*-*-* 05:00:00");

    // Act
    selectOption("local バックアップのタイミング", "毎週");
    const weeklyTarget = onChange.mock.calls[3]?.[0];

    // Assert
    expect(weeklyTarget?.schedule).toBe("Mon *-*-* 03:00:00");

    // Act
    setCurrent(weeklyTarget);
    flush();
    selectOption("実行する曜日", "日曜");

    // Assert
    expect(onChange.mock.calls[4]?.[0]?.schedule).toBe("Sun *-*-* 03:00:00");
  });

  it("detects local destination overlapping a source folder", () => {
    // Arrange
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/home/user/Documents/backup",
    );
    const local = requireTarget(profile.targets[0], "local");

    // Act
    const err = getTargetValidationError(local, local, "ja");

    // Assert
    expect(err).not.toBeNull();
    expect(err).toContain("/home/user/Documents");
  });

  it("always shows the rclone remote name help button for Google Drive targets", () => {
    // Arrange
    const target = createSecondaryTarget("work", "gdrive", []);
    render(() => <TargetEditor target={target} lang="ja" onChange={() => {}} />);

    // Act
    const helpBtn = screen.getByRole("button", { name: "rclone リモート名のヘルプ" });
    fireEvent.click(helpBtn);

    // Assert
    expect(screen.getByText("rclone リモート名とは")).toBeTruthy();
    expect(screen.getByText(/専用 rclone\.conf 内のセクション名/)).toBeTruthy();
  });

  it("toggles .gitignore only when clicking the checkbox itself, not the label text", () => {
    // Arrange
    const profile = createDefaultProfile("work", "Work", ["/home/user/Docs"], "/backup/work");
    const target = requireTarget(profile.targets[0], "local");
    const onChange = vi.fn();
    render(() => <TargetEditor target={target} lang="ja" onChange={onChange} />);

    // Act — clicking label text must not toggle
    fireEvent.click(screen.getByText(".gitignore のルールに従う"));
    expect(onChange).not.toHaveBeenCalled();

    // Act — clicking the checkbox itself toggles
    const checkbox = screen.getByRole("checkbox", { name: ".gitignore のルールに従う" });
    fireEvent.click(checkbox);

    // Assert
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange.mock.calls[0]?.[0]?.selection.respectGitignore).toBe(false);
  });

  it("keeps typed characters in local repo_path and mount_point inputs after microtask flush", async () => {
    // Arrange
    const profile = createDefaultProfile("work", "Work", ["/home/user/Docs"], "/backup/work");
    const [target, setTarget] = createSignal(requireTarget(profile.targets[0], "local"));
    render(() => <TargetEditor target={target()} lang="ja" onChange={setTarget} />);
    const repoInput = screen.getByLabelText<HTMLInputElement>("保存先フォルダーパス");

    // Act
    for (const nextValue of ["/backup/work-1", "/backup/work-12", "/backup/work-123"]) {
      fireEvent.input(repoInput, { target: { value: nextValue } });
      await Promise.resolve();
      flush();
      expect(repoInput.value).toBe(nextValue);
    }

    fireEvent.click(screen.getByRole("button", { name: /高度な設定/ }));
    const mountInput = screen.getByLabelText<HTMLInputElement>("接続確認パス（任意）");
    fireEvent.input(mountInput, { target: { value: "/mnt/usb" } });
    await Promise.resolve();
    flush();

    // Assert
    expect(repoInput.value).toBe("/backup/work-123");
    expect(target().options?.repo_path).toBe("/backup/work-123");
    expect(mountInput.value).toBe("/mnt/usb");
    expect(target().options?.mount_point).toBe("/mnt/usb");
  });

  it("keeps typed characters in gdrive repo_subpath and rclone_remote inputs after microtask flush", async () => {
    // Arrange
    const [target, setTarget] = createSignal(createSecondaryTarget("work", "gdrive", []));
    render(() => <TargetEditor target={target()} lang="ja" onChange={setTarget} />);
    const folderInput = screen.getByLabelText<HTMLInputElement>(
      "Google ドライブ上の保存先フォルダー",
    );
    const remoteInput = screen.getByLabelText<HTMLInputElement>("rclone リモート名");

    // Act
    for (const nextFolder of ["Kura/a", "Kura/ab", "Kura/abc"]) {
      fireEvent.input(folderInput, { target: { value: nextFolder } });
      await Promise.resolve();
      flush();
      expect(folderInput.value).toBe(nextFolder);
    }

    for (const nextRemote of ["my-g", "my-gd", "my-gdrive"]) {
      fireEvent.input(remoteInput, { target: { value: nextRemote } });
      await Promise.resolve();
      flush();
      expect(remoteInput.value).toBe(nextRemote);
    }

    // Assert
    expect(folderInput.value).toBe("Kura/abc");
    expect(target().options?.repo_subpath).toBe("Kura/abc");
    expect(remoteInput.value).toBe("my-gdrive");
    expect(target().options?.rclone_remote).toBe("my-gdrive");
  });

  it("keeps RetentionFields and speed_limit inputs empty while cleared mid-typing and commits on new input or blur", async () => {
    // Arrange
    const profile = createDefaultProfile("work", "Work", ["/home/user/Docs"], "/backup/work");
    const [target, setTarget] = createSignal(requireTarget(profile.targets[0], "local"));
    render(() => <TargetEditor target={target()} lang="ja" onChange={setTarget} />);
    const keepLastInput = screen.getByLabelText<HTMLInputElement>("直近の履歴");
    fireEvent.click(screen.getByRole("button", { name: /高度な設定/ }));
    const speedInput = screen.getByLabelText<HTMLInputElement>("書き込み速度上限");

    // Act
    fireEvent.input(keepLastInput, { target: { value: "" } });
    await Promise.resolve();
    flush();

    // Assert
    expect(keepLastInput.value).toBe("");

    // Act
    fireEvent.input(keepLastInput, { target: { value: "14" } });
    await Promise.resolve();
    flush();

    // Assert
    expect(keepLastInput.value).toBe("14");
    expect(target().retention.keepLast).toBe(14);

    // Act
    fireEvent.input(keepLastInput, { target: { value: "" } });
    fireEvent.blur(keepLastInput);
    await Promise.resolve();
    flush();

    // Assert
    expect(keepLastInput.value).toBe("0");
    expect(target().retention.keepLast).toBe(0);

    // Act
    fireEvent.input(speedInput, { target: { value: "" } });
    await Promise.resolve();
    flush();

    // Assert
    expect(speedInput.value).toBe("");

    // Act
    fireEvent.input(speedInput, { target: { value: "512" } });
    await Promise.resolve();
    flush();

    // Assert
    expect(speedInput.value).toBe("512");
    expect(target().recovery.uploadLimitValue).toBe(512);

    // Act
    fireEvent.input(speedInput, { target: { value: "" } });
    fireEvent.blur(speedInput);
    await Promise.resolve();
    flush();

    // Assert
    expect(speedInput.value).toBe("0");
    expect(target().recovery.uploadLimitValue).toBe(0);
  });
});
