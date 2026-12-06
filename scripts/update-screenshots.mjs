import crypto from "node:crypto";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { execFileSync, spawn } from "node:child_process";

const repoDir = path.resolve(import.meta.dirname, "..");
const distDir = path.join(repoDir, "frontend", "dist");
const outDir = path.join(repoDir, "docs", "images");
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

function buildAppHtml(appVersion) {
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

  const mockWails = `
    try { window.localStorage.setItem("kura:lang", "ja"); } catch {}
    const DEMO_VERSION = ${JSON.stringify(appVersion)};
    const DEMO_JA = ${JSON.stringify(jaLocale)};
    const DEMO_EN = ${JSON.stringify(enLocale)};
    const DEMO_PROFILES = [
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
    const DEMO_RUNS = [
      { id: "r1", profileId: "work-docs", targetId: "local-ssd", operation: "backup", triggerSource: "schedule", status: "success", startedAt: "2026-12-04T03:00:00+09:00", finishedAt: "2026-12-04T03:01:12+09:00", filesNew: 14, filesChanged: 8, filesUnmodified: 1240, bytesAdded: 48234496, bytesProcessed: 4294967296, skippedCount: 0 },
      { id: "r2", profileId: "work-docs", targetId: "gdrive-work", operation: "backup", triggerSource: "schedule", status: "success", startedAt: "2026-12-04T04:00:00+09:00", finishedAt: "2026-12-04T04:02:05+09:00", filesNew: 14, filesChanged: 8, filesUnmodified: 1240, bytesAdded: 48234496, bytesProcessed: 4294967296, skippedCount: 0 },
      { id: "r3", profileId: "photo-library", targetId: "local-hdd", operation: "backup", triggerSource: "schedule", status: "warning", startedAt: "2026-12-01T02:30:00+09:00", finishedAt: "2026-12-01T02:44:10+09:00", filesNew: 320, filesChanged: 0, filesUnmodified: 18400, bytesAdded: 2147483648, bytesProcessed: 180388626432, skippedCount: 1 },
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
            case "RestoreService.ListActiveMounts":
              return [{ id: "m1", profileId: "work-docs", targetId: "local-ssd", mountDir: "/tmp/kura-mount-work-docs", mountedAt: "2026-12-04T09:00:00+09:00" }];
            case "RestoreService.ListSnapshots": return DEMO_SNAPSHOTS;
            case "RestoreService.ListFiles": return DEMO_FILES;
            case "SystemService.HealthCheck":
              return {
                healthy: true, os: "linux", arch: "amd64", appVersion: DEMO_VERSION,
                restic: { available: true, path: "/usr/bin/restic", version: "restic 0.17.3 compiled with go1.25.0" },
                rclone: { available: true, path: "/usr/bin/rclone", version: "rclone v1.69.1", goVersion: "go1.25.0", pqTlsReady: true, configPath: "~/.config/kura/rclone.conf" },
                fuse: { supported: true, available: true, binary: "fusermount3" },
                schedulerOk: true, schedulerNote: "systemd --user (active)", checkedAt: "2026-12-04T09:00:00+09:00",
              };
            case "SystemService.GetTranslations":
              return args[0] === "en" ? DEMO_EN : DEMO_JA;
            case "UpdateService.GetUpdateStatus":
              return { currentVersion: DEMO_VERSION, available: false, skipped: false, checkEnabled: true, installMode: "user_binary" };
            default:
              return null;
          }
        },
      },
      Events: { On: () => () => {} },
    };
  `;

  return `<!doctype html>
<html lang="ja" data-theme="light">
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

async function main() {
  const chromiumBin = findChromiumBinary();
  const appVersion = detectAppVersion();
  const html = buildAppHtml(appVersion);
  fs.mkdirSync(outDir, { recursive: true });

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

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setTimezoneOverride", { timezoneId: "Asia/Tokyo" });
    await send("Emulation.setDeviceMetricsOverride", {
      width: 1280,
      height: 820,
      deviceScaleFactor: 2,
      mobile: false,
    });
    await send("Emulation.setEmulatedMedia", {
      features: [{ name: "prefers-color-scheme", value: "light" }],
    });

    const { frameTree } = await send("Page.getFrameTree");
    await send("Page.setDocumentContent", { frameId: frameTree.frame.id, html });
    await new Promise((r) => setTimeout(r, 900));

    const capture = async (filename) => {
      const result = await send("Page.captureScreenshot", { format: "png" });
      const targetPath = path.join(outDir, filename);
      fs.writeFileSync(targetPath, Buffer.from(result.data, "base64"));
      console.log(`Updated docs/images/${filename}`);
    };

    await capture("dashboard.png");

    await send("Runtime.evaluate", {
      expression: `(() => {
        const tabs = [...document.querySelectorAll('[role="tab"]')];
        tabs.find((t) => t.textContent?.includes("復元・比較"))?.click();
      })()`,
    });
    await new Promise((r) => setTimeout(r, 300));
    await send("Runtime.evaluate", {
      expression: `(() => {
        const buttons = [...document.querySelectorAll("button")];
        buttons.find((b) => b.textContent?.includes("過去の履歴を読み込む"))?.click();
      })()`,
    });
    await new Promise((r) => setTimeout(r, 400));
    await send("Runtime.evaluate", {
      expression: `(() => {
        const rows = [...document.querySelectorAll("tbody tr")];
        rows[0]?.click();
      })()`,
    });
    await new Promise((r) => setTimeout(r, 400));
    await capture("restore.png");

    await send("Runtime.evaluate", {
      expression: `(() => {
        const tabs = [...document.querySelectorAll('[role="tab"]')];
        tabs.find((t) => t.textContent?.includes("バックアップ設定"))?.click();
      })()`,
    });
    await new Promise((r) => setTimeout(r, 300));
    await send("Runtime.evaluate", {
      expression: `(() => {
        const triggers = [...document.querySelectorAll(".disclosure-trigger")];
        triggers[0]?.click();
      })()`,
    });
    await new Promise((r) => setTimeout(r, 400));
    await capture("profiles.png");

    await send("Runtime.evaluate", {
      expression: `(() => {
        const tabs = [...document.querySelectorAll('[role="tab"]')];
        tabs.find((t) => t.textContent?.includes("履歴・診断"))?.click();
      })()`,
    });
    await new Promise((r) => setTimeout(r, 400));
    await capture("diagnostics.png");

    ws.close();
  } finally {
    chrome.kill();
    await new Promise((r) => setTimeout(r, 300));
    try {
      fs.rmSync(userDataDir, { recursive: true, force: true });
    } catch {}
  }
}

await main();
