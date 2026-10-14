// Verify every Go module the platform contains.
//
// The platform has shared contracts and extension SDK modules plus two Go
// services. None of them is built by any other automated step: the
// Console's npm build does not touch Go, and the Dockerfiles and the Helm chart
// only describe how to package the already-built binaries. Without this script
// the Go code is not compiled or tested anywhere except on a developer's machine.
//
// It is a Node script rather than shell so it runs identically in CI, in a
// container, and on Windows, and so it can share the toolchain discovery the
// rest of the repository already relies on.
//
// Toolchain: the Go version in go.mod is newer than what many images ship, so the
// lookup (GO_BIN, eligible vendored SDK, PATH, then cached Go toolchain) lives in
// scripts/go-toolchain.mjs, shared with the development launcher.
//
// Whatever it finds must satisfy go.mod: the modules never download a toolchain
// (GOTOOLCHAIN=local), so a too-old `go` fails loudly instead of silently
// switching versions.
//
// Usage: node scripts/check-go.mjs [--no-race] [--quiet]

import { access, readFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { resolveToolchain } from "./go-toolchain.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const args = new Set(process.argv.slice(2));
const runRace = !args.has("--no-race");
const quiet = args.has("--quiet");

/** Every module, with the order the summary reports them in. */
const modules = [
  "packages/go-mcp-protocol",
  "packages/go-contracts",
  "packages/go-mcp-apps",
  "packages/go-mcp-conformance",
  "packages/go-mcp-tasks",
  "apps/gateway-go",
  "apps/manager-go",
];

async function exists(path) {
  try {
    await access(path);
    return true;
  } catch {
    return false;
  }
}

const { go, gofmt, env } = await resolveToolchain({ root });

function run(command, commandArgs, cwd, { allowFailure = false } = {}) {
  const printable = [command, ...commandArgs].join(" ");
  if (!quiet) process.stdout.write(`\n$ (cd ${cwd.replace(`${root}/`, "")} && ${printable})\n`);
  const result = spawnSync(command, commandArgs, { cwd, env, encoding: "utf8" });
  const stdout = result.stdout ?? "";
  const stderr = result.stderr ?? "";
  // Quiet successful steps, but retain actual test diagnostics on failure.
  if ((!quiet || result.status !== 0) && stdout.trim()) process.stdout.write(stdout);
  if (stderr.trim()) process.stderr.write(stderr);
  if (result.error) throw result.error;
  if (result.status !== 0 && !allowFailure) {
    throw new Error(`${printable} failed with exit code ${result.status}`);
  }
  return { status: result.status ?? 1, stdout, stderr };
}

const failures = [];

// `go version` first: a stale system Go must be reported as a toolchain problem
// rather than as a wall of syntax errors from the newer language features.
{
  const version = run(go, ["version"], root, { allowFailure: true });
  if (version.status !== 0) {
    process.stderr.write(`cannot run ${go}: ${version.stderr.trim()}\n`);
    process.exit(1);
  }
  if (!quiet) process.stdout.write(`${version.stdout.trim()}\n`);
}

for (const module of modules) {
  const cwd = join(root, module);
  if (!(await exists(join(cwd, "go.mod")))) {
    failures.push(`${module}: go.mod is missing`);
    continue;
  }
  // Every module declares the same minimum, so one read is enough to state it.
  const required = (await readFile(join(cwd, "go.mod"), "utf8")).match(/^go (\S+)$/m)?.[1];

  // Standalone protocol/extension SDKs must not acquire platform dependencies,
  // including indirect module dependencies through another local package.
  if (module.startsWith("packages/go-mcp-")) {
    const graph = run(go, ["list", "-m", "all"], cwd, { allowFailure: true });
    if (graph.status !== 0) {
      failures.push(`${module}: cannot inspect module dependencies`);
    } else {
      const forbidden = graph.stdout.split(/\r?\n/).filter((line) =>
        /^github\.com\/mcp-platform\/(contracts|gateway|manager)(\s|$)/.test(line));
      if (forbidden.length > 0) failures.push(`${module}: SDK depends on platform: ${forbidden.join(", ")}`);
    }
  }

  // `gofmt -l` rather than `go fmt`: the latter rewrites files and always exits
  // 0, so it can never fail a check. On WSL, a Windows checkout's CRLF alone
  // makes gofmt list every file; recheck those files after normalizing only
  // line endings so actual formatting differences still fail.
  const unformatted = run(gofmt, ["-l", "."], cwd, { allowFailure: true });
  if (unformatted.status !== 0) {
    failures.push(`${module}: gofmt could not run (${unformatted.stderr.trim().split("\n")[0] ?? "unknown error"})`);
  } else if (unformatted.stdout.trim()) {
    const listed = unformatted.stdout.trim().split(/\r?\n/);
    const needsFormatting = [];
    for (const file of listed) {
      const source = await readFile(join(cwd, file), "utf8");
      if (!source.includes("\r\n")) {
        needsFormatting.push(file);
        continue;
      }
      const normalized = source.replace(/\r\n/g, "\n");
      const result = spawnSync(gofmt, [], { cwd, env, encoding: "utf8", input: normalized });
      if (result.status !== 0 || result.stdout !== normalized) needsFormatting.push(file);
    }
    if (needsFormatting.length > 0) {
      failures.push(`${module}: gofmt would rewrite ${needsFormatting.join(", ")}`);
    }
  }

  const steps = [
    ["build", ["build", "./..."]],
    ["vet", ["vet", "./..."]],
    ["test", ["test", "-count=1", "./..."]],
  ];
  if (runRace) steps.push(["race", ["test", "-race", "-count=1", "./..."]]);

  for (const [name, commandArgs] of steps) {
    const result = run(go, commandArgs, cwd, { allowFailure: true });
    if (result.status !== 0) {
      failures.push(`${module}: go ${name} failed${required ? ` (module requires go ${required})` : ""}`);
    }
  }
}

if (failures.length > 0) {
  process.stderr.write(`\nGo verification failed:\n${failures.map((line) => `  - ${line}`).join("\n")}\n`);
  process.exit(1);
}
process.stdout.write(`\nGo verification passed for ${modules.length} module(s)${runRace ? " (including -race)" : ""}.\n`);
