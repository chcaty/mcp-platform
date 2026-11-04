import { spawn } from "node:child_process";
import { createRequire } from "node:module";
import { mkdtemp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { prepareUpstream, upstreamInfo } from "./upstream.mjs";
import { checkProjectHost } from "./browser.mjs";

const projectRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const outputRoot = resolve(process.env.GATEWAY_TEST_MCP_CONFORMANCE_OUTPUT ?? join(projectRoot, "tmp-verify/conformance"));
const outputDirectory = join(outputRoot, "apps");
await mkdir(outputDirectory, { recursive: true });
const temporaryRoot = await mkdtemp(join(tmpdir(), "mcp-apps-check-"));
const result = {
  kind: "apps-official-sdk-and-project-integration",
  upstream: upstreamInfo,
  hostCertificationClaimed: false,
  sdk: { status: "not-run" },
  projectHost: { status: "not-run" },
  status: "running",
};
await writeFile(join(outputDirectory, "project-host-results.json"), JSON.stringify(result.projectHost, null, 2) + "\n");

async function packageVersion(require, name) {
  let directory = dirname(require.resolve(name));
  for (;;) {
    try {
      const entry = JSON.parse(await readFile(join(directory, "package.json"), "utf8"));
      if (entry.name === name) return entry.version;
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
    }
    const parent = dirname(directory);
    if (parent === directory) throw new Error(`Cannot find package metadata: ${name}`);
    directory = parent;
  }
}

async function runSDK(bunPath, sdkTests, cwd) {
  const started = Date.now();
  let log = "";
  const child = spawn(bunPath, ["test", ...sdkTests], { cwd, env: process.env, stdio: ["ignore", "pipe", "pipe"] });
  const capture = (chunk) => {
    const value = String(chunk);
    log += value;
    process.stdout.write(value);
  };
  child.stdout.on("data", capture);
  child.stderr.on("data", capture);
  const exitCode = await new Promise((accept, reject) => {
    child.once("error", reject);
    child.once("close", (code) => accept(code ?? 1));
  });
  await writeFile(join(outputDirectory, "official-sdk.log"), log);
  const plain = log.replace(/\u001b\[[0-9;]*m/g, "");
  const passed = Number(plain.match(/(\d+) pass\b/)?.[1] ?? 0);
  const failed = Number(plain.match(/(\d+) fail\b/)?.[1] ?? 0);
  return {
    kind: "unchanged-upstream-sdk-tests-against-installed-public-exports",
    status: exitCode === 0 && passed > 0 && failed === 0 ? "passed" : "failed",
    exitCode,
    durationSeconds: (Date.now() - started) / 1000,
    files: sdkTests.map((path) => path.slice(cwd.length + 1)),
    passed,
    failed,
    skipped: Number(plain.match(/(\d+) skip\b/)?.[1] ?? 0),
    todo: Number(plain.match(/(\d+) todo\b/)?.[1] ?? 0),
    log: "official-sdk.log",
    projectHostValidated: false,
  };
}

try {
  const require = createRequire(join(projectRoot, "package.json"));
  const packageLock = JSON.parse(await readFile(join(projectRoot, "package-lock.json"), "utf8"));
  const installed = {};
  for (const name of ["@modelcontextprotocol/ext-apps", "@modelcontextprotocol/client", "@modelcontextprotocol/core", "@modelcontextprotocol/server", "@playwright/test"]) {
    const locked = packageLock.packages?.[`node_modules/${name}`]?.version;
    if (!locked) throw new Error(`Missing locked test dependency ${name}; use the project's current package-lock.json and npm ci.`);
    const actual = await packageVersion(require, name);
    if (actual !== locked) throw new Error(`${name} is installed as ${actual}, but package-lock.json requires ${locked}. Run npm ci.`);
    installed[name] = actual;
  }
  const sdkVersion = installed["@modelcontextprotocol/ext-apps"];
  if (sdkVersion !== "2.0.4") throw new Error(`Expected locked ext-apps 2.0.4, found ${sdkVersion}. Run npm ci.`);
  try { require.resolve("@modelcontextprotocol/server"); }
  catch { throw new Error("Official SDK tests require the test-only @modelcontextprotocol/server package. Run npm ci with the checked-in test dependencies."); }
  const playwrightVersion = installed["@playwright/test"];
  if (playwrightVersion !== "1.57.0") throw new Error(`Expected test-only Playwright 1.57.0, found ${playwrightVersion}. Run npm ci.`);
  result.environment = {
    node: process.version, sdk: sdkVersion, playwright: playwrightVersion, installedPackages: installed,
    projectLockMatched: true,
    qualification: "Unmodified ext-apps 2.0.4 tests exercise the project's installed public SDK exports and project-locked peers; this is not the entire upstream dependency-lock environment.",
  };
  console.log(`Apps official SDK ${sdkVersion}: preparing pinned upstream ${upstreamInfo.commit}`);
  const source = await prepareUpstream({ temporaryRoot, projectRoot });
  result.sources = { files: source.files, originalBytesVerified: true, testAssertionsModified: false, sidecars: "Four relative modules re-export the installed SDK's public package exports." };
  result.sdk = await runSDK(source.bunPath, source.sdkTests, source.sourceRoot);
  await writeFile(join(outputDirectory, "official-sdk-results.json"), JSON.stringify(result.sdk, null, 2) + "\n");
  result.projectHost = await checkProjectHost({ projectRoot, fixtureDirectory: source.fixtureDirectory, temporaryRoot, outputDirectory });
  result.status = result.sdk.status === "passed" && result.projectHost.status === "passed" ? "passed" : "failed";
} catch (error) {
  result.status = "failed";
  result.error = error instanceof Error ? error.stack : String(error);
  if (result.projectHost.status === "not-run") {
    try {
      result.projectHost = JSON.parse(await readFile(join(outputDirectory, "project-host-results.json"), "utf8"));
    } catch { /* Preserve not-run when preparation/browser launch never completed. */ }
  }
  console.error(result.error);
} finally {
  await rm(temporaryRoot, { recursive: true, force: true });
  result.temporaryFilesCleaned = true;
  await writeFile(join(outputDirectory, "summary.json"), JSON.stringify(result, null, 2) + "\n");
}
process.exitCode = result.status === "passed" ? 0 : 1;
