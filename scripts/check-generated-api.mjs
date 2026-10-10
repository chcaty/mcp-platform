import { access, mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, resolve } from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const contract = resolve(root, "contracts/openapi/manager/v1/openapi.yaml");
const committed = resolve(root, "apps/console/src/generated/manager-api.ts");
const temporaryDirectory = await mkdtemp(resolve(tmpdir(), "mcp-platform-openapi-"));
const generated = resolve(temporaryDirectory, "manager-api.ts");
const cliCandidates = [
  resolve(root, "node_modules/openapi-typescript/bin/cli.js"),
  resolve(root, "apps/console/node_modules/openapi-typescript/bin/cli.js"),
];
const cli = await (async () => {
  for (const candidate of cliCandidates) {
    try {
      await access(candidate);
      return candidate;
    } catch { /* Try the next valid npm workspace layout. */ }
  }
  throw new Error("openapi-typescript is not installed; run `npm run bootstrap` first.");
})();

try {
  const result = spawnSync(process.execPath, [cli, contract, "-o", generated], {
    cwd: root,
    encoding: "utf8",
  });
  if (result.status !== 0) {
    process.stderr.write(result.stdout ?? "");
    process.stderr.write(result.stderr ?? "");
    throw new Error(`OpenAPI type generation failed with exit code ${result.status ?? "unknown"}`);
  }

  const normalize = (value) => value.replaceAll("\r\n", "\n").trimEnd();
  const [expected, actual] = await Promise.all([
    readFile(generated, "utf8"),
    readFile(committed, "utf8"),
  ]);
  if (normalize(expected) !== normalize(actual)) {
    throw new Error("Generated Manager API types are stale. Run `npm run generate:api --workspace @mcp-platform/console` and commit the result.");
  }
  console.log("Generated Manager API types match the OpenAPI contract.");
} finally {
  await rm(temporaryDirectory, { recursive: true, force: true });
}
