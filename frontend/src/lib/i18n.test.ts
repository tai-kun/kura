import { describe, expect, it } from "vite-plus/test";
import {
  SUPPORTED_LANGUAGES,
  embeddedCatalogs,
  getLanguageOptions,
  intlLocale,
  isSupportedLanguage,
  tLang,
  translate,
} from "./i18n";

const PLACEHOLDER_RE = /\{([a-zA-Z0-9_]+)\}/g;

function extractPlaceholders(value: string): Array<string> {
  return [...value.matchAll(PLACEHOLDER_RE)].map((m) => m[1]).sort();
}

describe("i18n catalogs & language selector", () => {
  it("exposes supported languages in the exact required order", () => {
    expect(SUPPORTED_LANGUAGES).toEqual(["ja", "ko", "zh-TW", "zh-CN", "en"]);
    expect(getLanguageOptions()).toEqual([
      ["ja", "日本語"],
      ["ko", "한국어"],
      ["zh-TW", "繁體中文"],
      ["zh-CN", "简体中文"],
      ["en", "English"],
    ]);
  });

  it("validates supported language codes", () => {
    for (const lang of SUPPORTED_LANGUAGES) {
      expect(isSupportedLanguage(lang)).toBe(true);
    }
    expect(isSupportedLanguage("fr")).toBe(false);
    expect(isSupportedLanguage("zh")).toBe(false);
    expect(isSupportedLanguage("")).toBe(false);
  });

  it("keeps 100% key parity and placeholder parity across all 5 locale files", () => {
    const baseKeys = Object.keys(embeddedCatalogs.ja).sort();
    expect(baseKeys.length).toBeGreaterThan(500);

    for (const lang of SUPPORTED_LANGUAGES) {
      const catalog = embeddedCatalogs[lang];
      expect(Object.keys(catalog).sort()).toEqual(baseKeys);
      for (const key of baseKeys) {
        const val = catalog[key];
        expect(typeof val).toBe("string");
        expect(val.trim().length).toBeGreaterThan(0);
        expect(extractPlaceholders(val)).toEqual(extractPlaceholders(embeddedCatalogs.ja[key]));
      }
    }
  });

  it("interpolates placeholders and falls back cleanly", () => {
    expect(tLang("ja", "dashboard.approx_bytes", { bytes: "12 MiB" })).toBe("約 12 MiB");
    expect(tLang("ko", "dashboard.approx_bytes", { bytes: "12 MiB" })).toContain("12 MiB");
    expect(tLang("zh-TW", "dashboard.approx_bytes", { bytes: "12 MiB" })).toContain("12 MiB");
    expect(tLang("zh-CN", "dashboard.approx_bytes", { bytes: "12 MiB" })).toContain("12 MiB");
    expect(tLang("en", "dashboard.approx_bytes", { bytes: "12 MiB" })).toBe("~12 MiB");

    expect(translate({}, "nav.dashboard")).toBe(embeddedCatalogs.en["nav.dashboard"]);
    expect(translate({}, "nonexistent.key")).toBe("nonexistent.key");
  });

  it("maps every supported language to an Intl locale", () => {
    expect(intlLocale("ja")).toBe("ja-JP");
    expect(intlLocale("ko")).toBe("ko-KR");
    expect(intlLocale("zh-TW")).toBe("zh-TW");
    expect(intlLocale("zh-CN")).toBe("zh-CN");
    expect(intlLocale("en")).toBe("en-US");
  });
});
