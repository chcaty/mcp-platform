// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { focusManager } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError, type ApiClient } from "../../../src/api";
import type { MarketEntry, MarketRelease, MarketReleaseCandidate, MarketReleaseList, PlatformMode } from "../../../src/model";
import { MarketReleasePanel } from "../../../src/features/marketplace/release-panel";
import { managementQueries } from "../../helpers/management-queries";
import { gitMode } from "./fixtures";
import { publishedRelease, releaseCandidate, releaseEntry, releaseList, releaseQuality } from "./release-fixtures";

let host: HTMLDivElement;
let root: Root;
const openRepository = vi.fn();
const openService = vi.fn();
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host); vi.clearAllMocks();
});
afterEach(async () => { await act(async () => root.unmount()); focusManager.setFocused(undefined); host.remove(); vi.unstubAllGlobals(); });
async function render(api: ApiClient, entry: MarketEntry = releaseEntry(), scope = "releases", platformMode: PlatformMode = gitMode) {
  await act(async () => root.render(managementQueries(React.createElement(MarketReleasePanel, { api, entry, platformMode, onOpenRepository: openRepository, onOpenService: openService }), scope)));
}
async function click(text: string) {
  const button = [...document.querySelectorAll("button")].find((element) => element.textContent === text);
  expect(button, `button ${text}`).toBeDefined();
  await act(async () => button!.click());
}
function field(label: string) {
  const wrapper = [...document.querySelectorAll("label")].find((element) => element.textContent?.startsWith(label));
  return wrapper?.querySelector<HTMLInputElement | HTMLTextAreaElement>("input,textarea");
}
async function fill(label: string, value: string) {
  const control = field(label);
  expect(control, label).toBeDefined();
  await act(async () => {
    const prototype = control instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(prototype, "value")!.set!.call(control, value);
    control!.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
async function chooseDeployment() {
  await act(async () => document.querySelector<HTMLButtonElement>('[aria-label="选择发行检查实例"]')!.click());
  const option = [...document.querySelectorAll('[role="option"]')].find((element) => element.textContent?.startsWith("invoice-production"));
  expect(option).toBeDefined();
  await act(async () => (option as HTMLElement).click());
}
async function startCheck() { await click("发布新版本"); await chooseDeployment(); await click("检查发布条件"); }
async function acknowledge() { await act(async () => document.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click()); }
const confirmPublish = () => [...document.querySelectorAll<HTMLButtonElement>("button")].find((element) => element.textContent === "确认发布");
function expectDialogClosingOrClosed() {
  const dialog = document.querySelector('[role="dialog"]');
  // Headless UI keeps a closing dialog mounted for its exit transition.
  expect(!dialog || Boolean(dialog.querySelector("[data-leave]"))).toBe(true);
}
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}

it("requires explicit warning confirmation and publishes only the checked artifact fingerprint", async () => {
  const saved: MarketRelease[] = [];
  const writes: Array<{ path: string; body: Record<string, unknown> }> = [];
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (options?.method !== "POST") return releaseList(saved);
    const body = JSON.parse(options.body as string) as Record<string, unknown>;
    writes.push({ path, body });
    if (path.endsWith("/release-check")) return releaseCandidate();
    const release = publishedRelease({ version: String(body.version), notes: String(body.notes) }); saved.push(release); return release;
  });
  await render(api as ApiClient); await startCheck();
  expect(document.body.textContent).toContain("原生只读检查");
  expect(document.body.textContent).toContain("不代表完整协议认证");
  expect(document.body.textContent).toContain("存在待确认警告");
  await fill("发行版本号", " 1.1.0 "); await fill("版本说明", " Reviewed version ");
  expect(confirmPublish()?.disabled).toBe(true);
  await click("确认发布");
  expect(writes).toHaveLength(1);
  await acknowledge();
  expect(confirmPublish()?.disabled).toBe(false);
  await click("确认发布");
  expect(writes[1]!.body).toEqual({ deploymentId: "invoice-production", version: "1.1.0", notes: "Reviewed version", fingerprint: "checked-warning-v1", acknowledgeWarnings: true });
  expect(host.querySelector('[aria-label="发行版本 1.1.0"]')).not.toBeNull();
  expect(host.textContent).toContain("发布时含已确认警告");
  expectDialogClosingOrClosed();
  expect(writes.every((write) => !write.path.includes("/deployments") && !write.path.includes("/builds"))).toBe(true);
});

