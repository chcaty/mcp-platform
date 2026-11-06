import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { inspectReleaseUsage } from "../inspect-release-usage.mjs";

async function snapshot(t) {
  const dir = await mkdtemp(join(tmpdir(), "mcp-release-inventory-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  return {
    write: (name, value) => writeFile(join(dir, name), JSON.stringify(value)),
    inspect: () => inspectReleaseUsage(["--data-dir", dir]),
  };
}

test("counts both revision slots and separates frozen builds, reused tags and withdrawals", async (t) => {
  const state = await snapshot(t);
  const manifest = { repoId: "repo", id: "svc", commit: "abc", imageRepository: "image",
    runtime: { env: { PASSWORD: "private-marker" } }, imageTags: ["stable", "one"] };
  const build = { id: "one", repoId: "repo", mcpId: "svc", phase: "done", digest: "digest",
    commit: "abc", imageRepository: "image", tag: "one", manifest };
  const release = { ...build, id: "v1", buildId: "one", status: "published", tag: "stable" };
  const current = { repoId: "repo", mcpId: "svc", manifestCommit: "abc", digest: "digest",
    runtime: manifest.runtime, image: "image@digest", releaseId: "v1" };
  await state.write("builds.json", { jobs: { one: build, two: { ...build, id: "two", tag: "stable", manifest: { ...manifest, imageTags: [] } } } });
  await state.write("release-versions.json", { versions: {
    v1: release,
    v2: { ...release, id: "v2", tag: "one", status: "withdrawn", manifest: { ...manifest, runtime: {} } },
    v3: { ...release, id: "v3", tag: "one", buildId: "removed" },
  } });
  await state.write("deployments.json", { deployments: {
    active: { id: "active", ...current, previousRevision: { ...current, releaseId: "v2", digest: "different" } },
    stopped: { id: "stopped", previousRevision: { ...current, releaseId: "missing", runtime: null } },
    legacy: { id: "legacy", previousImage: "old" },
  } });
  const report = await state.inspect();
  assert.deepEqual(report.counts, { release_versions: 3, deployments: 3, builds: 2 });
  assert.deepEqual(report.releases.map(r => [r.status, r.buildEvidence, r.tagResolution]), [
    ["published", "snapshot-matches", "ambiguous"],
    ["withdrawn", "snapshot-differs", "original-build"],
    ["published", "build-missing", "different-build"],
  ]);
  assert.deepEqual(report.references.map(r => [r.deploymentId, r.position, r.releaseFound, r.sourceAndDigestMatch, r.hasRuntimeAndImage]), [
    ["active", "current", true, true, true], ["active", "previous", true, false, true],
    ["stopped", "previous", false, null, false],
  ]);
  assert.deepEqual(report.legacyRollback, ["legacy"]);
  assert.doesNotMatch(JSON.stringify(report), /private-marker|PASSWORD/);
});

test("distinguishes absent stores from empty stores and rejects malformed snapshots", async (t) => {
  const state = await snapshot(t);
  await state.write("deployments.json", { deployments: { one: { id: "one", releaseId: "unknown" } } });
  await state.write("builds.json", { jobs: {} });
  const result = await state.inspect();
  assert.deepEqual(result.counts, { release_versions: null, deployments: 1, builds: 0 });
  assert.equal(result.references[0].releaseFound, null);
  await state.write("release-versions.json", { versions: [] });
  await assert.rejects(state.inspect, /entity map/);
  await state.write("release-versions.json", { versions: { one: { id: "two" } } });
  await assert.rejects(state.inspect, /Invalid entity/);
});
