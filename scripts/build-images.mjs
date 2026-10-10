import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const values = new Map();
const services = [];
for (const argument of process.argv.slice(2)) {
  const match = /^--(tag|prefix|profile)=(.+)$/.exec(argument);
  if (match) values.set(match[1], match[2]);
  else services.push(argument);
}
// `--profile=<name>` is passed straight through to `docker compose --profile`, for
// deployments that keep extra services behind a compose profile. The platform
// services themselves are no longer profiled, and no service arguments still
// means "everything the selected profile defines".
const profile = values.get("profile") ?? process.env.COMPOSE_PROFILE ?? "";
const imageTag = values.get("tag") ?? process.env.IMAGE_TAG ?? "latest";
const imagePrefix = values.get("prefix") ?? process.env.IMAGE_PREFIX ?? "mcp-platform";

function run(command, args, environment = process.env) {
  return new Promise((done, reject) => {
    const child = spawn(command, args, { cwd: root, env: environment, stdio: "inherit" });
    child.once("error", (error) => reject(error));
    child.once("exit", (code, signal) => {
      if (code === 0) done();
      else reject(new Error(`${command} failed (${signal ?? code ?? "unknown"})`));
    });
  });
}

try {
  // Prefer the operator's deploy/docker/.env (mirrors, ports, prefixes) and fall
  // back to the shipped example so a fresh checkout still builds.
  const envFile = existsSync(resolve(root, "deploy/docker/.env"))
    ? "deploy/docker/.env"
    : "deploy/docker/.env.example";
  await run("docker", [
    "compose",
    "--env-file", envFile,
    "-f", "deploy/docker/compose.yaml",
    ...(profile ? ["--profile", profile] : []),
    "build",
    ...services,
  ], {
    ...process.env,
    IMAGE_PREFIX: imagePrefix,
    IMAGE_TAG: imageTag,
  });
  console.log(`Built ${services.length > 0 ? services.join(", ") : "all"} image(s) with prefix '${imagePrefix}' and tag '${imageTag}'${profile ? ` (profile ${profile})` : ""}.`);
} catch (error) {
  if (error?.code === "ENOENT" && error?.path === "docker") {
    console.error("Docker CLI is required. Install or start Docker Desktop first.");
  } else {
    console.error(error instanceof Error ? error.message : error);
  }
  process.exitCode = 1;
}
