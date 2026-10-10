#!/usr/bin/env node
// Ensures the containerized build infrastructure is running for the runtime:
//   - mcp-registry : local registry on 127.0.0.1:5000 (simulates Harbor in dev)
//   - mcp-buildkitd: resident BuildKit daemon exposed on tcp://127.0.0.1:1234
// The Manager talks the BuildKit gateway protocol straight to that daemon
// (BUILDKIT_ADDRESS): there is no buildx builder to create or remove, because
// the Go build path uses buildkit/client instead of the docker CLI.
// Usage: node scripts/run-build-infra.mjs [up|down|status]
// Optional: MCP_BUILDKITD_CONFIG=/path/to/buildkitd.toml mounts the file into the
// buildkitd container (/etc/buildkit/buildkitd.toml) so Docker Hub pulls go through
// a mirror (see deploy/docker/buildkitd.toml.example). Only applied when the
// container is first created; run "down" first if it already exists without one.
import { spawnSync } from "node:child_process";
import { resolve } from "node:path";

const action = process.argv[2] ?? "up";
const registryName = "mcp-registry";
const buildkitName = "mcp-buildkitd";
const registryPort = "127.0.0.1:5000";
const buildkitPort = "127.0.0.1:1234";
const buildkitConfig = process.env.MCP_BUILDKITD_CONFIG?.trim();

function docker(args, check = true) {
  const result = spawnSync("docker", args, { stdio: ["ignore", "pipe", "pipe"], encoding: "utf8" });
  if (check && result.status !== 0) {
    console.error(`docker ${args.join(" ")} failed:\n${result.stderr}`);
    process.exit(1);
  }
  return result.stdout.trim();
}

function exists(name) {
  return docker(["ps", "-a", "--filter", `name=^/${name}$`, "--format", "{{.Names}}"], false).includes(name);
}

function running(name) {
  return docker(["ps", "--filter", `name=^/${name}$`, "--format", "{{.Names}}"], false).includes(name);
}

function ensureRegistry() {
  if (running(registryName)) return console.log(`[infra] ${registryName} already running`);
  if (exists(registryName)) {
    console.log(`[infra] starting stopped ${registryName}`);
    docker(["start", registryName]);
    return;
  }
  console.log(`[infra] starting ${registryName} on ${registryPort}`);
  docker(["run", "-d", "--name", registryName, "--restart", "unless-stopped", "-p", `${registryPort}:5000`, "registry:2"]);
}

function ensureBuildkit() {
  if (running(buildkitName)) return console.log(`[infra] ${buildkitName} already running`);
  if (exists(buildkitName)) {
    console.log(`[infra] starting stopped ${buildkitName}`);
    docker(["start", buildkitName]);
  } else {
    console.log(`[infra] starting ${buildkitName} (resident BuildKit daemon) on ${buildkitPort}`);
    // Privileged: the daemon runs as root and needs its process sandbox; without
    // this, --oci-worker-no-process-sandbox aborts with "can't enable ... without Rootless".
    const runArgs = ["run", "-d", "--name", buildkitName, "--restart", "unless-stopped", "--privileged", "-p", `${buildkitPort}:1234`];
    if (buildkitConfig) {
      // Optional registry-mirror / registry config (e.g. China Docker Hub mirrors).
      runArgs.push("-v", `${resolve(buildkitConfig)}:/etc/buildkit/buildkitd.toml:ro`);
      console.log(`[infra] buildkitd config: ${buildkitConfig} -> /etc/buildkit/buildkitd.toml`);
    }
    runArgs.push("moby/buildkit:latest", "--addr", "tcp://0.0.0.0:1234");
    docker(runArgs);
  }
}

function ensureDown() {
  for (const name of [registryName, buildkitName]) {
    if (exists(name)) {
      console.log(`[infra] removing ${name}`);
      docker(["rm", "-f", name]);
    }
  }
}

switch (action) {
  case "up":
    ensureRegistry();
    ensureBuildkit();
    console.log("[infra] ready: registry http://127.0.0.1:5000, buildkit tcp://127.0.0.1:1234");
    break;
  case "down":
    ensureDown();
    break;
  case "status": {
    console.log(`registry ${registryName}: ${running(registryName) ? "running" : "stopped"}`);
    console.log(`buildkit ${buildkitName}: ${running(buildkitName) ? "running" : "stopped"}`);
    break;
  }
  default:
    console.error("usage: node scripts/run-build-infra.mjs [up|down|status]");
    process.exit(1);
}
