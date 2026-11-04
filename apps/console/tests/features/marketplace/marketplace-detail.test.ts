// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { MarketEntry, PlatformMode } from "../../../src/model";
import { MarketplaceDetail } from "../../../src/features/marketplace/marketplace-detail";
import { gitMode, marketEntry } from "./fixtures";

let host: HTMLDivElement;
let root: Root;
const openService = vi.fn();
const openRepository = vi.fn();
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });
async function render(entry: MarketEntry, platformMode: PlatformMode = gitMode) {
  await act(async () => root.render(React.createElement(MarketplaceDetail, { entry, platformMode, onBack: vi.fn(), onOpenService: openService, onOpenRepository: openRepository })));
}
async function click(text: string) {
  const button = [...host.querySelectorAll("button")].find((item) => item.textContent === text);
  expect(button).toBeDefined();
  await act(async () => button!.click());
}

it("routes an undeployed repository MCP to its existing repository and keeps unknown capabilities explicit", async () => {
  await render(marketEntry());
  await click("前往仓库部署");
  expect(openRepository).toHaveBeenCalledWith("finance");
  expect(openService).not.toHaveBeenCalled();
  expect(host.textContent).toContain("尚未读取到能力快照");
  expect(host.textContent).not.toContain("实例提交");
  expect(host.querySelector("dl")?.textContent).not.toContain("工具0");
});

it("opens App, tools and connection panels on the exact existing service", async () => {
  await render(marketEntry({ serviceIds: ["invoice"], services: [{ id: "invoice", observedState: "connected", capabilities: { known: true, tools: 3, apps: 1, playgroundTools: 1, resources: 1, prompts: 0 } }] }));
  await click("打开 App"); expect(openService).toHaveBeenLastCalledWith("invoice", "app");
  await click("使用工具"); expect(openService).toHaveBeenLastCalledWith("invoice", "tools");
  await click("连接信息"); expect(openService).toHaveBeenLastCalledWith("invoice", "connection");
});

it("keeps offline services inspectable without offering App or tool execution", async () => {
  await render(marketEntry({ services: [{ id: "invoice", observedState: "error", capabilities: { known: true, tools: 3, apps: 1, playgroundTools: 1, resources: 1, prompts: 0 } }] }));
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === "打开 App")).toBe(false);
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === "使用工具")).toBe(false);
  await click("连接信息"); expect(openService).toHaveBeenLastCalledWith("invoice", "connection");
  await click("服务检查"); expect(openService).toHaveBeenLastCalledWith("invoice", "declarations");
});

it("offers specific services for each deployment and distinguishes source from installed revisions", async () => {
  await render(marketEntry({ deploymentCount: 2, serviceIds: ["invoice-prod", "invoice-dev"], instances: [
    { id: "prod", state: "healthy", commit: "installed-commit", imageDigest: "sha256:production", serviceIds: ["invoice-prod"] },
    { id: "dev", state: "starting", commit: "candidate-commit", serviceIds: ["invoice-dev"] },
  ] }));
  expect(host.textContent).toContain("仓库当前提交 source-commit");
  expect(host.textContent).toContain("实例提交installed-commit");
  expect(host.textContent).toContain("sha256:production");
  await click("打开服务 · invoice-prod");
  expect(openService).toHaveBeenLastCalledWith("invoice-prod");
  await click("打开服务 · invoice-dev");
  expect(openService).toHaveBeenLastCalledWith("invoice-dev");
});

it.each(["local", "external"] as const)("keeps %s access separate from container deployment", async (type) => {
  await render(marketEntry({ id: `${type}:invoice`, origins: [{ type }], serviceIds: ["invoice"], observedState: "connected" }));
  expect(host.textContent).not.toContain("前往仓库部署");
  expect(host.textContent).not.toContain("镜像摘要");
  expect(host.textContent).not.toContain("仓库当前提交");
  await click("打开服务 · invoice");
  expect(openService).toHaveBeenCalledWith("invoice");
});

it("keeps a retained deployment linked to its repository without inventing a current source commit", async () => {
  await render(marketEntry({ origins: [{ type: "deployment", repoId: "finance", deploymentId: "prod" }],
    deploymentCount: 1, serviceIds: ["invoice-prod"], instances: [{ id: "prod", state: "healthy", commit: "retained-commit", serviceIds: ["invoice-prod"] }] }));
  await click("查看源码仓库");
  expect(openRepository).toHaveBeenCalledWith("finance");
  const source = [...host.querySelectorAll("section")].find((section) => section.querySelector("h3")?.textContent === "来源资料");
  expect(source?.textContent).not.toContain("仓库当前提交");
  expect(host.textContent).toContain("retained-commit");
  expect([...host.querySelectorAll("button")].filter((button) => button.textContent === "打开服务 · invoice-prod")).toHaveLength(1);
});

it("keeps confirmed service navigation available when a same-name source needs attention", async () => {
  await render(marketEntry({ origins: [{ type: "local" }], serviceIds: ["invoice"], conflicts: ["Another source also declares invoice"] }));
  await click("打开服务 · invoice");
  expect(openService).toHaveBeenCalledWith("invoice");
  expect(host.textContent).toContain("已确认归属的关联服务");
});

it("renders supplied descriptions as text and refuses credential-bearing or executable documentation links", async () => {
  await render(marketEntry({ metadata: { description: "<script>alert(1)</script>", setupInstructions: "<img src=x onerror=alert(2)>", documentationUrl: "javascript:alert(1)" } }));
  expect(host.querySelector("script,img")).toBeNull();
  expect(host.textContent).toContain("<script>alert(1)</script>");
  expect(host.textContent).toContain("文档链接不可用");
  expect(host.querySelector('a[href]')).toBeNull();
  await render(marketEntry({ metadata: { documentationUrl: "https://token:password@docs.example.com" } }));
  expect(host.querySelector('a[href]')).toBeNull();
});

it("disables repository deployment navigation when repository hosting is unavailable", async () => {
  await render(marketEntry(), { capabilities: { repositories: false } } as PlatformMode);
  await click("前往仓库部署");
  expect(openRepository).not.toHaveBeenCalled();
  expect(host.textContent).toContain("当前托管模式未启用仓库构建与部署");
});
