// Offline inventory for retiring Manager's standalone market release API.
// Run against a backup (JSON) or a role with SELECT permission (PostgreSQL).
import { readFile, stat } from "node:fs/promises";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { isDeepStrictEqual } from "node:util";

const stores = [
  ["release_versions", "release-versions.json", "versions"],
  ["deployments", "deployments.json", "deployments"],
  ["builds", "builds.json", "jobs"],
];

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function records(entries, name) {
  const result = new Map();
  for (const [id, record] of entries) {
    if (!id || !isObject(record) || record.id !== id) throw new Error(`Invalid entity in ${name}`);
    result.set(id, record);
  }
  return result;
}

async function readFiles(directory) {
  if (!(await stat(directory)).isDirectory()) throw new Error("Expected a Manager state directory");
  const state = {};
  for (const [table, file, key] of stores) {
    let source;
    try {
      source = await readFile(join(directory, file), "utf8");
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
      continue;
    }
    let document;
    try {
      document = JSON.parse(source);
    } catch {
      throw new Error(`Invalid JSON in ${file}`);
    }
    if (!isObject(document?.[key])) throw new Error(`Expected an entity map in ${file}.${key}`);
    state[table] = records(Object.entries(document[key]), file);
  }
  return state;
}

async function readDatabase() {
  if (!process.env.DATABASE_URL) throw new Error("DATABASE_URL is required for --postgres");
  const { Client } = await import("pg");
  let client;
  try {
    client = new Client({ connectionString: process.env.DATABASE_URL });
    await client.connect();
    await client.query("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY");
    const state = {};
    for (const [table] of stores) {
      const name = `mcp_platform.${table}`;
      const exists = await client.query("SELECT to_regclass($1) AS name", [name]);
      if (exists.rows[0].name === null) continue;
      const { rows } = await client.query(`SELECT id, payload FROM ${name} ORDER BY id`);
      state[table] = records(rows.map(({ id, payload }) => [id, payload]), table);
    }
    await client.query("COMMIT");
    return state;
  } catch {
    // Connection and driver errors may include credentials or payload excerpts.
    throw new Error("PostgreSQL inventory failed. Check the connection, SELECT grants and entity records.");
  } finally {
    await client?.end();
  }
}

function compareBuild(release, builds) {
  if (!builds) return "store-missing";
  const build = builds.get(release.buildId);
  if (!build) return "build-missing";
  if (!release.commit || !release.digest || !release.imageRepository || !isObject(release.manifest?.runtime)
    || build.phase !== "done" || build.repoId !== release.repoId || build.mcpId !== release.mcpId
    || build.manifest?.commit !== release.commit || (build.commit && build.commit !== release.commit)
    || build.digest !== release.digest || build.imageRepository !== release.imageRepository
    || release.manifest.repoId !== release.repoId || release.manifest.id !== release.mcpId
    || release.manifest.commit !== release.commit || release.manifest.imageRepository !== release.imageRepository
    || !isDeepStrictEqual(build.manifest, release.manifest)) return "snapshot-differs";
  return "snapshot-matches";
}

function inventory({ release_versions: versions, deployments, builds }) {
  const tagBuilds = new Map();
  const tagKey = (repoId, mcpId, tag) => JSON.stringify([repoId, mcpId, tag]);
  for (const build of builds?.values() ?? []) {
    if (build.phase !== "done") continue;
    const aliases = build.manifest?.imageTags ?? [];
    if (!Array.isArray(aliases)) throw new Error("Invalid build manifest imageTags");
    for (const tag of new Set([build.tag, ...aliases])) {
      if (!tag) continue;
      const key = tagKey(build.repoId, build.mcpId, tag);
      // null denotes a reused tag. The normal deployment route rejects it.
      tagBuilds.set(key, tagBuilds.has(key) ? null : build.id);
    }
  }
  const releases = [];
  for (const release of versions?.values() ?? []) {
    const tagBuild = tagBuilds.get(tagKey(release.repoId, release.mcpId, release.tag));
    let tagResolution = "store-missing";
    if (builds) {
      if (tagBuild === undefined) tagResolution = "no-build";
      else if (tagBuild === null) tagResolution = "ambiguous";
      else tagResolution = tagBuild === release.buildId ? "original-build" : "different-build";
    }
    releases.push({
      releaseId: release.id,
      status: ["published", "withdrawn"].includes(release.status) ? release.status : "unknown",
      buildId: typeof release.buildId === "string" ? release.buildId : null,
      buildEvidence: compareBuild(release, builds),
      tagResolution,
    });
  }
  const references = [];
  const legacyRollback = [];
  for (const deployment of deployments?.values() ?? []) {
    if (deployment.previousImage && !deployment.previousRevision) legacyRollback.push(deployment.id);
    for (const [position, revision] of [["current", deployment], ["previous", deployment.previousRevision]]) {
      if (revision == null) continue;
      if (!isObject(revision) || (revision.releaseId != null && typeof revision.releaseId !== "string")) {
        throw new Error("Invalid deployment revision or releaseId");
      }
      if (!revision.releaseId) continue;
      const release = versions?.get(revision.releaseId);
      references.push({
        deploymentId: deployment.id, position, releaseId: revision.releaseId,
        releaseFound: versions ? !!release : null,
        sourceAndDigestMatch: release ? !!(release.commit && release.digest && release.repoId && release.mcpId
          && revision.repoId === release.repoId && revision.mcpId === release.mcpId
          && revision.manifestCommit === release.commit && revision.digest === release.digest) : null,
        hasRuntimeAndImage: isObject(revision.runtime) && typeof revision.image === "string" && !!revision.image,
      });
    }
  }
  return {
    counts: { release_versions: versions?.size ?? null, deployments: deployments?.size ?? null, builds: builds?.size ?? null },
    releases, references, legacyRollback,
  };
}

export async function inspectReleaseUsage(args) {
  if (args.length === 1 && args[0] === "--postgres") return inventory(await readDatabase());
  if (args.length === 2 && args[0] === "--data-dir" && args[1]) return inventory(await readFiles(args[1]));
  throw new Error("Use --data-dir <Manager state snapshot> or --postgres");
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    console.log(JSON.stringify(await inspectReleaseUsage(process.argv.slice(2)), null, 2));
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
