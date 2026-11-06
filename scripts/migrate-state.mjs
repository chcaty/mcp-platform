#!/usr/bin/env node
// Offline upsert of the legacy entity documents. The Manager owns the schema
// and the full migration of current state; see docs/operations.md.
import { readFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { parseArgs } from "node:util";
import pg from "pg";

const collections = [
  ["catalog.json", { repositories: "catalog_repositories", checkouts: "catalog_checkouts" }],
  ["builds.json", { jobs: "builds" }],
  ["deployments.json", { deployments: "deployments" }],
  ["pipelines.json", { pipelines: "pipelines" }],
];

async function readDocument(path) {
  let data;
  try {
    data = await readFile(path, "utf8");
  } catch (error) {
    if (error.code === "ENOENT") return undefined;
    throw error;
  }
  try {
    const doc = JSON.parse(data);
    if (doc === null || Array.isArray(doc) || typeof doc !== "object") throw new Error();
    return doc;
  } catch {
    throw new Error(`Expected a JSON object in ${path}`);
  }
}

function upsert(client, table, id, payload) {
  return client.query(
    `INSERT INTO mcp_platform.${table} (id, payload, updated_at)
     VALUES ($1, $2, now())
     ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, updated_at = now()`,
    [id, JSON.stringify(payload)],
  );
}

export async function migrateState(client, dataDir, configPath) {
  const counts = {};
  await client.query("BEGIN");
  try {
    for (const [file, fields] of collections) {
      const doc = await readDocument(join(dataDir, file));
      if (!doc) continue;
      for (const [field, table] of Object.entries(fields)) {
        const entities = doc[field];
        if (entities == null) continue;
        if (Array.isArray(entities) || typeof entities !== "object") {
          throw new Error(`Expected an entity map in ${file}.${field}`);
        }
        const rows = Object.entries(entities);
        for (const [id, entity] of rows) await upsert(client, table, id, entity);
        counts[table] = rows.length;
      }
    }
    const platform = await readDocument(configPath);
    if (platform) {
      await upsert(client, "platform_config", 1, platform);
      counts.platform_config = 1;
    }
    await client.query("COMMIT");
    return counts;
  } catch (error) {
    await client.query("ROLLBACK");
    throw error;
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const connectionString = process.env.DATABASE_URL;
  if (!connectionString) {
    console.error("DATABASE_URL is required");
    process.exit(2);
  }
  const { values } = parseArgs({ options: { "data-dir": { type: "string" }, config: { type: "string" } } });
  const dataDir = resolve(values["data-dir"] ?? process.env.MCP_DATA_DIR ?? "data");
  const configPath = resolve(values.config ?? process.env.PLATFORM_CONFIG_PATH ?? "config/platform.json");
  const client = new pg.Client({ connectionString });
  await client.connect();
  try {
    const counts = await migrateState(client, dataDir, configPath);
    console.log(`Migration committed from ${dataDir}.`, counts);
  } finally {
    await client.end();
  }
}
