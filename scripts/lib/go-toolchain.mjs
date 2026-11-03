// The single Go toolchain lookup for the repository: scripts/check-go.mjs (the
// CI driver) and scripts/run-dev-all.mjs (the development launcher) both resolve
// their `go` through this module, so "what CI builds" and "what a developer
// runs" can no longer drift apart.
//
// Lookup order, identical for both callers:
//
//   1. GO_BIN, an explicit path to a `go` binary;
//   2. the newest vendored toolchain meeting every module's minimum;
//   3. `go` on PATH, if it meets that minimum;
//   4. an already-cached Go auto toolchain, resolved without network access.
//
// The verification environment pins GOTOOLCHAIN=local. A cached auto toolchain
// may be discovered offline, but the build uses its binary directly; no build
// step silently switches or downloads a different Go release. An explicitly
// selected GO_BIN remains authoritative.

import { constants } from "node:fs";
import { access, readFile, readdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { spawnSync } from "node:child_process";

/** A toolchain directory name that is exactly one release version, e.g. `go1.26.8`. */
const TOOLCHAIN_NAME = /^go(\d+(?:\.\d+)*)$/;

/** The version components of an eligible toolchain name, or `undefined`. */
function toolchainVersion(name) {
  const match = TOOLCHAIN_NAME.exec(String(name));
  return match ? match[1].split(".").map(Number) : undefined;
}

function compareVersions(a, b) {
  for (let index = 0; index < Math.max(a.length, b.length); index += 1) {
    const difference = (a[index] ?? 0) - (b[index] ?? 0);
    if (difference !== 0) return difference;
  }
  return 0;
}

async function minimumToolchain(root) {
  let minimum = [0];
  let directory = root;
  for (const group of ["apps", "packages"]) {
    for (const entry of await readdir(join(root, group)).catch(() => [])) {
      const mod = await readFile(join(root, group, entry, "go.mod"), "utf8").catch(() => "");
      const version = /^go (\d+(?:\.\d+)*)$/m.exec(mod)?.[1];
      if (version) {
        const parts = version.split(".").map(Number);
        if (compareVersions(parts, minimum) > 0) {
          minimum = parts;
          directory = join(root, group, entry);
        }
      }
    }
  }
  return { version: minimum, directory };
}

function binaryVersion(binary, env) {
  const result = spawnSync(binary, ["version"], {
    encoding: "utf8", env: { ...env, GOTOOLCHAIN: "local", GOPROXY: "off" },
  });
  const version = /go version go(\d+(?:\.\d+)*)/.exec(result.stdout ?? "")?.[1];
  return result.status === 0 && version ? version.split(".").map(Number) : undefined;
}

/** `go`/`gofmt` carry an `.exe` suffix on Windows. */
function executable(name) {
  return process.platform === "win32" ? `${name}.exe` : name;
}

async function exists(path) {
  try {
    await access(path);
    return true;
  } catch {
    return false;
  }
}

async function writable(path) {
  if (!path) return false;
  try {
    await access(path, constants.W_OK);
    return true;
  } catch {
    return false;
  }
}

/**
 * Orders `.go-sdk` directory names by version rather than by string: a plain
 * sort puts `go1.9` after `go1.26` and `go1.26.10` before `go1.26.9`.
 *
 * Credit is version-aware and nothing else: only a name that is exactly one
 * version is eligible. Anything else — a pre-release (`go1.26.8rc1`), a
 * platform-suffixed release (`go1.26.8.linux-amd64`), a stray directory — is
 * ranked *below* every eligible name, so it can never win a highest-version
 * selection, whether the caller takes the max or sorts descending and takes the
 * first. Ordered names among themselves fall back to `localeCompare` so the
 * comparator stays a total order and is safe to hand to `Array#sort`.
 */
export function compareToolchainNames(left, right) {
  const a = toolchainVersion(left);
  const b = toolchainVersion(right);
  if (!a || !b) {
    if (!a && !b) return String(left).localeCompare(String(right));
    // Exactly one side is a release name: the release name is the greater one.
    return a ? 1 : -1;
  }
  const difference = compareVersions(a, b);
  if (difference !== 0) return difference;
  return String(left).localeCompare(String(right));
}

/**
 * Resolves the `go` binary, its sibling `gofmt`, and the environment both should
 * run with. `env` defaults to `process.env` and is never mutated: the result is
 * a copy with the missing values filled in, and an already-set value always
 * wins (a caller with its own GOCACHE or GOTOOLCHAIN keeps it).
 *
 * @param {{ root: string, env?: NodeJS.ProcessEnv }} options
 * @returns {Promise<{ go: string, gofmt: string, env: NodeJS.ProcessEnv }>}
 */
export async function resolveToolchain({ root, env = process.env } = {}) {
  // Let Go use the native home cache when it is writable. On WSL a checkout on
  // /mnt/c is much slower for the thousands of small compiler/cache files.
  // Keep the checkout fallback for restricted or missing home directories.
  const fallbackCache = await writable(env.HOME ?? env.USERPROFILE) ? {} : {
    GOCACHE: env.GOCACHE ?? join(root, ".go-cache", "build"),
    GOMODCACHE: env.GOMODCACHE ?? join(root, ".go-cache", "mod"),
    GOPATH: env.GOPATH ?? join(root, ".go-cache", "gopath"),
  };
  const envWithDefaults = {
    ...env,
    ...fallbackCache,
    GOTOOLCHAIN: env.GOTOOLCHAIN ?? "local",
  };

  if (env.GO_BIN) {
    // An explicit binary is authoritative: use it and its sibling gofmt exactly
    // as given, and still refuse to let it fetch another toolchain.
    return {
      go: env.GO_BIN,
      gofmt: join(dirname(env.GO_BIN), executable("gofmt")),
      env: { ...env, GOTOOLCHAIN: env.GOTOOLCHAIN ?? "local" },
    };
  }

  const { version: required, directory: probeDirectory } = await minimumToolchain(root);
  const eligible = (binary) => {
    const version = binaryVersion(binary, env);
    return version && compareVersions(version, required) >= 0;
  };

  const sdkRoot = join(root, ".go-sdk");
  // Prefer the newest vendored SDK that actually satisfies every module.
  // A stale .go-sdk installation must not shadow a usable system toolchain.
  const entries = (await readdir(sdkRoot).catch(() => [])).sort(compareToolchainNames).reverse();
  for (const entry of entries) {
    if (!toolchainVersion(entry)) continue;
    const candidate = join(sdkRoot, entry, "bin", executable("go"));
    if (await exists(candidate) && eligible(candidate)) {
      return { go: candidate, gofmt: join(dirname(candidate), executable("gofmt")), env: envWithDefaults };
    }
  }

  if (eligible("go")) return { go: "go", gofmt: "gofmt", env: envWithDefaults };

  // A distribution's /usr/bin/go may be an older bootstrap binary even when
  // `go version` normally reports a newer cached toolchain through auto mode.
  // Resolve that already-installed binary with GOPROXY=off, then pin it with
  // GOTOOLCHAIN=local for all subsequent builds. An explicit local setting
  // remains authoritative and never triggers this probe.
  if (env.GOTOOLCHAIN !== "local") {
    const probeEnv = { ...env, GOPROXY: "off" };
    // The dev launcher passes "auto" as its fallback. For this offline lookup,
    // let Go's configured default identify a newer cached toolchain first.
    if (probeEnv.GOTOOLCHAIN === "auto") delete probeEnv.GOTOOLCHAIN;
    const probe = spawnSync("go", ["env", "GOROOT"], {
      encoding: "utf8", cwd: probeDirectory, env: probeEnv,
    });
    const goroot = probe.status === 0 ? probe.stdout.trim() : "";
    const cached = goroot && join(goroot, "bin", executable("go"));
    if (cached && eligible(cached)) {
      return { go: cached, gofmt: join(dirname(cached), executable("gofmt")), env: envWithDefaults };
    }
  }

  // The fallback fails with the module's version error during verification.
  return { go: "go", gofmt: "gofmt", env: envWithDefaults };
}
