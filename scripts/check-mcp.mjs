// Official protocol checks run only against the test's disposable fake MCP.
// No live Manager, hosted service, repository, or user credential is used.
import { readFile, mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { resolveToolchain } from "./lib/go-toolchain.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));
const require = createRequire(import.meta.url);
const { values } = parseArgs({ options: { suite: { type: "string", default: "all" }, help: { type: "boolean", short: "h" } } });
const available = ["core", "tasks", "apps"];
if (values.help) {
  console.log("Usage: npm run test:mcp -- [--suite core|tasks|apps|all]");
} else if (values.suite !== "all" && !available.includes(values.suite)) {
  console.error(`Unknown MCP suite: ${values.suite}. Choose core, tasks, apps or all.`);
  process.exitCode = 1;
} else {
  const suites = values.suite === "all" ? available : [values.suite];
  const output = path.resolve(process.env.GATEWAY_TEST_MCP_CONFORMANCE_OUTPUT ?? path.join(root, "tmp-verify/conformance"));
  // The Go tests spawn `node` themselves. Keep the same runtime as this entry
  // point even when the user invokes it by an absolute path outside PATH.
  const env = { ...process.env, PATH: path.dirname(process.execPath) + path.delimiter + (process.env.PATH ?? ""), GATEWAY_TEST_MCP_CONFORMANCE_OUTPUT: output };
  const results = [];
  await mkdir(output, { recursive: true });
  for (const suite of suites) {
    const started = Date.now();
    try {
      let command, args, cwd, testName, childEnv = env;
      if (suite === "apps") {
        command = process.execPath;
        args = [path.join(root, "scripts/conformance/apps/check.mjs")];
        cwd = root;
        childEnv = { ...env, NODE_USE_ENV_PROXY: "1" };
      } else {
        const expected = JSON.parse(await readFile(path.join(root, "package.json"), "utf8")).devDependencies["@modelcontextprotocol/conformance"];
        const runner = path.resolve(env.GATEWAY_TEST_MCP_CONFORMANCE ?? path.join(path.dirname(require.resolve("@modelcontextprotocol/conformance/package.json")), "dist/index.js"));
        const manifest = JSON.parse(await readFile(path.join(path.dirname(runner), "../package.json"), "utf8"));
        if (manifest.name !== "@modelcontextprotocol/conformance" || manifest.version !== expected) {
          throw new Error(`Official conformance runner must be ${expected}; found ${manifest.name}@${manifest.version}. Run npm ci.`);
        }
        const resolved = await resolveToolchain({ root, env });
        command = resolved.go;
        testName = suite === "tasks" ? "TestOfficialMCPTasksConformance" : "TestOfficialMCPConformance";
        args = ["test", "./internal/node", "-run", `^${testName}$`, "-count=1", "-timeout=10m", "-v", "-json"];
        cwd = path.join(root, "apps/gateway-go");
        childEnv = { ...resolved.env, GATEWAY_TEST_MCP_CONFORMANCE: runner, GATEWAY_TEST_MCP_CONFORMANCE_OUTPUT: output };
      }
      console.log(`\n[MCP ${suite}] running official checks`);
      const result = spawnSync(command, args, { cwd, env: childEnv, ...(testName ? { encoding: "utf8", maxBuffer: 32 * 1024 * 1024 } : { stdio: "inherit" }) });
      if (result.error) throw result.error;
      let exitCode = result.status ?? 1;
      const cases = { passed: [], skipped: [], failed: [], expectedFailures: [] };
      if (testName) {
        const log = result.stdout ?? "";
        await writeFile(path.join(output, `${suite}.go-test.jsonl`), log);
        if (result.stderr) process.stderr.write(result.stderr);
        const events = log.split(/\r?\n/).filter(Boolean).map((line) => JSON.parse(line));
        for (const event of events) {
          if (event.Output) {
            process.stdout.write(event.Output);
            const expected = event.Output.match(/upstream XFAIL ([\w-]+)/)?.[1];
            if (expected && !cases.expectedFailures.some((entry) => entry.check === expected)) {
              cases.expectedFailures.push({ test: event.Test, check: expected });
            }
          }
          if (!event.Test || event.Test === testName) continue;
          if (event.Action === "pass") cases.passed.push(event.Test);
          if (event.Action === "skip") cases.skipped.push(event.Test);
          if (event.Action === "fail") cases.failed.push(event.Test);
        }
        if (!events.some((event) => event.Test === testName && event.Action === "pass")) {
          console.error(`[MCP ${suite}] ${testName} did not run to a passing result; a missing or skipped suite is not a pass.`);
          exitCode = 1;
        }
      }
      results.push({ suite, exitCode, signal: result.signal, ...(testName ? { cases } : {}), durationMs: Date.now() - started });
    } catch (error) {
      console.error(`[MCP ${suite}] ${error.message}`);
      results.push({ suite, exitCode: 1, error: error.message, durationMs: Date.now() - started });
    }
  }
  const passed = results.every((result) => result.exitCode === 0);
  const limited = results.some((result) => result.cases?.skipped.length || result.cases?.expectedFailures.length);
  const status = !passed ? "failed" : limited ? "passed-with-upstream-limitations" : "passed";
  await writeFile(path.join(output, "summary.json"), JSON.stringify({ suites, results, passed, status, finishedAt: new Date().toISOString() }, null, 2) + "\n");
  process.exitCode = passed ? 0 : 1;
}
