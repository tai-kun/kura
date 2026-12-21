#!/usr/bin/env node
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoDir = path.resolve(__dirname, "..");
const distDir = path.join(repoDir, "frontend", "dist");
const localesDir = path.join(repoDir, "locales");

const CSP_HEADER =
  "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'";

const ORIGIN = "https://kura.app.test";
const E2E_VERSION = "0.9.9-e2e";
const SERVICE_PKG = "github.com/tai-kun/kura/internal/app/wails";

function loadKnownI18nKeys() {
  const enPath = path.join(localesDir, "en.json");
  if (!fs.existsSync(enPath)) {
    return [];
  }
  const en = JSON.parse(fs.readFileSync(enPath, "utf8"));
  return Object.keys(en).filter((k) => k.includes(".") && k.length >= 8);
}

function findChromiumBinary() {
  const candidates = [
    process.env.CHROME_BIN,
    process.env.CHROMIUM_BIN,
    "chromium",
    "chromium-browser",
    "google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/google-chrome",
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
    "chrome.exe",
    "msedge.exe",
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
    "C:\\Program Files (x86)\\Google\\Chrome\\Application\\chrome.exe",
    "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
    process.env.LOCALAPPDATA
      ? path.join(process.env.LOCALAPPDATA, "Google", "Chrome", "Application", "chrome.exe")
      : "",
  ].filter(Boolean);
  for (const bin of candidates) {
    if (path.isAbsolute(bin)) {
      if (fs.existsSync(bin)) {
        return bin;
      }
      continue;
    }
    for (const dir of (process.env.PATH || "").split(path.delimiter)) {
      if (!dir) {
        continue;
      }
      const full = path.join(dir, bin);
      if (fs.existsSync(full)) {
        return full;
      }
    }
  }
  throw new Error("Chromium binary not found. Set CHROME_BIN or install chromium/google-chrome.");
}

function loadWailsRuntimeJS() {
  const queryModDir = () =>
    execFileSync("go", ["list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v3"], {
      cwd: repoDir,
      encoding: "utf8",
    }).trim();
  let modDir = queryModDir();
  if (!modDir) {
    execFileSync("go", ["mod", "download", "github.com/wailsapp/wails/v3"], {
      cwd: repoDir,
      stdio: "inherit",
    });
    modDir = queryModDir();
  }
  const runtimePath = path.join(modDir, "internal", "assetserver", "bundledassets", "runtime.js");
  if (!modDir || !fs.existsSync(runtimePath)) {
    throw new Error(`Wails v3 runtime.js not found at ${runtimePath}`);
  }
  return fs.readFileSync(runtimePath);
}

function contentTypeFor(filePath) {
  switch (path.extname(filePath).toLowerCase()) {
    case ".html":
      return "text/html; charset=utf-8";
    case ".js":
    case ".mjs":
      return "application/javascript; charset=utf-8";
    case ".css":
      return "text/css; charset=utf-8";
    case ".woff2":
      return "font/woff2";
    case ".woff":
      return "font/woff";
    case ".png":
      return "image/png";
    case ".svg":
      return "image/svg+xml";
    case ".json":
      return "application/json; charset=utf-8";
    default:
      return "application/octet-stream";
  }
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
          `Sec-WebSocket-Version: 13\r\n\r\n`,
      );
    });
    socket.on("error", reject);
    socket.on("data", (chunk) => {
      buffer = Buffer.concat([buffer, chunk]);
      if (!upgraded) {
        const headerEnd = buffer.indexOf("\r\n\r\n");
        if (headerEnd === -1) return;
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
          if (buffer.length < 4) return;
          len = buffer.readUInt16BE(2);
          offset = 4;
        } else if (len === 127) {
          if (buffer.length < 10) return;
          len = Number(buffer.readBigUInt64BE(2));
          offset = 10;
        }
        if (buffer.length < offset + len) return;
        const payload = buffer.subarray(offset, offset + len);
        buffer = buffer.subarray(offset + len);
        if (opcode === 1) {
          const text = payload.toString("utf8");
          for (const fn of listeners) fn(text);
        }
      }
    });
  });
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function waitForPageTarget(cdpPort, getStderr) {
  for (let i = 0; i < 120; i++) {
    try {
      const res = await fetch(`http://127.0.0.1:${cdpPort}/json`);
      const targets = await res.json();
      const page = targets.find((t) => t.type === "page");
      if (page?.webSocketDebuggerUrl) return page.webSocketDebuggerUrl;
    } catch {}
    await sleep(200);
  }
  const diag = getStderr?.().trim();
  throw new Error(
    `Chromium CDP endpoint did not start in time.${diag ? `\nChrome stderr:\n${diag}` : ""}`,
  );
}

