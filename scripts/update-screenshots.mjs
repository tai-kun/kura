import crypto from "node:crypto";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { execFileSync, spawn } from "node:child_process";

const repoDir = path.resolve(import.meta.dirname, "..");
const distDir = path.join(repoDir, "frontend", "dist");
const outDir = path.join(repoDir, "docs", "images");
const auditDir = path.join(outDir, "audit");
const jaLocale = JSON.parse(fs.readFileSync(path.join(repoDir, "locales", "ja.json"), "utf8"));
const enLocale = JSON.parse(fs.readFileSync(path.join(repoDir, "locales", "en.json"), "utf8"));

function detectAppVersion() {
  if (process.env.KURA_VERSION) {
    return process.env.KURA_VERSION.trim();
  }
  try {
    return execFileSync("git", ["describe", "--tags", "--abbrev=0"], {
      cwd: repoDir,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
  } catch {
    return "0.2.1";
  }
}

function nextDemoVersion(appVersion) {
  const m = /^v?(\d+)\.(\d+)\.(\d+)$/.exec(appVersion);
  if (!m) {
    return "v0.7.0";
  }
  const prefix = appVersion.startsWith("v") ? "v" : "";
  return `${prefix}${m[1]}.${m[2]}.${Number(m[3]) + 1}`;
}

function findChromiumBinary() {
  const candidates = [
    process.env.KURA_CHROMIUM_BIN,
    "chromium",
    "chromium-browser",
    "google-chrome",
    "google-chrome-stable",
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
  ].filter(Boolean);

  for (const bin of candidates) {
    if (bin.includes("/") && fs.existsSync(bin)) {
      return bin;
    }
    try {
      execFileSync("which", [bin], { stdio: "ignore" });
      return bin;
    } catch {
      continue;
    }
  }
  throw new Error(
    "Chromium or Google Chrome was not found in PATH. Set KURA_CHROMIUM_BIN or install chromium."
  );
}

function buildAppHtml(appVersion, { empty = false, theme = "light", pqTlsReady = true, updateAvailable = false } = {}) {
  const assetsDir = path.join(distDir, "assets");
  if (!fs.existsSync(assetsDir)) {
    throw new Error("frontend/dist/assets not found. Run 'mise run build:frontend' first.");
  }
  const files = fs.readdirSync(assetsDir);
  const cssFile = files.find((f) => f.startsWith("index-") && f.endsWith(".css"));
  const jsFile = files.find((f) => f.startsWith("index-") && f.endsWith(".js"));
  if (!cssFile || !jsFile) {
    throw new Error("Built frontend index CSS/JS bundles not found in frontend/dist/assets.");
  }

  let css = fs.readFileSync(path.join(assetsDir, cssFile), "utf8");
  css = css.replace(/url\(\/assets\/([^)]+\.woff2)\)/g, (match, fname) => {
    const fontPath = path.join(assetsDir, fname);
    if (!fs.existsSync(fontPath)) {
      return match;
    }
    return `url(data:font/woff2;base64,${fs.readFileSync(fontPath).toString("base64")})`;
  });
  const js = fs.readFileSync(path.join(assetsDir, jsFile), "utf8");

  const mockWails = `(() => {
    try {
      window.localStorage.setItem("kura:lang", "ja");
      window.localStorage.setItem("kura:theme:v1", ${JSON.stringify(theme)});
    } catch {}
    const DEMO_EMPTY = ${JSON.stringify(empty)};
    const DEMO_PQ_TLS = ${JSON.stringify(pqTlsReady)};
    const DEMO_UPDATE_AVAILABLE = ${JSON.stringify(updateAvailable)};
    const DEMO_VERSION = ${JSON.stringify(appVersion)};
    const DEMO_JA = ${JSON.stringify(jaLocale)};
    const DEMO_EN = ${JSON.stringify(enLocale)};
    const DEMO_PROFILES = DEMO_EMPTY ? [] : [
      {
        id: "work-docs",
        name: "仕事用ドキュメント",
        enabled: true,
        embedConfigInRepo: true,
        targets: [
          {
            id: "local-ssd",
            type: "local",
            primary: true,
            mode: "read_write",
            enabled: true,
            schedule: "*-*-* 03:00:00",
            passwordKeyringKey: "kura:profile:work-docs:local-ssd",
            options: { repo_path: "~/Backups/kura/work-docs", mount_point: "", marker_file: ".kura-target" },
            selection: {
              paths: ["~/Documents", "~/Projects/kura"],
              respectGitignore: true,
              includeGitDir: true,
              useGlobalGitignore: false,
              include: ["**/.env", "**/.env.local"],
              exclude: ["**/node_modules/", "**/*.tmp", "**/target/"],
            },
            retention: { groupBy: "tags", keepLast: 5, keepDaily: 14, keepWeekly: 8, keepMonthly: 12, minKeepGuard: 1 },
            maintenance: { pruneSchedule: "Sun *-*-* 03:00:00", checkSchedule: "*-*-01 04:00:00", checkReadDataSubset: "10%" },
            recovery: { autoUnlockStaleMinutes: 30, retryMaxAttempts: 4, retryInitialDelaySec: 5, uploadLimitKiB: 0 },
          },
          {
            id: "gdrive-work",
            type: "gdrive",
            primary: false,
            mode: "read_write",
            enabled: true,
            schedule: "*-*-* 04:00:00",
            passwordKeyringKey: "kura:profile:work-docs:gdrive-work",
            inheritSelection: true,
            inheritRetention: true,
            options: { rclone_remote: "kura-gdrive", repo_subpath: "KuraBackups/work-docs", custom_client_id_enabled: false },
            selection: { paths: [], respectGitignore: true, includeGitDir: true, useGlobalGitignore: false, include: [], exclude: [] },
            retention: { groupBy: "tags", keepLast: 3, keepDaily: 7, keepWeekly: 4, keepMonthly: 6, minKeepGuard: 1 },
            maintenance: { pruneSchedule: "Sun *-*-* 04:00:00", checkSchedule: "*-*-15 04:30:00", checkReadDataSubset: "5%" },
            recovery: { autoUnlockStaleMinutes: 30, retryMaxAttempts: 5, retryInitialDelaySec: 10, uploadLimitKiB: 4096 },
          },
        ],
      },
      {
        id: "photo-library",
        name: "写真ライブラリ",
        enabled: true,
        embedConfigInRepo: true,
        targets: [
          {
            id: "local-hdd",
            type: "local",
            primary: true,
            mode: "read_write",
            enabled: true,
            schedule: "Sun *-*-* 02:30:00",
            passwordKeyringKey: "kura:profile:photo-library:local-hdd",
            options: { repo_path: "/mnt/backup/kura/photos", mount_point: "/mnt/backup", marker_file: ".kura-target" },
            selection: {
              paths: ["~/Pictures"],
              respectGitignore: true,
              includeGitDir: false,
              useGlobalGitignore: false,
              include: [],
              exclude: ["**/*.tmp"],
            },
            retention: { groupBy: "tags", keepLast: 5, keepDaily: 14, keepWeekly: 8, keepMonthly: 12, minKeepGuard: 1 },
            maintenance: { pruneSchedule: "Sun *-*-* 03:00:00", checkSchedule: "*-*-01 04:00:00", checkReadDataSubset: "10%" },
            recovery: { autoUnlockStaleMinutes: 30, retryMaxAttempts: 4, retryInitialDelaySec: 5, uploadLimitKiB: 0 },
          },
          {
            id: "gdrive-photo",
            type: "gdrive",
            primary: false,
            mode: "restore_only",
            enabled: true,
            schedule: "",
            passwordKeyringKey: "kura:profile:photo-library:gdrive-photo",
            inheritSelection: true,
            inheritRetention: true,
            options: { rclone_remote: "kura-gdrive", repo_subpath: "KuraBackups/photos", custom_client_id_enabled: false },
            selection: { paths: [], respectGitignore: true, includeGitDir: false, useGlobalGitignore: false, include: [], exclude: [] },
            retention: { groupBy: "tags", keepLast: 3, keepDaily: 7, keepWeekly: 4, keepMonthly: 6, minKeepGuard: 1 },
            maintenance: { pruneSchedule: "Sun *-*-* 04:00:00", checkSchedule: "*-*-15 04:30:00", checkReadDataSubset: "5%" },
            recovery: { autoUnlockStaleMinutes: 30, retryMaxAttempts: 5, retryInitialDelaySec: 10, uploadLimitKiB: 4096 },
          },
        ],
      },
    ];
    const DEMO_RUNS = DEMO_EMPTY ? [] : [
      { id: "r1", profileId: "work-docs", targetId: "local-ssd", operation: "backup", triggerSource: "schedule", status: "success", startedAt: "2026-12-04T03:00:00+09:00", finishedAt: "2026-12-04T03:01:12+09:00", filesNew: 14, filesChanged: 8, filesUnmodified: 1240, bytesAdded: 48234496, bytesProcessed: 4294967296, skippedCount: 0 },
      { id: "r2", profileId: "work-docs", targetId: "gdrive-work", operation: "backup", triggerSource: "schedule", status: "success", startedAt: "2026-12-04T04:00:00+09:00", finishedAt: "2026-12-04T04:02:05+09:00", filesNew: 14, filesChanged: 8, filesUnmodified: 1240, bytesAdded: 48234496, bytesProcessed: 4294967296, skippedCount: 0 },
      { id: "r3", profileId: "photo-library", targetId: "local-hdd", operation: "backup", triggerSource: "schedule", status: "warning", startedAt: "2026-12-01T02:30:00+09:00", finishedAt: "2026-12-01T02:44:10+09:00", filesNew: 320, filesChanged: 0, filesUnmodified: 18400, bytesAdded: 2147483648, bytesProcessed: 180388626432, skippedCount: 1, errorCode: "error.backup.partial_warning", detailLog: ${JSON.stringify("{\"time\":\"2026-12-01T02:30:00.120+09:00\",\"level\":\"info\",\"source\":\"kura\",\"event\":\"run_started\",\"msg\":\"backup started\",\"attrs\":{\"profile\":\"photo-library\",\"target\":\"local-hdd\",\"repo\":\"/mnt/backup/kura/photos\"}}\n{\"time\":\"2026-12-01T02:30:01.480+09:00\",\"level\":\"info\",\"source\":\"restic\",\"event\":\"scan_started\",\"msg\":\"scanning source directories\",\"attrs\":{\"paths\":[\"~/Pictures\"]}}\n{\"time\":\"2026-12-01T02:36:18.904+09:00\",\"level\":\"warn\",\"source\":\"restic\",\"event\":\"item_error\",\"item\":\"~/Pictures/raw/IMG_20261201_0042.dng\",\"msg\":\"~/Pictures/raw/IMG_20261201_0042.dng: permission denied\"}\n{\"time\":\"2026-12-01T02:44:09.712+09:00\",\"level\":\"warn\",\"source\":\"restic\",\"event\":\"summary\",\"msg\":\"incomplete snapshot saved (1 unreadable file skipped)\",\"attrs\":{\"files_new\":320,\"files_unmodified\":18400,\"skipped\":1,\"exit_code\":3}}\n{\"time\":\"2026-12-01T02:44:10.005+09:00\",\"level\":\"warn\",\"source\":\"kura\",\"event\":\"run_finished\",\"error_code\":\"error.backup.partial_warning\",\"msg\":\"restic exit code: 3 (incomplete snapshot saved)\",\"attrs\":{\"exit_code\":3}}")} },
      { id: "r4", profileId: "work-docs", targetId: "local-ssd", operation: "check", triggerSource: "schedule", status: "success", startedAt: "2026-11-28T05:00:00+09:00", finishedAt: "2026-11-28T05:02:18+09:00", filesNew: 0, filesChanged: 0, filesUnmodified: 0, bytesAdded: 0, bytesProcessed: 0, skippedCount: 0 },
    ];
    const DEMO_SNAPSHOTS = [
      { id: "8f2a91c4abcdef12", shortId: "8f2a91c4", time: "2026-12-04T03:00:00+09:00", hostname: "thinkpad-trixie", username: "tai", paths: ["~/Documents", "~/Projects/kura"], tags: ["kura"], size: 4294967296 },
      { id: "5d91b7e0abcdef12", shortId: "5d91b7e0", time: "2026-12-03T03:00:00+09:00", hostname: "thinkpad-trixie", username: "tai", paths: ["~/Documents", "~/Projects/kura"], tags: ["kura"], size: 4246732800 },
      { id: "2a74c0f8abcdef12", shortId: "2a74c0f8", time: "2026-12-02T03:00:00+09:00", hostname: "thinkpad-trixie", username: "tai", paths: ["~/Documents", "~/Projects/kura"], tags: ["kura"], size: 4187593114 },
    ];
    const DEMO_FILES = [
      { path: "~/Documents/architecture-notes.md", type: "file", size: 24576, mtime: "2026-12-04T02:10:00+09:00" },
      { path: "~/Documents/2026-tax-receipts.pdf", type: "file", size: 1887437, mtime: "2026-12-03T18:20:00+09:00" },
      { path: "~/Documents/ssh-keys-backup.age", type: "file", size: 4096, mtime: "2026-11-29T10:05:00+09:00" },
      { path: "~/Projects/kura/docs/spec.md", type: "file", size: 42291, mtime: "2026-12-04T01:40:00+09:00" },
      { path: "~/Projects/kura/config.toml", type: "file", size: 2150, mtime: "2026-12-04T01:30:00+09:00" },
    ];
    window.wails = {
      Call: {
        ByName: async (method, ...args) => {
          const short = method.split(".").slice(-2).join(".");
          switch (short) {
            case "ProfileService.ListProfiles": return DEMO_PROFILES;
            case "BackupService.ListRuns": return DEMO_RUNS;
            case "BackupService.RunNow":
            case "BackupService.RunNowWithKey": {
              const [profileId, targetId] = args;
              if (targetId === "gdrive-work") {
                return {
                  id: "r-demo-warn",
                  profileId: profileId || "work-docs",
                  targetId: "gdrive-work",
                  operation: "backup",
                  triggerSource: "manual",
                  status: "warning",
                  startedAt: "2026-12-06T18:10:00+09:00",
                  finishedAt: "2026-12-06T18:14:00+09:00",
                  filesNew: 5,
                  filesChanged: 2,
                  filesUnmodified: 1240,
                  bytesAdded: 18432000,
                  bytesProcessed: 4294967296,
                  skippedCount: 0,
                  errorCode: "error.lock.too_fresh",
                  errorParams: { age_minutes: 4, threshold_minutes: 30 },
                  detailLog: ${JSON.stringify("{\"time\":\"2026-12-06T18:10:00.085+09:00\",\"level\":\"info\",\"source\":\"kura\",\"event\":\"lock_check\",\"msg\":\"checking repository lock\",\"attrs\":{\"repository\":\"rclone:kura-gdrive:KuraBackups/work-docs\"}}\n{\"time\":\"2026-12-06T18:10:01.412+09:00\",\"level\":\"warn\",\"source\":\"kura\",\"event\":\"lock_too_fresh\",\"error_code\":\"error.lock.too_fresh\",\"msg\":\"lock file age=4m (< threshold=30m)\",\"attrs\":{\"age_minutes\":4,\"threshold_minutes\":30,\"repository\":\"rclone:kura-gdrive:KuraBackups/work-docs\"}}\n{\"time\":\"2026-12-06T18:10:01.415+09:00\",\"level\":\"warn\",\"source\":\"kura\",\"event\":\"unlock_skipped\",\"msg\":\"skipping automatic unlock to avoid colliding with another active backup\"}")},
                };
              }
              return {
                id: "r-demo-ok",
                profileId: profileId || "work-docs",
                targetId: targetId || "local-ssd",
                operation: "backup",
                triggerSource: "manual",
                status: "success",
                startedAt: "2026-12-06T18:08:00+09:00",
                finishedAt: "2026-12-06T18:09:12+09:00",
                filesNew: 12,
                filesChanged: 4,
                filesUnmodified: 1240,
                bytesAdded: 32505856,
                bytesProcessed: 4294967296,
                skippedCount: 0,
              };
            }
            case "RestoreService.ListActiveMounts":
              return DEMO_EMPTY ? [] : [{ id: "m1", profileId: "work-docs", targetId: "local-ssd", mountDir: "/tmp/kura-mount-work-docs", mountedAt: "2026-12-04T09:00:00+09:00" }];
            case "RestoreService.ListSnapshots": return DEMO_SNAPSHOTS;
            case "RestoreService.ListFiles": return DEMO_FILES;
            case "RestoreService.DiffSnapshots":
              return [
                { modifier: "+", path: "~/Documents/2026-tax-receipts.pdf", sizeDiff: 1887436 },
                { modifier: "M", path: "~/Documents/architecture-notes.md", sizeDiff: 4096 },
                { modifier: "M", path: "~/Projects/kura/docs/spec.md", sizeDiff: 12800 },
                { modifier: "-", path: "~/Documents/old-draft-2025.md", sizeDiff: -18432 },
              ];
            case "SystemService.HealthCheck":
              return {
                healthy: true, os: "linux", arch: "amd64", appVersion: DEMO_VERSION,
                restic: { available: true, path: "/usr/bin/restic", version: "restic 0.17.3 compiled with go1.25.0" },
                rclone: { available: true, path: "/usr/bin/rclone", version: DEMO_PQ_TLS ? "rclone v1.69.1" : "rclone v1.68.1", goVersion: DEMO_PQ_TLS ? "go1.25.0" : "go1.23.2", pqTlsReady: DEMO_PQ_TLS, configPath: "~/.config/kura/rclone.conf" },
                fuse: { supported: true, available: true, binary: "fusermount3" },
                schedulerOk: true, schedulerNote: "systemd --user (active)", checkedAt: "2026-12-04T09:00:00+09:00",
              };
            case "SystemService.GetPresetFolders":
              return [
                { key: "documents", path: "~/Documents", exists: true },
                { key: "desktop", path: "~/Desktop", exists: true },
                { key: "downloads", path: "~/Downloads", exists: true },
                { key: "pictures", path: "~/Pictures", exists: true },
              ];
            case "SystemService.ListGDriveRemotes":
              return DEMO_EMPTY ? [] : ["kura-gdrive"];
            case "SystemService.GetTranslations":
              return args[0] === "en" ? DEMO_EN : DEMO_JA;
            case "UpdateService.GetUpdateStatus":
              return DEMO_UPDATE_AVAILABLE
                ? {
                    currentVersion: DEMO_VERSION,
                    available: true,
                    skipped: false,
                    checkEnabled: true,
                    canSelfUpgrade: true,
                    installMode: "user_binary",
                    checkedAt: "2026-12-09T09:00:00+09:00",
                    release: {
                      version: ${JSON.stringify(nextDemoVersion(appVersion))},
                      releaseUrl: ${JSON.stringify(`https://github.com/tai-kun/kura/releases/tag/${nextDemoVersion(appVersion)}`)},
                      publishedAt: "2026-12-09T09:00:00+09:00",
                      releaseNotes: ${JSON.stringify(
                        [
                          "## What's Changed",
                          "",
                          "- **多言語対応 (i18n)**: 日本語・韓国語・中国語（繁体 / 簡体）・英語の 5 言語に対応しました。",
                          "- **Google ドライブ予測容量**: ホーム画面に前回同期からの増分に基づくアップロード予測容量を表示します。",
                          "- **UI 改善**: アップデート通知ポップアップのボタン配置とリリースノートの Markdown 表示を刷新しました。",
                          "",
                          "### Fixes",
                          "- `rclone` ミラー同期時のファイル内訳・データ量集計を修正しました。",
                          `- 詳細は [リリースページ](https://github.com/tai-kun/kura/releases/tag/${nextDemoVersion(appVersion)}) をご覧ください。`,
                        ].join("\n")
                      )},
                    },
                  }
                : { currentVersion: DEMO_VERSION, available: false, skipped: false, checkEnabled: true, installMode: "user_binary" };
            default:
              return null;
          }
        },
      },
      Events: { On: () => () => {} },
    };
  })();`;

  return `<!doctype html>
