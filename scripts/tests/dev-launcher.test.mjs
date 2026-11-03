import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { chmod, copyFile, mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { test } from "node:test";

const posix = { skip: process.platform === "win32", timeout: 15_000 };
async function within(promise, timeoutMs, message) {
  const controller = new AbortController();
  try {
    return await Promise.race([
      promise,
      delay(timeoutMs, undefined, { signal: controller.signal }).then(() => assert.fail(message)),
    ]);
  } finally {
    controller.abort();
  }
}

async function waitFor(read, message) {
  const deadline = Date.now() + 5_000;
  while (Date.now() < deadline) {
    const value = await read();
    if (value) return value;
    await delay(20);
  }
  assert.fail(typeof message === "function" ? message() : message);
}

async function fixture(t, env = {}) {
  const root = await mkdtemp(join(tmpdir(), "mcp-dev-launcher-"));
  for (const path of ["scripts/lib", "apps/manager-go", "apps/gateway-go", "apps/console", "node_modules/vite/bin", "node_modules/@tailwindcss/vite", "bin"]) {
    await mkdir(join(root, path), { recursive: true });
  }
  for (const path of ["run-dev-all.mjs", "lib/process-tree.mjs", "lib/go-toolchain.mjs"]) {
    await copyFile(new URL(`../${path}`, import.meta.url), join(root, "scripts", path));
  }
  // Record the PID in the launcher immediately after spawn returns. A child
  // can be scheduled after Console, or fail before writing its ready marker.
  await writeFile(join(root, "record-children.mjs"), `
import childProcess from 'node:child_process';
import {appendFileSync} from 'node:fs';
import {syncBuiltinESMExports} from 'node:module';
const spawn = childProcess.spawn;
childProcess.spawn = (...args) => {
  const child = spawn(...args);
  if (child.pid) appendFileSync(${JSON.stringify(join(root, "children.jsonl"))}, JSON.stringify({pid:child.pid, detached:Boolean(args[2]?.detached)}) + '\\n');
  return child;
};
syncBuiltinESMExports();
`);
  for (const name of ["vite", "@tailwindcss/vite"]) {
    await writeFile(join(root, "node_modules", name, "package.json"), JSON.stringify({ type: "module", exports: "./index.js" }));
    await writeFile(join(root, "node_modules", name, "index.js"), "export {};\n");
  }
  const go = join(root, "bin/go");
  await writeFile(go, `#!/usr/bin/env node
const fs = require('node:fs'); const path = require('node:path');
const name = process.cwd().endsWith('manager-go') ? 'manager' : 'gateway';
const port = Number(name === 'manager' ? process.env.PORT : process.env.GATEWAY_PORT);
const publish = (ready) => {
  const marker = path.join(process.env.TEST_ROOT, name + '.json');
  fs.writeFileSync(marker + '.tmp', JSON.stringify({pid:process.pid, port, ready, publicUrl:process.env.GATEWAY_PUBLIC_BASE_URL, internalUrl:process.env.GATEWAY_INTERNAL_URL, controlUrl:process.env.GATEWAY_CONTROL_ADDRESS}));
  fs.renameSync(marker + '.tmp', marker);
};
process.on('SIGTERM', () => { fs.writeFileSync(path.join(process.env.TEST_ROOT, name + '.stopped'), 'yes'); process.exit(0); });
if (name === 'manager') publish(false);
if (name === 'manager' && process.env.TEST_EXIT_ZERO === 'true') process.exit(0);
const listen = () => require('node:http').createServer((req,res) => {res.end(process.env.TEST_ROOT + ':' + name);}).listen(port, '127.0.0.1', () => publish(true));
if (name === 'manager' && process.env.TEST_READY === 'true') {
  if (process.env.TEST_REMOVE_GO === 'true') fs.unlinkSync(process.env.GO_BIN);
  listen();
}
if (name === 'gateway') {
  if (process.env.TEST_GATEWAY_BARRIER === 'true') {
    const timer = setInterval(() => {
      if (fs.existsSync(path.join(process.env.TEST_ROOT, 'gateway.release'))) { clearInterval(timer); listen(); }
    }, 10);
  } else listen();
}
setInterval(() => {}, 1000);
`);
  await chmod(go, 0o755);
  await writeFile(join(root, "node_modules/vite/bin/vite.js"), `import {writeFileSync,renameSync} from 'node:fs'; import {join} from 'node:path'; import {createServer} from 'node:http';
const port = Number(process.argv[process.argv.indexOf('--port')+1]);
process.on('SIGTERM', () => process.exit(0));
createServer((req,res) => {res.end(process.env.TEST_ROOT + ':console');}).listen(port, '127.0.0.1', () => {
  const marker = join(process.env.TEST_ROOT, 'console.json');
  writeFileSync(marker + '.tmp', JSON.stringify({pid:process.pid, port, ready:true, strict:process.argv.includes('--strictPort')}));
  renameSync(marker + '.tmp', marker);
});
`);
  const child = spawn(process.execPath, ["--import", join(root, "record-children.mjs"), join(root, "scripts/run-dev-all.mjs")], {
    env: { ...process.env, AIR_BIN: "", GO_BIN: go, PLATFORM_DEV_PORT: "0", GATEWAY_DEV_PORT: "0", CONSOLE_DEV_PORT: "0", TEST_ROOT: root, ...env },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let output = "";
  child.stdout.on("data", (chunk) => { output += chunk; });
  child.stderr.on("data", (chunk) => { output += chunk; });
  // close includes inherited stdout/stderr, unlike exit. Keep error observation
  // installed even when a test fails before it starts awaiting completion.
  child.once("error", (error) => { output += `\n${error.stack}\n`; });
  const exited = new Promise((resolve) => child.once("close", (code, signal) => resolve([code, signal])));
  const readText = async (path, fallback) => readFile(path, "utf8").catch((error) => {
    if (error.code === "ENOENT") return fallback;
    throw error;
  });
  const read = async (name) => JSON.parse(await readText(join(root, `${name}.json`), "null"));
  const ready = (name) => waitFor(async () => {
    const entry = await read(name);
    if (!entry?.ready) return;
    try {
      const response = await fetch(`http://127.0.0.1:${entry.port}/health`, { headers: { connection: "close" }, signal: AbortSignal.timeout(500) });
      if (response.ok && await response.text() === `${root}:${name}`) return entry;
    } catch { /* Its listener may have closed during test shutdown. */ }
  }, () => `${name} did not become ready: ${output}`);
  const killRecordedGroups = async () => {
    const records = await readText(join(root, "children.jsonl"), "");
    for (const line of records.trim().split("\n").filter(Boolean)) {
      const entry = JSON.parse(line);
      // Only PIDs returned by this fixture's spawn calls are eligible.
      try { process.kill(entry.detached ? -entry.pid : entry.pid, "SIGKILL"); }
      catch (error) { if (error.code !== "ESRCH") throw error; }
    }
  };
  let cleanup;
  const close = () => cleanup ??= (async () => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
    try {
      await within(exited, 5_000, `Fixture launcher did not stop: ${output}`);
    } finally {
      // Also handles an already-exited wrapper and a not-yet-ready child.
      await killRecordedGroups();
      if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
      try {
        await within(exited, 3_000, `Fixture pipes did not close: ${output}`);
      } finally {
        await rm(root, { recursive: true, force: true });
      }
    }
  })();
  t.after(close);
  return { root, child, exited, read, ready, close, output: () => output };
}

test("stops the Manager when interrupted during initial readiness", posix, async (t) => {
  const app = await fixture(t);
  await waitFor(() => app.read("manager"), "Manager did not start");
  app.child.kill("SIGTERM");
  await app.exited;
  assert.equal(await readFile(join(app.root, "manager.stopped"), "utf8").catch(() => ""), "yes", app.output());
  assert.equal(await app.read("gateway"), null);
  assert.equal(await app.read("console"), null);
});

test("a failed Gateway spawn also stops the already running Manager", posix, async (t) => {
  const app = await fixture(t, { TEST_READY: "true", TEST_REMOVE_GO: "true" });
  const [code] = await app.exited;
  assert.notEqual(code, 0);
  assert.equal(await readFile(join(app.root, "manager.stopped"), "utf8").catch(() => ""), "yes", app.output());
});

test("an unexpected clean child exit still fails the development group", posix, async (t) => {
  const app = await fixture(t, { TEST_EXIT_ZERO: "true" });
  const [code] = await app.exited;
  assert.notEqual(code, 0, app.output());
});

test("assigns distinct ports and starts Vite with strict binding", posix, async (t) => {
  const listener = createServer();
  t.after(() => new Promise((resolve) => listener.close(resolve)));
  await new Promise((resolve, reject) => { listener.once("error", reject); listener.listen(0, "127.0.0.1", resolve); });
  const port = listener.address().port; await new Promise((resolve) => listener.close(resolve));
  const app = await fixture(t, { TEST_READY: "true", TEST_GATEWAY_BARRIER: "true", PLATFORM_DEV_PORT: String(port), CONSOLE_DEV_PORT: String(port), GATEWAY_DEV_PORT: String(port), GATEWAY_PUBLIC_BASE_URL: "" });
  // Reproduce the scheduling order that used to dereference a null Gateway:
  // Console can be ready while Gateway has not published any marker yet.
  await app.ready("console");
  assert.equal(await app.read("gateway"), null);
  await writeFile(join(app.root, "gateway.release"), "yes");
  const [manager, gateway, console] = await Promise.all(["manager", "gateway", "console"].map(app.ready));
  assert.equal(new Set([manager.port, gateway.port, console.port]).size, 3);
  assert.equal(console.strict, true);
  assert.equal(manager.publicUrl, `http://localhost:${gateway.port}`);
  assert.equal(gateway.publicUrl, manager.publicUrl);
  app.child.kill("SIGTERM"); await app.exited;
});

test("passes the same custom public Gateway URL without changing internal connections", posix, async (t) => {
  const publicUrl = "https://gateway.example.test/platform/mcp";
  const app = await fixture(t, { TEST_READY: "true", GATEWAY_PUBLIC_BASE_URL: `  ${publicUrl}  ` });
  const [manager, gateway] = await Promise.all(["manager", "gateway"].map(app.ready));
  assert.equal(manager.publicUrl, publicUrl);
  assert.equal(gateway.publicUrl, publicUrl);
  assert.equal(manager.internalUrl, `http://localhost:${gateway.port}`);
  assert.equal(gateway.controlUrl, `http://localhost:${manager.port}`);
  app.child.kill("SIGTERM"); await app.exited;
});

test("fixture teardown joins children that have not published readiness", posix, async (t) => {
  const app = await fixture(t, { TEST_READY: "true", TEST_GATEWAY_BARRIER: "true" });
  await app.ready("console");
  assert.equal(await app.read("gateway"), null);
  const children = (await readFile(join(app.root, "children.jsonl"), "utf8")).trim().split("\n").map((line) => JSON.parse(line));
  assert.equal(children.length, 3, "all children must be tracked before they can publish readiness");
  await app.close();
  for (const child of children) assert.throws(() => process.kill(child.pid, 0), { code: "ESRCH" });
  await assert.rejects(readFile(join(app.root, "children.jsonl")), { code: "ENOENT" });
});
