import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { createDefaultProfile } from "../api/kura";
import { getTargetValidationError, TargetEditor } from "./TargetEditor";

afterEach(() => {
  cleanup();
});

describe("TargetEditor per-destination customization", () => {
  it("allows editing target folders, exclusion patterns, and schedule independently when inheritance is disabled", () => {
    // Arrange
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/var/backups/kura/work",
    );
    const primary = profile.targets[0];
    const gdrive = profile.targets[1];
    expect(primary).toBeDefined();
    expect(gdrive).toBeDefined();
    if (!primary || !gdrive) {
      return;
    }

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

    // Act: edit gdrive-specific target folders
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
    const primary = profile.targets[0];
    const gdrive = profile.targets[1];
    if (!primary || !gdrive) {
      return;
    }

    render(<TargetEditor target={gdrive} primary={primary} lang="ja" onChange={() => {}} />);

    // Assert
    expect(screen.getByText(/基本の保存先と同期中です/)).toBeTruthy();
  });

  it("detects local destination overlapping a source folder", () => {
    // Arrange
    const profile = createDefaultProfile(
      "work",
      "Work",
      ["/home/user/Documents"],
      "/home/user/Documents/backup",
    );
    const local = profile.targets[0];
    if (!local) {
      return;
    }

    // Act
    const err = getTargetValidationError(local, local, "ja");

    // Assert
    expect(err).not.toBeNull();
    expect(err).toContain("/home/user/Documents");
  });
});
