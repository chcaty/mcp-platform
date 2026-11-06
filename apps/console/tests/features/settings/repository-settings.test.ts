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
function findButton(label: string, within: ParentNode = document) {
  return [...within.querySelectorAll("button")].find((item) => item.textContent === label);
}
async function click(label: string, within?: ParentNode) {
  const button = findButton(label, within);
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
  const record = (id: string): RepositoryView => ({ spec: { id, url: "https://example.test/old", auth: "ssh-key", enabled: true, ref: "main" } });
  const repos = [record("known")];
  let finishRefresh!: (entries: typeof repos) => void;
  const pendingRefresh = new Promise<typeof repos>((resolve) => { finishRefresh = resolve; });
  let lists = 0;
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/repositories") return ++lists === 2 ? pendingRefresh : [...repos];
    if (path === "/api/settings/ssh-public-key") return { publicKey: "platform key" };
    if (options?.method === "PUT") {
      if (path.endsWith("/racing")) { repos.push(record("racing")); throw new ApiError("exists", 412); }
      const registered: RepositoryView = { spec: JSON.parse(String(options.body)) };
      repos.push(registered);
      return registered;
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
  expect(lists).toBe(2);
  expect(findButton("注册仓库")?.disabled).toBe(true);
  expect(findButton("生成密钥对")?.disabled ?? true).toBe(true);
  await act(async () => { id.form!.requestSubmit(); });
  expect(api.mock.calls.filter(([, options]) => options?.method === "PUT")).toHaveLength(1);
  expect(api.mock.calls.some(([path]) => path.endsWith("/racing/ssh-key"))).toBe(false);
  await fill(id, "new-repo");
  expect(document.body.textContent).not.toContain("仓库 ID racing 已被占用");
  await act(async () => finishRefresh([...repos]));
  await click("注册仓库");
  const writes = api.mock.calls.filter(([, options]) => options?.method === "PUT");
  expect(writes.map(([path]) => path)).toEqual(["/api/repositories/racing", "/api/repositories/new-repo"]);
  for (const [, options] of writes) {
    expect(new Headers(options?.headers).get("if-none-match")).toBe("*");
    expect(JSON.parse(String(options?.body)).url).toBe("https://example.test/new");
  }
  expect(host.querySelector("output")?.textContent).toContain("new-repo");
});

it("clears an editor write error when registration is canceled", async () => {
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/repositories") return [];
    if (path === "/api/settings/ssh-public-key") return { publicKey: "platform key" };
    if (options?.method === "PUT") throw new ApiError("write failed", 400);
    throw new Error(`unexpected request ${path}`);
  });
  await mountSettings(api as ApiClient);
  await click("新增仓库");
  const id = document.querySelector<HTMLInputElement>('input[placeholder="my-mcps"]')!;
  await fill(id, "repo");
  await fill(document.querySelector<HTMLInputElement>('input[placeholder^="git@"]')!, "https://example.test/new");
  await act(async () => { id.form!.requestSubmit(); });
  expect(document.body.textContent).toContain("write failed");
  await click("取消");
  expect(host.textContent).not.toContain("write failed");
  expect(host.textContent).toContain("还没有注册的仓库");
});

it("shows a failed checkout on its declared repository and clears it after a successful retry", async () => {
  const repo: RepositoryView = {
    spec: { id: "enabled", ref: "main", url: "https://example.test/enabled", auth: "https-token", enabled: true },
    checkout: { repoId: "enabled", ref: "main", commit: "abc123", syncedAt: "2026-11-01T00:00:00Z", mcps: [], issues: [] },
  };
  const disabled = { spec: { ...repo.spec, id: "disabled", enabled: false } };
  const failure = "Git authentication failed";
  let syncs = 0;
  let view = repo;
  let failRefresh = false;
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/repositories") {
      if (failRefresh) throw new ApiError("catalog temporarily unavailable", 503);
      return [view, disabled];
    }
    if (options?.method === "POST" && path === "/api/repositories/enabled/sync") {
      syncs++;
      view = syncs === 1 ? { ...repo, checkout: { ...repo.checkout!, error: failure } } : repo;
      failRefresh = syncs === 2;
      return view;
    }
    throw new Error(`unexpected request ${path}`);
  });
  await act(async () => root.render(managementQueries(React.createElement(RepositorySettings, {
    api: api as ApiClient, repositoriesManaged: true,
  }))));
  const row = (id: string) => [...host.querySelectorAll("article")].find((article) => article.querySelector("h2")?.textContent === id)!;
  expect(findButton("新增仓库")).toBeUndefined();
  expect(findButton("编辑")).toBeUndefined();
  expect(findButton("删除")).toBeUndefined();
  expect(findButton("同步", row("disabled"))?.disabled).toBe(true);
  await click("同步", row("enabled"));
  expect(row("enabled").textContent).toContain(failure);
  expect(row("disabled").textContent).not.toContain(failure);
  await click("同步", row("enabled"));
  expect(syncs).toBe(2);
  expect(row("enabled").textContent).not.toContain(failure);
  expect(host.textContent).toContain("catalog temporarily unavailable");
  failRefresh = false;
  await click("刷新");
  expect(host.textContent).not.toContain("catalog temporarily unavailable");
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
    if (options?.method === "PUT") { spec = JSON.parse(String(options.body)); return { spec }; }
    if (options?.method === "POST") { spec = { ...spec, displayName: "updated" }; return { spec }; }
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

