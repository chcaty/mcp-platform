// Official protocol checks run only against the test's disposable fake MCP.
// No live Manager, hosted service, repository, or user credential is used.
import { createRequire } from "node:module";
import { spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { resolveToolchain } from "./lib/go-toolchain.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));
const require = createRequire(import.meta.url);
const runner = path.join(path.dirname(require.resolve("@modelcontextprotocol/conformance/package.json")), "dist/index.js");
const { go, env } = await resolveToolchain({ root });
const result = spawnSync(go, ["test", "./internal/node", "-run", "^TestOfficialMCPConformance$", "-count=1", "-timeout=8m"], {
  cwd: path.join(root, "apps/gateway-go"),
  env: {
    ...env,
    GATEWAY_TEST_MCP_CONFORMANCE: runner,
    GATEWAY_TEST_MCP_CONFORMANCE_OUTPUT: path.join(root, "tmp-verify/conformance"),
  },
  stdio: "inherit",
});
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