it.each(["failed", "unavailable"] as const)("blocks publication when the Manager reports %s and offers service diagnostics", async (status) => {
  const api = vi.fn(async (path: string, options?: RequestInit) => options?.method === "POST" ? releaseCandidate({ quality: releaseQuality(status) }) : releaseList());
  await render(api as ApiClient); await startCheck();
  expect(confirmPublish()?.disabled).toBe(true);
  expect(field("发行版本号")).toBeUndefined();
  expect(document.body.textContent).toContain("当前发布条件未满足");
  await click("打开对应服务 · invoice");
  expect(openService).toHaveBeenCalledWith("invoice");
  expectDialogClosingOrClosed();
});

it("clears conflicted evidence and warning acknowledgement before another publish attempt", async () => {
  let checks = 0; let publishes = 0;
  const fingerprints: string[] = [];
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (options?.method !== "POST") return releaseList();
    if (path.endsWith("/release-check")) return releaseCandidate({ fingerprint: `proof-${++checks}` });
    const body = JSON.parse(options.body as string); fingerprints.push(body.fingerprint);
    if (++publishes === 1) throw new ApiError("Evidence changed", 409);
    return publishedRelease();
  });
  await render(api as ApiClient); await startCheck(); await fill("发行版本号", "1.0.0"); await acknowledge(); await click("确认发布");
  expect(document.body.textContent).toContain("请重新检查后确认");
  expect(confirmPublish()?.disabled).toBe(true);
  expect(document.querySelector('input[type="checkbox"]')).toBeNull();
  await click("检查发布条件");
  expect(field("发行版本号")?.value).toBe("1.0.0");
  expect(document.querySelector<HTMLInputElement>('input[type="checkbox"]')?.checked).toBe(false);
  expect(confirmPublish()?.disabled).toBe(true);
  await acknowledge(); await click("确认发布");
  expect(fingerprints).toEqual(["proof-1", "proof-2"]);
});

it("ignores a canceled check after the editor was reopened and a newer proof arrived", async () => {
  const old = deferred<MarketReleaseCandidate>(); let reads = 0;
  const fresh = releaseCandidate({ quality: { ...releaseQuality("passed"), checks: [{ id: "fresh", label: "Fresh check result", status: "pass" }] } });
  const api = vi.fn(async (_path: string, options?: RequestInit) => options?.method === "POST" ? ++reads === 1 ? old.promise : fresh : releaseList());
  await render(api as ApiClient); await startCheck(); await click("取消");
  await click("发布新版本"); await click("检查发布条件");
  expect(document.body.textContent).toContain("Fresh check result");
  await act(async () => old.resolve(releaseCandidate({ quality: { ...releaseQuality("failed"), checks: [{ id: "old", label: "Old canceled result", status: "fail" }] } })));
  expect(document.body.textContent).toContain("Fresh check result");
  expect(document.body.textContent).not.toContain("Old canceled result");
});

it.each(["entry", "scope"] as const)("isolates pending checks and drafts when the %s changes", async (change) => {
  const pending = deferred<MarketReleaseCandidate>();
  const api = vi.fn(async (_path: string, options?: RequestInit) => options?.method === "POST" ? pending.promise : releaseList());
  await render(api as ApiClient); await startCheck();
  await render(api as ApiClient, releaseEntry(change === "entry" ? { id: "repository:other:invoice" } : {}), change === "scope" ? "other-scope" : "releases");
  expect(document.querySelector('[role="dialog"]')).toBeNull();
  await act(async () => pending.resolve(releaseCandidate()));
  await click("发布新版本");
  expect(document.querySelector<HTMLButtonElement>('[aria-label="选择发行检查实例"]')?.textContent).toContain("选择健康");
  expect(document.body.textContent).not.toContain("产物与固定构建记录一致");
  expect(confirmPublish()?.disabled).toBe(true);
});

it("requires a reason and revision to withdraw historical releases even in local hosting mode", async () => {
  let release = publishedRelease(); const writes: Array<{ path: string; body: unknown }> = [];
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (options?.method !== "POST") return releaseList([release]);
    const body = JSON.parse(options.body as string); writes.push({ path, body });
    release = { ...release, status: "withdrawn", revision: 2, withdrawReason: body.reason, withdrawnAt: "2026-10-29T09:00:00Z" }; return release;
  });
  await render(api as ApiClient, releaseEntry({ origins: [{ type: "release", repoId: "finance" }], instances: [] }), "releases", { capabilities: { repositories: false } } as PlatformMode);
  expect(host.textContent).not.toContain("发布新版本");
  await click("撤回上架");
  expect(document.body.textContent).toContain("现有实例继续运行");
  expect([...document.querySelectorAll<HTMLButtonElement>("button")].find((button) => button.textContent === "确认撤回上架")?.disabled).toBe(true);
  await fill("撤回原因", "  Superseded by reviewed version  "); await click("确认撤回上架");
  expect(writes[0]!.body).toEqual({ expectedRevision: 1, reason: "Superseded by reviewed version" });
  expect(host.textContent).toContain("已撤回");
  expect(host.textContent).toContain("Superseded by reviewed version");
  expect(writes[0]!.path).toContain("/release-1/withdraw");
  expect(writes.every((write) => !write.path.includes("/deployments"))).toBe(true);
});

