import { cleanup, fireEvent, render, screen } from "@testing-library/react";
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
    const gdrive = requireTarget(profile.targets[1], "gdrive");

    const detachedGDrive = {
      ...gdrive,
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

    render(
      <TargetEditor target={detachedGDrive} primary={primary} lang="ja" onChange={onChange} />,
    );

    // Act
    const foldersTextarea = screen.getByLabelText("gdrive 対象のフォルダー");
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
    const gdrive = requireTarget(profile.targets[1], "gdrive");

    // Act
    render(<TargetEditor target={gdrive} primary={primary} lang="ja" onChange={() => {}} />);

    // Assert
    expect(screen.getByText(/基本の保存先と同期中です/)).toBeTruthy();
  });

  it("reveals mount check path, force-include patterns, and upload cap inside Advanced settings collapsible", () => {
    // Arrange
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/var/backups/kura/work",
    );
    const local = requireTarget(profile.targets[0], "local");

    render(<TargetEditor target={local} primary={local} lang="ja" onChange={() => {}} />);

    // Assert collapsed initially
    const advTrigger = screen.getByRole("button", { name: /高度な設定/ });
    expect(advTrigger.getAttribute("aria-expanded")).toBe("false");

    // Act
    fireEvent.click(advTrigger);

    // Assert expanded
    expect(advTrigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("接続確認パス（任意）")).toBeTruthy();
    expect(screen.getByLabelText("local 強制対象パターン")).toBeTruthy();
    expect(screen.getByText(/通信速度上限/)).toBeTruthy();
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
    render(<TargetEditor target={target} lang="ja" onChange={() => {}} />);

    // Act
    const helpBtn = screen.getByRole("button", { name: "rclone リモート名のヘルプ" });
    fireEvent.click(helpBtn);

    // Assert
    expect(screen.getByText("rclone リモート名とは")).toBeTruthy();
    expect(screen.getByText(/専用 rclone\.conf 内のセクション名/)).toBeTruthy();
  });
});