<html lang="ja" data-theme="${theme}">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>Kura</title>
  <style>${css}</style>
</head>
<body>
  <div id="root"></div>
  <script>${mockWails}</script>
  <script type="module">${js}</script>
</body>
</html>`;
}

function connectWebSocket(wsUrl) {
  return new Promise((resolve, reject) => {
    const url = new URL(wsUrl);
    const socket = net.connect(Number(url.port), url.hostname);
    const key = crypto.randomBytes(16).toString("base64");
    let upgraded = false;
    let buffer = Buffer.alloc(0);
    const listeners = [];

    socket.on("connect", () => {
      socket.write(
        `GET ${url.pathname}${url.search} HTTP/1.1\r\n` +
          `Host: ${url.host}\r\n` +
          `Upgrade: websocket\r\n` +
          `Connection: Upgrade\r\n` +
          `Sec-WebSocket-Key: ${key}\r\n` +
          `Sec-WebSocket-Version: 13\r\n\r\n`
      );
    });
    socket.on("error", reject);
    socket.on("data", (chunk) => {
      buffer = Buffer.concat([buffer, chunk]);
      if (!upgraded) {
        const headerEnd = buffer.indexOf("\r\n\r\n");
        if (headerEnd === -1) {
          return;
        }
        upgraded = true;
        buffer = buffer.subarray(headerEnd + 4);
        resolve({
          send(text) {
            const payload = Buffer.from(text, "utf8");
            const mask = crypto.randomBytes(4);
            let header;
            if (payload.length < 126) {
              header = Buffer.from([0x81, 0x80 | payload.length]);
            } else if (payload.length < 65536) {
              header = Buffer.alloc(4);
              header[0] = 0x81;
              header[1] = 0x80 | 126;
              header.writeUInt16BE(payload.length, 2);
            } else {
              header = Buffer.alloc(10);
              header[0] = 0x81;
              header[1] = 0x80 | 127;
              header.writeBigUInt64BE(BigInt(payload.length), 2);
            }
            const masked = Buffer.alloc(payload.length);
            for (let i = 0; i < payload.length; i++) {
              masked[i] = payload[i] ^ mask[i & 3];
            }
            socket.write(Buffer.concat([header, mask, masked]));
          },
          onMessage(fn) {
            listeners.push(fn);
          },
          close() {
            socket.end();
          },
        });
      }

      while (buffer.length >= 2) {
        const opcode = buffer[0] & 0x0f;
        let len = buffer[1] & 0x7f;
        let offset = 2;
        if (len === 126) {
          if (buffer.length < 4) {
            return;
          }
          len = buffer.readUInt16BE(2);
          offset = 4;
        } else if (len === 127) {
          if (buffer.length < 10) {
            return;
          }
          len = Number(buffer.readBigUInt64BE(2));
          offset = 10;
        }
        if (buffer.length < offset + len) {
          return;
        }
        const payload = buffer.subarray(offset, offset + len);
        buffer = buffer.subarray(offset + len);
        if (opcode === 1) {
          const text = payload.toString("utf8");
          for (const fn of listeners) {
            fn(text);
          }
        }
      }
    });
  });
}

async function waitForPageTarget(cdpPort) {
  for (let i = 0; i < 40; i++) {
    try {
      const res = await fetch(`http://127.0.0.1:${cdpPort}/json`);
      const targets = await res.json();
      const page = targets.find((t) => t.type === "page");
      if (page?.webSocketDebuggerUrl) {
        return page.webSocketDebuggerUrl;
      }
    } catch {}
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error("Chromium CDP endpoint did not start in time.");
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function parseOnlyFilter(argv, env) {
  const tokens = [];
  if (env.KURA_SCREENSHOTS_ONLY) {
    tokens.push(...env.KURA_SCREENSHOTS_ONLY.split(","));
  }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg.startsWith("--only=")) {
      tokens.push(...arg.slice("--only=".length).split(","));
    } else if (arg === "--only" && argv[i + 1]) {
      tokens.push(...argv[i + 1].split(","));
      i += 1;
    }
  }
  const normalized = tokens.map((s) => s.trim()).filter(Boolean);
  return normalized.length > 0 ? new Set(normalized) : null;
}

