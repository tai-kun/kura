import type { Language, RecoveryConfig, UploadLimitUnit } from "../types/kura";

export const INPUT_LIMITS = {
  profileNameMaxLen: 120,
  pathMaxLen: 1024,
  patternMaxLen: 512,
  scheduleMaxLen: 128,
  passwordMaxLen: 16_384,
  selectionPathsMaxCount: 200,
  excludePatternsMaxCount: 500,
  includePatternsMaxCount: 200,
  pathsTextMaxLen: 65_536,
  patternsTextMaxLen: 65_536,
} as const;

export const BUILTIN_DEFAULT_EXCLUDE_PATTERNS: ReadonlyArray<string> = [
  "**/node_modules/",
  "**/*.tmp",
  "**/target/",
];

export const UPLOAD_LIMIT_UNITS: ReadonlyArray<UploadLimitUnit> = ["kbps", "Mbps", "KiB", "MiB"];

export const DEFAULT_GDRIVE_UPLOAD_LIMIT = {
  value: 10,
  unit: "Mbps" as UploadLimitUnit,
  kib: 1220,
};

export interface UploadLimitDisplay {
  value: number;
  unit: UploadLimitUnit;
}

const MAX_UPLOAD_LIMIT_KIB = 10_000_000;

/**
 * Converts a user-facing upload speed limit into KiB/s using floor rounding,
 * clamping positive values to [1, 10_000_000] to match backend validation.
 */
export function convertUploadLimitToKiB(value: number, unit: UploadLimitUnit): number {
  if (!Number.isFinite(value) || value <= 0) {
    return 0;
  }

  let rawKiB: number;
  switch (unit) {
    case "kbps": {
      rawKiB = (value * 1000) / 8192;
      break;
    }
    case "Mbps": {
      rawKiB = (value * 1_000_000) / 8192;
      break;
    }
    case "KiB": {
      rawKiB = value;
      break;
    }
    case "MiB": {
      rawKiB = value * 1024;
      break;
    }
  }

  const floored = Math.floor(rawKiB);
  return Math.min(MAX_UPLOAD_LIMIT_KIB, Math.max(1, floored));
}

/**
 * Resolves the display value and unit for a target's upload speed limit,
 * falling back to raw KiB/s when no unit preference is stored.
 */
export function resolveUploadLimitDisplay(recovery: RecoveryConfig): UploadLimitDisplay {
  if (recovery.uploadLimitUnit && typeof recovery.uploadLimitValue === "number") {
    return {
      value: recovery.uploadLimitValue,
      unit: recovery.uploadLimitUnit,
    };
  }
  return {
    value: recovery.uploadLimitKiB,
    unit: "KiB",
  };
}

/**
 * Splits a multi-line config textarea into active entries,
 * ignoring blank lines and `#`-prefixed comment lines.
 */
export function parseConfigLines(rawText: string): Array<string> {
  const result: Array<string> = [];
  for (const rawLine of rawText.split(/\r?\n/)) {
    const trimmed = rawLine.trim();
    if (trimmed.length === 0 || trimmed.startsWith("#")) {
      continue;
    }
    result.push(trimmed);
  }
  return result;
}

export function validateTextareaRawSize(
  rawText: string,
  maxChars: number,
  fieldLabelJa: string,
  fieldLabelEn: string,
  lang: Language,
): string | null {
  if (rawText.length > maxChars) {
    return lang === "ja"
      ? `${fieldLabelJa}の入力全体（コメント含む）は最大 ${maxChars.toLocaleString("ja-JP")} 文字までです（現在 ${rawText.length.toLocaleString("ja-JP")} 文字）。`
      : `Total ${fieldLabelEn} text (including comments) cannot exceed ${maxChars.toLocaleString("en-US")} characters (currently ${rawText.length.toLocaleString("en-US")}).`;
  }
  return null;
}

export function validateLineItems(
  items: ReadonlyArray<string>,
  maxCount: number,
  maxItemLen: number,
  fieldLabelJa: string,
  fieldLabelEn: string,
  lang: Language,
): string | null {
  const isJa = lang === "ja";
  if (items.length > maxCount) {
    return isJa
      ? `${fieldLabelJa}は最大 ${maxCount} 件まで指定できます（現在 ${items.length} 件）。`
      : `${fieldLabelEn} cannot exceed ${maxCount} entries (currently ${items.length}).`;
  }
  const tooLong = items.find((item) => item.length > maxItemLen);
  if (tooLong) {
    return isJa
      ? `${fieldLabelJa}の各行は ${maxItemLen} 文字以内で入力してください。`
      : `Each entry in ${fieldLabelEn} must not exceed ${maxItemLen} characters.`;
  }
  return null;
}
