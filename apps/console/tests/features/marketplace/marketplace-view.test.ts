// @vitest-environment jsdom
import React, { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError, type ApiClient } from "../../../src/api";
import type { MarketEntry, MarketplaceList, Skill } from "../../../src/model";
import { MarketplaceView } from "../../../src/features/marketplace";
import { defaultMarketplaceFilters, type MarketplaceFilters, type MarketService } from "../../../src/features/marketplace/model";
import { managementQueries } from "../../helpers/management-queries";
import { gitMode, marketEntry, marketList } from "./fixtures";

let host: HTMLDivElement;
let root: Root;
let changeFilters: (filters: MarketplaceFilters) => void;
let changeSelection: (id?: string) => void;
let currentFilters: MarketplaceFilters;
const openService = vi.fn();
const openRepository = vi.fn();
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
function Harness({ api, selectedId }: { api: ApiClient; selectedId?: string }) {
  const [filters, setFilters] = useState(defaultMarketplaceFilters);
  const [selection, setSelection] = useState(selectedId);
  const [kind, setKind] = useState<"mcp" | "skill">("mcp");
  const [skillId, setSkillId] = useState<string>();
  changeFilters = setFilters; changeSelection = setSelection; currentFilters = filters;
  return React.createElement(MarketplaceView, { api, platformMode: gitMode, filters, selectedId: selection, kind, skillId,
    onKindChange: setKind, onSelectSkill: setSkillId,
    onFiltersChange: setFilters, onSelect: setSelection, onOpenService: openService, onOpenRepository: openRepository });
}
async function render(api: ApiClient, selectedId?: string) {
  await act(async () => root.render(managementQueries(React.createElement(Harness, { api, selectedId }))));
}
async function click(text: string) {
  const button = [...host.querySelectorAll("button")].find((item) => item.textContent === text);
  expect(button).toBeDefined();
  await act(async () => button!.click());
}
async function choose(label: string, text: string) {
  const trigger = host.querySelector<HTMLButtonElement>(`[aria-label="${label}"]`);
  expect(trigger).toBeDefined();
  await act(async () => trigger!.click());
  const option = [...document.querySelectorAll('[role="option"]')].find((item) => item.textContent === text);
  expect(option).toBeDefined();
  await act(async () => (option as HTMLElement).click());
}

it("preserves Skill search and pagination when returning from a detail", async () => {
  const skill: Skill = { id: "review", source: "local", repoId: "local", path: "review", commit: "local-version", name: "review", description: "Review changes" };
  const api = vi.fn(async (path: string) => {
    if (path.startsWith("/api/skills?")) {
      const params = new URL(path, "https://manager.test").searchParams;
      return { items: [skill], total: 49, offset: Number(params.get("offset")), limit: 24, sources: ["local"] };
    }
    if (path === "/api/skills/review") return { skill, body: "# Review", files: [{ path: "SKILL.md", size: 20 }] };
    return marketList([]);
  });
  await render(api as ApiClient);
  await click("Skills");
  const input = host.querySelector<HTMLInputElement>('[aria-label="搜索 Skills"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "review");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await click("下一页");
  await click("查看详情");
  expect(host.textContent).toContain("来源资料");
  await click("返回 Skills");
  expect(host.querySelector<HTMLInputElement>('[aria-label="搜索 Skills"]')?.value).toBe("review");
  const calls = api.mock.calls.map(([path]) => path).filter((path) => path.startsWith("/api/skills?"));
  expect(new URL(calls.at(-1)!, "https://manager.test").searchParams.get("offset")).toBe("24");
  expect(host.textContent).toContain("清除筛选");
});
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}

it("uses server-side facets, search and pagination and keeps filters when returning from a detail", async () => {
  const entry = marketEntry();
  const api = vi.fn(async (path: string) => {
    if (!path.includes("?")) return entry;
    const params = new URL(path, "https://manager.test").searchParams;
    return marketList([entry], { total: 49, offset: Number(params.get("offset") ?? 0) });
  });
  await render(api as ApiClient);
  await click("下一页");
  expect(new URL(api.mock.calls.at(-1)![0], "https://manager.test").searchParams.get("offset")).toBe("24");
  await choose("筛选 MCP 来源", "Git 仓库");
  expect(currentFilters.page).toBe(0);
  await choose("筛选 MCP 分类", "财务");
  await act(async () => changeFilters({ ...currentFilters, query: "server search" }));
  const requested = new URL(api.mock.calls.at(-1)![0], "https://manager.test");
  expect(requested.searchParams.get("q")).toBe("server search");
  expect(requested.searchParams.get("category")).toBe("财务");
  expect(requested.searchParams.get("source")).toBe("repository");
  // The displayed item deliberately does not contain the query: the Manager owns filtering.
  expect(host.textContent).toContain("发票查询");
  await click("查看详情");
  expect(api.mock.calls.some(([path]) => path === `/api/marketplace/${encodeURIComponent(entry.id)}`)).toBe(true);
  await click("返回市场");
  expect(host.querySelector<HTMLInputElement>('[aria-label="搜索 MCP 市场"]')?.value).toBe("server search");
  expect(host.querySelector('[aria-label="筛选 MCP 分类"]')?.textContent).toContain("财务");
  expect(host.querySelector('[aria-label="筛选 MCP 来源"]')?.textContent).toContain("Git 仓库");
});

