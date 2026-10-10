#!/usr/bin/env node
/**
 * One-shot migration of the legacy JSON state documents into PostgreSQL.
 *
 * Reads the same files the file backend would load and upserts them into the
 * `mcp_platform` schema used by PgStateStore/PgConfigStore:
 *
 *   catalog.json   repositories/checkouts → mcp_platform.catalog_repositories / catalog_checkouts
 *   builds.json    jobs                    → mcp_platform.builds
 *   deployments.json deployments           → mcp_platform.deployments
 *   pipelines.json pipelines               → mcp_platform.pipelines
 *   platform.json  (whole document)        → mcp_platform.platform_config (id=1)
 *
 * Usage:
 *   DATABASE_URL=postgres://... node scripts/migrate-state.mjs \
 *     [--data-dir <MCP_DATA_DIR>] [--config <path to platform.json>]
 *
 * Idempotent (upsert). The JSON files are NOT deleted — keep them until the
 * PostgreSQL backend is verified (docs/database-and-secrets-design.md).
 *
 * Not covered here: the Gateway control snapshot is imported automatically by
 * the Manager on its first boot with DATA_BACKEND=postgres, and the legacy audit
 * JSONL is left in place (copy `audit_event_p_*` history from it manually if you
 * need it in the partitioned table).
 */
import { readFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import pg from "pg";

const { Client } = pg;

const args = process.argv.slice(2);
const flag = (name, fallback) => {
  const index = args.indexOf(`--${name}`);
  return index >= 0 && args[index + 1] ? args[index + 1] : fallback;
};

const connectionString = process.env.DATABASE_URL;
if (!connectionString) {
  console.error("DATABASE_URL is required");
  process.exit(2);
}
const dataDir = resolve(flag("data-dir", process.env.MCP_DATA_DIR ?? "data"));
const configPath = resolve(flag("config", process.env.PLATFORM_CONFIG_PATH ?? "config/platform.json"));

const client = new Client({ connectionString });
await client.connect();
try {
  await client.query("CREATE SCHEMA IF NOT EXISTS mcp_platform");

  /** Upsert one entity map into a table (delete is not needed: upsert only adds/updates). */
  const upsertMap = async (table, entities) => {
    let count = 0;
    for (const [id, entity] of Object.entries(entities ?? {})) {
      await client.query(
        `INSERT INTO mcp_platform.${table} (id, payload, updated_at)
         VALUES ($1, $2, now())
         ON CONFLICT (id) DO UPDATE SET payload = $2, updated_at = now()`,
        [id, JSON.stringify(entity)],
      );
      count += 1;
    }
    return count;
  };

  const readDoc = async (path, name) => {
    try {
      return JSON.parse(await readFile(path, "utf8"));
    } catch (error) {
      if (error.code === "ENOENT") {
        console.log(`  (skip ${name}: ${path} not found)`);
        return undefined;
      }
      throw error;
    }
  };

  console.log(`Migrating JSON state under ${dataDir} → ${new URL(connectionString).host ?? connectionString}`);

  const catalog = await readDoc(join(dataDir, "catalog.json"), "catalog");
  if (catalog) {
    const repos = await upsertMap("catalog_repositories", catalog.repositories);
    const checkouts = await upsertMap("catalog_checkouts", catalog.checkouts);
    console.log(`  catalog: ${repos} repository(ies), ${checkouts} checkout(s)`);
  }

  const builds = await readDoc(join(dataDir, "builds.json"), "builds");
  if (builds) console.log(`  builds: ${await upsertMap("builds", builds.jobs)} job(s)`);

  const deployments = await readDoc(join(dataDir, "deployments.json"), "deployments");
  if (deployments) console.log(`  deployments: ${await upsertMap("deployments", deployments.deployments)} record(s)`);

  const pipelines = await readDoc(join(dataDir, "pipelines.json"), "pipelines");
  if (pipelines) console.log(`  pipelines: ${await upsertMap("pipelines", pipelines.pipelines)} record(s)`);

  const platform = await readDoc(configPath, "platform config");
  if (platform) {
    await client.query(
      `INSERT INTO mcp_platform.platform_config (id, payload, updated_at)
       VALUES (1, $1, now())
       ON CONFLICT (id) DO UPDATE SET payload = $1, updated_at = now()`,
      [JSON.stringify(platform)],
    );
    console.log("  platform_config: 1 row");
  }

  console.log("Done. JSON files were kept; verify with DATA_BACKEND=postgres before removing them.");
} finally {
  await client.end();
}
