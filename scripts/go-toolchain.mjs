// The single Go toolchain lookup for the repository: scripts/check-go.mjs (the
// CI driver) and scripts/run-dev-all.mjs (the development launcher) both resolve
// their `go` through this module, so "what CI builds" and "what a developer
// runs" can no longer drift apart.
//
// Lookup order, identical for both callers:
//
//   1. GO_BIN, an explicit path to a `go` binary;
//   2. the vendored toolchain in `<root>/.go-sdk/<version>/bin` (see `.goenv.sh`),
//      highest version first;
//   3. `go` on PATH.
//
// Fallback contract (the reason this module exists): whichever branch wins, the
// returned environment pins GOTOOLCHAIN to `local` unless the caller already set
// it. A bare `go` that is older than the version in go.mod must therefore fail
// loudly with `go.mod requires go >= X` — it must never make `go` silently
// download a second toolchain behind our back, because then the version that
// built the code is not the version anyone requested (and a hermetic or offline
// CI image has no say in it either). That is true for the PATH branch too: it is
// the branch CI actually takes, since `.go-sdk` is gitignored and never exists there.

import { access, readdir } from "node:fs/promises";
import { dirname, join } from "node:path";

/** A toolchain directory name that is exactly one release version, e.g. `go1.26.8`. */
const TOOLCHAIN_NAME = /^go(\d+(?:\.\d+)*)$/;

/** The version components of an eligible toolchain name, or `undefined`. */
function toolchainVersion(name) {
  const match = TOOLCHAIN_NAME.exec(String(name));
  return match ? match[1].split(".").map(Number) : undefined;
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
  for (let index = 0; index < Math.max(a.length, b.length); index += 1) {
    const difference = (a[index] ?? 0) - (b[index] ?? 0);
    if (difference !== 0) return difference;
  }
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
  // A read-only or missing HOME makes Go's default cache unusable, so keep the
  // caches inside the checkout unless the caller chose its own.
  const envWithDefaults = {
    ...env,
    GOCACHE: env.GOCACHE ?? join(root, ".go-cache", "build"),
    GOMODCACHE: env.GOMODCACHE ?? join(root, ".go-cache", "mod"),
    GOPATH: env.GOPATH ?? join(root, ".go-cache", "gopath"),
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

  const sdkRoot = join(root, ".go-sdk");
  // A vendored SDK is authoritative: this is the toolchain the project pins.
  //
  // The *newest* one wins. `.go-sdk` accumulates a directory per upgrade, and
  // readdir order is alphabetical, so `go1.26.0` would shadow `go1.26.8`
  // forever — and after a go.mod bump that no longer compiles the modules, the
  // check fails with a toolchain error that looks like a code error.
  const entries = (await readdir(sdkRoot).catch(() => [])).sort(compareToolchainNames).reverse();
  for (const entry of entries) {
    if (!toolchainVersion(entry)) continue;
    const candidate = join(sdkRoot, entry, "bin", executable("go"));
    if (await exists(candidate)) {
      return { go: candidate, gofmt: join(dirname(candidate), executable("gofmt")), env: envWithDefaults };
    }
  }

  // The fallback: a `go` on PATH. It must be new enough on its own, because the
  // environment below pins GOTOOLCHAIN=local — a too-old `go` fails with
  // `go.mod requires go >= X` instead of downloading a replacement toolchain.
  return { go: "go", gofmt: "gofmt", env: envWithDefaults };
}
