// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError } from "../../../src/api";
import type { BuildJob, RepositoryView } from "../../../src/model";
import { RepositoriesView } from "../../../src/features/repositories";
import { managementQueries } from "../../helpers/management-queries";

const { api } = vi.hoisted(() => ({ api: vi.fn() }));
vi.mock("../../../src/api", async (original) => ({ ...await original<typeof import("../../../src/api")>(), useApi: () => api }));
let root: Root;
let host: HTMLDivElement;
const repo: RepositoryView = { spec: { id: "repo", url: "https://example.test/repo.git", auth: "https-token", ref: "main", enabled: true }, checkout: { repoId: "repo", ref: "main", syncedAt: "2026-10-28T00:00:00Z", issues: [], commit: "commit", mcps: [] } };
const render = async () => { await act(async () => root.render(managementQueries(React.createElement(RepositoriesView, { repos: [repo], repoId: "repo", onReposChanged: vi.fn(), onOpenSettings: vi.fn() })))); };
const click = async (element?: Element) => { expect(element).toBeTruthy(); await act(async () => { (element as HTMLElement).click(); }); };
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host); api.mockReset();
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

it("shows pending build history as loading rather than an empty successful result", async () => {
  let resolve!: (jobs: BuildJob[]) => void;
  const pending = new Promise<BuildJob[]>((done) => { resolve = done; });
  api.mockImplementation((path: string) => path.endsWith("/runtime") ? Promise.reject(new ApiError("Unknown route", 404)) : path.startsWith("/api/builds?") ? pending : Promise.resolve([]));
  await render();
  expect(host.textContent).toContain("正在读取版本与运行状态");
  await click([...host.querySelectorAll('[role="tab"]')].find((item) => item.textContent?.startsWith("构建")));
  expect(host.textContent).toContain("正在读取构建记录");
  expect(host.textContent).not.toContain("还没有构建任务");
  await act(async () => resolve([]));
  expect(host.textContent).toContain("还没有构建任务");
  expect(host.textContent).not.toContain("正在读取构建记录");
});

it("keeps a failed initial read distinct from empty history and offers a retry", async () => {
  let failing = true;
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/runtime")) throw new ApiError("Unknown route", 404);
    if (path.startsWith("/api/builds?") && failing) throw new ApiError("read unavailable", 500);
    return [];
  });
  await render();
  await click([...host.querySelectorAll('[role="tab"]')].find((item) => item.textContent?.startsWith("构建")));
  expect(host.textContent).toContain("构建记录暂不可用");
  expect(host.textContent).not.toContain("还没有构建任务");
  failing = false;
  await click([...host.querySelectorAll("button")].find((item) => item.textContent === "重新读取"));
  expect(host.textContent).toContain("还没有构建任务");
  expect(host.textContent).not.toContain("read unavailable");
});

it("shows a missing explicit repository without loading another repository's runtime", async () => {
  const choose = vi.fn();
  await act(async () => root.render(managementQueries(React.createElement(RepositoriesView, {
    repos: [repo], repoId: "removed", onReposChanged: vi.fn(), onOpenSettings: vi.fn(), onChooseRepository: choose,
  }))));
  expect(host.textContent).toContain("仓库不存在");
  expect(host.textContent).toContain("找不到仓库 removed");
  expect(api).not.toHaveBeenCalled();
  await click([...host.querySelectorAll("button")].find((item) => item.textContent === "选择其他仓库"));
  expect(choose).toHaveBeenCalledOnce();
});
