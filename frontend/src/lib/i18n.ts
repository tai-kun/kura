import enCatalog from "../../../locales/en.json";
import jaCatalog from "../../../locales/ja.json";
import koCatalog from "../../../locales/ko.json";
import zhCnCatalog from "../../../locales/zh-CN.json";
import zhTwCatalog from "../../../locales/zh-TW.json";
import type { Language } from "../types/kura";

export const SUPPORTED_LANGUAGES: ReadonlyArray<Language> = ["ja", "ko", "zh-TW", "zh-CN", "en"];

export const embeddedCatalogs: Record<Language, Record<string, string>> = {
  ja: jaCatalog,
  ko: koCatalog,
  "zh-TW": zhTwCatalog,
  "zh-CN": zhCnCatalog,
  en: enCatalog,
};

export function isSupportedLanguage(value: string): value is Language {
  return (SUPPORTED_LANGUAGES as ReadonlyArray<string>).includes(value);
}

export function getLanguageOptions(): ReadonlyArray<readonly [Language, string]> {
  return SUPPORTED_LANGUAGES.map(
    (code) => [code, embeddedCatalogs[code][`lang.name.${code}`] ?? code] as const,
  );
}

export function intlLocale(lang: Language): string {
  switch (lang) {
    case "ja": {
      return "ja-JP";
    }
    case "ko": {
      return "ko-KR";
    }
    case "zh-TW": {
      return "zh-TW";
    }
    case "zh-CN": {
      return "zh-CN";
    }
    case "en": {
      return "en-US";
    }
  }
}

export function translate(
  dict: Record<string, string>,
  key: string,
  params?: Record<string, string | number>,
): string {
  let msg = dict[key] ?? embeddedCatalogs.en[key] ?? key;
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      msg = msg.replaceAll(`{${k}}`, String(v));
    }
  }
  return msg;
}

export function tLang(
  lang: Language,
  key: string,
  params?: Record<string, string | number>,
): string {
  return translate(embeddedCatalogs[lang], key, params);
}
