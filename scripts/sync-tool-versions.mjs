import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

const rootDir = path.resolve(import.meta.dirname, "..");

function parseMiseTools(tomlText) {
  const tools = {};
  let inTools = false;
  for (const rawLine of tomlText.split(/\r?\n/)) {
    const line = rawLine.replace(/#.*$/, "").trim();
    if (!line) continue;
    if (line.startsWith("[")) {
      inTools = line === "[tools]";
      continue;
    }
    if (!inTools) continue;
    const match = line.match(/^(?:"([^"]+)"|([A-Za-z0-9_.:/-]+))\s*=\s*"([^"]+)"$/);
    if (match) {
      const key = match[1] ?? match[2];
      tools[key] = match[3];
    }
  }
  return tools;
}

function withV(version) {
  return version.startsWith("v") ? version : `v${version}`;
}

function updateFile(relPath, transform) {
  const fullPath = path.join(rootDir, relPath);
  if (!fs.existsSync(fullPath)) return false;
  const before = fs.readFileSync(fullPath, "utf8");
  const after = transform(before);
  if (before === after) return false;
  fs.writeFileSync(fullPath, after, "utf8");
  console.log(`updated: ${relPath}`);
  return true;
}

const miseTomlPath = path.join(rootDir, "mise.toml");
const tools = parseMiseTools(fs.readFileSync(miseTomlPath, "utf8"));

const goVersion = tools["go"];
const nodeVersion = tools["node"];
const pnpmVersion = tools["pnpm"];
const golangciLintVersion = tools["golangci-lint"];
const declscopeVersion = tools["github:mpyw/declscope"];
const nilawayVersion = tools["go:go.uber.org/nilaway/cmd/nilaway"];
const govulncheckVersion = tools["go:golang.org/x/vuln/cmd/govulncheck"];
const gremlinsVersion = tools["github:go-gremlins/gremlins"];

let changed = false;

if (goVersion) {
  changed =
    updateFile("go.mod", (text) => text.replace(/^go\s+\S+$/m, `go ${goVersion}`)) || changed;
}

const workflowsDir = path.join(rootDir, ".github", "workflows");
if (fs.existsSync(workflowsDir)) {
  const workflowFiles = fs
    .readdirSync(workflowsDir)
    .filter((f) => f.endsWith(".yml") || f.endsWith(".yaml"))
    .sort();

  for (const file of workflowFiles) {
    const relPath = path.posix.join(".github/workflows", file);
    const updated = updateFile(relPath, (text) => {
      let next = text;
      if (golangciLintVersion) {
        next = next.replace(
          /(uses:\s*golangci\/golangci-lint-action@[^\n]*\n\s+with:\n\s+version:\s*)\S+/g,
          `$1${withV(golangciLintVersion)}`,
        );
      }
      if (declscopeVersion) {
        next = next.replace(
          /(go install github\.com\/mpyw\/declscope\/cmd\/declscope@)\S+/g,
          `$1${withV(declscopeVersion)}`,
        );
      }
      if (nilawayVersion) {
        next = next.replace(
          /(go install go\.uber\.org\/nilaway\/cmd\/nilaway@)\S+/g,
          `$1${withV(nilawayVersion)}`,
        );
      }
      if (govulncheckVersion) {
        next = next.replace(
          /(go install golang\.org\/x\/vuln\/cmd\/govulncheck@)\S+/g,
          `$1${withV(govulncheckVersion)}`,
        );
      }
      if (gremlinsVersion) {
        next = next.replace(
          /(mise exec github:go-gremlins\/gremlins@)\S+/g,
          `$1${gremlinsVersion}`,
        );
      }
      if (pnpmVersion) {
        next = next.replace(
          /(uses:\s*pnpm\/action-setup@[^\n]*\n\s+with:\n\s+version:\s*)\S+/g,
          `$1${pnpmVersion}`,
        );
      }
      if (nodeVersion) {
        next = next.replace(/(node-version:\s*)"[^"]+"/g, `$1"${nodeVersion}"`);
      }
      return next;
    });
    changed = updated || changed;
  }
}

const updatedPnpmDirs = [];
if (pnpmVersion) {
  for (const dir of ["frontend", "website"]) {
    const relPath = `${dir}/package.json`;
    const updated = updateFile(relPath, (text) =>
      text.replace(/"packageManager":\s*"pnpm@[^"]+"/g, `"packageManager": "pnpm@${pnpmVersion}"`),
    );
    if (updated) {
      changed = true;
      updatedPnpmDirs.push(dir);
    }
  }
}

const forceInstall = process.argv.includes("--install");
const dirsToInstall = forceInstall ? ["frontend", "website"] : updatedPnpmDirs;
for (const dir of dirsToInstall) {
  console.log(`refreshing lockfile: ${dir}/pnpm-lock.yaml`);
  execFileSync("pnpm", ["--dir", dir, "install"], {
    cwd: rootDir,
    stdio: "inherit",
  });
}

if (!changed) {
  console.log("Tool versions are already in sync.");
}
