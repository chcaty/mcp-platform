// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError } from "../../../src/api";
import type { ApiClient, BuildJob, Pipeline } from "../../../src/model";
import { BuildsPanel } from "../../../src/features/repositories/builds/builds-panel";
import { TaskDialog } from "../../../src/features/repositories/task-dialog";

const api = vi.fn();
let root: Root;
let host: HTMLDivElement;
const build = (phase: BuildJob["phase"] = "building"): BuildJob => ({
  id: "b", repoId: "r", mcpId: "m", ref: "reviewed", imageRepository: "m", tag: "v1", phase, createdAt: "2026-10-27T00:00:00Z",
  actions: { cancel: { allowed: ["queued", "building"].includes(phase) }, retry: { allowed: phase === "canceled" }, deploy: { allowed: false } },
});
const emptyLog = { lines: [], hasMore: false, cursor: { generation: "g", byteOffset: 0, lineOffset: 0 } };
const button = (text: string) => [...document.querySelectorAll("button")].find((item) => item.textContent === text);
const content = () => document.body.textContent ?? "";
async function render(element: React.ReactNode) { await act(async () => root.render(element)); }
async function click(text: string) {
  expect(button(text)).toBeTruthy();
  await act(async () => button(text)!.click());
}
async function advance(ms: number) { await act(async () => { await vi.advanceTimersByTimeAsync(ms); }); }
const dialog = (kind: "build" | "pipeline" = "build", id = "b", onRetry = vi.fn()) => React.createElement(TaskDialog, { task: { kind, id, title: "task" }, api: api as ApiClient, onClose: vi.fn(), onRetry });
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((yes) => { resolve = yes; });
  return { promise, resolve };
}

beforeEach(() => {
  vi.useFakeTimers();
  api.mockReset();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount()); host.remove(); vi.useRealTimers(); vi.unstubAllGlobals();
});

it("offers list cancellation only with explicit server support and write permission", async () => {
  const onCancel = vi.fn();
  const renderBuild = (job: BuildJob, canManage = true) => render(React.createElement(BuildsPanel, { jobs: [job], busy: false, onDeploy: vi.fn(), onCancel, canManage, readLog: vi.fn() }));
  await renderBuild({ ...build(), actions: undefined });
  expect(button("取消构建")).toBeUndefined();
  await renderBuild(build(), false);
  expect(button("取消构建")).toBeUndefined();
  await renderBuild(build());
  await click("取消构建");
  expect(onCancel).toHaveBeenCalledExactlyOnceWith(build());
});

it("persists a cancel request without confusing cancellation with failure", async () => {
  let current = build();
  const post = deferred<BuildJob>();
  api.mockImplementation(async (path: string, options?: RequestInit) => {
    if (path.endsWith("/cancel")) { expect(options?.method).toBe("POST"); expect(options?.signal).toBeUndefined(); return post.promise; }
    return path.includes("/log?") ? emptyLog : current;
  });
  await render(dialog());
  await click("取消任务");
  expect(button("请求取消…")?.disabled).toBe(true);
  expect(api.mock.calls.filter(([path]) => String(path).endsWith("/cancel"))).toHaveLength(1);
  await act(async () => { current = build("canceling"); post.resolve(current); });
  expect(content()).toContain("取消中");
  expect(button("重试")).toBeUndefined();
  current = build("canceled");
  await advance(1_200);
  expect(content()).toContain("已取消");
  expect(content()).not.toContain("执行失败");
  expect(button("重试")).toBeTruthy();
  const reads = api.mock.calls.length;
  await advance(6_000);
  expect(api.mock.calls).toHaveLength(reads);
});

it("ignores a GET started before an accepted cancellation", async () => {
  const old = deferred<BuildJob>();
  let reads = 0;
  let current = build();
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/cancel")) { current = build("canceled"); return current; }
    if (path.includes("/log?")) return emptyLog;
    reads += 1;
    return reads === 2 ? old.promise : current;
  });
  await render(dialog());
  await advance(1_200);
  expect(reads).toBe(2);
  await click("取消任务");
  expect(content()).toContain("已取消");
  await act(async () => old.resolve(build()));
  expect(content()).toContain("已取消");
  expect(content()).not.toContain("构建中");
});

