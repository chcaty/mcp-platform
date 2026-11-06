import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmod, copyFile, mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

test("image build entry points let Compose resolve file defaults and pass only explicit overrides", { skip: process.platform === "win32" }, async (t) => {
  const root = await mkdtemp(join(tmpdir(), "mcp-image-build-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  await mkdir(join(root, "scripts"));
  await mkdir(join(root, "deploy/docker"), { recursive: true });
  await writeFile(join(root, "deploy/docker/.env"), "IMAGE_PREFIX=internal\nIMAGE_TAG=pinned\n");
  for (const name of ["build-images.sh", "build-images.mjs"]) {
    await copyFile(new URL(`../${name}`, import.meta.url), join(root, "scripts", name));
  }
  const docker = join(root, "docker");
  await writeFile(docker, '#!/usr/bin/env node\nconsole.log(JSON.stringify([process.env.IMAGE_TAG, process.env.IMAGE_PREFIX, ...process.argv.slice(2)]))\n');
  await chmod(docker, 0o755);
  const env = { ...process.env, PATH: root + ":" + process.env.PATH };
  delete env.IMAGE_TAG;
  delete env.IMAGE_PREFIX;
  delete env.COMPOSE_PROFILE;
  for (const [args, tag, prefix] of [[[], null, null], [["v2", "internal/test"], "v2", "internal/test"]]) {
    const result = spawnSync("bash", ["scripts/build-images.sh", ...args], { cwd: root, env, encoding: "utf8" });
    assert.equal(result.status, 0, result.stderr);
    assert.deepEqual(JSON.parse(result.stdout.split("\n")[0]), [
      tag, prefix, "compose", "--env-file", "deploy/docker/.env", "-f", "deploy/docker/compose.yaml", "build",
    ]);
  }
});
