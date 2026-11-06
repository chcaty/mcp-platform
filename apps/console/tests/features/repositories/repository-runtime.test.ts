// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError } from "../../../src/api";
import type { BuildJob, RepositoryRuntime, RepositoryView } from "../../../src/model";
import { RepositoriesView } from "../../../src/features/repositories";
import { managementQueries } from "../../helpers/management-queries";

const { api } = vi.hoisted(() => ({ api: vi.fn() }));
vi.mock("../../../src/api", async (original) => ({ ...await original<typeof import("../../../src/api")>(), useApi: () => api }));
let root: Root;
let host: HTMLDivElement;
const build: BuildJob = { id: "quiet-build", repoId: "repo", mcpId: "quiet", ref: "main", commit: "old-commit", sourceRevision: "source", imageRepository: "quiet", tag: "v1", phase: "done", createdAt: "2020-01-01T00:00:00Z" };
const repo: RepositoryView = { spec: { id: "repo", url: "https://example.test/repo.git", auth: "https-token", ref: "main", enabled: true }, checkout: { repoId: "repo", ref: "main", syncedAt: "2026-10-10T00:00:00Z", issues: [], commit: "commit", mcps: [{ repoId: "repo", id: "quiet", displayName: "Quiet service", subdir: "quiet", commit: "commit", sourceRevision: "source", manifestPath: "mcp.yaml", dockerfilePresent: true, build: {}, runtime: { port: 3000, replicas: 1 }, imageRepository: "quiet" }] } };
const overview: RepositoryRuntime = { repoId: "repo", sourceCommit: "commit", buildCount: 71, deploymentCount: 101, hasActiveJobs: false, summary: { currentBuilds: 1, currentDeployments: 1, outdatedDeployments: 0, unknownDeployments: 0 }, services: [{ mcpId: "quiet", buildSourceState: "current", deploymentSourceState: "current", latestBuild: build, currentBuild: build, deployedBuild: build, deployment: { id: "quiet", repoId: "repo", mcpId: "quiet", state: "healthy", image: "quiet:v1", driver: "docker" } }] };
const render = async () => { await act(async () => { root.render(managementQueries(React.createElement(RepositoriesView, { repos: [repo], repoId: "repo", onReposChanged: vi.fn(), onOpenSettings: vi.fn() }))); }); };
const click = async (element?: Element) => { expect(element).toBeTruthy(); await act(async () => { (element as HTMLElement).click(); }); };
const tab = (label: string) => [...host.querySelectorAll('[role="tab"]')].find((item) => item.textContent?.startsWith(label));

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host); api.mockReset();
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

it("uses complete server state when a quiet service is outside the latest history windows", async () => {
  api.mockImplementation(async (path: string) => path.endsWith("/runtime") ? overview : []);
  await render();
  expect(host.querySelector("article")?.textContent).toContain("当前源码已构建");
  expect(host.querySelector("article")?.textContent).toContain("运行中");
  expect(tab("构建")?.textContent).toBe("构建71");
  expect(tab("部署")?.textContent).toBe("部署101");
  expect(host.textContent).not.toContain("概览基于最近");
  expect(host.textContent).not.toContain("概览由 Manager");
  expect(api.mock.calls.some(([path]) => path === "/api/repositories/repo/runtime")).toBe(true);
});

it("retains summary totals and quiet service state while browsing older pages", async () => {
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/runtime")) return overview;
    if (path.startsWith("/api/builds?")) return path.includes("offset=50") ? [{ ...build, id: "history", mcpId: "older-service" }] : Array.from({ length: 50 }, (_, index) => ({ ...build, id: `busy-${index}`, mcpId: "busy-service" }));
    return [];
  });
  await render(); await click(tab("构建"));
  await click([...host.querySelectorAll('[aria-label="构建历史分页"] button')].find((item) => item.textContent === "下一页"));
  expect(api.mock.calls.filter(([path]) => String(path).endsWith("/runtime"))).toHaveLength(1);
  expect(host.textContent).toContain("older-service");
  expect(tab("构建")?.textContent).toBe("构建71");
  await click(tab("服务"));
  expect(host.querySelector("article")?.textContent).toContain("当前源码已构建");
});

it("surfaces authorization failures from the summary instead of silently falling back", async () => {
  api.mockImplementation(async (path: string) => { if (path.endsWith("/runtime")) throw new ApiError("Scope denied", 403); return []; });
  await render();
  expect(host.textContent).toContain("Scope denied");
  expect(host.textContent).toContain("HTTP 403");
});

it.each(["Unknown route", "Not found"])("keeps old Manager history read-only after a missing runtime route (%s)", async (message) => {
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/runtime")) throw new ApiError(message, 404);
    return path.startsWith("/api/builds?") ? [{ ...build, actions: { deploy: { allowed: true }, retry: { allowed: false } } }] : [];
  });
  await render();
  expect(host.textContent).toContain("升级 Manager");
  expect(tab("构建")?.textContent).toBe("构建—");
  expect(host.querySelector("article")?.textContent).toContain("构建状态待确认");
  expect(host.querySelector("article")?.textContent).not.toContain("构建与部署");
  await click(tab("构建"));
  const labels = [...host.querySelectorAll("button")].map((item) => item.textContent);
  expect(labels).toContain("查看日志");
  expect(labels).not.toContain("部署");
});

it("keeps source verdicts scoped to their deployment even when other instances share a tag or digest", async () => {
  const selected = { ...overview.services[0]!.deployment!, digest: "sha256:current", manifestCommit: "selected-config" };
  const service = { ...overview.services[0]!, deployment: selected, deploymentSourceState: "outdated" as const };
  const historical = { ...selected, id: "other-instance", digest: "sha256:older", manifestCommit: "old-config" };
  const sameImage = { ...selected, id: "same-artifact", manifestCommit: "new-manifest" };
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/runtime")) return { ...overview, services: [service] };
    return path.startsWith("/api/deployments?") ? [selected, historical, sameImage] : [];
  });
  await render(); await click(tab("部署"));
  function row(id: string) {
    return [...host.querySelectorAll("section[data-state]")].find((item) => item.querySelector("h2")?.textContent === id)?.textContent;
  }
  expect(row("quiet")).toContain("源码有更新");
  expect(row("same-artifact")).toContain("版本来源未知");
  expect(row("same-artifact")).toContain("配置 commit new-manifest");
  expect(row("same-artifact")).not.toContain("old-commit");
  expect(row("other-instance")).toContain("版本来源未知");
  expect(row("other-instance")).toContain("配置 commit old-config");
});

it.each([["commit", "current-tag"], ["different-checkout", ""]])("prefills the Manager-selected tag only for the matching checkout (%s)", async (sourceCommit, expectedTag) => {
  const latest = { ...build, tag: "old-tag" };
  const current = { ...build, id: "chosen", tag: "current-tag" };
  const service = { ...overview.services[0]!, latestBuild: latest, currentBuild: current };
  api.mockImplementation(async (path: string) => path.endsWith("/runtime") ? { ...overview, sourceCommit, services: [service] } : []);
  await render(); await click(host.querySelector("article button") ?? undefined);
  const tag = document.querySelector<HTMLInputElement>('[role="dialog"] input[placeholder="填写构建列表中的 Tag"]');
  expect(tag?.value).toBe(expectedTag);
});