it("hides cached release details and pending editor data after access is denied", async () => {
  const api = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "POST") throw new ApiError("Denied", 403);
    return releaseList([publishedRelease({ version: "Private-release" })]);
  });
  await render(api as ApiClient);
  expect(host.textContent).toContain("Private-release");
  await startCheck();
  expect(host.textContent).not.toContain("Private-release");
  expect(document.querySelector('[role="dialog"]')).toBeNull();
  expect(host.textContent).toContain("HTTP 403");
});

it("keeps old cached records hidden until a fresh read succeeds after access was denied", async () => {
  const pending = deferred<MarketReleaseList>(); let reads = 0;
  const api = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "POST") throw new ApiError("Denied", 403);
    return ++reads === 1 ? releaseList([publishedRelease({ version: "Old-private-release" })]) : pending.promise;
  });
  await render(api as ApiClient); await startCheck();
  await click("刷新版本");
  expect(host.textContent).not.toContain("Old-private-release");
  await act(async () => pending.resolve(releaseList([publishedRelease({ version: "Authorized-fresh-release" })])));
  expect(host.textContent).toContain("Authorized-fresh-release");
  expect(host.textContent).not.toContain("Old-private-release");
});

it("does not restore denied cache data when a publish response arrives after a background read was rejected", async () => {
  const pending = deferred<MarketRelease>(); let allowRead = true;
  const api = vi.fn(async (path: string, options?: RequestInit) => {
    if (path.endsWith("/release-check")) return releaseCandidate({ quality: releaseQuality("passed") });
    if (options?.method === "POST") return pending.promise;
    if (!allowRead) throw new ApiError("Read access revoked", 403);
    return releaseList([publishedRelease({ version: "Existing-private-release" })]);
  });
  await render(api as ApiClient); await startCheck(); await fill("发行版本号", "2.0.0"); await click("确认发布");
  allowRead = false;
  await act(async () => focusManager.setFocused(false));
  await act(async () => focusManager.setFocused(true));
  expect(host.textContent).not.toContain("Existing-private-release");
  await act(async () => pending.resolve(publishedRelease({ id: "late-release", version: "Late-private-release" })));
  expect(host.textContent).not.toContain("Late-private-release");
  expect(host.textContent).not.toContain("Existing-private-release");
  expect(host.textContent).toContain("HTTP 403");
});

it("keeps immutable release information separate from the current source and delegates only repository navigation", async () => {
  const release = publishedRelease({ commit: "d".repeat(40), notes: "<script>release note</script>", metadata: { description: "Frozen release information", maintainer: "Release maintainer", categories: ["Old category"], tags: ["Old tag"], documentationUrl: "https://docs.example.com/releases/1.0.0", setupInstructions: "Use the frozen configuration guide." } });
  await render(vi.fn(async () => releaseList([release])) as ApiClient, releaseEntry({ metadata: { description: "Current source information" } }));
  expect(host.textContent).toContain("Frozen release information");
  expect(host.textContent).not.toContain("Current source information");
  expect(host.textContent).toContain("<script>release note</script>");
  expect(host.querySelector("script")).toBeNull();
  expect(host.textContent).toContain("d".repeat(40));
  expect(host.textContent).toContain("Old category");
  expect(host.textContent).toContain("Use the frozen configuration guide.");
  expect(host.querySelector<HTMLAnchorElement>('a[href="https://docs.example.com/releases/1.0.0"]')?.textContent).toContain("发行版本文档");
  await click("前往仓库");
  expect(openRepository).toHaveBeenCalledWith("finance");
});

it("requests history pagination from the Manager and keeps a route back from an empty later page", async () => {
  const api = vi.fn(async (path: string) => new URL(path, "https://manager.test").searchParams.get("offset") === "24" ? releaseList([], { total: 25, offset: 24 }) : releaseList([publishedRelease()], { total: 25 }));
  await render(api as ApiClient); await click("下一页");
  expect(api.mock.calls.at(-1)![0]).toContain("offset=24&limit=24");
  expect(host.textContent).toContain("当前页没有发行版本");
  await click("返回第一页");
  expect(host.querySelector('[aria-label="发行版本 1.0.0"]')).not.toBeNull();
});
