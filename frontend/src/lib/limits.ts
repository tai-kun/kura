import type { Language } from "../types/kura";

export const INPUT_LIMITS = {
  profileNameMaxLen: 120,
  pathMaxLen: 1024,
  patternMaxLen: 512,
  scheduleMaxLen: 128,
  passwordMaxLen: 256,
  selectionPathsMaxCount: 200,
  excludePatternsMaxCount: 500,
  includePatternsMaxCount: 200,
} as const;

export const BUILTIN_DEFAULT_EXCLUDE_PATTERNS: ReadonlyArray<string> = [
  "**/node_modules/",
  "**/*.tmp",
  "**/target/",
];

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
