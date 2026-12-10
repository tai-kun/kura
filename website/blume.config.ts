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
    locales: [{ code: "ja", label: "日本語" }],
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
        label: "リリース",
        href: "https://github.com/tai-kun/kura/releases",
      },
    ],
  },
  footer: {
    copyright: "© 2026 tai-kun. Released under the MIT License.",
    links: [
      {
        label: "はじめに",
        href: "/getting-started/overview",
      },
      {
        label: "CLI リファレンス",
        href: "/reference/cli",
      },
      {
        label: "セキュリティ設計",
        href: "/architecture/security",
      },
      {
        label: "リリース",
        href: "https://github.com/tai-kun/kura/releases",
      },
    ],
    socials: {
      github: "https://github.com/tai-kun/kura",
    },
  },
});
