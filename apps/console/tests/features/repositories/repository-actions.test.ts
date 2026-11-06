// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { BuildJob, Deployment } from "../../../src/model";
import { BuildsPanel } from "../../../src/features/repositories/builds/builds-panel";
import { DeploymentsPanel } from "../../../src/features/repositories/deployments/deployments-panel";
import { TaskDialog } from "../../../src/features/repositories/task-dialog";

const { api } = vi.hoisted(() => ({ api: vi.fn() }));
vi.mock("../../../src/api", async (original) => ({ ...await original<typeof import("../../../src/api")>(), useApi: () => api }));
let root: Root;
let host: HTMLDivElement;
const build: BuildJob = { id: "b", repoId: "r", mcpId: "m", ref: "main", imageRepository: "m", tag: "v1", phase: "done", createdAt: "2026-10-10T00:00:00Z" };
const deployment: Deployment = { id: "d", repoId: "r", mcpId: "m", image: "m:v2", previousImage: "m:v1", state: "error", driver: "docker" };
const buttons = () => [...host.querySelectorAll("button")].map((item) => item.textContent);
const render = async (element: React.ReactNode) => { await act(async () => { root.render(element); }); };

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  api.mockReset();
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

it("honors a server deployment denial even when the build phase is done", async () => {
  const onDeploy = vi.fn();
  const actions = { deploy: { allowed: false, reason: "capability_unavailable" }, retry: { allowed: false } };
  await render(React.createElement(BuildsPanel, { jobs: [{ ...build, actions }], busy: false, onDeploy, readLog: vi.fn() }));
  expect(buttons()).not.toContain("部署");
  expect(buttons()).toContain("查看日志");
  await render(React.createElement(BuildsPanel, { jobs: [build], busy: false, onDeploy, readLog: vi.fn() }));
  expect(buttons()).not.toContain("部署");
  await render(React.createElement(BuildsPanel, { jobs: [{ ...build, actions: { ...actions, deploy: { allowed: true } } }], busy: false, onDeploy, readLog: vi.fn() }));
  expect(buttons()).toContain("部署");
});

it("uses server replay permissions instead of the image and error state", async () => {
  const actions = { retry: { allowed: false }, rollback: { allowed: false, reason: "secret_scope_required" }, remove: { allowed: true } };
  await render(React.createElement(DeploymentsPanel, { deployments: [{ ...deployment, actions }], busy: false, act: vi.fn(), onRetry: vi.fn() }));
  expect(buttons()).not.toContain("重试");
  expect(buttons()).not.toContain("回滚");
  expect(buttons()).toContain("移除");
  await render(React.createElement(DeploymentsPanel, { deployments: [deployment], busy: false, act: vi.fn(), onRetry: vi.fn() }));
  expect(buttons()).toContain("运行日志");
  expect(buttons()).not.toContain("移除");
  expect(buttons()).not.toContain("重试");
  expect(buttons()).not.toContain("回滚");
});

it("does not offer a denied retry in a failed task dialog", async () => {
  api.mockImplementation(async (path: string) => path.includes("/log?")
    ? { lines: [], hasMore: false }
    : { ...build, phase: "failed", error: "build failed", actions: { retry: { allowed: false }, deploy: { allowed: false } } });
  await render(React.createElement(TaskDialog, { task: { kind: "build", id: "b", title: "build m" }, api, onClose: vi.fn(), onRetry: vi.fn() }));
  const dialog = document.querySelector('[role="dialog"]');
  expect(dialog?.textContent).toContain("执行失败");
  expect([...dialog!.querySelectorAll("button")].map((item) => item.textContent)).not.toContain("重试");
});
