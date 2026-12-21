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

const CSP_HEADER =
  "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'";

const ORIGIN = "https://kura.app.test";
const E2E_VERSION = "0.9.9-e2e";
const SERVICE_PKG = "github.com/tai-kun/kura/internal/app/wails";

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
    `Chromium CDP endpoint did not start in time.${diag ? `
Chrome stderr:
${diag}` : ""}`,
  );
}

async function main() {
  if (!fs.existsSync(path.join(distDir, "index.html"))) {
    throw new Error("frontend/dist/index.html not found. Run `mise run build:frontend` first.");
  }
  const runtimeJS = loadWailsRuntimeJS();
  const chromiumBin = findChromiumBinary();

  const savedProfiles = [];
  const openedUrls = [];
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
            assert.ok(initialPassword.length >= 12, "wizard SaveProfile must pass initialPassword >= 12 chars");
          } else {
            assert.equal(initialPassword, "", "edit SaveProfile must pass empty initialPassword");
          }
          const idx = savedProfiles.findIndex((p) => p.id === profile.id);
          if (idx >= 0) savedProfiles[idx] = profile;
          else savedProfiles.push(profile);
          return { status: 200, json: profile };
        }
        case `${SERVICE_PKG}.BackupService.ListRuns`:
          return { status: 200, json: [] };
        case `${SERVICE_PKG}.RestoreService.ListActiveMounts`:
          return { status: 200, json: [] };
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
      }
    });

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Fetch.enable", { patterns: [{ urlPattern: `${ORIGIN}/*` }] });
    await send("Emulation.setDeviceMetricsOverride", {
      width: 1360,
      height: 880,
      deviceScaleFactor: 1,
      mobile: false,
    });

    await send("Page.navigate", { url: `${ORIGIN}/` });
    for (let i = 0; i < 40; i++) {
      const ready = await evalJS(
        `Boolean(document.querySelector('[data-testid="status-app-version"]')?.textContent?.trim())`,
      );
      if (ready) break;
      await sleep(200);
    }

    // 1. Verify real Wails v3 runtime.js loaded and initialized window.wails
    const runtimeCheck = await evalJS(`({
      hasCallByName: typeof window.wails?.Call?.ByName === "function",
      hasBrowserOpenURL: typeof window.wails?.Browser?.OpenURL === "function",
      hasEventsOn: typeof window.wails?.Events?.On === "function",
      versionText: document.querySelector('[data-testid="status-app-version"]')?.textContent?.trim() ?? "",
      alertText: document.querySelector('[role="alert"]')?.textContent?.trim() ?? "",
    })`);
    assert.equal(runtimeCheck.hasCallByName, true, "window.wails.Call.ByName must be loaded from /wails/runtime.js");
    assert.equal(runtimeCheck.hasBrowserOpenURL, true, "window.wails.Browser.OpenURL must be loaded from /wails/runtime.js");
    assert.equal(runtimeCheck.hasEventsOn, true, "window.wails.Events.On must be loaded from /wails/runtime.js");
    assert.equal(runtimeCheck.alertText, "", `Unexpected error banner on startup: ${runtimeCheck.alertText}`);
    assert.equal(runtimeCheck.versionText, `v${E2E_VERSION}`, "Status bar must display release version");
    console.log("PASS [1/7] Production /wails/runtime.js loaded & release version displayed:", runtimeCheck.versionText);

    // 2. Verify external links invoke Wails Browser.OpenURL without navigating WebView
    await evalJS(`document.querySelector('.top-nav-icon-link[href*="github.com/tai-kun/kura"]')?.click()`);
    await sleep(250);
    await evalJS(`document.querySelector('.top-nav-tab-link[href="https://tai-kun.github.io/kura/"]')?.click()`);
    await sleep(250);
    const currentHref = await evalJS(`window.location.href`);
    assert.equal(currentHref, `${ORIGIN}/`, "Clicking external links must not navigate the WebView away");
    assert.deepEqual(
      openedUrls,
      ["https://github.com/tai-kun/kura", "https://tai-kun.github.io/kura/"],
      "Clicking GitHub and documentation links must call Wails Browser.OpenURL",
    );
    console.log("PASS [2/7] GitHub & docs links invoked Wails Browser.OpenURL:", openedUrls.join(", "));

    // 3. Verify OS-detected preset folders appear in FirstRunWizardDialog
    await evalJS(`[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('バックアップの設定'))?.click()`);
    await sleep(250);
    await evalJS(`[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`);
    await sleep(250);
    const hasOneDrivePreset = await evalJS(`document.querySelector('[role="dialog"]')?.textContent?.includes('~/OneDrive/Documents') ?? false`);
    assert.equal(hasOneDrivePreset, true, "Wizard must render OS-detected preset folder ~/OneDrive/Documents");
    console.log("PASS [3/7] OS-detected preset folder rendered in wizard");

    // 4. Verify saving a backup profile succeeds end-to-end over real /wails/runtime
    await evalJS(`[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`);
    await sleep(180);
    await evalJS(`[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`);
    await sleep(180);
    await evalJS(`[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`);
    await sleep(180);
    await evalJS(`(() => {
      const el = document.querySelector('[role="dialog"] [aria-label="暗号化パスワード"]');
      const proto = el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
      const setter = Object.getOwnPropertyDescriptor(proto, "value").set;
      setter.call(el, "e2e-strong-passphrase-2026");
      el.dispatchEvent(new Event("input", { bubbles: true }));
      el.dispatchEvent(new Event("change", { bubbles: true }));
    })()`);
    await sleep(150);
    await evalJS(`[...document.querySelectorAll('[role="dialog"] [role="checkbox"]')].find((c) => c.closest('label')?.textContent?.includes('控えました'))?.click()`);
    await sleep(150);
    await evalJS(`[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('次へ'))?.click()`);
    await sleep(200);
    await evalJS(`[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent?.includes('この内容で設定を作成'))?.click()`);
    await sleep(450);

    const postSave = await evalJS(`({
      dialogOpen: Boolean(document.querySelector('[role="dialog"]')),
      alertText: document.querySelector('[role="alert"]')?.textContent?.trim() ?? "",
      bodyText: document.body.textContent ?? "",
    })`);
    assert.equal(postSave.alertText, "", `Unexpected error banner after SaveProfile: ${postSave.alertText}`);
    assert.equal(postSave.dialogOpen, false, "Wizard dialog must close after saving");
    assert.equal(savedProfiles.length, 1, "SaveProfile must persist profile via /wails/runtime");
    assert.deepEqual(savedProfiles[0].targets[0].selection.paths, ["~/OneDrive/Documents"]);
    assert.ok(postSave.bodyText.includes("大切なファイル"), "Dashboard must render newly saved profile");
    assert.deepEqual(pageErrors, [], `Unexpected page exceptions: ${pageErrors.join("; ")}`);
    assert.deepEqual(consoleErrors, [], `Unexpected console errors: ${consoleErrors.join("; ")}`);
    console.log("PASS [4/7] ProfileService.SaveProfile succeeded end-to-end via real /wails/runtime");

    // 5. Verify editing destination fields in Backup Settings persists and saves with initRepo=false
    await evalJS(`[...document.querySelectorAll('button, a')].find((b) => b.textContent?.includes('バックアップ設定'))?.click()`);
    await waitFor(
      () =>
        evalJS(`[...document.querySelectorAll('button')].some((b) => b.textContent?.includes('設定を編集'))`),
      "edit settings disclosure trigger in profiles view",
    );
    await evalJS(`[...document.querySelectorAll('button')].find((b) => b.textContent?.includes('設定を編集'))?.click()`);
    await waitFor(
      () =>
        evalJS(`(() => {
          const label = [...document.querySelectorAll('label')].find((l) => l.textContent?.includes('保存先フォルダーパス'));
          return Boolean(label && document.getElementById(label.getAttribute('for')));
        })()`),
      "repo_path input in destination settings",
    );
    const initialRepoPath = await evalJS(`(() => {
      const label = [...document.querySelectorAll('label')].find((l) => l.textContent?.includes('保存先フォルダーパス'));
      const input = document.getElementById(label.getAttribute('for'));
      input.focus();
      input.setSelectionRange(input.value.length, input.value.length);
      return input.value;
    })()`);
    for (const ch of [..."-edited"]) {
      await send("Input.insertText", { text: ch });
      await sleep(80);
    }
    await sleep(150);
    const editedRepoPath = await evalJS(`(() => {
      const label = [...document.querySelectorAll('label')].find((l) => l.textContent?.includes('保存先フォルダーパス'));
      return document.getElementById(label.getAttribute('for'))?.value ?? "";
    })()`);
    assert.equal(
      editedRepoPath,
      `${initialRepoPath}-edited`,
      `Destination input reverted or dropped typed text: expected ${initialRepoPath}-edited, got ${editedRepoPath}`,
    );
    await evalJS(`[...document.querySelectorAll('.target-editor-footer button')].find((b) => b.textContent?.includes('保存'))?.click()`);
    await waitFor(
      () => savedProfiles[0]?.targets?.[0]?.options?.repo_path === `${initialRepoPath}-edited`,
      "SaveProfile to persist edited repo_path",
    );
    assert.equal(savedProfiles[0].targets[0].options.repo_path, `${initialRepoPath}-edited`);
    console.log("PASS [5/7] Destination field editing persisted and saved with initRepo=false");

    // 6. Verify update badge, popover, ApplyUpgrade, and SkipVersion flow
    const updateBadgeText = await evalJS(`
      [...document.querySelectorAll('footer button')].find((b) => b.textContent?.includes('v0.3.0'))?.textContent?.trim() ?? ""
    `);
    assert.ok(updateBadgeText.includes("v0.3.0"), `Expected update badge for v0.3.0, got: ${updateBadgeText}`);
    await evalJS(`[...document.querySelectorAll('footer button')].find((b) => b.textContent?.includes('v0.3.0'))?.click()`);
    await sleep(200);
    const popoverNotes = await evalJS(`document.querySelector('.update-popover')?.textContent ?? ""`);
    assert.ok(popoverNotes.includes("ML-DSA-87 verified updater fixes"), "Update popover must show release notes");
    await evalJS(`[...document.querySelectorAll('.update-popover button')].find((b) => b.textContent?.includes('今すぐ更新'))?.click()`);
    await sleep(250);
    assert.equal(applyUpgradeCalls, 1, "Clicking upgrade button must invoke UpdateService.ApplyUpgrade");
    await evalJS(`[...document.querySelectorAll('.update-popover button')].find((b) => b.textContent?.includes('スキップ'))?.click()`);
    await sleep(300);
    assert.equal(skippedVersion, "v0.3.0", "Clicking skip must invoke UpdateService.SkipVersion('v0.3.0')");
    const badgeAfterSkip = await evalJS(`
      [...document.querySelectorAll('footer button')].some((b) => b.textContent?.includes('v0.3.0'))
    `);
    assert.equal(badgeAfterSkip, false, "Update badge must hide after skipping version");
    console.log("PASS [6/7] Updater badge, ApplyUpgrade, and SkipVersion flow verified");

    // 7. Verify unsigned local build (canSelfUpgrade=false) opens release page via Browser.OpenURL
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
    assert.ok(
      openedUrls.includes(expectedReleaseUrl),
      `Expected release URL to be opened via Browser.OpenURL, got: ${JSON.stringify(openedUrls)}`,
    );
    assert.deepEqual(pageErrors, [], `Unexpected page exceptions: ${pageErrors.join("; ")}`);
    assert.deepEqual(consoleErrors, [], `Unexpected console errors: ${consoleErrors.join("; ")}`);
    console.log("PASS [7/7] Unsigned build falls back to opening GitHub release URL via Browser.OpenURL");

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
