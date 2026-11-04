import { createHash } from "node:crypto";
import { execFile } from "node:child_process";
import { createWriteStream, readFileSync } from "node:fs";
import { chmod, lstat, mkdir, readFile, realpath, rename, rm, symlink, writeFile } from "node:fs/promises";
import { dirname, join, resolve, sep } from "node:path";
import { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";
import { promisify } from "node:util";

const exec = promisify(execFile);
const manifest = JSON.parse(readFileSync(new URL("./upstream.json", import.meta.url), "utf8"));

// File digests come from this commit's official codeload archive. Bun's SRI is
// also pinned by that archive's package-lock.json; no upstream test is edited.
export const upstreamInfo = Object.freeze({
  tag: manifest.tag,
  commit: manifest.commit,
  archiveSHA: manifest.archiveSHA256,
  archiveURL: manifest.archiveURL,
  bunVersion: manifest.bun.version,
});

const sdkTestFiles = ["src/app.test.ts", "src/app-bridge.test.ts", "src/message-transport.test.ts"];

async function statIfPresent(path) {
  try {
    return await lstat(path);
  } catch (error) {
    if (error.code === "ENOENT") return undefined;
    throw error;
  }
}

async function temporaryDirectory(root, path) {
  await mkdir(path, { recursive: true });
  const actual = await realpath(path);
  if (actual !== root && !actual.startsWith(root + sep)) {
    throw new Error(`Preparation path escapes the temporary root: ${path}`);
  }
  return actual;
}

async function downloadVerified(url, path, algorithm, expected, encoding = "hex") {
  const existing = await statIfPresent(path);
  if (existing && !existing.isFile()) throw new Error(`Expected a temporary regular file: ${path}`);
  const digest = async (file) => createHash(algorithm).update(await readFile(file)).digest(encoding);
  if (existing && await digest(path) === expected) return;

  // The parent starts Node 24 with NODE_USE_ENV_PROXY=1, so the native fetch
  // uses the same environment proxy as other test-only dependency downloads.
  const partial = `${path}.download-${process.pid}`;
  await rm(partial, { force: true });
  try {
    const response = await fetch(url, { signal: AbortSignal.timeout(180_000) });
    if (!response.ok || !response.body) throw new Error(`Download failed (${response.status}) for ${url}`);
    await pipeline(Readable.fromWeb(response.body), createWriteStream(partial));
    if (await digest(partial) !== expected) throw new Error(`Integrity mismatch for ${url}`);
    await rename(partial, path);
  } finally {
    await rm(partial, { force: true });
  }
}

async function verifiedBunVersion(path) {
  const { stdout } = await exec(path, ["--version"], { timeout: 15_000 });
  if (stdout.trim() !== manifest.bun.version) {
    throw new Error(`MCP Apps upstream tests require Bun ${manifest.bun.version}; ${path} returned ${stdout.trim()}`);
  }
  return path;
}

async function prepareBun(temporaryRoot) {
  if (process.env.MCP_APPS_BUN_BIN) {
    return verifiedBunVersion(resolve(process.env.MCP_APPS_BUN_BIN));
  }
  if (process.platform !== "linux" || process.arch !== "x64") {
    throw new Error("The pinned Bun archive is for Linux x64; set MCP_APPS_BUN_BIN to a Bun 1.3.10 executable on other platforms.");
  }
  const directory = await temporaryDirectory(temporaryRoot, join(temporaryRoot, "bun"));
  const archive = join(directory, "bun-linux-x64-1.3.10.tgz");
  const integrity = manifest.bun.integrity;
  if (!integrity.startsWith("sha512-")) throw new Error("The pinned Bun archive must have SHA-512 integrity.");
  await downloadVerified(manifest.bun.tarball, archive, "sha512", integrity.slice(7), "base64");
  const binary = join(directory, "bun");
  await rm(binary, { force: true });
  // Extract only the verified archive's executable, never arbitrary members.
  await exec("tar", [
    "-xzf", archive, "-C", directory, "--strip-components=2",
    "--no-same-owner", "--no-same-permissions", "package/bin/bun",
  ], { timeout: 60_000, maxBuffer: 1024 * 1024 });
  await chmod(binary, 0o755);
  return verifiedBunVersion(binary);
}

async function linkProjectDependencies(sourceRoot, projectRoot) {
  const dependencies = await realpath(join(projectRoot, "node_modules"));
  const link = join(sourceRoot, "node_modules");
  const existing = await statIfPresent(link);
  if (existing) {
    if (!existing.isSymbolicLink() || await realpath(link) !== dependencies) {
      throw new Error(`Unexpected existing upstream node_modules path: ${link}`);
    }
    return;
  }
  await symlink(dependencies, link, process.platform === "win32" ? "junction" : "dir");
}

export async function prepareUpstream({ temporaryRoot, projectRoot }) {
  await mkdir(resolve(temporaryRoot), { recursive: true });
  const root = await realpath(resolve(temporaryRoot));
  const project = await realpath(resolve(projectRoot));
  const sourceRoot = await temporaryDirectory(root, join(root, "upstream"));
  const files = [];
  for (const file of manifest.files) {
    const destination = join(sourceRoot, file.path);
    await temporaryDirectory(root, dirname(destination));
    await downloadVerified(
      `https://raw.githubusercontent.com/modelcontextprotocol/ext-apps/${manifest.commit}/${file.path}`,
      destination, "sha256", file.sha256,
    );
    files.push({ path: file.path, sha256: file.sha256 });
  }
  await linkProjectDependencies(sourceRoot, project);
  await writeFile(join(sourceRoot, "package.json"), '{"private":true,"type":"module"}\n');
  for (const name of ["app", "types", "message-transport"]) {
    await writeFile(join(sourceRoot, "src", `${name}.js`), 'export * from "@modelcontextprotocol/ext-apps";\n');
  }
  await writeFile(join(sourceRoot, "src", "app-bridge.js"), 'export * from "@modelcontextprotocol/ext-apps/app-bridge";\n');
  return {
    sourceRoot,
    sdkTests: sdkTestFiles.map((file) => join(sourceRoot, file)),
    fixtureDirectory: join(sourceRoot, "examples", "integration-server"),
    files,
    bunPath: await prepareBun(root),
  };
}
