import { defineConfig } from "blume";

export default defineConfig({
  title: "Kura",
  description:
    "restic と rclone を基盤にした、暗号化・重複排除対応のクロスプラットフォームバックアップクライアント",
  logo: {
    image: {
      light: "/icon.png",
      dark: "/icon.png",
      alt: "Kura",
    },
    text: "Kura",
  },
  deployment: {
    site: "https://tai-kun.github.io",
    base: "/kura",
  },
  github: {
    owner: "tai-kun",
    repo: "kura",
    branch: "main",
    dir: "website",
  },
  lastModified: "git",
  dateFormat: {
    dateStyle: "long",
    timeZone: "Asia/Tokyo",
  },
  i18n: {
    defaultLocale: "ja",
    locales: [
      { code: "ja", label: "日本語" },
      { code: "ko", label: "한국어" },
      { code: "zh-TW", label: "繁體中文" },
      { code: "zh-CN", label: "简体中文" },
      { code: "en", label: "English" },
    ],
  },
  theme: {
    mode: "system",
    accent: "blue",
    radius: "md",
    fonts: {
      display: {
        name: "Noto Sans JP",
        weights: [500, 600, 700],
      },
      body: {
        name: "Noto Sans JP",
        weights: [400, 500, 600, 700],
      },
      mono: "ibm-plex-mono",
    },
  },
  navigation: {
    repo: true,
    actions: [
      {
        label: {
          ja: "リリース",
          ko: "릴리스",
          "zh-TW": "發布版本",
          "zh-CN": "发布版本",
          en: "Releases",
        },
        href: "https://github.com/tai-kun/kura/releases",
      },
    ],
  },
  footer: {
    copyright: "© 2026 tai-kun. Released under the MIT License.",
    links: [
      {
        label: {
          ja: "はじめに",
          ko: "시작하기",
          "zh-TW": "快速入門",
          "zh-CN": "快速入门",
          en: "Getting Started",
        },
        href: "/getting-started/overview",
      },
      {
        label: {
          ja: "CLI リファレンス",
          ko: "CLI 레퍼런스",
          "zh-TW": "CLI 參考",
          "zh-CN": "CLI 参考",
          en: "CLI Reference",
        },
        href: "/reference/cli",
      },
      {
        label: {
          ja: "セキュリティ設計",
          ko: "보안 설계",
          "zh-TW": "安全性設計",
          "zh-CN": "安全性设计",
          en: "Security",
        },
        href: "/architecture/security",
      },
      {
        label: {
          ja: "リリース",
          ko: "릴리스",
          "zh-TW": "發布版本",
          "zh-CN": "发布版本",
          en: "Releases",
        },
        href: "https://github.com/tai-kun/kura/releases",
      },
    ],
    socials: {
      github: "https://github.com/tai-kun/kura",
    },
  },
});
