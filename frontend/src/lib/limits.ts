import type { Language } from "../types/kura";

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
