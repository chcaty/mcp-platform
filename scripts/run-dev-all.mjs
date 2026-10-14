// Development launcher for the whole platform: the Go Manager, the Go Gateway and
// the Vite dev server for the Console.
//
// The platform is Go-only, so this runs the two Go binaries straight from source
// with `go run` (there is no TypeScript watcher any more) and serves the Console
// from Vite. The Console talks to the Manager through Vite's proxy, which is why
// VITE_PLATFORM_URL / MANAGER_CONSOLE_TOKEN are passed to it rather than to the
// browser.
//
// The Go toolchain comes from the shared scripts/go-toolchain.mjs helper, which
// is exactly what scripts/check-go.mjs uses:
//
//   1. GO_BIN, an explicit path to a `go` binary;
//   2. the newest vendored toolchain satisfying every go.mod;
//   3. `go` on PATH when it is new enough;
//   4. an already-cached Go auto toolchain.
//
// The environment the helper returns is passed to every `go` process this
// launcher starts. Development allows Go to select the patch release required
// by go.mod; scripts/check-go.mjs retains GOTOOLCHAIN=local for CI.
import { constants, copyFileSync, existsSync, mkdirSync } from "node:fs";
import { randomBytes } from "node:crypto";
import { spawnSync } from "node:child_process";
import { spawnManagedProcess, stopProcessTree } from "./process-tree.mjs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "node:net";
import { loadEnvFile } from "node:process";
import { resolveToolchain } from "./go-toolchain.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
try {
  loadEnvFile(resolve(root, ".env"));
} catch (error) {
  if (error?.code !== "ENOENT") throw error;
}

// Older launchers ran Manager with apps/manager-go as PLATFORM_ROOT. Carry its
// local documents forward once, without replacing state already at the actual
// repository root. Runtime snapshots and process state are rebuilt on startup.
const legacyManagerRoot = resolve(root, "apps/manager-go");
function copyLegacyDocument(source, destination) {
  if (!existsSync(source) || existsSync(destination)) return;
  mkdirSync(dirname(destination), { recursive: true });
  try {
    copyFileSync(source, destination, constants.COPYFILE_EXCL);
    console.log(`[dev:all] Migrated local state: ${destination}`);
  } catch (error) {
    if (error?.code !== "EEXIST") throw error;
  }
}
if ([undefined, "", "data", "./data"].includes(process.env.MCP_DATA_DIR)) {
  for (const name of ["platform-accounts.json", "services.json", "tool-publications.json", "local-runtime-configs.json"]) {
    copyLegacyDocument(resolve(legacyManagerRoot, "data", name), resolve(root, "data", name));
  }
}
if ([undefined, "", "config/platform.json", "./config/platform.json"].includes(process.env.PLATFORM_CONFIG_PATH)) {
  copyLegacyDocument(resolve(legacyManagerRoot, "config/platform.json"), resolve(root, "config/platform.json"));
}

// Resolved after `.env` is loaded, so a GO_BIN/GOCACHE/GOTOOLCHAIN set there is
// honoured rather than overwritten by the defaults.
const { go, env: goEnv } = await resolveToolchain({
  root,
  env: { ...process.env, GOTOOLCHAIN: process.env.GOTOOLCHAIN ?? "auto" },
});
const air = process.env.AIR_BIN?.trim();
const viteCli = resolve(root, "node_modules/vite/bin/vite.js");
const managerDirectory = resolve(root, "apps/manager-go");
const gatewayDirectory = resolve(root, "apps/gateway-go");

// The Console is the only npm workspace left, and its dev server is the only
// JavaScript process this launcher starts. A checkout can carry node_modules
// installed on the other OS, so verify native Vite/Tailwind bindings before
// reusing it. A clean npm ci rebuilds those optional packages for this OS.
function consoleDependenciesReady() {
  if (!existsSync(viteCli)) return false;
  const probe = spawnSync(process.execPath, [
    "--input-type=module", "-e", "await import('vite'); await import('@tailwindcss/vite');",
  ], { cwd: root, env: process.env, stdio: "ignore" });
  return probe.status === 0;
}

if (!consoleDependenciesReady()) {
  console.log("[dev:all] Console dependencies are missing or built for another OS; running npm ci...");
  const npm = process.platform === "win32" ? "npm.cmd" : "npm";
  const bootstrap = spawnSync(npm, ["ci", "--ignore-scripts", "--no-audit", "--no-fund", "--no-progress"], {
    cwd: root,
    env: process.env,
    stdio: "inherit",
  });
  if (bootstrap.error) throw new Error(`Unable to start dependency bootstrap: ${bootstrap.error.message}`);
  if (bootstrap.status !== 0) {
    throw new Error(`Dependency bootstrap failed${bootstrap.signal ? ` (${bootstrap.signal})` : ` (exit ${bootstrap.status ?? "unknown"})`}.`);
  }
  if (!consoleDependenciesReady()) throw new Error("Console dependencies are still unusable after npm ci.");
}

async function availablePort(requested, label, host) {
  const probe = (port) => new Promise((resolvePort) => {
    const server = createServer();
    server.unref();
    server.once("error", () => resolvePort(undefined));
    server.listen({ host, port, exclusive: true }, () => {
      const address = server.address();
      const selected = address && typeof address === "object" ? address.port : undefined;
      server.close(() => resolvePort(selected));
    });
  });
  const preferred = Number(requested);
  if (Number.isInteger(preferred) && preferred > 0 && await probe(preferred)) return String(preferred);
  const selected = await probe(0);
  if (!selected) throw new Error(`Unable to allocate a ${label} port`);
  console.warn(`[dev:all] ${label} port ${requested} is occupied; using ${selected}`);
  return String(selected);
}

