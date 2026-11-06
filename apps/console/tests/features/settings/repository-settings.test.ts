// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ApiClient, RepositoryView } from "../../../src/model";
import { RepositorySettings } from "../../../src/features/settings/repository-settings";
import { useRepositoryList } from "../../../src/features/repositories/use-repository-list";
import { managementQueries } from "../../helpers/management-queries";
import { ApiError } from "../../../src/api";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

it("distinguishes a failed repository read from an empty catalog and supports retry", async () => {
  let reject!: (reason: unknown) => void;
  const first = new Promise<never>((_yes, no) => { reject = no; });
  const api = vi.fn().mockImplementationOnce(() => first).mockResolvedValue([]);
  await act(async () => root.render(managementQueries(React.createElement(RepositorySettings, {
    api: api as ApiClient, repositoriesManaged: true,
  }))));
  expect(host.textContent).toContain("正在加载仓库");
  expect(host.textContent).not.toContain("配置文件中暂无仓库");
  await act(async () => reject(new Error("offline")));
  expect(host.textContent).toContain("仓库加载失败");
  expect(host.textContent).not.toContain("配置文件中暂无仓库");
  const retry = Array.from(host.querySelectorAll("button")).find((button) => button.textContent === "重试加载");
  await act(async () => retry!.click());
  expect(host.textContent).toContain("配置文件中暂无仓库");
  expect(host.textContent).not.toContain("仓库加载失败");
});

const noop = () => undefined;
function SidebarList({ api }: { api: ApiClient }) {
  const { repos } = useRepositoryList(api, true, false, noop);
  return React.createElement("output", null, JSON.stringify(repos.map((entry) => entry.spec)));
}
async function mountSettings(api: ApiClient, onRepositoryRemoved?: (id: string) => Promise<void>) {
  await act(async () => root.render(managementQueries(React.createElement(React.Fragment, null,
    React.createElement(SidebarList, { api }),
    React.createElement(RepositorySettings, { api, repositoriesManaged: false, onRepositoryRemoved }),
  ))));
}
async function click(label: string) {
  const button = [...document.querySelectorAll("button")].find((item) => item.textContent === label);
  expect(button, label).toBeDefined();
  await act(async () => button!.click());
}

async function fill(field: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(field, value);
    field.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

it("protects existing repository configurations and SSH keys during new registration", async () => {
  const record = (id: string) => ({ spec: { id, url: "https://example.test/old", auth: "ssh-key", enabled: true, ref: "main" } });
  const repos = [record("known")];
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/repositories") return [...repos];
    if (path === "/api/settings/ssh-public-key") return { publicKey: "platform key" };
    if (options?.method === "PUT") {
      if (path.endsWith("/racing")) { repos.push(record("racing")); throw new ApiError("exists", 412); }
      repos.push(record("new-repo")); return {};
    }
    throw new Error(`unexpected request ${path}`);
  });
  await mountSettings(api as ApiClient);
  await click("新增仓库");
  const id = document.querySelector<HTMLInputElement>('input[placeholder="my-mcps"]')!;
  await fill(id, "known");
  expect(document.body.textContent).toContain("仓库 ID known 已被占用");
  expect(document.body.textContent).not.toContain("生成密钥对");
  expect(api.mock.calls.some(([path]) => path.endsWith("/known/ssh-key"))).toBe(false);
  await fill(id, "racing");
  await fill(document.querySelector<HTMLInputElement>('input[placeholder^="git@"]')!, "https://example.test/new");
  await click("注册仓库");
  expect(document.body.textContent).toContain("仓库 ID racing 已被占用");
  await fill(id, "new-repo");
  await click("注册仓库");
  const writes = api.mock.calls.filter(([, options]) => options?.method === "PUT");
  expect(writes.map(([path]) => path)).toEqual(["/api/repositories/racing", "/api/repositories/new-repo"]);
  for (const [, options] of writes) {
    expect(new Headers(options?.headers).get("if-none-match")).toBe("*");
    expect(JSON.parse(String(options?.body)).url).toBe("https://example.test/new");
  }
  expect(host.querySelector("output")?.textContent).toContain("new-repo");
});

it("notifies explicit repository removal and refreshes settings and sidebar with one GET", async () => {
  let entries: RepositoryView[] = [{ spec: { id: "repo", url: "https://example.test/repo", ref: "main", auth: "https-token", enabled: true } }];
  const order: string[] = [];
  const api = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "DELETE") { entries = []; return { ok: true }; }
    order.push("list");
    return entries;
  });
  const removed = vi.fn(async (id: string) => { order.push(`removed:${id}`); });
  await mountSettings(api as ApiClient, removed);
  expect(host.querySelector("output")?.textContent).toContain("repo");
  await click("删除");
  await click("删除仓库");
  expect(removed).toHaveBeenCalledExactlyOnceWith("repo");
  expect(order).toEqual(["list", "removed:repo", "list"]);
  expect(host.querySelector("output")?.textContent).toBe("[]");
  expect(host.textContent).toContain("还没有注册的仓库");
});

it("preserves separators while typing MCP IDs, then refreshes the shared list once after save and sync", async () => {
  let spec: RepositoryView["spec"] = { id: "repo", url: "https://example.test/r", ref: "main", auth: "https-token", enabled: true };
  const api = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "PUT") { spec = JSON.parse(String(options.body)); return {}; }
    if (options?.method === "POST") { spec = { ...spec, displayName: "updated" }; return {}; }
    return [{ spec }];
  });
  await mountSettings(api as ApiClient);
  await click("编辑");
  const field = document.querySelector<HTMLInputElement>('input[placeholder="例如：weather-mcp, order-mcp"]')!;
  for (const part of ["alpha", ",", " beta", " alpha"]) {
    const next = field.value + part;
    await fill(field, next);
    expect(field.value).toBe(next);
  }
  await click("保存更新");
  expect(spec.mcpSelection?.mcpIds).toEqual(["alpha", "beta"]);
  expect(host.querySelector("output")?.textContent).toContain('"mcpIds":["alpha","beta"]');
  await click("同步");
  expect(host.querySelector("output")?.textContent).toContain('"displayName":"updated"');
  expect(api.mock.calls.map(([, options]) => options?.method ?? "GET")).toEqual(["GET", "PUT", "GET", "POST", "GET"]);
  expect(new Headers(api.mock.calls[1]![1]?.headers).has("if-none-match")).toBe(false);
});
