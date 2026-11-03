import assert from "node:assert/strict";
import { chmod, mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { resolveToolchain } from "../lib/go-toolchain.mjs";

async function writeExecutable(path, contents) {
  await mkdir(dirname(path), { recursive: true });
  await writeFile(path, contents);
  await chmod(path, 0o755);
}

async function fixture(t) {
  const root = await mkdtemp(join(tmpdir(), "mcp-go-toolchain-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  await mkdir(join(root, "packages"));
  for (const [name, version] of [["manager-go", "1.26.8"], ["gateway-go", "1.26.10"]]) {
    const directory = join(root, "apps", name);
    await mkdir(directory, { recursive: true });
    await writeFile(join(directory, "go.mod"), `module fixture/${name}\n\ngo ${version}\n`);
  }
  const cached = join(root, "cached", "bin", "go");
  await writeExecutable(cached, "#!/usr/bin/env node\nconsole.log('go version go1.26.10 linux/amd64');\n");
  await writeExecutable(join(root, "bin", "go"), `#!/usr/bin/env node
if (process.argv[2] === 'version') console.log('go version go1.24.4 linux/amd64');
else if (process.argv[2] === 'env' && process.argv[3] === 'GOROOT') {
  if (process.cwd() === ${JSON.stringify(join(root, "apps", "gateway-go"))} && process.env.GOPROXY === 'off') console.log(${JSON.stringify(join(root, "cached"))});
  else console.log(${JSON.stringify(join(root, "old-system"))});
} else process.exit(1);
`);
  return { root, cached, env: { ...process.env, HOME: root, GO_BIN: "", GOTOOLCHAIN: "auto", PATH: join(root, "bin") + ":" + process.env.PATH } };
}

test("finds a cached toolchain from the module with the highest Go minimum", { skip: process.platform === "win32" }, async (t) => {
  const { root, cached, env } = await fixture(t);
  const resolved = await resolveToolchain({ root, env });
  assert.equal(resolved.go, cached);
  assert.equal(resolved.gofmt, join(dirname(cached), "gofmt"));
  assert.equal(env.GOTOOLCHAIN, "auto");
});

test("preserves an explicit local-only toolchain selection", { skip: process.platform === "win32" }, async (t) => {
  const { root, env } = await fixture(t);
  const resolved = await resolveToolchain({ root, env: { ...env, GOTOOLCHAIN: "local" } });
  assert.equal(resolved.go, "go");
  assert.equal(resolved.env.GOTOOLCHAIN, "local");
});

test("preserves an explicit Go binary", { skip: process.platform === "win32" }, async (t) => {
  const { root, env } = await fixture(t);
  const go = join(root, "selected", "bin", "go");
  const resolved = await resolveToolchain({ root, env: { ...env, GO_BIN: go } });
  assert.equal(resolved.go, go);
  assert.equal(resolved.gofmt, join(dirname(go), "gofmt"));
});