it("keeps existing directory names intact when editing the Git ref", async () => {
  const mcpIds = ["Accounts Payable", "a,b", "财务.MCP"];
  let spec: RepositoryView["spec"] = {
    id: "repo", url: "https://example.test/r", ref: "main", auth: "https-token", enabled: true,
    mcpSelection: { mcpIds }, username: "bot", secretRef: "env:BOT_TOKEN",
  };
  const api = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "PUT") {
      spec = JSON.parse(String(options.body));
      return { spec };
    }
    return [{ spec }];
  });
  await mountSettings(api as ApiClient);
  await click("编辑");
  const ref = document.querySelector<HTMLInputElement>('input[placeholder="main"]')!;
  await fill(ref, "v2");
  await act(async () => { ref.form!.requestSubmit(); });
  expect(spec.ref).toBe("v2");
  expect(spec.mcpSelection?.mcpIds).toEqual(mcpIds);
  expect(spec.username).toBe("bot");
  expect(spec.secretRef).toBe("env:BOT_TOKEN");
});

it("keeps invalid directory arrays in the editor and accepts literal bracketed names", async () => {
  let spec: RepositoryView["spec"] = { id: "repo", url: "https://example.test/r", ref: "main", auth: "https-token", enabled: true };
  const write = vi.fn();
  const api = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "PUT") {
      spec = JSON.parse(String(options.body));
      write(spec);
      return { spec };
    }
    return [{ spec }];
  });
  await mountSettings(api as ApiClient);
  await click("编辑");
  const field = document.querySelector<HTMLInputElement>('input[placeholder="例如：weather-mcp, order-mcp"]')!;
  for (const value of ['["Orders, East"', '[1, 2]']) {
    await fill(field, value);
    await click("保存更新");
    expect(document.body.textContent).toContain("请用字符串数组填写检出目录");
    expect(field.value).toBe(value);
    expect(write).not.toHaveBeenCalled();
  }
  await fill(field, "[internal], public");
  await click("保存更新");
  expect(spec.mcpSelection?.mcpIds).toEqual(["[internal]", "public"]);
});

it("drops HTTPS-only credentials when an existing repository switches to SSH", async () => {
  let spec: RepositoryView["spec"] = {
    id: "repo", url: "https://example.test/r", ref: "main", enabled: true,
    auth: "https-token", username: "bot", secretRef: "env:BOT_TOKEN",
  };
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/repositories") return [{ spec }];
    if (path === "/api/repositories/repo/ssh-key") throw new ApiError("no dedicated key", 404);
    if (path === "/api/settings/ssh-public-key") return { publicKey: "platform key" };
    if (options?.method === "PUT") {
      spec = JSON.parse(String(options.body));
      return { spec };
    }
    throw new Error(`unexpected request ${path}`);
  });
  await mountSettings(api as ApiClient);
  await click("编辑");
  const method = document.querySelector<HTMLButtonElement>('[aria-label="仓库认证方式"]')!;
  await act(async () => method.click());
  const ssh = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find((option) => option.textContent === "SSH Key");
  await act(async () => ssh!.click());
  await fill(document.querySelector<HTMLInputElement>('input[placeholder^="git@"]')!, "git@example.test:org/r.git");
  await click("保存更新");
  expect(spec.auth).toBe("ssh-key");
  expect(spec).not.toHaveProperty("username");
  expect(spec).not.toHaveProperty("secretRef");
});
