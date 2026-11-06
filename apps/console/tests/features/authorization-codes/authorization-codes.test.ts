// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../../../src/api";
import type { RepositoryView, ServiceCatalogEntry } from "../../../src/model";
import { AuthorizationCodesView, authorizationMcpOptions, type ModelAuthorization } from "../../../src/features/authorization-codes";
import { managementQueries } from "../../helpers/management-queries";

const authorization: ModelAuthorization = { id: "code-1", name: "部署助手", mcpIds: ["weather"], permissions: ["deploy"], enabled: true, createdAt: "2026-10-01T00:00:00Z" };
const catalog = [{ id: "weather", displayName: "天气服务", origins: [] }] as unknown as ServiceCatalogEntry[];
const status = { enabled: false, writeEnabled: false, endpoint: "https://manager.example.test/mcp/management" };
const rawCode = "mcp-model-one-time-test-code";
let root: Root; let host: HTMLDivElement;
let records: ModelAuthorization[];
const api = vi.fn();

async function click(label: string) {
  const button = [...document.querySelectorAll("button")].find((item) => item.textContent?.trim() === label);
  expect(button, `button ${label}`).toBeDefined();
  await act(async () => button!.click());
}
async function input(label: string, value: string) {
  const element = [...document.querySelectorAll<HTMLInputElement>("input")].find((item) => item.closest("label")?.querySelector(".form-field__label")?.textContent === label);
  expect(element).toBeDefined();
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(element, value);
    element!.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
async function selectMcp() {
  const checkbox = [...document.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')].find((item) => item.closest("label")?.textContent?.includes("天气服务"));
  expect(checkbox).toBeDefined();
  await act(async () => checkbox!.click());
}
const mount = async () => { await act(async () => root.render(managementQueries(React.createElement(AuthorizationCodesView, { api: api as ApiClient })))); };
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  records = [authorization]; api.mockReset();
  api.mockImplementation(async (path: string, options?: RequestInit) => {
    if (path === "/api/authorization-codes/status") return status;
    if (path === "/api/service-catalog") return catalog;
    if (path === "/api/authorization-codes" && options?.method === "POST") {
      const body = JSON.parse(String(options.body));
      const created = { ...authorization, id: "code-2", ...body };
      records = [created, ...records]; return { authorization: created, code: rawCode };
    }
    if (path === "/api/authorization-codes") return records;
    if (options?.method === "PUT") { records = records.map((item) => ({ ...item, enabled: false })); return records[0]; }
    if (options?.method === "DELETE") { records = []; return { ok: true }; }
    throw new Error(`Unexpected API call ${path}`);
  });
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); Reflect.deleteProperty(navigator, "clipboard"); vi.restoreAllMocks(); });

