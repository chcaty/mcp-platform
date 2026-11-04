import assert from "node:assert/strict";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = fileURLToPath(new URL(".", import.meta.url));

async function bundledHTML(build, react, entry, html) {
  const result = await build({
    configFile: false,
    logLevel: "warn",
    plugins: [react()],
    define: { "process.env.NODE_ENV": JSON.stringify("production") },
    resolve: { dedupe: ["react", "react-dom"] },
    build: {
      write: false,
      minify: true,
      cssCodeSplit: false,
      lib: { entry, formats: ["iife"], name: "AppsHostTest" },
    },
  });
  const outputs = (Array.isArray(result) ? result : [result]).flatMap((item) => item.output);
  const script = outputs.filter((item) => item.type === "chunk").map((item) => item.code).join("\n").replaceAll("</script", "<\\/script");
  const css = outputs.filter((item) => item.type === "asset" && item.fileName.endsWith(".css")).map((item) => item.source).join("\n");
  return html.replace(/<script\b[^>]*src=["'][^"']+["'][^>]*><\/script>/, () => `<script>${script}</script>`)
    .replace(/<link\b[^>]*href=["']\/src\/global\.css["'][^>]*>/, () => `<style>${css}</style>`);
}

export async function checkProjectHost({ projectRoot, fixtureDirectory, temporaryRoot, outputDirectory }) {
  const require = createRequire(join(projectRoot, "package.json"));
  const { build } = await import(pathToFileURL(require.resolve("vite")).href);
  const { default: react } = await import(pathToFileURL(require.resolve("@vitejs/plugin-react")).href);
  const loaded = await import(pathToFileURL(require.resolve("@playwright/test")).href);
  const { chromium, expect } = loaded.default ?? loaded;
  const officialHTML = await readFile(join(fixtureDirectory, "mcp-app.html"), "utf8");
  const appHTML = await bundledHTML(build, react, join(fixtureDirectory, "src/mcp-app.tsx"), officialHTML);
  const globalCSS = await readFile(join(fixtureDirectory, "src/global.css"), "utf8");
  const view = appHTML.replace("</head>", () => `<style>${globalCSS}</style></head>`);
  const hostHTML = await bundledHTML(build, react, join(here, "project-host.tsx"),
    "<!doctype html><html><head><meta charset=\"utf-8\"><style>body{margin:20px;font:15px system-ui}iframe{width:100%;border:0}button{padding:8px;margin:4px}[role=dialog]{position:fixed;inset:20% 25%;background:white;border:1px solid #aaa;padding:20px;z-index:50}</style></head><body><div id=\"root\"></div><script src=\"host.js\"></script></body></html>");
  const pageHTML = hostHTML.replace("<script>", () => `<script>window.appsHostEvidence=${JSON.stringify({ calls: [], html: view }).replaceAll("<", "\\u003c")};</script><script>`);
  await writeFile(join(temporaryRoot, "project-host.html"), pageHTML);
  const server = createServer((_request, response) => {
    response.writeHead(200, { "content-type": "text/html; charset=utf-8" });
    response.end(pageHTML);
  });
  await new Promise((accept, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", accept);
  });
  const address = server.address();
  assert.ok(address && typeof address !== "string");
  let browser;
  let page;
  try {
    browser = await chromium.launch({ headless: true });
    const context = await browser.newContext({ acceptDownloads: true, viewport: { width: 1280, height: 900 } });
    page = await context.newPage();
  } catch (error) {
    await browser?.close();
    await new Promise((accept) => server.close(accept));
    throw error;
  }
  const consoleMessages = [];
  const errors = [];
  page.on("console", (message) => consoleMessages.push({ type: message.type(), text: message.text() }));
  page.on("pageerror", (error) => errors.push(error.message));
  const cases = [];
  const run = async (name, action) => {
    const start = Date.now();
    try {
      await action();
      cases.push({ name, status: "passed", durationMs: Date.now() - start });
      console.log(`PASS project-host ${name}`);
    } catch (error) {
      cases.push({ name, status: "failed", error: String(error), durationMs: Date.now() - start });
      throw error;
    }
  };
  let failure;
  try {
    await page.goto(`http://127.0.0.1:${address.port}/`);
    const app = page.frameLocator("iframe");
    await run("official View handshake and launch context reach production Host", async () => {
      await expect(page.getByText("Host 已连接", { exact: true })).toBeVisible();
      await expect(app.getByText("official-fixture-1", { exact: true })).toBeVisible();
      await expect(page.locator("iframe")).toHaveCount(1);
      await expect(page.locator("iframe")).not.toHaveAttribute("sandbox", /allow-same-origin/);
    });
    await run("official View callServerTool uses production API adapter", async () => {
      await app.getByRole("button", { name: "Get Server Time", exact: true }).click();
      await expect(app.getByText("official-fixture-2", { exact: true })).toBeVisible();
      const calls = await page.evaluate(() => window.appsHostEvidence.calls);
      assert.equal(calls.length, 2);
      assert.equal(calls[1].path, "/api/playground/official-host%2Fservice/tools/get-time/call");
      assert.deepEqual(calls[1].body.arguments, {});
      assert.equal(calls[1].hasAbortSignal, true);
    });
    await run("official View logging reaches production Host event UI", async () => {
      await app.locator('input[type="text"]').fill("official-fixture-log-marker");
      await app.getByRole("button", { name: "Send Log", exact: true }).click();
      await expect(page.getByText(/· info · official-fixture-log-marker/)).toBeVisible();
    });
    await run("official View embedded download requires real Host confirmation", async () => {
      await app.getByRole("button", { name: "Embedded", exact: true }).click();
      await expect(page.getByRole("dialog")).toContainText("允许 MCP App 下载文件");
      const downloading = page.waitForEvent("download");
      await page.getByRole("button", { name: "允许下载", exact: true }).click();
      const download = await downloading;
      assert.equal(download.suggestedFilename(), "export.json");
      const path = join(outputDirectory, "official-view-export.json");
      await download.saveAs(path);
      assert.equal(JSON.parse(await readFile(path, "utf8")).time, "official-fixture-2");
    });
    await run("official View resource-link download uses production resource API", async () => {
      await app.getByRole("button", { name: "Link", exact: true }).click();
      await expect(page.getByRole("dialog")).toContainText("sample-report.txt");
      const downloading = page.waitForEvent("download");
      await page.getByRole("button", { name: "允许下载", exact: true }).click();
      const download = await downloading;
      assert.equal(download.suggestedFilename(), "sample-report.txt");
      const calls = await page.evaluate(() => window.appsHostEvidence.calls);
      assert.equal(calls.at(-1).path, "/api/playground/official-host%2Fservice/resources/read");
      assert.deepEqual(calls.at(-1).body, { uri: "resource:///sample-report.txt" });
    });
    await run("official View teardown is awaited and the production Host reopens", async () => {
      await page.getByRole("button", { name: "停止 App", exact: true }).click();
      await expect(page.locator("iframe")).toHaveCount(0);
      assert.ok(consoleMessages.some((message) => message.text.includes("App teardown complete")));
      await page.getByRole("button", { name: "启动 App", exact: true }).click();
      await expect(page.getByText("Host 已连接", { exact: true })).toBeVisible();
      await expect(page.frameLocator("iframe").getByText("official-fixture-3", { exact: true })).toBeVisible();
    });
    if (errors.length) throw new Error(`Uncaught browser page errors: ${errors.join("; ")}`);
  } catch (error) {
    failure = error;
    await page.screenshot({ path: join(outputDirectory, "project-host-failure.png"), fullPage: true }).catch(() => undefined);
  } finally {
    await writeFile(join(outputDirectory, "project-host-console.json"), JSON.stringify({ consoleMessages, pageErrors: errors }, null, 2) + "\n");
    await browser.close();
    await new Promise((accept, reject) => server.close((error) => error ? reject(error) : accept()));
  }
  const result = {
    kind: "official-fixture-project-host-integration",
    officialAssertions: false,
    hostConformanceCertification: false,
    target: "production McpAppFrame + connectAppBridge; only Manager API edge is a fixture",
    browser: chromium.name(),
    browserVersion: browser.version(),
    status: failure ? "failed" : "passed",
    cases,
    pageErrors: errors,
    error: failure ? String(failure) : undefined,
  };
  await writeFile(join(outputDirectory, "project-host-results.json"), JSON.stringify(result, null, 2) + "\n");
  if (failure) throw failure;
  return result;
}
