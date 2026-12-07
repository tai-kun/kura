import { describe, expect, it } from "vite-plus/test";
import type { RecoveryConfig } from "../types/kura";
import {
  DEFAULT_GDRIVE_UPLOAD_LIMIT,
  INPUT_LIMITS,
  UPLOAD_LIMIT_UNITS,
  convertUploadLimitToKiB,
  parseConfigLines,
  resolveUploadLimitDisplay,
  validateLineItems,
  validateTextareaRawSize,
} from "./limits";

describe("INPUT_LIMITS, parseConfigLines & validation", () => {
  it("ignores blank lines and #-prefixed comment lines", () => {
    // Arrange
    const raw = [
      "# Work folders",
      "  # Indented comment",
      "/home/user/Work",
      "",
      "  /home/user/Notes  ",
      "#/home/user/CommentedOut",
    ].join("\n");

    // Act & Assert
    expect(parseConfigLines(raw)).toEqual(["/home/user/Work", "/home/user/Notes"]);
  });

  it("enforces raw textarea size limit including comments", () => {
    // Arrange
    const hugeComments = `# ${"a".repeat(INPUT_LIMITS.pathsTextMaxLen)}`;

    // Act
    const err = validateTextareaRawSize(
      hugeComments,
      INPUT_LIMITS.pathsTextMaxLen,
      "対象のフォルダー",
      "Target folders",
      "ja",
    );

    // Assert
    expect(err).not.toBeNull();
    expect(err).toContain("65,536");
  });

  it("allows up to maxCount items and rejects exceeding maxCount", () => {
    // Arrange
    const exactMax = Array.from(
      { length: INPUT_LIMITS.selectionPathsMaxCount },
      (_, i) => `/home/user/dir-${i}`,
    );

    // Act & Assert
    expect(
      validateLineItems(
        exactMax,
        INPUT_LIMITS.selectionPathsMaxCount,
        INPUT_LIMITS.pathMaxLen,
        "対象のフォルダー",
        "Target folders",
        "ja",
      ),
    ).toBeNull();

    const overMax = [...exactMax, "/home/user/overflow"];
    const err = validateLineItems(
      overMax,
      INPUT_LIMITS.selectionPathsMaxCount,
      INPUT_LIMITS.pathMaxLen,
      "対象のフォルダー",
      "Target folders",
      "ja",
    );
    expect(err).toContain("200");
  });

  it("rejects any single line exceeding maxItemLen", () => {
    // Arrange
    const tooLong = ["a".repeat(INPUT_LIMITS.patternMaxLen + 1)];

    // Act
    const err = validateLineItems(
      tooLong,
      INPUT_LIMITS.excludePatternsMaxCount,
      INPUT_LIMITS.patternMaxLen,
      "除外パターン",
      "Exclusion patterns",
      "ja",
    );

    // Assert
    expect(err).toContain("512");
  });
});

describe("upload speed limit conversion and display resolution", () => {
  it("exposes supported units and Google Drive default limit consistently", () => {
    // Assert
    expect(UPLOAD_LIMIT_UNITS).toEqual(["kbps", "Mbps", "KiB", "MiB"]);
    expect(DEFAULT_GDRIVE_UPLOAD_LIMIT).toEqual({ value: 10, unit: "Mbps", kib: 1220 });
    expect(
      convertUploadLimitToKiB(DEFAULT_GDRIVE_UPLOAD_LIMIT.value, DEFAULT_GDRIVE_UPLOAD_LIMIT.unit),
    ).toBe(DEFAULT_GDRIVE_UPLOAD_LIMIT.kib);
  });

  it("returns 0 for zero, negative, NaN, and non-finite inputs", () => {
    // Act & Assert
    expect(convertUploadLimitToKiB(0, "Mbps")).toBe(0);
    expect(convertUploadLimitToKiB(0, "KiB")).toBe(0);
    expect(convertUploadLimitToKiB(-10, "Mbps")).toBe(0);
    expect(convertUploadLimitToKiB(-1, "kbps")).toBe(0);
    expect(convertUploadLimitToKiB(Number.NaN, "KiB")).toBe(0);
    expect(convertUploadLimitToKiB(Number.POSITIVE_INFINITY, "MiB")).toBe(0);
    expect(convertUploadLimitToKiB(Number.NEGATIVE_INFINITY, "kbps")).toBe(0);
  });

  it("converts kbps, Mbps, KiB, and MiB to KiB/s using floor rounding", () => {
    // Act & Assert
    expect(convertUploadLimitToKiB(8192, "kbps")).toBe(1000);
    expect(convertUploadLimitToKiB(100, "kbps")).toBe(12);
    expect(convertUploadLimitToKiB(10, "Mbps")).toBe(1220);
    expect(convertUploadLimitToKiB(100, "Mbps")).toBe(12_207);
    expect(convertUploadLimitToKiB(512.9, "KiB")).toBe(512);
    expect(convertUploadLimitToKiB(4, "MiB")).toBe(4096);
    expect(convertUploadLimitToKiB(1.5, "MiB")).toBe(1536);
  });

  it("clamps positive values below 1 KiB/s up to 1 KiB/s", () => {
    // Act & Assert
    expect(convertUploadLimitToKiB(1, "kbps")).toBe(1);
    expect(convertUploadLimitToKiB(8, "kbps")).toBe(1);
    expect(convertUploadLimitToKiB(0.001, "Mbps")).toBe(1);
    expect(convertUploadLimitToKiB(0.5, "KiB")).toBe(1);
  });

  it("clamps oversized values to the 10_000_000 KiB/s upper bound", () => {
    // Act & Assert
    expect(convertUploadLimitToKiB(20_000, "MiB")).toBe(10_000_000);
    expect(convertUploadLimitToKiB(100_000, "Mbps")).toBe(10_000_000);
    expect(convertUploadLimitToKiB(15_000_000, "KiB")).toBe(10_000_000);
  });

  it("resolves display value and unit from stored preference or falls back to KiB", () => {
    // Arrange
    const baseRecovery: RecoveryConfig = {
      autoUnlockStaleMinutes: 60,
      retryMaxAttempts: 3,
      retryInitialDelaySec: 5,
      uploadLimitKiB: 1220,
    };

    // Act & Assert
    expect(resolveUploadLimitDisplay(baseRecovery)).toEqual({ value: 1220, unit: "KiB" });
    expect(
      resolveUploadLimitDisplay({
        ...baseRecovery,
        uploadLimitValue: 10,
        uploadLimitUnit: "Mbps",
      }),
    ).toEqual({ value: 10, unit: "Mbps" });
    expect(
      resolveUploadLimitDisplay({
        ...baseRecovery,
        uploadLimitKiB: 0,
        uploadLimitValue: 0,
        uploadLimitUnit: "MiB",
      }),
    ).toEqual({ value: 0, unit: "MiB" });
  });
});
