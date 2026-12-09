const root = document.documentElement;
const darkMedia = window.matchMedia("(prefers-color-scheme: dark)");

function isEffectiveDark() {
  const current = root.getAttribute("data-theme");
  return current ? current === "dark" : darkMedia.matches;
}

function readSiteTheme() {
  try {
    return localStorage.getItem("kura-site-theme");
  } catch {
    return null;
  }
}

function writeSiteTheme(theme) {
  try {
    localStorage.setItem("kura-site-theme", theme);
  } catch {
    return;
  }
}

const savedTheme = readSiteTheme();
if (savedTheme === "dark" || savedTheme === "light") {
  root.setAttribute("data-theme", savedTheme);
}

const themeToggle = document.getElementById("theme-toggle");
if (themeToggle) {
  themeToggle.addEventListener("click", () => {
    const next = isEffectiveDark() ? "light" : "dark";
    root.setAttribute("data-theme", next);
    writeSiteTheme(next);
  });
}

const menuToggle = document.getElementById("menu-toggle");
const mobileNav = document.getElementById("mobile-nav");

function setMobileNavOpen(open) {
  if (!menuToggle || !mobileNav) {
    return;
  }
  menuToggle.setAttribute("aria-expanded", String(open));
  menuToggle.setAttribute("aria-label", open ? "メニューを閉じる" : "メニューを開く");
  mobileNav.hidden = !open;
}

if (menuToggle && mobileNav) {
  menuToggle.addEventListener("click", () => {
    const isOpen = menuToggle.getAttribute("aria-expanded") === "true";
    setMobileNavOpen(!isOpen);
  });

  mobileNav.querySelectorAll("a").forEach((link) => {
    link.addEventListener("click", () => setMobileNavOpen(false));
  });

  window.matchMedia("(min-width: 901px)").addEventListener("change", (e) => {
    if (e.matches) {
      setMobileNavOpen(false);
    }
  });
}

const shots = {
  dashboard: {
    src: "./images/dashboard.png",
    alt: "Kura ホーム画面",
    title: "ホーム",
    detail:
      "バックアップ設定ごとのローカル保存先・Google ドライブ同期の状態、前回実行・次回予定、「今すぐバックアップ」／「今すぐ同期」、開いている履歴（マウント）件数を一目で確認できます。",
  },
  restore: {
    src: "./images/restore.png",
    alt: "Kura 復元・比較画面",
    title: "復元・比較",
    detail:
      "リサイズ可能な分割画面で過去の履歴からファイルを絞り込み・復元できます。番号付き 2 時点の差分比較、フォルダーとして開くマウント参照、Google ドライブからの取得にも対応しています。",
  },
  profiles: {
    src: "./images/profiles.png",
    alt: "Kura バックアップ設定画面",
    title: "バックアップ設定",
    detail:
      "パソコン・外付けドライブを基本の保存先とし、必要に応じて Google ドライブへの暗号化ミラーを追加構成。対象ファイルの事前確認や古い履歴の削除予定確認、設定の書き出しも行えます。",
  },
  diagnostics: {
    src: "./images/diagnostics.png",
    alt: "Kura 履歴・診断画面",
    title: "履歴・診断",
    detail:
      "列フィルター・日付範囲カレンダー・選択削除・詳細ログに対応した実行履歴と、restic・rclone（耐量子 TLS）・FUSE・スケジューラーの動作診断、匿名化診断 ZIP・リカバリーシート出力を提供します。",
  },
};

function renderShotCaption(container, title, detail) {
  container.textContent = "";
  const strong = document.createElement("strong");
  strong.textContent = title;
  container.append(strong, document.createTextNode(` — ${detail}`));
}

const activeImg = document.getElementById("active-shot-img");
const activeCaption = document.getElementById("active-shot-caption");
document.querySelectorAll(".gallery-tab").forEach((btn) => {
  btn.addEventListener("click", () => {
    const item = shots[btn.dataset.shot];
    if (!item || !activeImg || !activeCaption) {
      return;
    }
    document
      .querySelectorAll(".gallery-tab")
      .forEach((b) => b.setAttribute("aria-selected", "false"));
    btn.setAttribute("aria-selected", "true");
    activeImg.src = item.src;
    activeImg.alt = item.alt;
    renderShotCaption(activeCaption, item.title, item.detail);
  });
});

document.querySelectorAll(".os-tab").forEach((btn) => {
  btn.addEventListener("click", () => {
    const os = btn.dataset.os;
    document.querySelectorAll(".os-tab").forEach((b) => b.setAttribute("aria-selected", "false"));
    btn.setAttribute("aria-selected", "true");
    document.querySelectorAll(".os-panel").forEach((panel) => {
      panel.hidden = panel.dataset.osPanel !== os;
    });
  });
});

const lightbox = document.getElementById("lightbox");
const lightboxImg = document.getElementById("lightbox-img");
const lightboxLabel = document.getElementById("lightbox-label");
const lightboxClose = document.getElementById("lightbox-close");
let lastFocused = null;

function closeLightbox() {
  if (!lightbox) {
    return;
  }
  lightbox.classList.remove("open");
  if (lastFocused && typeof lastFocused.focus === "function") {
    lastFocused.focus();
  }
}

document.querySelectorAll('img[data-zoom="true"]').forEach((img) => {
  img.addEventListener("click", () => {
    if (!lightbox || !lightboxImg || !lightboxLabel || !lightboxClose) {
      return;
    }
    lastFocused = document.activeElement;
    lightboxImg.src = img.src;
    lightboxImg.alt = img.alt;
    lightboxLabel.textContent = img.alt;
    lightbox.classList.add("open");
    lightboxClose.focus();
  });
});

if (lightboxClose) {
  lightboxClose.addEventListener("click", closeLightbox);
}
if (lightbox) {
  lightbox.addEventListener("click", (e) => {
    if (e.target === lightbox) {
      closeLightbox();
    }
  });
}
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") {
    return;
  }
  if (lightbox && lightbox.classList.contains("open")) {
    closeLightbox();
    return;
  }
  if (menuToggle && menuToggle.getAttribute("aria-expanded") === "true") {
    setMobileNavOpen(false);
    menuToggle.focus();
  }
});
