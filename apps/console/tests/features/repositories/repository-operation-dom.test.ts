// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../../src/api";
import type { ApiClient, BuildJob, Deployment, RepositoryRuntime, RepositoryView } from "../../../src/model";
import { RepositoriesView } from "../../../src/features/repositories";
import { BuildsPanel } from "../../../src/features/repositories/builds/builds-panel";
import { DeploymentsPanel } from "../../../src/features/repositories/deployments/deployments-panel";
import { HistoryPagination } from "../../../src/features/repositories/history-pagination";
import { createDeploymentWatch } from "../../../src/features/repositories/deployment-watch";
import { LOG_BYTE_BUDGET, LOG_WINDOW_LINES, type LogSlice } from "../../../src/features/repositories/log-tailing";
import { TaskDialog, type WatchTask } from "../../../src/features/repositories/task-dialog";
import { managementQueries } from "../../helpers/management-queries";

const { apiMock, runtimeMock } = vi.hoisted(() => ({ apiMock: vi.fn(), runtimeMock: vi.fn() }));
vi.mock("../../../src/api", async (original) => {
  const actual = await original<typeof import("../../../src/api")>();
  const api = (path: string, options?: RequestInit) => {
    const match = /^\/api\/repositories\/([^/]+)\/runtime$/.exec(path);
    return match ? runtimeMock(match[1]!) : apiMock(path, options);
  };
  return { ...actual, useApi: () => api };
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}
const replayActions = { retry: { allowed: true }, rollback: { allowed: true }, remove: { allowed: true } };
const deployment = (state: Deployment["state"] = "healthy", overrides: Partial<Deployment> = {}): Deployment => ({
  id: "weather", repoId: "repo", mcpId: "weather", image: "weather:new", driver: "docker", state,
  updatedAt: "2026-10-10T11:00:00Z", ...overrides,
});
const emptyLog = { lines: [], hasMore: false, cursor: { generation: "g1", byteOffset: 0, lineOffset: 0 } };
let root: Root;
let host: HTMLDivElement;
const body = () => document.body.textContent ?? "";
async function render(element: React.ReactNode) { await act(async () => { root.render(managementQueries(element)); }); }
async function click(button: Element | undefined | null) {
  expect(button).toBeTruthy();
  await act(async () => { (button as HTMLElement).click(); });
}
async function advance(ms: number) { await act(async () => { await vi.advanceTimersByTimeAsync(ms); }); }
function taskElement(task: WatchTask, onClose: () => void = () => root.render(null)) {
  return React.createElement(TaskDialog, { task, api: apiMock as ApiClient, onClose });
}

beforeEach(() => {
  vi.useFakeTimers();
  apiMock.mockReset();
  runtimeMock.mockReset().mockImplementation((repoId: string) => Promise.resolve(runtimeOverview(repoId)));
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("deployment operation lifecycle in the real DOM", () => {
  it.each(["healthy", "error"] as const)("does not claim previous %s during a delayed POST", async (previousState) => {
    const post = deferred<Deployment>();
    apiMock.mockImplementation(async (path: string) => path.includes("/log?") ? emptyLog : deployment(previousState, { image: "weather:old", error: "old failure" }));
    await render(taskElement(createDeploymentWatch("weather", "部署 weather", post.promise)));
    await advance(3_600);
    expect(body()).toContain("部署请求处理中");
    expect(body()).not.toContain("本次部署已完成");
    expect(body()).not.toContain("old failure");
    expect(apiMock.mock.calls.some(([path]) => String(path).includes("/log?"))).toBe(false);
    await act(async () => post.resolve(deployment()));
    expect(body()).toContain("本次部署已完成");
    const reads = apiMock.mock.calls.length;
    await advance(5_000);
    expect(apiMock).toHaveBeenCalledTimes(reads);
  });

  it("uses the POST result even when a pre-acceptance GET arrives late", async () => {
    const post = deferred<Deployment>();
    const oldGet = deferred<Deployment>();
    let getSignal: AbortSignal | undefined;
    apiMock.mockImplementation((path: string, options: RequestInit) => {
      if (path.includes("/log?")) return Promise.resolve(emptyLog);
      getSignal = options.signal as AbortSignal;
      return oldGet.promise;
    });
    await render(taskElement(createDeploymentWatch("weather", "部署 weather", post.promise)));
    await act(async () => post.resolve(deployment()));
    expect(getSignal?.aborted).toBe(true);
    await act(async () => oldGet.resolve(deployment("error", { error: "stale GET", image: "weather:old" })));
    expect(body()).toContain("本次部署已完成");
    expect(body()).not.toContain("stale GET");
  });

  it("restarts repeated deployments and rollbacks of the same entity without reusing success", async () => {
    apiMock.mockImplementation(async (path: string) => path.includes("/log?") ? emptyLog : deployment());
    const first = createDeploymentWatch("weather", "部署 weather", Promise.resolve(deployment()));
    await render(taskElement(first));
    expect(body()).toContain("本次部署已完成");
    const secondPost = deferred<Deployment>();
    const second = createDeploymentWatch("weather", "回滚 weather", secondPost.promise);
    expect(second.operation.id).not.toBe(first.operation.id);
    await render(taskElement(second));
    expect(body()).toContain("回滚 weather");
    expect(body()).not.toContain("本次部署已完成");
    await act(async () => secondPost.resolve(deployment("error", { error: "rollback failed" })));
    expect(body()).toContain("执行失败，请查看日志与错误详情。");
    expect(body()).toContain("rollback failed");
  });

  it("uses the accepted version as the floor if a nonterminal POST result needs more polling", async () => {
    let fresh = false;
    apiMock.mockImplementation(async (path: string) => path.includes("/log?") ? emptyLog : fresh
      ? deployment("healthy", { updatedAt: "2026-10-10T11:00:01Z" })
      : deployment("healthy", { updatedAt: "2026-10-10T10:00:00Z" }));
    await render(taskElement(createDeploymentWatch("weather", "部署 weather", Promise.resolve(deployment("starting")))));
    await advance(1_200);
    expect(body()).not.toContain("本次部署已完成");
    expect(body()).toContain("等待本次部署状态");
    fresh = true;
    await advance(1_200);
    expect(body()).toContain("本次部署已完成");
  });

  it("does not reopen after close; reopening follows the same accepted result", async () => {
    const post = deferred<Deployment>();
    apiMock.mockImplementation(async (path: string) => path.includes("/log?") ? emptyLog : deployment());
    const task = createDeploymentWatch("weather", "部署 weather", post.promise);
    await render(taskElement(task));
    await click(document.querySelector('[aria-label="关闭任务日志"]'));
    await act(async () => post.resolve(deployment()));
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    await render(taskElement(task));
    expect(body()).toContain("本次部署已完成");
  });

  it.each([403, 500])("shows HTTP %i GET failures rather than a missing-record status", async (status) => {
    const post = deferred<Deployment>();
    apiMock.mockRejectedValue(new ApiError("read failed", status, "read_error", "request-123"));
    await render(taskElement(createDeploymentWatch("weather", "部署 weather", post.promise)));
    expect(body()).toContain(`HTTP ${status}`);
    expect(body()).toContain("read_error");
    expect(body()).toContain("request-123");
    expect(body()).not.toContain("部署请求处理中");
  });

  it.each([403, 500])("shows rejected HTTP %i POST as this operation's failure", async (status) => {
    const post = deferred<Deployment>();
    apiMock.mockResolvedValue(deployment());
    await render(taskElement(createDeploymentWatch("weather", "部署 weather", post.promise)));
    await act(async () => post.reject(new ApiError("deploy denied", status, "deploy_error", "post-123")));
    expect(body()).toContain("执行失败，请查看日志与错误详情。");
    expect(body()).toContain(`HTTP ${status}`);
    expect(body()).toContain("post-123");
  });

  it("treats only a pre-acceptance 404 as not started and never overlaps slow polls", async () => {
    const post = deferred<Deployment>();
    const get = deferred<Deployment>();
    apiMock.mockReturnValueOnce(get.promise).mockRejectedValue(new ApiError("missing", 404));
    await render(taskElement(createDeploymentWatch("weather", "部署 weather", post.promise)));
    await advance(12_000);
    expect(apiMock).toHaveBeenCalledTimes(1);
    await act(async () => get.resolve(deployment()));
    await advance(1_199);
    expect(apiMock).toHaveBeenCalledTimes(1);
    await advance(1);
    expect(apiMock).toHaveBeenCalledTimes(2);
    expect(body()).toContain("部署请求处理中");
    expect(body()).not.toContain("HTTP 404");
  });
});

const runtimeElement = () => React.createElement(DeploymentsPanel, {
  deployments: [deployment("healthy", { id: "A" }), deployment("healthy", { id: "B" })],
  busy: false, act: () => undefined,
});
function openRuntime(index: number) { return click([...document.querySelectorAll("button")].filter((item) => item.textContent?.includes("运行日志"))[index]); }

describe("runtime log selection and sequential polling in the real DOM", () => {
  it.each(["resolve", "reject"] as const)("ignores late A %s after selecting B, including busy/error state", async (settle) => {
    const a = deferred<{ lines: string[] }>();
    const b = deferred<{ lines: string[] }>();
    let aSignal: AbortSignal | undefined;
    apiMock.mockImplementation((path: string, options: RequestInit) => {
      if (path.includes("/A/")) { aSignal = options.signal as AbortSignal; return a.promise; }
      return b.promise;
    });
    await render(runtimeElement());
    await openRuntime(0);
    await click(document.querySelector('[aria-label="关闭运行时日志"]'));
    await openRuntime(1);
    expect(aSignal?.aborted).toBe(true);
    await act(async () => { if (settle === "resolve") a.resolve({ lines: ["A stale logs"] }); else a.reject(new Error("A stale error")); });
    expect(body()).toContain("读取中…");
    expect(body()).not.toContain("A stale");
    await act(async () => b.resolve({ lines: ["B current logs"] }));
    expect(document.querySelector('[role="dialog"] h2')?.textContent).toBe("B");
    expect(document.querySelector('[data-testid="log-dialog-pane"]')?.textContent).toBe("B current logs");
    expect(body()).not.toContain("A stale");
  });

  it("waits three seconds after completion before polling again", async () => {
    const first = deferred<{ lines: string[] }>();
    apiMock.mockReturnValueOnce(first.promise).mockResolvedValue({ lines: ["next"] });
    await render(runtimeElement());
    await openRuntime(0);
    await advance(15_000);
    expect(apiMock).toHaveBeenCalledTimes(1);
    expect([...document.querySelectorAll("button")].find((item) => item.textContent === "刷新")?.disabled).toBe(true);
    await act(async () => first.resolve({ lines: ["first"] }));
    await advance(2_999);
    expect(apiMock).toHaveBeenCalledTimes(1);
    await advance(1);
    expect(apiMock).toHaveBeenCalledTimes(2);
  });

  it("bounds oversized runtime tails before rendering", async () => {
    apiMock.mockResolvedValue({ lines: Array.from({ length: 5_000 }, () => "x".repeat(300)) });
    await render(runtimeElement());
    await openRuntime(0);
    const text = document.querySelector('[data-testid="log-dialog-pane"]')?.textContent ?? "";
    expect(text.split("\n").length).toBeLessThanOrEqual(LOG_WINDOW_LINES);
    expect(new TextEncoder().encode(text).length).toBeLessThanOrEqual(LOG_BYTE_BUDGET);
  });
});

it("keeps terminal build draining bounded turns and only retains a bounded DOM window", async () => {
  const job: BuildJob = { id: "b1", repoId: "repo", mcpId: "weather", ref: "main", imageRepository: "weather", tag: "1", phase: "done", createdAt: "2026-10-10T11:00:00Z" };
  const readLog = vi.fn(async (_id: string, offset: number): Promise<LogSlice> => ({
    lines: Array.from({ length: Math.min(300, 3_000 - offset) }, (_, index) => `line-${offset + index}`), total: 3_000,
  }));
  await render(React.createElement(BuildsPanel, { jobs: [job], busy: false, onDeploy: () => undefined, readLog }));
  await click([...document.querySelectorAll("button")].find((item) => item.textContent?.includes("查看日志")));
  expect(readLog).toHaveBeenCalledTimes(4);
  await advance(1_200);
  expect(readLog).toHaveBeenCalledTimes(8);
  await advance(1_200);
  expect(readLog).toHaveBeenCalledTimes(10);
  const pane = document.querySelector('[data-testid="log-dialog-pane"]')?.textContent ?? "";
  expect(pane.split("\n")).toHaveLength(2_000);
  expect(pane).toContain("line-2999");
  expect(pane).not.toContain("line-999\n");
  await advance(12_000);
  expect(readLog).toHaveBeenCalledTimes(10);
});


const repository = (id = "repo"): RepositoryView => ({
  spec: { id, url: "https://example.com/repo", auth: "https-token", ref: "main", enabled: true },
  checkout: { repoId: id, ref: "main", commit: "commit", syncedAt: "2026-10-10T11:00:00Z", issues: [], mcps: [{
    repoId: id, id: "weather", displayName: "Weather Service", commit: "commit", subdir: "weather", manifestPath: "mcp.yaml", dockerfilePresent: true,
    build: {}, runtime: { port: 3000, replicas: 1 }, imageRepository: "weather",
  }] },
});
const historyBuild = (id: string, mcpId = "weather", repoId = "repo"): BuildJob => ({
  id, repoId, mcpId, ref: "main", commit: "commit", phase: "done", imageRepository: "weather", tag: "new", createdAt: "2026-10-10T11:00:00Z",
});
function runtimeOverview(repoId: string): RepositoryRuntime {
  const job = historyBuild("current", "weather", repoId);
  return { repoId, sourceCommit: "commit", buildCount: 51, deploymentCount: 1, hasActiveJobs: false,
    summary: { currentBuilds: 1, currentDeployments: 1, outdatedDeployments: 0, unknownDeployments: 0 },
    services: [{ mcpId: "weather", buildSourceState: "current", currentBuild: job, latestBuild: job,
      deploymentSourceState: "current", deployedBuild: job, deployment: deployment("healthy", { repoId }) }] };
}
const repositoryElement = (repoId = "repo") => React.createElement(RepositoriesView, {
  repos: [repository("repo"), repository("other")], repoId, onReposChanged: async () => undefined, onOpenSettings: () => undefined,
});
const tab = (name: string) => [...document.querySelectorAll('[role="tab"]')].find((item) => item.textContent?.startsWith(name));

describe("bounded repository history in the real DOM", () => {
  it("scopes and pages history while retaining newest service detail", async () => {
    const newest = Array.from({ length: 50 }, (_, index) => historyBuild(`b${index}`, index === 0 ? "weather" : `other${index}`));
    apiMock.mockImplementation(async (path: string) => {
      const url = new URL(path, "http://localhost");
      if (url.pathname === "/api/builds") return url.searchParams.get("offset") === "50" ? [historyBuild("older", "older-service")] : newest;
      return [deployment()];
    });
    await render(repositoryElement());
    expect(apiMock.mock.calls.map(([path]) => path)).toEqual([
      "/api/builds?repoId=repo&limit=50&offset=0", "/api/deployments?repoId=repo&limit=100&offset=0",
    ]);
    await click(tab("构建"));
    await click([...document.querySelectorAll('[aria-label="构建历史分页"] button')].find((item) => item.textContent === "下一页"));
    expect(apiMock.mock.calls.some(([path]) => path === "/api/builds?repoId=repo&limit=50&offset=50")).toBe(true);
    expect(body()).toContain("older-service");
    expect(body()).toContain("第 2 页");
    await click(tab("服务"));
    const card = document.querySelector("article")?.textContent ?? "";
    expect(card).toContain("当前源码已构建");
    expect(card).toContain("运行中");
  });

  it("keeps service state unknown when an older Manager only provides bounded history", async () => {
    runtimeMock.mockRejectedValue(new ApiError("Unknown route", 404));
    apiMock.mockImplementation(async (path: string) => path.startsWith("/api/builds?")
      ? Array.from({ length: 50 }, (_, index) => historyBuild(`b${index}`, `other${index}`))
      : path.includes("mcpId=") ? [] : Array.from({ length: 100 }, (_, index) => deployment("healthy", { id: `d${index}`, mcpId: `other${index}` })));
    await render(repositoryElement());
    const card = document.querySelector("article")?.textContent ?? "";
    expect(card).toContain("构建状态待确认");
    expect(card).toContain("部署状态待确认");
    expect(card).not.toContain("未部署");
    expect(card).not.toContain("等待构建");
    expect(document.querySelector("article button")).toBeNull();
  });

  it("aborts an older repository read and ignores its late data/error/busy updates", async () => {
    const old = deferred<BuildJob[]>();
    const next = deferred<BuildJob[]>();
    let oldSignal: AbortSignal | undefined;
    apiMock.mockImplementation((path: string, options: RequestInit) => {
      if (!path.startsWith("/api/builds?")) return Promise.resolve([]);
      if (path.includes("repoId=repo&")) { oldSignal = options.signal as AbortSignal; return old.promise; }
      return next.promise;
    });
    await render(repositoryElement());
    await advance(30_000);
    // Build and deployment histories refresh independently; the pending build
    // read must remain deduplicated even while deployment reads complete.
    expect(apiMock.mock.calls.filter(([path]) => String(path).startsWith("/api/builds?"))).toHaveLength(1);
    await render(repositoryElement("other"));
    expect(oldSignal?.aborted).toBe(true);
    await act(async () => old.reject(new Error("old repository failure")));
    expect(body()).not.toContain("old repository failure");
    await act(async () => next.resolve([historyBuild("other-build", "weather", "other")]));
    expect(document.querySelector("article")?.textContent).toContain("当前源码已构建");
  });
});


it("wires rollback and retry POST completion into distinct dialogs without reopening a closed operation", async () => {
  const rollback = deferred<Deployment>();
  const retry = deferred<Deployment>();
  const prior = deployment("error", { actions: replayActions, previousImage: "weather:old", error: "previous failure" });
  apiMock.mockImplementation((path: string, options: RequestInit = {}) => {
    if (options.method === "POST") return path.endsWith("/rollback") ? rollback.promise : retry.promise;
    if (path.startsWith("/api/builds?")) return Promise.resolve([]);
    if (path.startsWith("/api/deployments?")) return Promise.resolve([prior]);
    if (path.includes("/log?")) return Promise.resolve(emptyLog);
    return Promise.resolve(prior);
  });
  await render(repositoryElement());
  await click(tab("部署"));
  await click([...document.querySelectorAll("button")].find((item) => item.textContent === "回滚"));
  expect(document.querySelector('[role="dialog"]')?.textContent).toContain("部署请求处理中");
  expect(document.querySelector('[role="dialog"]')?.textContent).not.toContain("previous failure");
  await act(async () => rollback.resolve(deployment("error", { actions: replayActions, error: "rollback operation failed" })));
  expect(document.querySelector('[role="dialog"]')?.textContent).toContain("rollback operation failed");
  await click([...document.querySelectorAll('[role="dialog"] button')].find((item) => item.textContent === "重试"));
  expect(document.querySelector('[role="dialog"]')?.textContent).toContain("部署请求处理中");
  expect(document.querySelector('[role="dialog"]')?.textContent).not.toContain("rollback operation failed");
  expect(apiMock.mock.calls.some(([path, options]) => path === "/api/deployments/weather/retry" && options.method === "POST")).toBe(true);
  await click(document.querySelector('[aria-label="关闭任务日志"]'));
  await act(async () => retry.resolve(deployment()));
  expect(document.querySelector('[role="dialog"]')).toBeNull();
});

it("drops a pending deployment result when the selected repository changes", async () => {
  const rollback = deferred<Deployment>();
  apiMock.mockImplementation((path: string, options: RequestInit = {}) => {
    if (options.method === "POST" && path.endsWith("/rollback")) return rollback.promise;
    if (path.startsWith("/api/builds?")) return Promise.resolve([]);
    if (path.startsWith("/api/deployments?")) return Promise.resolve([deployment("error", { actions: replayActions, previousImage: "weather:old" })]);
    if (path.includes("/log?")) return Promise.resolve(emptyLog);
    return Promise.resolve(deployment());
  });
  await render(repositoryElement());
  await click(tab("部署"));
  await click([...document.querySelectorAll("button")].find((item) => item.textContent === "回滚"));
  expect(document.querySelector('[role="dialog"]')).not.toBeNull();
  await render(repositoryElement("other"));
  expect(document.querySelector('[role="dialog"]')).toBeNull();
  await act(async () => rollback.resolve(deployment()));
  expect(document.querySelector('[role="dialog"]')).toBeNull();
  expect(body()).not.toContain("部署请求处理中");
});


it.each([[50, 200], [100, 100]])("bounds %i-row history navigation at the supported final page", async (pageSize, page) => {
  const onPage = vi.fn();
  await render(React.createElement(HistoryPagination, { label: "历史", page, pageSize, count: pageSize, busy: false, onPage }));
  const next = [...document.querySelectorAll("button")].find((item) => item.textContent === "下一页");
  expect(next?.disabled).toBe(true);
  expect(body()).toContain("已到历史浏览上限");
  await click(next);
  expect(onPage).not.toHaveBeenCalled();
});

it("resolves only the latest selected service's existing deployment configuration", async () => {
  const first = deferred<Deployment[]>();
  const repo = repository();
  const wind = { ...repo.checkout!.mcps[0]!, id: "wind", displayName: "Wind Service" };
  repo.checkout!.mcps.push(wind);
  const overview = runtimeOverview("repo");
  overview.services.push({ mcpId: "wind", buildSourceState: "unknown", deploymentSourceState: "unknown" });
  runtimeMock.mockResolvedValue(overview);
  let firstSignal: AbortSignal | undefined;
  apiMock.mockImplementation((path: string, options: RequestInit = {}) => {
    if (path.includes("mcpId=weather")) { firstSignal = options.signal as AbortSignal; return first.promise; }
    if (path.includes("mcpId=wind")) return Promise.resolve([deployment("healthy", {
      id: "wind-custom", mcpId: "wind", runtime: { port: 3000, replicas: 1, docker: { resources: { cpus: 4, memory: "2g" } } },
      envOverrides: { ENDPOINT: { kind: "literal", value: "wind-value" } },
    })]);
    return Promise.resolve([]);
  });
  await render(React.createElement(RepositoriesView, { repos: [repo], repoId: "repo", onReposChanged: async () => undefined, onOpenSettings: () => undefined }));
  await click(document.querySelectorAll("article button")[0]);
  expect(document.querySelector('[role="dialog"]')).toBeNull();
  expect(body()).toContain("读取中…");
  await click(document.querySelectorAll("article button")[1]);
  expect(firstSignal?.aborted).toBe(true);
  const dialog = document.querySelector('[role="dialog"]');
  expect(dialog?.textContent).toContain("Wind Service");
  const values = () => [...document.querySelectorAll<HTMLInputElement>('[role="dialog"] input')].map((input) => input.value);
  expect(values()).toEqual(expect.arrayContaining(["wind-custom", "4", "2g", "wind-value"]));
  await act(async () => first.resolve([deployment("healthy", { id: "weather-custom" })]));
  expect(values()).toContain("wind-custom");
  expect(values()).not.toContain("weather-custom");
});

it("does not offer deployment defaults when loading the selected service configuration fails", async () => {
  apiMock.mockImplementation((path: string) => path.includes("mcpId=")
    ? Promise.reject(new ApiError("lookup denied", 403, "forbidden", "prefill-request")) : Promise.resolve([]));
  await render(repositoryElement());
  await click(document.querySelector("article button"));
  expect(document.querySelector('[role="dialog"]')).toBeNull();
  expect(body()).toContain("无法读取现有部署配置");
  expect(body()).toContain("HTTP 403");
  expect(body()).toContain("prefill-request");
});


it("normalizes a cross-poll CRLF continuation in the rendered build log", async () => {
  const job = { ...historyBuild("crlf"), phase: "building" as const };
  const readLog = vi.fn(async (): Promise<LogSlice> => readLog.mock.calls.length === 1
    ? { lines: ["foo\r"], partial: true, hasMore: false, cursor: { generation: "g1", byteOffset: 4, lineOffset: 0 } }
    : { lines: ["", "bar"], continued: true, trimPreviousCR: true, hasMore: false, cursor: { generation: "g1", byteOffset: 9, lineOffset: 2 } });
  await render(React.createElement(BuildsPanel, { jobs: [job], busy: false, onDeploy: () => undefined, readLog }));
  await click([...document.querySelectorAll("button")].find((item) => item.textContent?.includes("查看日志")));
  expect(document.querySelector('[data-testid="log-dialog-pane"]')?.textContent).toBe("foo\r");
  await advance(1_200);
  expect(document.querySelector('[data-testid="log-dialog-pane"]')?.textContent).toBe("foo\nbar");
});

it("does not prefill a removed service's data into its replacement during a catalog refresh", async () => {
  const lookup = deferred<Deployment[]>();
  apiMock.mockImplementation((path: string) => path.includes("mcpId=") ? lookup.promise : Promise.resolve([]));
  await render(repositoryElement());
  await click(document.querySelector("article button"));
  const nextRepo = repository();
  nextRepo.checkout!.mcps[0] = { ...nextRepo.checkout!.mcps[0]!, id: "replacement", displayName: "Replacement Service" };
  await render(React.createElement(RepositoriesView, { repos: [nextRepo], repoId: "repo", onReposChanged: async () => undefined, onOpenSettings: () => undefined }));
  await act(async () => lookup.resolve([deployment()]));
  expect(body()).toContain("Replacement Service");
  expect(document.querySelector('[role="dialog"]')).toBeNull();
});
