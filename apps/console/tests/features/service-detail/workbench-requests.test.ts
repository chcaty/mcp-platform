// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToolWorkbench } from "../../../src/features/service-detail/tool-workbench";
import { ResourceWorkbench } from "../../../src/features/service-detail/resource-workbench";
import { PromptWorkbench } from "../../../src/features/service-detail/prompt-workbench";
import { ToolPicker } from "../../../src/features/service-playground/tool-picker";
import type { ApiClient, ServerSnapshot } from "../../../src/model";

const server: ServerSnapshot = {
  id: "one", status: "connected", config: { displayName: "One", transport: "http", enabled: true, expose: true },
  tools: [{ name: "echo", inputSchema: { type: "object" } }], resources: [{ uri: "res://one", name: "One" }],
  prompts: [{ name: "first" }, { name: "second" }],
};
function deferred() {
  let resolve!: (value: unknown) => void;
  const promise = new Promise<unknown>((done) => { resolve = done; });
  return { promise, resolve };
}
let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

describe("workbench request lifetime", () => {
  it("searches tools, selects without running and resets the search on reopening", async () => {
    const onSelect = vi.fn();
    await act(async () => root.render(React.createElement(ToolPicker, {
      tools: [{ name: "echo" }, { name: "other", title: "Other tool", description: "Searchable description" }],
      selectedName: "echo", onSelect,
    })));
    const trigger = host.querySelector<HTMLButtonElement>('[aria-label="选择工具：echo"]')!;
    await act(async () => trigger.click());
    const search = document.querySelector<HTMLInputElement>('[aria-label="搜索工具"]')!;
    const setSearch = async (value: string) => act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(search, value);
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await setSearch("missing");
    expect(document.body.textContent).toContain("没有匹配的工具");
    await setSearch("searchable");
    const list = document.querySelector('[aria-label="工具列表"]')!;
    expect(list.querySelectorAll("button")).toHaveLength(1);
    await act(async () => list.querySelector<HTMLButtonElement>("button")!.click());
    expect(onSelect).toHaveBeenCalledExactlyOnceWith("other");
    expect(document.querySelector('[aria-label="工具列表"]')).toBeNull();
    await act(async () => trigger.click());
    expect(document.querySelector<HTMLInputElement>('[aria-label="搜索工具"]')!.value).toBe("");
    expect(document.querySelectorAll('[aria-label="工具列表"] button')).toHaveLength(2);
  });

  it("uses one tool selector and keeps form and JSON editing in sync", async () => {
    const tools = [
      { name: "echo", inputSchema: { type: "object", properties: { message: { type: "string" } } } },
      { name: "other", inputSchema: { type: "object" } },
    ];
    const api = vi.fn();
    await act(async () => root.render(React.createElement(ToolWorkbench, { server: { ...server, tools }, tools, api, identityKey: "alice", busy: false })));
    expect(host.querySelectorAll('button[aria-label="选择工具：echo"]')).toHaveLength(1);
    expect(host.querySelectorAll('label[for="argument-message"]')).toHaveLength(1);
    expect(host.querySelector('label[for="argument-message"]')!.textContent).toBe("message");
    const switchMode = (mode: string) => [...host.querySelectorAll("button")].find((button) => button.textContent === mode)!;
    await act(async () => switchMode("原始 JSON").click());
    const input = host.querySelector<HTMLTextAreaElement>('textarea[aria-label="工具参数 JSON"]')!;
    expect(input).not.toBeNull();
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(input, '{"message":"hello"}');
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => switchMode("智能表单").click());
    expect(host.querySelector<HTMLInputElement>("#argument-message")!.value).toBe("hello");
    expect(api).not.toHaveBeenCalled();
  });

  for (const panel of ["tool", "resource"] as const) {
    it(`cancels the previous caller's ${panel} operation and ignores its late result`, async () => {
      const first = deferred();
      let signal: AbortSignal | undefined;
      const api = vi.fn((_path: string, options: RequestInit) => { signal = options.signal as AbortSignal; return first.promise; }) as unknown as ApiClient;
      const element = (identityKey: string) => panel === "tool"
        ? React.createElement(ToolWorkbench, { server, tools: server.tools, api, identityKey, busy: false })
        : React.createElement(ResourceWorkbench, { server, api, identityKey, busy: false });
      await act(async () => root.render(element("alice")));
      await act(async () => { [...host.querySelectorAll("button")].find((button) => button.textContent?.includes(panel === "tool" ? "运行工具" : "读取资源"))!.click(); });
      expect(api).toHaveBeenCalledOnce();
      await act(async () => root.render(element("bob")));
      expect(signal!.aborted).toBe(true);
      await act(async () => first.resolve(panel === "tool"
        ? { content: [{ type: "text", text: "late Alice output" }] }
        : { contents: [{ uri: "res://one", mimeType: "text/plain", text: "late Alice output" }] }));
      expect(host.textContent).not.toContain("late Alice output");
      expect([...host.querySelectorAll("button")].find((button) => button.textContent?.includes(panel === "tool" ? "运行工具" : "读取资源"))!.disabled).toBe(false);
    });
  }

  it("cancels a Prompt response when a different Prompt is selected", async () => {
    const first = deferred();
    let signal: AbortSignal | undefined;
    const api = vi.fn((_path: string, options: RequestInit) => { signal = options.signal as AbortSignal; return first.promise; }) as unknown as ApiClient;
    const onError = vi.fn();
    await act(async () => root.render(React.createElement(PromptWorkbench, { serverId: server.id, prompts: server.prompts, api, busy: false })));
    await act(async () => { [...host.querySelectorAll("button")].find((button) => button.textContent === "生成消息")!.click(); });
    await act(async () => { host.querySelector("button[aria-haspopup='listbox']")!.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
    await act(async () => { [...document.querySelectorAll("[role='option']")].find((option) => option.textContent === "second")!.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
    expect(signal!.aborted).toBe(true);
    await act(async () => first.resolve({ messages: [{ role: "user", content: { type: "text", text: "late first prompt" } }] }));
    expect(host.textContent).not.toContain("late first prompt");
  });

  it("does not generate a Prompt during a service management operation", async () => {
    const api = vi.fn();
    await act(async () => root.render(React.createElement(PromptWorkbench, { serverId: server.id, prompts: server.prompts, api, busy: true })));
    const generate = [...host.querySelectorAll("button")].find((button) => button.textContent === "生成消息")!;
    expect(generate.disabled).toBe(true);
    await act(async () => generate.click());
    expect(api).not.toHaveBeenCalled();
  });
});
