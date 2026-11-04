import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtemp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { basename, dirname, join, resolve } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const entry = fileURLToPath(new URL("../check-mcp.mjs", import.meta.url));

test("MCP suite help works without Go or browser tools", () => {
  const result = spawnSync(process.execPath, [entry, "--help"], { encoding: "utf8" });
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, /--suite core\|tasks\|apps\|all/);
});

test("unknown MCP suites fail instead of silently running a subset", () => {
  const result = spawnSync(process.execPath, [entry, "--suite", "typo"], { encoding: "utf8" });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /Unknown MCP suite: typo/);
});

test("an outdated official runner fails before any Gateway checks run", async (t) => {
  const temporary = await mkdtemp(join(tmpdir(), "mcp-cli-test-"));
  t.after(async () => {
    assert.equal(dirname(resolve(temporary)), resolve(tmpdir()));
    assert.ok(basename(temporary).startsWith("mcp-cli-test-"));
    await rm(temporary, { recursive: true, force: true });
  });
  const directory = join(temporary, "old-runner");
  await mkdir(join(directory, "dist"), { recursive: true });
  await writeFile(join(directory, "package.json"), JSON.stringify({ name: "@modelcontextprotocol/conformance", version: "0.0.0" }));
  const runner = join(directory, "dist", "index.js");
  await writeFile(runner, 'throw new Error("Old runner must never execute");\n');
  const output = join(temporary, "report");
  const result = spawnSync(process.execPath, [entry, "--suite", "tasks"], {
    encoding: "utf8",
    env: { ...process.env, GO_BIN: join(temporary, "no-go-toolchain"), GATEWAY_TEST_MCP_CONFORMANCE: runner, GATEWAY_TEST_MCP_CONFORMANCE_OUTPUT: output },
  });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /found @modelcontextprotocol\/conformance@0\.0\.0/);
  assert.match(result.stderr, /Run npm ci/);
  const report = JSON.parse(await readFile(join(output, "summary.json"), "utf8"));
  assert.equal(report.passed, false);
  assert.equal(report.status, "failed");
  assert.deepEqual(report.results.map(({ suite, exitCode }) => ({ suite, exitCode })), [{ suite: "tasks", exitCode: 1 }]);
});
