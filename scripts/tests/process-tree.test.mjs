import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { spawnManagedProcess, stopProcessTree } from "../lib/process-tree.mjs";

test("retires surviving process-group members after their wrapper has exited", { skip: process.platform === "win32", timeout: 10_000 }, async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "mcp-process-group-"));
  const marker = join(directory, "stopped");
  const childCode = `process.on('SIGTERM',()=>{require('node:fs').writeFileSync(${JSON.stringify(marker)},'yes');process.exit(0)}); require('node:fs').writeFileSync(${JSON.stringify(join(directory, "ready"))},'yes'); setInterval(()=>{},1000);`;
  const wrapper = spawnManagedProcess(process.execPath, ["-e", `
    const {spawn} = require('node:child_process'); const {existsSync} = require('node:fs');
    const child = spawn(process.execPath, ['-e', ${JSON.stringify(childCode)}], {stdio:'ignore'}); child.unref();
    const timer = setInterval(()=>{if(existsSync(${JSON.stringify(join(directory, "ready"))})){clearInterval(timer)}},10);
  `], { stdio: "ignore" });
  let spawnError;
  wrapper.once("error", (error) => { spawnError = error; });
  const closed = new Promise((resolve) => wrapper.once("close", resolve));
  t.after(async () => {
    try { if (wrapper.pid) process.kill(-wrapper.pid, "SIGKILL"); }
    catch (error) { if (error.code !== "ESRCH") throw error; }
    const controller = new AbortController();
    try {
      await Promise.race([closed, delay(3_000, undefined, { signal: controller.signal }).then(() => assert.fail("Fixture wrapper did not close"))]);
    } finally {
      controller.abort();
      await rm(directory, { recursive: true, force: true });
    }
  });
  await closed;
  assert.ifError(spawnError);
  await stopProcessTree(wrapper);
  assert.equal(await readFile(marker, "utf8").catch(() => ""), "yes", "orphaned group member did not receive shutdown");
});
