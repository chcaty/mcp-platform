// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient, ExternalServerEntry } from "../../../src/model";
import { ExternalServerForm } from "../../../src/features/external-servers/external-server-form";
import { headerRowsError, parseHeaderRows, serializeHeaderRows } from "../../../src/features/external-servers/header-rows";
import { ExternalServersPanel } from "../../../src/features/external-servers";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
const entry: ExternalServerEntry = { id: "external", config: {
  displayName: "Existing service", transport: "http", url: "https://example.com/mcp", enabled: true, expose: false,
  headers: { "X-Credential": "secret:env:TOKEN" }, authentication: { type: "bearer", secretRef: "env:AUTH" },
  metadata: { description: "External catalog description", categories: ["Business"], documentationUrl: "https://docs.example.com/mcp" },
} };
async function renderForm(config?: ExternalServerEntry) {
  const api = vi.fn(async (_path: string, _options?: RequestInit) => ({ status: "connected", tools: [] }));
  await act(async () => root.render(React.createElement(ExternalServerForm, {
    api: api as ApiClient, id: "external", entry: config,
    onCancel: () => undefined, onSaved: () => undefined, onError: () => undefined, notify: () => undefined,
  })));
  return api;
}

describe("external server editing", () => {
  it("opens with the listed configuration and retains credentials and market metadata on save", async () => {
    const api = await renderForm(entry);
    expect(Array.from(document.querySelectorAll("input")).map((input) => input.value)).toContain("Existing service");
    expect(api).not.toHaveBeenCalled();
    const save = Array.from(document.querySelectorAll("button")).find((button) => button.textContent === "保存并重连");
    await act(async () => save!.click());
    expect(JSON.parse(api.mock.calls[0]![1]!.body as string)).toEqual(entry.config);
  });

  it("cannot save an empty replacement for a missing configuration", async () => {
    const api = await renderForm();
    expect(document.body.textContent).toContain("找不到外部服务 external");
    expect(document.body.textContent).not.toContain("保存并重连");
    expect(api).not.toHaveBeenCalled();
  });

  it("reports a saved service when the following overview refresh fails", async () => {
    const api = vi.fn(async () => ({ status: "connected", tools: [] }));
    const notify = vi.fn();
    const onError = vi.fn();
    await act(async () => root.render(React.createElement(ExternalServerForm, {
      api: api as ApiClient, id: "external", entry,
      onCancel: () => undefined, onSaved: async () => { throw new Error("overview offline"); }, onError, notify,
    })));
    const save = [...document.querySelectorAll("button")].find((button) => button.textContent === "保存并重连");
    await act(async () => save!.click());
    expect(api).toHaveBeenCalledOnce();
    expect(notify).toHaveBeenLastCalledWith("已保存 external，MCP 连接成功（0 个工具）。 刷新服务列表失败：overview offline", "warning");
    expect(onError.mock.calls).toEqual([[undefined]]);
  });

  it("shows a retryable read error instead of claiming the list is empty", async () => {
    const api = vi.fn(async () => { throw new Error("offline"); });
    await act(async () => root.render(React.createElement(ExternalServersPanel, { api: api as ApiClient, onChanged: () => undefined })));
    expect(document.body.textContent).toContain("外部服务加载失败");
    expect(document.body.textContent).not.toContain("还没有外部服务");
    expect(document.body.textContent).toContain("重试加载");
  });
});

describe("external server headers", () => {
  it("round trips literal values and Secret references", () => {
    const headers = { "X-Token": "secret:env:TOKEN", "X-Client": "console" };
    expect(serializeHeaderRows(parseHeaderRows(headers))).toEqual(headers);
  });
  it("rejects incomplete and case-insensitive duplicate rows", () => {
    expect(headerRowsError([{ name: "X-Token", value: "", secret: false }])).toContain("不能为空");
    expect(headerRowsError([{ name: "X-Token", value: "one", secret: false }, { name: "x-token", value: "two", secret: false }])).toContain("重复");
    expect(headerRowsError([{ name: "Bad Header", value: "one", secret: false }])).toContain("名称无效");
    expect(headerRowsError([{ name: "X-Test", value: "one\r\nInjected: two", secret: false }])).toContain("换行");
  });
});
