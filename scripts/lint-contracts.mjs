// Keep local contract validation local: the vendor CLI otherwise sends command
// telemetry and checks for updates after linting. These are its documented
// opt-out variables, also verified against the installed CLI's startup/finally
// guards. Do not change this to a shell-only prefix: checks run on Windows too.
import { dirname, resolve } from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const cli = resolve(root, "node_modules/@redocly/cli/bin/cli.js");
const result = spawnSync(process.execPath, [
  cli, "lint", "contracts/openapi/manager/v1/openapi.yaml", "--extends=minimal",
], {
  cwd: root,
  stdio: "inherit",
  env: {
    ...process.env,
    REDOCLY_TELEMETRY: "off",
    REDOCLY_SUPPRESS_UPDATE_NOTICE: "true",
  },
});
if (result.error) throw result.error;
process.exit(result.status ?? 1);