// The Manager serves the control plane and the management API on one port; the
// Console bundle is embedded in the image but in development Vite serves it.
const platformPort = await availablePort(process.env.PLATFORM_DEV_PORT ?? "8080", "Platform", "127.0.0.1");
const consolePort = await availablePort(process.env.CONSOLE_DEV_PORT ?? "5173", "Console", "127.0.0.1");
const gatewayPort = await availablePort(process.env.GATEWAY_DEV_PORT ?? "8090", "Gateway", "0.0.0.0");
const platformUrl = `http://localhost:${platformPort}`;
const consoleUrl = `http://localhost:${consolePort}`;
const gatewayUrl = `http://localhost:${gatewayPort}`;
const localSourcesEnabled = (process.env.PLATFORM_HOSTING_MODE?.trim().toLowerCase() ?? "auto") !== "git";
const authMode = process.env.AUTH_MODE ?? "trusted-gateway";
const children = new Map();
let stopping = false;

function start(name, command, args, environment = {}, cwd = root, baseEnv = process.env) {
  const child = spawnManagedProcess(command, args, {
    cwd,
    env: { ...baseEnv, FORCE_COLOR: "1", ...environment },
    stdio: "inherit",
  });
  children.set(name, child);
  child.once("exit", (code, signal) => {
    if (stopping) return;
    if (signal === "SIGINT" || signal === "SIGTERM") {
      void shutdown(0);
      return;
    }
    console.error(`[dev:all] ${name} stopped unexpectedly (${signal ?? code ?? "unknown"}).`);
    void shutdown(code ?? 1);
  });
}

async function waitForManager(url, timeoutMs = 120_000) {
  const deadline = Date.now() + timeoutMs;
  while (!stopping && Date.now() < deadline) {
    try {
      const response = await fetch(`${url}/health`, { signal: AbortSignal.timeout(1_000) });
      if (response.ok) return;
    } catch { /* The Manager is still compiling or binding its socket. */ }
    await new Promise((resolveWait) => setTimeout(resolveWait, 200));
  }
  throw new Error(`Manager did not become ready within ${timeoutMs / 1000}s (${url})`);
}

async function shutdown(exitCode = 0) {
  if (stopping) return;
  stopping = true;
  const exits = await Promise.allSettled([...children.values()].map(stopProcessTree));
  for (const result of exits) {
    if (result.status === "rejected") {
      console.error("[dev:all] Failed to stop a process tree:", result.reason);
      exitCode = 1;
    }
  }
  process.exit(exitCode);
}

console.log(`[dev:all] Console: ${consoleUrl}`);
console.log(`[dev:all] Manager: ${platformUrl} (control plane + management API)`);
console.log(`[dev:all] Gateway: ${gatewayUrl}`);
console.log("[dev:all] Starting the Go Manager, the Go Gateway and the Vite Console. Press Ctrl+C to stop all.");

// A per-run service credential keeps the control channel authenticated even in
// development, so the "no token configured" state never occurs.
const controlToken = process.env.GATEWAY_CONTROL_TOKEN ?? randomBytes(24).toString("hex");
const consoleAccessToken = process.env.MANAGER_CONSOLE_TOKEN?.trim() || randomBytes(24).toString("hex");
// Development should exercise the same signed-download flow as production.
// Keep one ephemeral key for this process group so Manager-issued links are
// accepted by the matching Gateway without requiring local .env setup.
const downloadSecret = process.env.GATEWAY_DOWNLOAD_SECRET?.trim() || randomBytes(32).toString("hex");

start("Manager", air || go, air ? ["-c", "scripts/air.manager.toml"] : ["run", "./cmd/manager"], {
  PLATFORM_ROOT: root,
  PORT: platformPort,
  MANAGER_HOST: "127.0.0.1",
  MANAGER_CONSOLE_TOKEN: consoleAccessToken,
  BASE_URL: platformUrl,
  GATEWAY_INTERNAL_URL: gatewayUrl,
  GATEWAY_NODES: `gateway-go=${gatewayUrl}`,
  GATEWAY_CONTROL_TOKEN: controlToken,
  MANAGER_GATEWAY_TOKEN: controlToken,
  GATEWAY_DOWNLOAD_SECRET: downloadSecret,
  AUTH_MODE: authMode,
  ...(localSourcesEnabled ? { ENABLE_SOURCE_MCP: "true" } : {}),
}, air ? root : managerDirectory, goEnv);

try {
  await waitForManager(platformUrl);
} catch (error) {
  console.error(`[dev:all] ${error instanceof Error ? error.message : String(error)}`);
  await shutdown(1);
}

start("Gateway", air || go, air ? ["-c", "scripts/air.gateway.toml"] : ["run", "./cmd/gateway"], {
  PLATFORM_ROOT: root,
  GATEWAY_PORT: gatewayPort,
  GATEWAY_CONTROL_ADDRESS: platformUrl,
  GATEWAY_PUBLIC_BASE_URL: gatewayUrl,
  GATEWAY_CONTROL_TOKEN: controlToken,
  GATEWAY_DOWNLOAD_SECRET: downloadSecret,
  AUTH_MODE: authMode,
}, air ? root : gatewayDirectory, goEnv);

start("Console", process.execPath, [
  viteCli,
  "--port",
  consolePort,
], {
  VITE_PLATFORM_URL: platformUrl,
  VITE_GATEWAY_URL: gatewayUrl,
  MANAGER_CONSOLE_TOKEN: consoleAccessToken,
}, resolve(root, "apps/console"));

process.once("SIGINT", () => void shutdown());
process.once("SIGTERM", () => void shutdown());
