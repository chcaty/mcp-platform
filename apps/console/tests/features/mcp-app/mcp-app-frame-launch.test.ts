import React, { act } from "react";
import { JSDOM } from "jsdom";
import { afterEach, expect, it, vi } from "vitest";
import { McpAppFrame } from "../../../src/features/mcp-app/mcp-app-frame";
import type { connectAppBridge } from "../../../src/features/mcp-app/mcp-app-bridge";
import type { ApiClient, ServerSnapshot, Tool } from "../../../src/model";

vi.mock("../../../src/features/mcp-app/mcp-app-bridge", () => ({
  connectAppBridge: vi.fn((options: Parameters<typeof connectAppBridge>[0]) => {
    options.documentReady();
    options.connected();
    return { bridge: { setHostContext: vi.fn(), getAppCapabilities: () => ({}) }, dispose: async () => undefined };
  }),
}));

afterEach(() => vi.unstubAllGlobals());

it("launches an App through the existing tool API and loads HTML without a signed proxy", async () => {
  const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost" });
  vi.stubGlobal("window", dom.window);
  vi.stubGlobal("document", dom.window.document);
  vi.stubGlobal("navigator", dom.window.navigator);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  dom.window.matchMedia = vi.fn(() => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() })) as unknown as typeof window.matchMedia;
  const { createRoot } = await import("react-dom/client");
  const tool: Tool = { name: "open_entry", _meta: { ui: { resourceUri: "ui://entry/view.html" } } };
  const server: ServerSnapshot = {
    id: "entry", config: { displayName: "Entry", transport: "http", enabled: true, expose: false },
    status: "connected", tools: [tool], resources: [], prompts: [],
  };
  const calls: string[] = [];
  const api: ApiClient = async <T,>(path: string) => {
    calls.push(path);
    if (path !== "/api/playground/entry/tools/open_entry/call") throw new Error(`Unexpected API: ${path}`);
    return { content: [] } as T;
  };
  const container = document.createElement("div");
  document.body.append(container);
  const root = createRoot(container);
  try {
    await act(async () => root.render(React.createElement(McpAppFrame, {
      server, api, tools: [tool], selectedTool: tool, onSelect: () => undefined,
      resource: { contents: [{ uri: "ui://entry/view.html", mimeType: "text/html;profile=mcp-app", text: "<html><body>Entry</body></html>" }] },
    })));
    expect(calls).toEqual(["/api/playground/entry/tools/open_entry/call"]);
    const iframe = container.querySelector("iframe");
    expect(iframe?.getAttribute("srcdoc")).toContain("<body>Entry</body>");
    expect(iframe?.getAttribute("srcdoc")).toContain("Content-Security-Policy");
    expect(iframe?.hasAttribute("src")).toBe(false);
    expect(iframe?.getAttribute("sandbox")).not.toContain("allow-same-origin");
  } finally {
    await act(async () => root.unmount());
    container.remove();
    dom.window.close();
  }
}, 30_000);