it("opens a single connected App directly but leaves multiple services for explicit detail selection", async () => {
  const service: MarketService = { id: "invoice-prod", observedState: "connected", capabilities: { known: true, tools: 2, apps: 1, playgroundTools: 0, resources: 1, prompts: 0 } };
  const entry = marketEntry({ services: [service] });
  let entries = [entry];
  const api = vi.fn(async () => marketList(entries));
  await render(api as ApiClient);
  await click("打开 App");
  expect(openService).toHaveBeenLastCalledWith("invoice-prod", "app");
  entries = [{ ...entry, services: [service, { ...service, id: "invoice-dev" }] }];
  await click("刷新目录");
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === "打开 App")).toBe(false);
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === "查看详情")).toBe(true);
});

it("ignores late responses from an earlier search", async () => {
  const old = deferred<MarketplaceList>();
  const latest = deferred<MarketplaceList>();
  const api = vi.fn(async (path: string) => {
    const q = new URL(path, "https://manager.test").searchParams.get("q");
    return q === "old" ? old.promise : q === "latest" ? latest.promise : marketList();
  });
  await render(api as ApiClient);
  await act(async () => changeFilters({ ...defaultMarketplaceFilters, query: "old" }));
  await act(async () => changeFilters({ ...defaultMarketplaceFilters, query: "latest" }));
  await act(async () => latest.resolve(marketList([marketEntry({ displayName: "Latest result" })])));
  expect(host.textContent).toContain("Latest result");
  await act(async () => old.resolve(marketList([marketEntry({ displayName: "Old result" })])));
  expect(host.textContent).toContain("Latest result");
  expect(host.textContent).not.toContain("Old result");
});

it("does not replace a newly selected source with an old detail response", async () => {
  const old = deferred<MarketEntry>();
  const next = marketEntry({ id: "external:invoice", origins: [{ type: "external" }], displayName: "External invoice" });
  const api = vi.fn(async (path: string) => path === `/api/marketplace/${encodeURIComponent(next.id)}` ? next : old.promise);
  await render(api as ApiClient, "repository:finance:invoice");
  await act(async () => changeSelection(next.id));
  expect(host.textContent).toContain("External invoice");
  await act(async () => old.resolve(marketEntry({ displayName: "Old source" })));
  expect(host.textContent).toContain("External invoice");
  expect(host.textContent).not.toContain("Old source");
});

it("retains a list during temporary refresh failure but hides it after access is denied", async () => {
  let status = 200;
  const api = vi.fn(async () => { if (status !== 200) throw new ApiError("Unavailable", status); return marketList(); });
  await render(api as ApiClient);
  status = 500; await click("刷新目录");
  expect(host.textContent).toContain("保留上次成功读取的数据");
  expect(host.textContent).toContain("发票查询");
  status = 403; await click("刷新目录");
  expect(host.textContent).not.toContain("发票查询");
  expect(host.textContent).toContain("HTTP 403");
});

it("offers a path back to the market after a source entry was removed", async () => {
  await render(vi.fn(async () => { throw new ApiError("Unknown MCP", 404); }) as ApiClient, "repository:gone:invoice");
  expect(host.textContent).toContain("该 MCP 目录条目已不存在");
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === "返回市场")).toBe(true);
});

it("keeps a cached detail during a temporary outage but removes its actions when the source is deleted", async () => {
  let status = 200;
  const entry = marketEntry();
  const api = vi.fn(async () => {
    if (status !== 200) throw new ApiError("Unavailable", status);
    return entry;
  });
  await render(api as ApiClient, entry.id);
  expect(host.textContent).toContain(entry.displayName);
  status = 503;
  await click("刷新资料");
  expect(host.textContent).toContain(entry.displayName);
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === "前往仓库部署")).toBe(true);
  status = 404;
  await click("刷新资料");
  expect(host.textContent).toContain("该 MCP 目录条目已不存在");
  expect(host.textContent).not.toContain(entry.displayName);
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === "前往仓库部署")).toBe(false);
});

it("keeps deployed instances accessible when their source checkout is gone", async () => {
  const entry = marketEntry({
    id: "deployment-0123456789abcdef0123456789abcdef",
    origins: [{ type: "deployment", repoId: "finance", mcpId: "invoice", deploymentId: "invoice-production" }],
    deploymentCount: 1,
    serviceIds: ["invoice-prod"],
    services: [{ id: "invoice-prod", observedState: "connected", capabilities: { known: true, tools: 3, apps: 0, playgroundTools: 3, resources: 0, prompts: 0 } }],
    instances: [{ id: "invoice-production", state: "healthy", commit: "installed-commit", imageDigest: "sha256:installed", serviceIds: ["invoice-prod"] }],
  });
  const detailPath = `/api/marketplace/${encodeURIComponent(entry.id)}`;
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (path !== detailPath || options?.method) throw new Error(`Unexpected market request: ${path}`);
    return entry;
  });
  await render(api as ApiClient, entry.id);
  expect(host.textContent).toContain("平台实例");
  expect(host.textContent).toContain("installed-commit");
  expect(host.textContent).toContain("sha256:installed");
  await click("使用工具");
  expect(openService).toHaveBeenLastCalledWith("invoice-prod", "tools");
  await click("查看源码仓库");
  expect(openRepository).toHaveBeenLastCalledWith("finance");
  expect(api.mock.calls.map(([path]) => path)).toEqual([detailPath]);
});