async function main() {
  const chromiumBin = findChromiumBinary();
  const appVersion = detectAppVersion();
  fs.mkdirSync(outDir, { recursive: true });
  fs.mkdirSync(auditDir, { recursive: true });

  const cdpPort = 19220 + Math.floor(Math.random() * 500);
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "kura-screenshots-"));
  const chrome = spawn(
    chromiumBin,
    [
      "--headless",
      "--no-sandbox",
      "--disable-dev-shm-usage",
      "--disable-gpu",
      "--no-first-run",
      `--remote-debugging-port=${cdpPort}`,
      `--user-data-dir=${userDataDir}`,
      "about:blank",
    ],
    { stdio: "ignore" }
  );

  try {
    const ws = await connectWebSocket(await waitForPageTarget(cdpPort));
    let msgId = 0;
    const pending = new Map();
    ws.onMessage((text) => {
      const msg = JSON.parse(text);
      if (msg.id && pending.has(msg.id)) {
        const { resolve, reject } = pending.get(msg.id);
        pending.delete(msg.id);
        if (msg.error) {
          reject(new Error(msg.error.message));
        } else {
          resolve(msg.result);
        }
      }
    });
    const send = (method, params = {}) =>
      new Promise((resolve, reject) => {
        const id = ++msgId;
        pending.set(id, { resolve, reject });
        ws.send(JSON.stringify({ id, method, params }));
      });
    const run = (expr) => send("Runtime.evaluate", { expression: expr });

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setTimezoneOverride", { timezoneId: "Asia/Tokyo" });
    const { frameTree } = await send("Page.getFrameTree");
    const frameId = frameTree.frame.id;

    const loadPage = async (html, { width, height, scale = 1, mobile = false, theme = "light" }) => {
      await send("Emulation.setDeviceMetricsOverride", {
        width,
        height,
        deviceScaleFactor: scale,
        mobile,
      });
      await send("Emulation.setEmulatedMedia", {
        features: [{ name: "prefers-color-scheme", value: theme }],
      });
      await send("Page.navigate", { url: "about:blank" });
      await sleep(120);
      await send("Page.setDocumentContent", { frameId, html });
      await sleep(750);
      await send("Runtime.evaluate", {
        expression: "document.fonts ? document.fonts.ready.then(() => true) : true",
        awaitPromise: true,
      });
      await sleep(100);
    };

    const onlyFilter = parseOnlyFilter(process.argv.slice(2), process.env);
    const shouldCapture = (...filenames) =>
      !onlyFilter || filenames.some((name) => onlyFilter.has(name));

    const captureTo = async (dir, filename) => {
      if (!shouldCapture(filename)) {
        return;
      }
      const result = await send("Page.captureScreenshot", { format: "png" });
      fs.writeFileSync(path.join(dir, filename), Buffer.from(result.data, "base64"));
      console.log(`Updated ${path.relative(repoDir, path.join(dir, filename))}`);
    };

    const clickTab = async (label) => {
      await run(`(() => {
        [...document.querySelectorAll('[role="tab"]')].find((t) => t.textContent?.includes(${JSON.stringify(label)}))?.click();
      })()`);
      await sleep(250);
    };
    const clickButton = async (label) => {
      await run(`(() => {
        [...document.querySelectorAll('button')].find((b) => !b.disabled && b.textContent?.includes(${JSON.stringify(label)}))?.click();
      })()`);
      await sleep(250);
    };
    const setInputValue = async (selector, value) => {
      await run(`(() => {
        const el = document.querySelector(${JSON.stringify(selector)});
        if (!el) return;
        const proto = el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
        const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
        setter?.call(el, ${JSON.stringify(value)});
        el.dispatchEvent(new Event("input", { bubbles: true }));
        el.dispatchEvent(new Event("change", { bubbles: true }));
      })()`);
      await sleep(180);
    };

    // --- 1. Main 4 docs/images/*.png (2560x1640, 2x) ---
    if (shouldCapture("dashboard.png", "restore.png", "profiles.png", "diagnostics.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), {
      width: 1280,
      height: 820,
      scale: 2,
      theme: "light",
    });
    await captureTo(outDir, "dashboard.png");

    await clickTab("復元・比較");
    await clickButton("過去の履歴を読み込む");
    await sleep(250);
    await run(`document.querySelector("tbody tr")?.click()`);
    await sleep(300);
    await captureTo(outDir, "restore.png");

    await clickTab("バックアップ設定");
    await run(`document.querySelector(".disclosure-trigger")?.click()`);
    await sleep(300);
    await captureTo(outDir, "profiles.png");

    await clickTab("履歴・診断");
    await run(`document.querySelector(".history-row-btn")?.click()`);
    await sleep(250);
    await captureTo(outDir, "diagnostics.png");
    }

    // --- 2. Audit screenshots (1360x880, 1x) ---
    const auditVp = { width: 1360, height: 880, scale: 1, theme: "light" };

    // 01: Empty home
    if (shouldCapture("01_home_empty.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: true, theme: "light" }), auditVp);
    await captureTo(auditDir, "01_home_empty.png");
    }

    // 02: Populated home (light)
    if (shouldCapture("02_home_populated.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await captureTo(auditDir, "02_home_populated.png");
    }

    // 03: Populated home (dark)
    if (shouldCapture("03_home_populated_dark.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "dark" }), {
      ...auditVp,
      theme: "dark",
    });
    await captureTo(auditDir, "03_home_populated_dark.png");
    }

    // 04 & 05: Restore default & overwrite confirm dialog
    if (shouldCapture("04_restore_default.png", "29_restore_compare_select_one.png", "30_restore_compare_select_two.png", "31_restore_diff_dialog.png", "05_restore_overwrite_dialog.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("復元・比較");
    await clickButton("過去の履歴を読み込む");
    await sleep(250);
    await run(`document.querySelector("tbody tr")?.click()`);
    await sleep(300);
    await captureTo(auditDir, "04_restore_default.png");

    // 29, 30, 31: Numbered compare checkboxes (1 selected -> 2 selected -> diff dialog)
    await run(`document.querySelectorAll(".compare-checkbox")[0]?.click()`);
    await sleep(200);
    await captureTo(auditDir, "29_restore_compare_select_one.png");

    await run(`document.querySelectorAll(".compare-checkbox")[1]?.click()`);
    await sleep(200);
    await captureTo(auditDir, "30_restore_compare_select_two.png");

    await clickButton("差分を表示する");
    await sleep(250);
    await captureTo(auditDir, "31_restore_diff_dialog.png");

    await clickButton("閉じる");
    await sleep(200);

    await run(`(() => {
      const trigger = [...document.querySelectorAll('.disclosure-trigger')].find((el) => el.textContent?.includes("高度な復元オプション"));
      trigger?.click();
    })()`);
    await sleep(250);
    await run(`(() => {
      const cb = [...document.querySelectorAll('[role="checkbox"]')].find((c) => c.closest("label")?.textContent?.includes("元の場所へ上書き復元"));
      cb?.click();
    })()`);
    await sleep(250);
    await clickButton("元の場所へ上書き復元");
    await sleep(300);
    await captureTo(auditDir, "05_restore_overwrite_dialog.png");
    }

    // 06, 07, 08: Profiles collapsed + retention popover, expanded editor, delete dialog
    if (shouldCapture("06_profiles_collapsed_retention_popover.png", "07_profiles_expanded_editor.png", "08_profiles_delete_dialog.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("バックアップ設定");
    await run(`document.querySelector(".dotted-trigger")?.click()`);
    await sleep(250);
    await captureTo(auditDir, "06_profiles_collapsed_retention_popover.png");

    await run(`document.querySelector(".dotted-trigger")?.click()`);
    await sleep(150);
    await run(`document.querySelector(".disclosure-trigger")?.click()`);
    await sleep(300);
    await captureTo(auditDir, "07_profiles_expanded_editor.png");

    await clickButton("設定を削除");
    await sleep(250);
    await captureTo(auditDir, "08_profiles_delete_dialog.png");
    }

    // 09: Diagnostics filters open
    if (shouldCapture("09_diagnostics_filters_open.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("履歴・診断");
    await run(`document.querySelector(".history-row-btn")?.click()`);
    await sleep(150);
    await run(`document.querySelector('.history-col-filter-trigger[aria-label*="結果"]')?.click()`);
    await sleep(250);
    await captureTo(auditDir, "09_diagnostics_filters_open.png");
    }

    // 10-14 & 19: First-run wizard steps
    if (shouldCapture("10_wizard_step1_folders_help.png", "11_wizard_step2_dest_conflict.png", "12_wizard_step3_schedule.png", "13_wizard_step4_pw_popover.png", "19_wizard_step4_password_visible.png", "14_wizard_step5_review.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("バックアップ設定");
    await clickButton("バックアップの設定");
    await sleep(250);
    await clickButton("次へ");
    await run(`document.querySelector('[aria-label*="バックアップ対象のヘルプ"]')?.click()`);
    await sleep(250);
    await captureTo(auditDir, "10_wizard_step1_folders_help.png");
    await run(`document.querySelector('[aria-label*="バックアップ対象のヘルプ"]')?.click()`);
    await sleep(150);

    await clickButton("次へ");
    await setInputValue('input[placeholder*="~/Backups/kura/personal"]', "~/Documents/backup");
    await sleep(200);
    await captureTo(auditDir, "11_wizard_step2_dest_conflict.png");

    await setInputValue('input[placeholder*="~/Backups/kura/personal"]', "~/Backups/kura/personal");
    await clickButton("次へ");
    await sleep(200);
    await captureTo(auditDir, "12_wizard_step3_schedule.png");

    await clickButton("次へ");
    await run(`document.querySelector('[role="dialog"] [aria-label="パスワード生成設定"]')?.click()`);
    await sleep(250);
    await captureTo(auditDir, "13_wizard_step4_pw_popover.png");

    await run(`(() => {
      [...document.querySelectorAll("button")].find((b) => b.textContent?.includes("この条件で生成"))?.click();
    })()`);
    await sleep(200);
    await run(`document.querySelector('[role="dialog"] [aria-label="パスワードを表示"]')?.click()`);
    await sleep(200);
    await captureTo(auditDir, "19_wizard_step4_password_visible.png");

    await run(`(() => {
      const cb = [...document.querySelectorAll('[role="checkbox"]')].find((c) => c.closest("label")?.textContent?.includes("控えました"));
      cb?.click();
    })()`);
    await sleep(150);
    await clickButton("次へ");
    await sleep(250);
    await captureTo(auditDir, "14_wizard_step5_review.png");
    }

    // 15: Stress large inputs review
    if (shouldCapture("15_stress_large_inputs_review.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("バックアップ設定");
    await clickButton("バックアップの設定");
    await setInputValue(
      'input[placeholder*="仕事用ドキュメント"]',
      "研究開発・設計資料・年次会計アーカイブ（暗号化二重バックアップ構成 2026）"
    );
    await clickButton("次へ");
    await setInputValue(
      'textarea[placeholder*="~/Work"]',
      "~/Work/2026-q4-architecture-specifications\n~/Notes/daily-engineering-logs\n~/Projects/kura/docs"
    );
    await clickButton("次へ");
    await clickButton("次へ");
    await clickButton("次へ");
    await setInputValue('[role="dialog"] [aria-label="暗号化パスワード"]', "correct-horse-battery-staple-2026-pqc");
    await run(`(() => {
      const cb = [...document.querySelectorAll('[role="checkbox"]')].find((c) => c.closest("label")?.textContent?.includes("控えました"));
      cb?.click();
    })()`);
    await clickButton("次へ");
    await sleep(250);
    await captureTo(auditDir, "15_stress_large_inputs_review.png");
    }

    // 20: Connect existing repo step 2 (password)
    if (shouldCapture("20_connect_existing_step2_pw.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("バックアップ設定");
    await clickButton("既存のバックアップを読み込む");
    await sleep(250);
    await clickButton("次へ");
    await sleep(250);
    await captureTo(auditDir, "20_connect_existing_step2_pw.png");
    }

    // 21: Wizard in dark mode
    if (shouldCapture("21_wizard_dark.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "dark" }), {
      ...auditVp,
      theme: "dark",
    });
    await clickTab("バックアップ設定");
    await clickButton("バックアップの設定");
    await clickButton("次へ");
    await sleep(250);
    await captureTo(auditDir, "21_wizard_dark.png");
    }

    // 22: Google Drive target settings editor expanded
    if (shouldCapture("22_profiles_gdrive_editor.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("バックアップ設定");
    await run(`(() => {
      const triggers = [...document.querySelectorAll(".disclosure-trigger")];
      triggers[1]?.click();
    })()`);
    await sleep(250);
    await run(`(() => {
      const pane = document.querySelector(".profile-detail-scroll");
      const triggers = [...document.querySelectorAll(".disclosure-trigger")];
      const gdriveTrigger = triggers[1];
      if (pane && gdriveTrigger) {
        const paneRect = pane.getBoundingClientRect();
        const trigRect = gdriveTrigger.getBoundingClientRect();
        pane.scrollTop += trigRect.top - paneRect.top - 12;
      }
    })()`);
    await sleep(250);
    await captureTo(auditDir, "22_profiles_gdrive_editor.png");
    }

    // 23 & 24: Toast notifications visible & bottom-right Notification Center popover open
    if (shouldCapture("23_notifications_toast_visible.png", "24_notifications_popover_open.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await run(`(() => {
      const btns = [...document.querySelectorAll("button.target-row-action")];
      btns[0]?.click();
    })()`);
    await sleep(250);
    await run(`(() => {
      const btns = [...document.querySelectorAll("button.target-row-action")];
      btns[1]?.click();
    })()`);
    await sleep(450);
    await captureTo(auditDir, "23_notifications_toast_visible.png");

    await run(`document.querySelector('[data-testid="notification-center-trigger"]')?.click()`);
    await sleep(300);
    await run(`document.querySelector('.notif-detail-trigger')?.click()`);
    await sleep(350);
    await captureTo(auditDir, "24_notifications_popover_open.png");
    }

    // 25: Diagnostics PQ-TLS not-ready red status & remediation help popover
    if (shouldCapture("25_diagnostics_pq_tls_not_ready.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light", pqTlsReady: false }), auditVp);
    await clickTab("履歴・診断");
    await clickTab("動作環境・診断");
    await run(`document.querySelector('[aria-label*="PQ-TLS"]')?.click()`);
    await sleep(300);
    await captureTo(auditDir, "25_diagnostics_pq_tls_not_ready.png");
    }

    // 26: Diagnostics detail log always visible & expanded
    if (shouldCapture("26_diagnostics_detail_log.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("履歴・診断");
    await run(`document.querySelectorAll(".history-row-btn")[2]?.click()`);
    await sleep(200);
    await run(`(() => {
      const handle = document.querySelector('[role="separator"]');
      if (handle) {
        handle.focus();
        for (let i = 0; i < 8; i++) {
          handle.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowUp", bubbles: true }));
        }
      }
      const scroller = document.querySelector(".history-detail-scroll");
      if (scroller) scroller.scrollTop = scroller.scrollHeight;
    })()`);
    await sleep(250);
    await captureTo(auditDir, "26_diagnostics_detail_log.png");
    }

    // 27: Diagnostics 2-month range calendar popover
    if (shouldCapture("27_diagnostics_date_range_calendar.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("履歴・診断");
    await run(`document.querySelector('.history-header-row .history-col-filter-trigger[aria-label*="開始時刻"]')?.click()`);
    await sleep(250);
    await captureTo(auditDir, "27_diagnostics_date_range_calendar.png");
    }

    // 28: Diagnostics bottom-row selection footer
    if (shouldCapture("28_diagnostics_selection_footer.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light" }), auditVp);
    await clickTab("履歴・診断");
    await run(`(() => {
      const boxes = document.querySelectorAll('.history-row-wrap [role="checkbox"]');
      boxes[boxes.length - 1]?.click();
    })()`);
    await sleep(250);
    await captureTo(auditDir, "28_diagnostics_selection_footer.png");
    }

    // 32 & 33: Update-available popover (light & dark) with Markdown release notes
    if (shouldCapture("32_update_popover_light.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "light", updateAvailable: true }), auditVp);
    await run(`document.querySelector(".status-update-available-trigger")?.click()`);
    await sleep(300);
    await captureTo(auditDir, "32_update_popover_light.png");
    }

    if (shouldCapture("33_update_popover_dark.png")) {
    await loadPage(buildAppHtml(appVersion, { empty: false, theme: "dark", updateAvailable: true }), {
      ...auditVp,
      theme: "dark",
    });
    await run(`document.querySelector(".status-update-available-trigger")?.click()`);
    await sleep(300);
    await captureTo(auditDir, "33_update_popover_dark.png");
    }

    ws.close();
  } finally {
    chrome.kill();
    await sleep(300);
    try {
      fs.rmSync(userDataDir, { recursive: true, force: true });
    } catch {}
  }
}

await main();
