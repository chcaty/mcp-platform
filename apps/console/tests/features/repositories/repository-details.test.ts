// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { RepositoryView } from "../../../src/model";
import { RepositoriesSidebarSection } from "../../../src/app/navigation/repositories-sidebar-section";
import { HistoryPagination } from "../../../src/features/repositories/history-pagination";
import { McpWorkspace } from "../../../src/features/repositories/mcp-workspace";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });

it("hides unnecessary pagination but keeps a way back from an empty later page", async () => {
  const onPage = vi.fn();
  const render = async (page: number, count: number) => act(async () => root.render(React.createElement(HistoryPagination, {
    label: "构建历史", page, count, pageSize: 50, busy: false, onPage,
  })));
  await render(0, 3);
  expect(host.querySelector("nav")).toBeNull();
  await render(0, 50);
  expect(host.querySelectorAll("button")).toHaveLength(2);
  await render(1, 0);
  const buttons = host.querySelectorAll("button");
  expect(buttons[0]!.disabled).toBe(false);
  expect(buttons[1]!.disabled).toBe(true);
  await act(async () => buttons[0]!.click());
  expect(onPage).toHaveBeenLastCalledWith(0);
});

it("shows every configuration issue even when no valid service was scanned", async () => {
  const issues = Array.from({ length: 8 }, (_, index) => ({ subdir: `service-${index}`, message: `Invalid configuration ${index}` }));
  await act(async () => root.render(React.createElement(McpWorkspace, {
    repoMcps: [], builds: [], deployments: [], issues, onSelect: vi.fn(), onPublish: vi.fn(),
  })));
  expect(host.textContent).toContain("还没有扫描到 MCP");
  expect(host.querySelector("details")?.open).toBe(true);
  expect(host.querySelectorAll("li")).toHaveLength(8);
  expect(host.textContent).toContain("Invalid configuration 7");
});

it("makes repository status readable and lets search be cleared without navigating", async () => {
  const repos: RepositoryView[] = [{ spec: { id: "repo", url: "https://example.test/repo", ref: "main", auth: "https-token", enabled: false } }];
  const onSelect = vi.fn();
  const onQueryChange = vi.fn();
  await act(async () => root.render(React.createElement(RepositoriesSidebarSection, {
    repos, filteredRepos: repos, query: "repo", collapsed: false, onSelect,
    onQueryChange, onManage: vi.fn(), canManage: true,
  })));
  expect(host.querySelector('nav[aria-label="Git 仓库"]')?.textContent).toContain("已停用");
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="清除仓库搜索"]')!.click());
  expect(onQueryChange).toHaveBeenCalledExactlyOnceWith("");
  expect(onSelect).not.toHaveBeenCalled();
});