function buildMockFixtures() {
  const now = Date.now();
  const snapshots = [
    {
      id: "snap-e2e-20261221-full-0002",
      shortId: "snap0002",
      time: new Date(now - 3600 * 1000).toISOString(),
      hostname: "kura-e2e-host",
      username: "tester",
      paths: ["~/OneDrive/Documents"],
      tags: ["auto"],
      size: 2048 * 1024,
    },
    {
      id: "snap-e2e-20261220-full-0001",
      shortId: "snap0001",
      time: new Date(now - 24 * 3600 * 1000).toISOString(),
      hostname: "kura-e2e-host",
      username: "tester",
      paths: ["~/OneDrive/Documents"],
      tags: ["manual"],
      size: 1024 * 1024,
    },
  ];
  const files = [
    {
      name: "report.pdf",
      type: "file",
      path: "/home/tester/OneDrive/Documents/report.pdf",
      size: 512000,
      mtime: new Date(now - 3600 * 1000).toISOString(),
      mode: 0o644,
    },
    {
      name: "budget.csv",
      type: "file",
      path: "/home/tester/OneDrive/Documents/budget.csv",
      size: 128000,
      mtime: new Date(now - 7200 * 1000).toISOString(),
      mode: 0o644,
    },
    {
      name: "notes.md",
      type: "file",
      path: "/home/tester/OneDrive/Documents/notes.md",
      size: 8192,
      mtime: new Date(now - 10800 * 1000).toISOString(),
      mode: 0o644,
    },
  ];
  const diffEntries = [
    { path: "OneDrive/Documents/report.pdf", modifier: "M", sizeDiff: 4096 },
    { path: "OneDrive/Documents/budget.csv", modifier: "+", sizeDiff: 12800 },
    { path: "OneDrive/Documents/archive-old.txt", modifier: "-", sizeDiff: -2048 },
    { path: "OneDrive/Documents/notes.md", modifier: "+", sizeDiff: 1024 },
  ];
  return { snapshots, files, diffEntries };
}

function buildMockRuns(profileId, targetId) {
  const now = Date.now();
  return [
    {
      id: "run-e2e-001",
      profileId,
      targetId,
      operation: "backup",
      triggerSource: "manual",
      status: "success",
      startedAt: new Date(now - 120 * 1000).toISOString(),
      finishedAt: new Date(now - 65 * 1000).toISOString(),
      snapshotId: "snap0002",
      filesNew: 12,
      filesChanged: 3,
      filesUnmodified: 140,
      bytesAdded: 256 * 1024,
      bytesProcessed: 4 * 1024 * 1024,
      skippedCount: 0,
      detailLog: [
        JSON.stringify({
          time: new Date(now - 118 * 1000).toISOString(),
          level: "INFO",
          source: "restic",
          msg: "e2e-backup-started",
        }),
        JSON.stringify({
          time: new Date(now - 66 * 1000).toISOString(),
          level: "INFO",
          source: "restic",
          msg: "e2e-backup-finished-ok",
        }),
      ].join("\n"),
    },
    {
      id: "run-e2e-002",
      profileId,
      targetId,
      operation: "check",
      triggerSource: "schedule",
      status: "warning",
      startedAt: new Date(now - 3600 * 1000).toISOString(),
      finishedAt: new Date(now - 3560 * 1000).toISOString(),
      filesNew: 0,
      filesChanged: 0,
      filesUnmodified: 152,
      bytesAdded: 0,
      bytesProcessed: 2 * 1024 * 1024,
      skippedCount: 1,
      detailLog: JSON.stringify({
        time: new Date(now - 3561 * 1000).toISOString(),
        level: "WARN",
        source: "check",
        msg: "e2e-check-minor-warning",
      }),
    },
  ];
}