it("refreshes a pipeline that passed the cancellation boundary without claiming success", async () => {
  let phase: Pipeline["phase"] = "building";
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/cancel")) { phase = "deploying"; throw new ApiError("deployment already started", 409); }
    if (path.includes("/log?")) return emptyLog;
    return { id: "p", repoId: "r", mcpId: "m", buildId: "child", phase, createdAt: "2026-10-27T00:00:00Z", actions: { retry: { allowed: false }, cancel: { allowed: phase === "building" } } };
  });
  await render(dialog("pipeline", "p"));
  await click("取消任务");
  expect(content()).toContain("deployment already started");
  expect(content()).toContain("部署中");
  expect(content()).not.toContain("已取消");
  expect(button("取消任务")).toBeUndefined();
});

it("does not read a preallocated child id while a pipeline is still queued", async () => {
  api.mockImplementation(async () => ({ id: "p", repoId: "r", mcpId: "m", buildId: "future", phase: "queued", createdAt: "2026-10-27T00:00:00Z" }));
  await render(dialog("pipeline", "p"));
  expect(api.mock.calls.some(([path]) => String(path).includes("/builds/"))).toBe(false);
});

it("stops a canceled pipeline even when its child was never created", async () => {
  api.mockImplementation(async (path: string) => {
    if (path.includes("/log?")) throw new ApiError("Unknown build job", 404);
    return { id: "p", repoId: "r", mcpId: "m", buildId: "future", phase: "canceled", createdAt: "2026-10-27T00:00:00Z", actions: { retry: { allowed: true }, cancel: { allowed: false } } };
  });
  await render(dialog("pipeline", "p"));
  expect(content()).toContain("已取消");
  expect(content()).not.toContain("Unknown build job");
  const reads = api.mock.calls.length;
  await advance(6_000);
  expect(api.mock.calls).toHaveLength(reads);
});

it("ignores the previous task's cancellation result after switching tasks", async () => {
  const post = deferred<BuildJob>();
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/cancel")) return post.promise;
    return path.includes("/log?") ? emptyLog : path.endsWith("/new") ? { ...build(), id: "new" } : build();
  });
  await render(dialog()); await click("取消任务");
  await render(dialog("build", "new"));
  await act(async () => post.resolve(build("canceled")));
  expect(content()).not.toContain("已取消");
  expect(content()).toContain("构建中");
  expect(button("取消任务")?.disabled).toBe(false);
});

it("does not infer cancellation support from a running task on an older Manager", async () => {
  api.mockImplementation(async (path: string) => path.includes("/log?") ? emptyLog : { ...build(), actions: undefined });
  await render(dialog());
  expect(button("取消任务")).toBeUndefined();
});

it("offers an explicit cancellation retry after child cleanup failed", async () => {
  let current: Pipeline = { id: "p", repoId: "r", mcpId: "m", phase: "canceling", createdAt: "2026-10-27T00:00:00Z", error: "取消构建失败，请重试取消", actions: { retry: { allowed: false }, cancel: { allowed: true } } };
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/cancel")) current = { ...current, phase: "canceled", error: undefined, actions: { retry: { allowed: true }, cancel: { allowed: false } } };
    return current;
  });
  await render(dialog("pipeline", "p"));
  expect(content()).toContain("取消构建失败");
  await click("重试取消");
  expect(content()).toContain("已取消");
  expect(content()).not.toContain("取消构建失败");
  expect(button("重试")).toBeTruthy();
});

it("keeps failure cleanup on the child build log and waits before offering retry", async () => {
  let current: Pipeline = { id: "p", repoId: "r", mcpId: "m", buildId: "child", tag: "built", phase: "failing", stage: "build", createdAt: "2026-10-27T00:00:00Z", error: "build timed out", actions: { retry: { allowed: false }, cancel: { allowed: false } } };
  api.mockImplementation(async (path: string) => path.includes("/log?") ? emptyLog : current);
  await render(dialog("pipeline", "p"));
  expect(content()).toContain("失败收尾中");
  expect(button("重试")).toBeUndefined();
  expect(api.mock.calls.some(([path]) => String(path).startsWith("/api/builds/child/log?"))).toBe(true);
  expect(api.mock.calls.some(([path]) => String(path).startsWith("/api/deployments/"))).toBe(false);
  current = { ...current, phase: "failed", actions: { retry: { allowed: true }, cancel: { allowed: false } } };
  await advance(1_200);
  expect(content()).toContain("执行失败");
  expect(button("重试")).toBeTruthy();
  expect(api.mock.calls.some(([path]) => String(path).startsWith("/api/deployments/"))).toBe(false);
});