describe("model authorization codes", () => {
  it("shows the model endpoint and switches while allowing code creation when management MCP is disabled", async () => {
    await mount();
    expect(host.textContent).toContain("管理 MCP：未启用");
    expect(host.textContent).toContain("写操作：已关闭");
    expect(host.textContent).toContain("Bearer <授权码>");
    expect(document.querySelector<HTMLInputElement>('input[readonly]')?.value).toBe(status.endpoint);
    expect(host.querySelector("details")?.open).toBe(false);
    expect(host.textContent).toContain("部署助手");
    expect(host.textContent).not.toContain(rawCode);
    expect(api.mock.calls.map(([path]) => path)).not.toContain("/api/service-catalog");
    await click("创建授权码");
    expect(api.mock.calls.map(([path]) => path)).toContain("/api/service-catalog");
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain("创建模型授权码");
    expect(api.mock.calls.some(([path]) => String(path).includes("/auth/"))).toBe(false);
  });

  it("expands client configuration on demand and copies the endpoint without creating a code", async () => {
    records = [];
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    await mount();
    const details = host.querySelector("details")!;
    await act(async () => details.querySelector("summary")!.click());
    expect(details.open).toBe(true);
    expect(details.querySelector("pre")?.textContent).toContain(status.endpoint);
    await click("复制地址");
    expect(writeText).toHaveBeenCalledWith(status.endpoint);
    expect(host.textContent).toContain("已复制");
    expect(host.querySelector(".empty-state")?.className).toContain("min-h-36");
    expect(api.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  });

  it("creates an explicit scope and shows the raw code only until the creation result is closed", async () => {
    const storage = vi.spyOn(Storage.prototype, "setItem");
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    await mount(); await click("创建授权码");
    await input("授权名称", "模型天气助手"); await selectMcp();
    await input("有效期（可选）", "2099-10-29T10:30");
    await click("生成授权码");
    const create = api.mock.calls.find(([path, options]) => path === "/api/authorization-codes" && options?.method === "POST");
    expect(JSON.parse(String(create?.[1]?.body))).toEqual({ name: "模型天气助手", mcpIds: ["weather"], permissions: ["deploy", "publish"], expiresAt: new Date("2099-10-29T10:30").toISOString() });
    expect(document.querySelector<HTMLTextAreaElement>('textarea[aria-label="新授权码"]')?.value).toBe(rawCode);
    await click("复制授权码"); expect(writeText).toHaveBeenCalledWith(rawCode);
    expect(storage).not.toHaveBeenCalled();
    await click("我已保存");
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull());
    expect(document.body.textContent).not.toContain(rawCode);
    await click("刷新"); expect(document.body.textContent).not.toContain(rawCode);
  });

  it("requires an MCP scope and a permission before creation", async () => {
    await mount(); await click("创建授权码"); await input("授权名称", "模型天气助手");
    const submit = [...document.querySelectorAll<HTMLButtonElement>("button")].find((button) => button.textContent === "生成授权码")!;
    expect(submit.disabled).toBe(true);
    await selectMcp(); expect(submit.disabled).toBe(false);
    const permissions = [...document.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')].filter((item) => ["部署 MCP", "发布 MCP"].includes(item.closest("label")?.textContent ?? ""));
    for (const permission of permissions) await act(async () => permission.click());
    expect(submit.disabled).toBe(true);
  });

  it("disables and deletes a saved code without requesting its raw value", async () => {
    await mount(); await click("停用");
    expect(api).toHaveBeenCalledWith("/api/authorization-codes/code-1", { method: "PUT", body: JSON.stringify({ enabled: false }) });
    expect(host.textContent).toContain("已停用");
    await click("删除"); await click("删除授权码");
    expect(api).toHaveBeenCalledWith("/api/authorization-codes/code-1", { method: "DELETE" });
    expect(host.textContent).toContain("还没有授权码");
  });

  it("shows a rejected creation without clearing the user's selections", async () => {
    await mount(); await click("创建授权码"); await input("授权名称", "模型天气助手"); await selectMcp();
    api.mockImplementationOnce(async () => { throw new Error("创建失败，请重试"); });
    await click("生成授权码");
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain("创建失败，请重试");
    expect([...document.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')].some((item) => item.checked && item.closest("label")?.textContent?.includes("天气服务"))).toBe(true);
    expect(document.querySelector('textarea[aria-label="新授权码"]')).toBeNull();
  });

  it("distinguishes an unreadable authorization list from an empty one and retries", async () => {
    const respond = api.getMockImplementation()!;
    let failed = false;
    api.mockImplementation((path: string, options?: RequestInit) => {
      if (path === "/api/authorization-codes" && !options?.method && !failed) {
        failed = true;
        return Promise.reject(new Error("authorization list offline"));
      }
      return respond(path, options);
    });
    await mount();
    expect(host.textContent).toContain("授权码加载失败");
    expect(host.textContent).not.toContain("还没有授权码");
    await click("重试加载");
    expect(host.textContent).toContain("部署助手");
    expect(host.textContent).not.toContain("授权码加载失败");
  });

  it("does not erase a newly created authorization when an older list arrives later", async () => {
    const respond = api.getMockImplementation()!;
    let finishInitial!: (items: ModelAuthorization[]) => void;
    let signal: AbortSignal | null | undefined;
    let initialRequested = false;
    const initial = new Promise<ModelAuthorization[]>((resolve) => { finishInitial = resolve; });
    api.mockImplementation((path: string, options?: RequestInit) => {
      if (path === "/api/authorization-codes" && !options?.method && !initialRequested) {
        initialRequested = true;
        signal = options?.signal;
        return initial;
      }
      return respond(path, options);
    });
    await mount();
    await click("创建授权码"); await input("授权名称", "模型天气助手"); await selectMcp();
    await click("生成授权码");
    expect(signal?.aborted).toBe(true);
    await click("我已保存");
    await act(async () => finishInitial([authorization]));
    expect(host.textContent).toContain("模型天气助手");
    expect(host.textContent).not.toContain(rawCode);
  });
});

it("uses source MCP IDs and includes undeployed repository declarations in the selection", () => {
  const entries = [{ id: "weather-route", displayName: "天气端点", origins: [{ type: "deployment", mcpId: "weather" }] }] as unknown as ServiceCatalogEntry[];
  const repositories = [{ checkout: { mcps: [{ id: "weather", displayName: "天气服务" }, { id: "orders", displayName: "订单服务" }] } }] as unknown as RepositoryView[];
  expect(authorizationMcpOptions(entries, repositories)).toEqual([{ id: "orders", label: "订单服务" }, { id: "weather", label: "天气服务" }]);
});
