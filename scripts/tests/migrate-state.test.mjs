import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { migrateState } from "../migrate-state.mjs";

test("legacy migration rolls back earlier writes when a later collection is invalid", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "mcp-legacy-state-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const config = join(dir, "platform.json");
  const deployments = join(dir, "deployments.json");
  await writeFile(join(dir, "builds.json"), JSON.stringify({ jobs: { b1: { phase: "done" } } }));
  await writeFile(deployments, '{"deployments":[]}');
  const statements = [];
  const client = { query: async (sql, params) => { statements.push({ sql, params }); } };

  await assert.rejects(migrateState(client, dir, config), /deployments.json.deployments/);
  assert.equal(statements.length, 3);
  assert.equal(statements[0].sql, "BEGIN");
  assert.deepEqual(statements[1].params, ["b1", '{"phase":"done"}']);
  assert.equal(statements[2].sql, "ROLLBACK");

  await writeFile(deployments, '{"deployments":{}}');
  await writeFile(config, '{"servers":[]}');
  statements.length = 0;
  assert.deepEqual(await migrateState(client, dir, config), { builds: 1, deployments: 0, platform_config: 1 });
  assert.deepEqual(statements[2].params, [1, '{"servers":[]}']);
  assert.equal(statements.at(-1).sql, "COMMIT");
});