async function main() {
  if (!fs.existsSync(path.join(distDir, "index.html"))) {
    throw new Error("frontend/dist/index.html not found. Run `mise run build:frontend` first.");
  }
  const runtimeJS = loadWailsRuntimeJS();
  const chromiumBin = findChromiumBinary();
  const knownI18nKeys = loadKnownI18nKeys();

  const savedProfiles = [];
  const openedUrls = [];
  const fixtures = buildMockFixtures();
  let applyUpgradeCalls = 0;
  let skippedVersion = "";
  let updateState = {
    currentVersion: E2E_VERSION,
    available: true,
    skipped: false,
    checkEnabled: true,
    canSelfUpgrade: true,
    installMode: "user_binary",
    release: {
      version: "v0.3.0",
      releaseUrl: "https://github.com/tai-kun/kura/releases/tag/v0.3.0",
      releaseNotes: "ML-DSA-87 verified updater fixes",
      publishedAt: new Date().toISOString(),
    },
  };
  const invokedMethods = [];
  const pageErrors = [];
  const consoleErrors = [];
  const logErrors = [];

  function assertNoRuntimeErrors(context) {
    assert.deepEqual(
      pageErrors,
      [],
      `[${context}] Unexpected page exceptions: ${pageErrors.join("; ")}`,
    );
    assert.deepEqual(
      consoleErrors,
      [],
      `[${context}] Unexpected console errors: ${consoleErrors.join("; ")}`,
    );
    assert.deepEqual(
      logErrors,
      [],
      `[${context}] Unexpected browser log errors: ${logErrors.join("; ")}`,
    );
  }

  function handleWailsRuntimeCall(bodyText) {
    const req = JSON.parse(bodyText);
    // Wails v3 objectNames: Call = 0, Browser = 9
    if (req.object === 9 && req.method === 0) {
      openedUrls.push(req.args?.url ?? "");
      return { status: 200, body: "" };
    }
    if (req.object === 0 && req.method === 0) {
      const methodName = req.args?.methodName ?? "";
      const args = req.args?.args ?? [];
      invokedMethods.push(methodName);
      switch (methodName) {
        case `${SERVICE_PKG}.ProfileService.ListProfiles`:
          return { status: 200, json: savedProfiles };
        case `${SERVICE_PKG}.ProfileService.SaveProfile`: {
          const [profile, initialPassword, initRepo] = args;
          assert.equal(typeof initialPassword, "string");
          assert.equal(typeof initRepo, "boolean");
          if (initRepo) {
            assert.ok(
              initialPassword.length >= 12,
              "wizard SaveProfile must pass initialPassword >= 12 chars",
            );
          } else {
            assert.equal(initialPassword, "", "edit SaveProfile must pass empty initialPassword");
          }
          const idx = savedProfiles.findIndex((p) => p.id === profile.id);
          if (idx >= 0) savedProfiles[idx] = profile;
          else savedProfiles.push(profile);
          return { status: 200, json: profile };
        }
        case `${SERVICE_PKG}.BackupService.ListRuns`: {
          if (savedProfiles.length === 0) {
            return { status: 200, json: [] };
          }
          const p = savedProfiles[0];
          const tId = p.targets?.[0]?.id ?? "primary";
          return { status: 200, json: buildMockRuns(p.id, tId) };
        }
        case `${SERVICE_PKG}.BackupService.ListActiveProgress`:
          return { status: 200, json: [] };
        case `${SERVICE_PKG}.RestoreService.ListActiveMounts`:
          return { status: 200, json: [] };
        case `${SERVICE_PKG}.RestoreService.ListSnapshots`:
          return { status: 200, json: fixtures.snapshots };
        case `${SERVICE_PKG}.RestoreService.ListFiles`:
          return { status: 200, json: fixtures.files };
        case `${SERVICE_PKG}.RestoreService.DiffSnapshots`:
          return { status: 200, json: fixtures.diffEntries };
        case `${SERVICE_PKG}.SystemService.HealthCheck`:
          return {
            status: 200,
            json: {
              healthy: true,
              os: process.platform,
              arch: process.arch,
              appVersion: E2E_VERSION,
              restic: { available: true, path: "/usr/bin/restic", version: "0.18.0" },
              rclone: {
                available: true,
                path: "/usr/bin/rclone",
                version: "1.69.0",
                goVersion: "go1.27",
                pqTlsReady: true,
                configPath: "~/.config/kura/rclone.conf",
              },
              fuse: { supported: true, available: true, binary: "fusermount3" },
              schedulerOk: true,
              schedulerNote: "systemd --user",
              checkedAt: new Date().toISOString(),
            },
          };
        case `${SERVICE_PKG}.SystemService.GetPresetFolders`:
          return {
            status: 200,
            json: [
              { id: "docs", path: "~/OneDrive/Documents" },
              { id: "pics", path: "~/Pictures" },
              { id: "desk", path: "~/Desktop" },
              { id: "dl", path: "~/Downloads" },
              { id: "proj", path: "~/Projects" },
            ],
          };
        case `${SERVICE_PKG}.SystemService.ListGDriveRemotes`:
          return { status: 200, json: ["kura-gdrive"] };
        case `${SERVICE_PKG}.SystemService.GetTranslations`: {
          const lang = String(args[0] || "en");
          const safeLang = /^[a-zA-Z-]+$/.test(lang) ? lang : "en";
          const filePath = path.join(localesDir, `${safeLang}.json`);
          const fallbackPath = path.join(localesDir, "en.json");
          const target = fs.existsSync(filePath) ? filePath : fallbackPath;
          return { status: 200, json: JSON.parse(fs.readFileSync(target, "utf8")) };
        }
        case `${SERVICE_PKG}.UpdateService.GetUpdateStatus`:
          return {
            status: 200,
            json: { ...updateState },
          };
        case `${SERVICE_PKG}.UpdateService.ApplyUpgrade`:
          applyUpgradeCalls += 1;
          return { status: 200, json: null };
        case `${SERVICE_PKG}.UpdateService.SkipVersion`:
          skippedVersion = args[0] || "";
          updateState = { ...updateState, skipped: true, available: false };
          return { status: 200, json: null };
        case `${SERVICE_PKG}.UpdateService.DisableChecks`:
          updateState = { ...updateState, checkEnabled: false, available: false };
          return { status: 200, json: null };
        default:
          return {
            status: 500,
            json: { kind: "ReferenceError", message: `Unknown bound method: ${methodName}` },
          };
      }
    }
    return { status: 200, json: null };
  }

  function serveRequest(urlStr, method, postData) {
    const parsed = new URL(urlStr);
    const baseHeaders = [
      { name: "Content-Security-Policy", value: CSP_HEADER },
      { name: "X-Content-Type-Options", value: "nosniff" },
    ];
    if (parsed.pathname === "/wails/runtime.js") {
      return {
        responseCode: 200,
        responseHeaders: [
          ...baseHeaders,
          { name: "Content-Type", value: "application/javascript; charset=utf-8" },
        ],
        body: runtimeJS.toString("base64"),
      };
    }
    if (parsed.pathname === "/wails/custom.js") {
      return {
        responseCode: 404,
        responseHeaders: baseHeaders,
        body: "",
      };
    }
    if (parsed.pathname === "/wails/runtime" && method === "POST") {
      const res = handleWailsRuntimeCall(postData || "{}");
      if ("json" in res) {
        return {
          responseCode: res.status,
          responseHeaders: [
            ...baseHeaders,
            { name: "Content-Type", value: "application/json; charset=utf-8" },
          ],
          body: Buffer.from(JSON.stringify(res.json), "utf8").toString("base64"),
        };
      }
      return {
        responseCode: res.status,
        responseHeaders: [...baseHeaders, { name: "Content-Type", value: "text/plain" }],
        body: Buffer.from(res.body || "", "utf8").toString("base64"),
      };
    }
    let relPath = parsed.pathname === "/" ? "index.html" : parsed.pathname.replace(/^\/+/, "");
    let filePath = path.join(distDir, relPath);
    if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
      filePath = path.join(distDir, "index.html");
    }
    return {
      responseCode: 200,
      responseHeaders: [...baseHeaders, { name: "Content-Type", value: contentTypeFor(filePath) }],
      body: fs.readFileSync(filePath).toString("base64"),
    };
  }

  const cdpPort = 19700 + Math.floor(Math.random() * 250);
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "kura-e2e-"));
  const stderrChunks = [];
  const chrome = spawn(
    chromiumBin,
    [
      "--headless=new",
      "--no-sandbox",
      "--disable-dev-shm-usage",
      "--disable-gpu",
      "--disable-extensions",
      "--disable-background-networking",
      "--no-first-run",
      "--remote-debugging-address=127.0.0.1",
      `--remote-debugging-port=${cdpPort}`,
      `--user-data-dir=${userDataDir}`,
      "about:blank",
    ],
    { stdio: ["ignore", "ignore", "pipe"] },
  );
  chrome.stderr?.on("data", (chunk) => {
    if (stderrChunks.length < 40) stderrChunks.push(chunk.toString("utf8"));
  });

  try {
    const ws = await connectWebSocket(
      await waitForPageTarget(cdpPort, () => stderrChunks.join("")),
    );
    let msgId = 0;
    const pending = new Map();
    const send = (method, params = {}) =>
      new Promise((resolve, reject) => {
        const id = ++msgId;
        pending.set(id, { resolve, reject });
        ws.send(JSON.stringify({ id, method, params }));
      });
    const evalJS = async (expression) => {
      const res = await send("Runtime.evaluate", {
        expression,
        awaitPromise: true,
        returnByValue: true,
      });
      if (res.exceptionDetails) {
        throw new Error(`JS exception: ${res.exceptionDetails.text}`);
      }
      return res.result?.value;
    };
    const waitFor = async (predicate, label, timeoutMs = 5000, intervalMs = 100) => {
      const deadline = Date.now() + timeoutMs;
      let lastError = null;
      while (Date.now() < deadline) {
        try {
          if (await predicate()) {
            return;
          }
          lastError = null;
        } catch (err) {
          lastError = err;
        }
        await sleep(intervalMs);
      }
      const suffix = lastError ? ` (last error: ${lastError.message})` : "";
      throw new Error(`Timed out after ${timeoutMs}ms waiting for ${label}${suffix}`);
    };
    const pressKey = async (key, code, windowsVirtualKeyCode) => {
      await send("Input.dispatchKeyEvent", {
        type: "keyDown",
        key,
        code,
        windowsVirtualKeyCode,
      });
      await send("Input.dispatchKeyEvent", {
        type: "keyUp",
        key,
        code,
        windowsVirtualKeyCode,
      });
    };
    const assertNoRawI18nKeys = async (context) => {
      const rawKeys = await evalJS(`(() => {
        const keys = ${JSON.stringify(knownI18nKeys)};
        const text = document.body?.innerText ?? "";
        return keys.filter((k) => text.includes(k));
      })()`);
      assert.deepEqual(
        rawKeys,
        [],
        `[${context}] Raw i18n keys found in visible DOM: ${rawKeys.join(", ")}`,
      );
    };
    const focusInputByLabel = async (labelSubstring, rootSelector = "document") =>
      evalJS(`(() => {
        const root = ${rootSelector === "document" ? "document" : `document.querySelector(${JSON.stringify(rootSelector)})`};
        if (!root) return null;
        const label = [...root.querySelectorAll('label')].find((l) => l.textContent?.includes(${JSON.stringify(labelSubstring)}));
        const input = label ? document.getElementById(label.getAttribute('for')) : null;
        if (!input) return null;
        input.focus();
        if (input.type !== "number" && typeof input.setSelectionRange === "function") {
          input.setSelectionRange(input.value.length, input.value.length);
        }
        return { id: input.id, value: input.value };
      })()`);
    const readInputByLabel = async (labelSubstring, rootSelector = "document") =>
      evalJS(`(() => {
        const root = ${rootSelector === "document" ? "document" : `document.querySelector(${JSON.stringify(rootSelector)})`};
        if (!root) return null;
        const label = [...root.querySelectorAll('label')].find((l) => l.textContent?.includes(${JSON.stringify(labelSubstring)}));
        const input = label ? document.getElementById(label.getAttribute('for')) : null;
        return input ? input.value : null;
      })()`);
    const clearAndTypeFocused = async (currentLen, text) => {
      for (let i = 0; i < currentLen; i++) {
        await pressKey("Backspace", "Backspace", 8);
        await sleep(25);
      }
      if (text) {
        for (const ch of [...text]) {
          await send("Input.insertText", { text: ch });
          await sleep(30);
        }
      }
    };

    ws.onMessage((text) => {
      const msg = JSON.parse(text);
      if (msg.id && pending.has(msg.id)) {
        const { resolve, reject } = pending.get(msg.id);
        pending.delete(msg.id);
        if (msg.error) reject(new Error(msg.error.message));
        else resolve(msg.result);
        return;
      }
      if (msg.method === "Fetch.requestPaused") {
        const { requestId, request } = msg.params;
        if (request.url.startsWith(ORIGIN)) {
          const resp = serveRequest(request.url, request.method, request.postData);
          send("Fetch.fulfillRequest", { requestId, ...resp }).catch(() => {});
        } else {
          send("Fetch.failRequest", { requestId, errorReason: "BlockedByClient" }).catch(() => {});
        }
      } else if (msg.method === "Runtime.exceptionThrown") {
        pageErrors.push(msg.params.exceptionDetails?.text || "unknown exception");
      } else if (msg.method === "Runtime.consoleAPICalled" && msg.params.type === "error") {
        const args = (msg.params.args || []).map((a) => a.value ?? a.description ?? "").join(" ");
        consoleErrors.push(args);
      } else if (msg.method === "Log.entryAdded" && msg.params.entry?.level === "error") {
        const entry = msg.params.entry;
        // Ignore the expected 404 for /wails/custom.js probed by Wails v3 runtime.js.
        if (entry.url?.endsWith("/wails/custom.js")) {
          return;
        }
        logErrors.push(`${entry.source}: ${entry.text}`);
      }
    });

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Log.enable");
    await send("Fetch.enable", { patterns: [{ urlPattern: `${ORIGIN}/*` }] });
    await send("Emulation.setDeviceMetricsOverride", {
      width: 1360,
      height: 880,
      deviceScaleFactor: 1,
      mobile: false,
    });

    await send("Page.navigate", { url: `${ORIGIN}/` });
    await waitFor(
      () =>
        evalJS(
          `Boolean(document.querySelector('[data-testid="status-app-version"]')?.textContent?.trim())`,
        ),
      "initial status bar app version",
    );

    // [1/9] Runtime load, version, zero raw i18n keys, external links
    const runtimeCheck = await evalJS(`({
      hasCallByName: typeof window.wails?.Call?.ByName === "function",
      hasBrowserOpenURL: typeof window.wails?.Browser?.OpenURL === "function",
      hasEventsOn: typeof window.wails?.Events?.On === "function",
      versionText: document.querySelector('[data-testid="status-app-version"]')?.textContent?.trim() ?? "",
      alertText: document.querySelector('[role="alert"]')?.textContent?.trim() ?? "",
    })`);
    assert.equal(
      runtimeCheck.hasCallByName,
      true,
      "window.wails.Call.ByName must be loaded from /wails/runtime.js",
    );
    assert.equal(
      runtimeCheck.hasBrowserOpenURL,
      true,
      "window.wails.Browser.OpenURL must be loaded from /wails/runtime.js",
    );
    assert.equal(
      runtimeCheck.hasEventsOn,
      true,
      "window.wails.Events.On must be loaded from /wails/runtime.js",
    );
    assert.equal(
      runtimeCheck.alertText,
      "",
      `Unexpected error banner on startup: ${runtimeCheck.alertText}`,
    );
    assert.equal(
      runtimeCheck.versionText,
      `v${E2E_VERSION}`,
      "Status bar must display release version",
    );
    await assertNoRawI18nKeys("startup");
    await evalJS(
      `document.querySelector('.top-nav-icon-link[href*="github.com/tai-kun/kura"]')?.click()`,
    );
    await sleep(200);
    await evalJS(
      `document.querySelector('.top-nav-tab-link[href="https://tai-kun.github.io/kura/"]')?.click()`,
    );
    await sleep(200);
    const currentHref = await evalJS(`window.location.href`);
    assert.equal(currentHref, `${ORIGIN}/`, "Clicking external links must not navigate away");
    assert.deepEqual(
      openedUrls,
      ["https://github.com/tai-kun/kura", "https://tai-kun.github.io/kura/"],
      "GitHub and docs links must call Wails Browser.OpenURL",
    );
    assertNoRuntimeErrors("step 1");
    console.log(
      "PASS [1/9] /wails/runtime.js loaded, version rendered, zero raw i18n keys, Browser.OpenURL verified",
    );

    // [2/9] First-Run Wizard: presets, cancel/reopen reset, complete creation
    await evalJS(
      `[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('バックアップの設定'))?.click()`,
    );
    await waitFor(
      () => evalJS(`Boolean(document.querySelector('[role="dialog"]'))`),
      "first-run wizard open",
    );
    const initialWizardName = await focusInputByLabel("設定の名前を入力", '[role="dialog"]');
    assert.ok(initialWizardName, "Wizard plan name input must exist");
    await send("Input.insertText", { text: "-stale-draft" });
    await sleep(100);
    const dirtyWizardName = await readInputByLabel("設定の名前を入力", '[role="dialog"]');
    assert.equal(dirtyWizardName, `${initialWizardName.value}-stale-draft`);

    await pressKey("Escape", "Escape", 27);
    await waitFor(
      () => evalJS(`!document.querySelector('[role="dialog"]')`),
      "wizard closed after Escape cancel",
    );
    await evalJS(
      `[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('バックアップの設定'))?.click()`,
    );
    await waitFor(
      () => evalJS(`Boolean(document.querySelector('[role="dialog"]'))`),
      "first-run wizard reopened",
    );
    const reopenedWizardName = await readInputByLabel("設定の名前を入力", '[role="dialog"]');
    assert.equal(
      reopenedWizardName,
      initialWizardName.value,
      `Wizard did not reset stale input on cancel/reopen: got ${reopenedWizardName}`,
    );

    await evalJS(
      `[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`,
    );
    await sleep(250);
    const hasOneDrivePreset = await evalJS(
      `document.querySelector('[role="dialog"]')?.textContent?.includes('~/OneDrive/Documents') ?? false`,
    );
    assert.equal(hasOneDrivePreset, true, "Wizard must render OS-detected preset folder");
    await evalJS(
      `[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`,
    );
    await sleep(150);
    await evalJS(
      `[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`,
    );
    await sleep(150);
    await evalJS(
      `[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`,
    );
    await sleep(150);
    await evalJS(`(() => {
      const el = document.querySelector('[role="dialog"] [aria-label="暗号化パスワード"]');
      el.focus();
    })()`);
    await send("Input.insertText", { text: "e2e-strong-passphrase-2026" });
    await sleep(150);
    await evalJS(
      `[...document.querySelectorAll('[role="dialog"] [role="checkbox"]')].find((c) => c.closest('label')?.textContent?.includes('控えました'))?.click()`,
    );
    await sleep(150);
    await evalJS(
      `[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`,
    );
    await sleep(200);
    await evalJS(
      `[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('この内容で設定を作成'))?.click()`,
    );
    await waitFor(
      () => savedProfiles.length === 1 && evalJS(`!document.querySelector('[role="dialog"]')`),
      "wizard save and close",
    );
    assert.deepEqual(savedProfiles[0].targets[0].selection.paths, ["~/OneDrive/Documents"]);
    assertNoRuntimeErrors("step 2");
    console.log(
      "PASS [2/9] First-Run Wizard presets, cancel/reopen reset, and SaveProfile (initRepo=true) verified",
    );

    // [3/9] Backup Settings - Local destination & numeric RetentionFields input
    await evalJS(
      `[...document.querySelectorAll('button, a')].find((b) => b.textContent?.includes('バックアップ設定'))?.click()`,
    );
    await waitFor(
      () =>
        evalJS(
          `[...document.querySelectorAll('button')].some((b) => b.textContent?.includes('設定を編集'))`,
        ),
      "edit settings disclosure trigger in profiles view",
    );
    await evalJS(
      `[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('設定を編集'))?.click()`,
    );
    await waitFor(
      () => evalJS(`Boolean([...document.querySelectorAll('label')].find((l) => l.textContent?.includes('保存先フォルダーパス')))`),
      "repo_path input in destination settings",
    );
    const repoInfo = await focusInputByLabel("保存先フォルダーパス");
    assert.ok(repoInfo, "repo_path input must be focusable");
    for (const ch of [..."-edited"]) {
      await send("Input.insertText", { text: ch });
      await sleep(50);
    }
    await sleep(150);
    const editedRepoPath = await readInputByLabel("保存先フォルダーパス");
    assert.equal(editedRepoPath, `${repoInfo.value}-edited`, "repo_path must not revert");

    await evalJS(
      `[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('高度な設定'))?.click()`,
    );
    await waitFor(
      () => evalJS(`Boolean([...document.querySelectorAll('label')].find((l) => l.textContent?.includes('接続確認パス')))`),
      "mount_point input after expanding advanced settings",
    );
    const mountInfo = await focusInputByLabel("接続確認パス");
    assert.ok(mountInfo, "mount_point input must be focusable");
    await clearAndTypeFocused(mountInfo.value.length, "/mnt/e2e-backup");
    await sleep(150);
    const editedMountPoint = await readInputByLabel("接続確認パス");
    assert.equal(editedMountPoint, "/mnt/e2e-backup", "mount_point must not revert");

    const keepLastInfo = await focusInputByLabel("直近の履歴");
    assert.ok(keepLastInfo, "keepLast numeric input must be focusable");
    await clearAndTypeFocused(keepLastInfo.value.length, "");
    await sleep(150);
    const clearedKeepLast = await readInputByLabel("直近の履歴");
    assert.equal(clearedKeepLast, "", `Retention numeric input snapped back to '${clearedKeepLast}' instead of staying empty`);
    await send("Input.insertText", { text: "9" });
    await sleep(150);
    const updatedKeepLast = await readInputByLabel("直近の履歴");
    assert.equal(updatedKeepLast, "9");

    await evalJS(
      `[...document.querySelectorAll('.target-editor-footer button')].find((b) => b.textContent?.includes('保存'))?.click()`,
    );
    await waitFor(
      () =>
        savedProfiles[0]?.targets?.[0]?.options?.repo_path === `${repoInfo.value}-edited` &&
        savedProfiles[0]?.targets?.[0]?.options?.mount_point === "/mnt/e2e-backup" &&
        savedProfiles[0]?.targets?.[0]?.retention?.keepLast === 9,
      "SaveProfile to persist local repo_path, mount_point, and keepLast",
    );
    assert.equal(await readInputByLabel("保存先フォルダーパス"), `${repoInfo.value}-edited`);
    assertNoRuntimeErrors("step 3");
    console.log(
      "PASS [3/9] Local repo_path, mount_point, and numeric RetentionFields (clear to '' -> 9) persisted",
    );

    // [4/9] Backup Settings - Google Drive destination
    await evalJS(
      `[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('Google ドライブを追加'))?.click()`,
    );
    await waitFor(
      () => savedProfiles[0]?.targets?.some((t) => t.type === "gdrive"),
      "gdrive target added via SaveProfile",
    );
    await evalJS(`(() => {
      const btns = [...document.querySelectorAll('button')].filter((b) => b.textContent?.includes('設定を編集'));
      btns.at(-1)?.click();
    })()`);
    await waitFor(
      () =>
        evalJS(
          `[...document.querySelectorAll('label')].some((l) => l.textContent?.includes('Google ドライブ上の保存先フォルダー'))`,
        ),
      "gdrive target editor fields",
    );
    const subpathInfo = await focusInputByLabel("Google ドライブ上の保存先フォルダー");
    assert.ok(subpathInfo, "repo_subpath input must be focusable");
    await clearAndTypeFocused(subpathInfo.value.length, "KuraE2E/backup-dir");
    await sleep(150);
    assert.equal(
      await readInputByLabel("Google ドライブ上の保存先フォルダー"),
      "KuraE2E/backup-dir",
      "repo_subpath must not revert",
    );

    const remoteInfo = await focusInputByLabel("rclone リモート名");
    assert.ok(remoteInfo, "rclone_remote input must be focusable");
    await clearAndTypeFocused(remoteInfo.value.length, "kura-gdrive-e2e");
    await sleep(150);
    assert.equal(
      await readInputByLabel("rclone リモート名"),
      "kura-gdrive-e2e",
      "rclone_remote must not revert",
    );

    await evalJS(
      `[...document.querySelectorAll('.target-editor-footer button')].find((b) => b.textContent?.includes('保存'))?.click()`,
    );
    await waitFor(
      () =>
        savedProfiles[0]?.targets?.some(
          (t) =>
            t.type === "gdrive" &&
            t.options?.repo_subpath === "KuraE2E/backup-dir" &&
            t.options?.rclone_remote === "kura-gdrive-e2e",
        ),
      "SaveProfile to persist gdrive repo_subpath and rclone_remote",
    );
    assertNoRuntimeErrors("step 4");
    console.log("PASS [4/9] Google Drive repo_subpath & rclone_remote editing persisted and saved");

    // [5/9] Restore & Snapshot Diff dynamic rendering + filter reset on reopen
    await evalJS(
      `[...document.querySelectorAll('.top-nav-tabs button, .top-nav-tabs a, button')].find((b) => b.textContent?.trim() === '復元・比較')?.click()`,
    );
    await waitFor(
      () =>
        evalJS(
          `[...document.querySelectorAll('button')].some((b) => b.textContent?.includes('過去の履歴を読み込む'))`,
        ),
      "load snapshots button in restore view",
    );
    await evalJS(
      `[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('過去の履歴を読み込む'))?.click()`,
    );
    await waitFor(
      () => evalJS(`document.body.textContent?.includes('snap0002') && document.body.textContent?.includes('snap0001')`),
      "snapshot list rows",
    );
    await evalJS(
      `[...document.querySelectorAll('button, [role="option"], tr')].find((el) => el.textContent?.includes('snap0002'))?.click()`,
    );
    await waitFor(
      () => evalJS(`document.body.textContent?.includes('report.pdf')`),
      "file list rows for snap0002",
    );
    const checkboxCountBefore = await evalJS(
      `document.querySelectorAll('.restore-files-area [role="checkbox"][aria-checked="true"]').length`,
    );
    await evalJS(
      `document.querySelector('.restore-files-area [role="checkbox"]')?.click()`,
    );
    await sleep(150);
    const checkboxCountAfter = await evalJS(
      `document.querySelectorAll('.restore-files-area [role="checkbox"][aria-checked="true"]').length`,
    );
    assert.notEqual(checkboxCountAfter, checkboxCountBefore, "File selection checkbox must toggle");

    await evalJS(`document.querySelector('[aria-label="比較対象として選択: snap0002"]')?.click()`);
    await sleep(150);
    await evalJS(`document.querySelector('[aria-label="比較対象として選択: snap0001"]')?.click()`);
    await waitFor(
      () =>
        evalJS(
          `[...document.querySelectorAll('button')].some((b) => b.textContent?.includes('差分を表示する') && !b.disabled)`,
        ),
      "enabled show diff button",
    );
    await evalJS(
      `[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('差分を表示する'))?.click()`,
    );
    await waitFor(
      () => evalJS(`Boolean(document.querySelector('[role="dialog"] [aria-label="差分をパスで絞り込み"]:not([disabled])'))`),
      "enabled snapshot diff dialog search input",
    );
    await evalJS(`document.querySelector('[role="dialog"] [aria-label="差分をパスで絞り込み"]:not([disabled])')?.focus()`);
    await send("Input.insertText", { text: "budget.csv" });
    await waitFor(
      () =>
        evalJS(`(() => {
          const text = document.querySelector('[role="dialog"]')?.textContent ?? "";
          return text.includes("budget.csv") && !text.includes("archive-old.txt");
        })()`),
      "filtered diff dialog to show budget.csv and exclude archive-old.txt",
    );

    await pressKey("Escape", "Escape", 27);
    await waitFor(
      () => evalJS(`!document.querySelector('[role="dialog"]')`),
      "snapshot diff dialog closed",
    );
    await evalJS(
      `[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('差分を表示する'))?.click()`,
    );
    await waitFor(
      () => evalJS(`Boolean(document.querySelector('[role="dialog"] [aria-label="差分をパスで絞り込み"]:not([disabled])'))`),
      "snapshot diff dialog reopened",
    );
    const reopenedDiffQuery = await evalJS(
      `document.querySelector('[role="dialog"] [aria-label="差分をパスで絞り込み"]:not([disabled])')?.value ?? ""`,
    );
    assert.equal(
      reopenedDiffQuery,
      "",
      `Snapshot diff search query must reset on reopen, got '${reopenedDiffQuery}'`,
    );
    await pressKey("Escape", "Escape", 27);
    await waitFor(
      () => evalJS(`!document.querySelector('[role="dialog"]')`),
      "snapshot diff dialog closed after reset check",
    );
    assertNoRuntimeErrors("step 5");
    console.log(
      "PASS [5/9] Restore snapshots, file checkboxes, Snapshot Diff filtering & query reset verified",
    );

    // [6/9] Diagnostics & Run History dynamic rendering
    await evalJS(
      `[...document.querySelectorAll('.top-nav-tabs button, .top-nav-tabs a, button')].find((b) => b.textContent?.trim()?.startsWith('履歴・診断'))?.click()`,
    );
    await waitFor(
      () => evalJS(`document.body.textContent?.includes('run-e2e-001') || document.body.textContent?.includes('成功')`),
      "run history rows rendered in diagnostics view",
    );
    await evalJS(
      `[...document.querySelectorAll('.history-row, [role="row"], button')].find((el) => el.textContent?.includes('成功') || el.textContent?.includes('e2e-backup'))?.click()`,
    );
    await waitFor(
      () => evalJS(`document.body.textContent?.includes('e2e-backup-started') || document.body.textContent?.includes('e2e-backup-finished-ok')`),
      "run detail log rendered after selecting row",
    );
    assertNoRuntimeErrors("step 6");
    console.log("PASS [6/9] Diagnostics Run History rows, status badges, and detail log rendering verified");

    // [7/9] Live language switching (ja -> en -> ja) with zero raw i18n keys
    const openLangAndSelect = async (targetLabel) => {
      await evalJS(
        `document.querySelector('button[aria-label*="言語"], button[aria-label*="Language"]')?.click()`,
      );
      await waitFor(
        () =>
          evalJS(
            `[...document.querySelectorAll('[role="menuitemradio"], [role="option"], [role="menuitem"]')].some((el) => el.textContent?.includes(${JSON.stringify(targetLabel)}))`,
          ),
        `language menu option ${targetLabel}`,
      );
      await evalJS(
        `[...document.querySelectorAll('[role="menuitemradio"], [role="option"], [role="menuitem"]')].find((el) => el.textContent?.includes(${JSON.stringify(targetLabel)}))?.click()`,
      );
    };
    await openLangAndSelect("English");
    await waitFor(
      () => evalJS(`document.body.textContent?.includes('Logs & Diagnostics') && document.body.textContent?.includes('Profiles')`),
      "live switch to English",
    );
    await assertNoRawI18nKeys("lang-en");

    await openLangAndSelect("日本語");
    await waitFor(
      () => evalJS(`document.body.textContent?.includes('履歴・診断') && document.body.textContent?.includes('バックアップ設定')`),
      "live switch back to Japanese",
    );
    await assertNoRawI18nKeys("lang-ja");
    assertNoRuntimeErrors("step 7");
    console.log("PASS [7/9] Live language switching (ja -> en -> ja) verified with zero raw i18n keys");

    // [8/9] Updater (signed build): badge, popover, ApplyUpgrade, SkipVersion
    const updateBadgeText = await evalJS(
      `[...document.querySelectorAll('footer button')].find((b) => b.textContent?.includes('v0.3.0'))?.textContent?.trim() ?? ""`,
    );
    assert.ok(updateBadgeText.includes("v0.3.0"), `Expected update badge for v0.3.0, got: ${updateBadgeText}`);
    await evalJS(
      `[...document.querySelectorAll('footer button')].find((b) => b.textContent?.includes('v0.3.0'))?.click()`,
    );
    await sleep(200);
    const popoverNotes = await evalJS(`document.querySelector('.update-popover')?.textContent ?? ""`);
    assert.ok(popoverNotes.includes("ML-DSA-87 verified updater fixes"), "Update popover must show release notes");
    await evalJS(
      `[...document.querySelectorAll('.update-popover button')].find((b) => b.textContent?.includes('今すぐ更新'))?.click()`,
    );
    await sleep(250);
    assert.equal(applyUpgradeCalls, 1, "Clicking upgrade button must invoke UpdateService.ApplyUpgrade");
    await evalJS(
      `[...document.querySelectorAll('.update-popover button')].find((b) => b.textContent?.includes('スキップ'))?.click()`,
    );
    await sleep(300);
    assert.equal(skippedVersion, "v0.3.0", "Clicking skip must invoke UpdateService.SkipVersion('v0.3.0')");
    const badgeAfterSkip = await evalJS(
      `[...document.querySelectorAll('footer button')].some((b) => b.textContent?.includes('v0.3.0'))`,
    );
    assert.equal(badgeAfterSkip, false, "Update badge must hide after skipping version");
    assertNoRuntimeErrors("step 8");
    console.log("PASS [8/9] Updater (signed build) badge, ApplyUpgrade, and SkipVersion flow verified");

    // [9/9] Updater (unsigned build): release URL fallback via Browser.OpenURL
    const expectedReleaseUrl = "https://github.com/tai-kun/kura/releases/tag/v0.3.0";
    updateState = { ...updateState, available: true, skipped: false, canSelfUpgrade: false };
    await send("Page.reload", { ignoreCache: true });
    await waitFor(
      () =>
        evalJS(
          `[...document.querySelectorAll('footer button')].some((b) => b.textContent?.includes('v0.3.0'))`,
        ),
      "update badge button for v0.3.0 after reload",
    );
    await evalJS(
      `[...document.querySelectorAll('footer button')].find((b) => b.textContent?.includes('v0.3.0'))?.click()`,
    );
    await waitFor(
      () =>
        evalJS(
          `[...document.querySelectorAll('.update-popover button')].some((b) => b.textContent?.includes('リリースページを開く'))`,
        ),
      "open release page button in update popover",
    );
    await evalJS(
      `[...document.querySelectorAll('.update-popover button')].find((b) => b.textContent?.includes('リリースページを開く'))?.click()`,
    );
    await waitFor(
      () => openedUrls.includes(expectedReleaseUrl),
      "release URL to be opened via Browser.OpenURL",
    );
    assert.equal(applyUpgradeCalls, 1, "Unsigned build must not call ApplyUpgrade");
    assertNoRuntimeErrors("step 9");
    console.log("PASS [9/9] Updater (unsigned build) falls back to GitHub release URL via Browser.OpenURL");

    try {
      await send("Browser.close");
    } catch {}
    ws.close();
  } finally {
    chrome.kill();
    await sleep(250);
    try {
      fs.rmSync(userDataDir, { recursive: true, force: true });
    } catch {}
  }
}

await main();
