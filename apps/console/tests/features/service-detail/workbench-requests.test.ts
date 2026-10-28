// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToolWorkbench } from "../../../src/features/service-detail/tool-workbench";
import { ResourceWorkbench } from "../../../src/features/service-detail/resource-workbench";
import { PromptsPanel } from "../../../src/features/service-playground/prompts-panel";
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
    await act(async () => root.render(React.createElement(PromptsPanel, { serverId: server.id, prompts: server.prompts, api, onError })));
    await act(async () => { [...host.querySelectorAll("button")].find((button) => button.textContent === "生成消息")!.click(); });
    await act(async () => { host.querySelector("button[aria-haspopup='listbox']")!.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
    await act(async () => { [...document.querySelectorAll("[role='option']")].find((option) => option.textContent === "second")!.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
    expect(signal!.aborted).toBe(true);
    await act(async () => first.resolve({ messages: [{ role: "user", content: { type: "text", text: "late first prompt" } }] }));
    expect(host.textContent).not.toContain("late first prompt");
  });
});
