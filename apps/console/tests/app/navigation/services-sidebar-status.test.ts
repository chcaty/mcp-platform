// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import type { ServerSnapshot, ServiceCatalogEntry } from "../../../src/model";
import { ServicesSidebarSection } from "../../../src/app/navigation/services-sidebar-section";

it("shows a local configuration failure while its old MCP connection remains usable", async () => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const server = { id: "local", status: "connected", config: { displayName: "Local MCP", transport: "http" },
    tools: [], resources: [], prompts: [] } as unknown as ServerSnapshot;
  const catalog = { id: "local", displayName: "Local MCP", origins: [{ type: "local" }], conflicts: [],
    observedState: "error", error: "Invalid manifest" } as unknown as ServiceCatalogEntry;
  const render = async () => act(async () => root.render(React.createElement(ServicesSidebarSection, {
    servers: [server], catalogEntries: [catalog], selectedId: "local", query: "", collapsed: false,
    onSelect: () => {}, onQueryChange: () => {},
  })));
  try {
    await render();
    expect(host.querySelector('[aria-label="服务接入设置"]')).toBeNull();
    expect(host.querySelector("h2")).toBeNull();
    const service = host.querySelector('[aria-current="true"]');
    expect(service?.textContent).toContain("异常");
    expect(service?.textContent).not.toContain("在线");
    const filters = host.querySelector('[aria-label="服务筛选"]');
    expect(filters?.textContent).toContain("在线0");
    expect(filters?.textContent).toContain("异常1");
    catalog.observedState = "connected";
    catalog.error = undefined;
    await render();
    expect(host.querySelector('[aria-current="true"]')?.textContent).toContain("在线");
    expect(host.querySelector('[aria-current="true"]')?.textContent).not.toContain("异常");
    expect(host.querySelector('[aria-label="服务筛选"]')?.textContent).toContain("异常0");
    expect(server.status).toBe("connected");
  } finally {
    await act(async () => root.unmount());
    host.remove();
  }
});

it("does not count a disabled live service as online because of an older catalog snapshot", async () => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const server = { id: "disabled", status: "disabled", config: { displayName: "Disabled MCP", transport: "http" },
    tools: [], resources: [], prompts: [] } as unknown as ServerSnapshot;
  const catalog = { id: "disabled", displayName: "Disabled MCP", origins: [{ type: "external" }], conflicts: [],
    observedState: "connected" } as unknown as ServiceCatalogEntry;
  try {
    await act(async () => root.render(React.createElement(ServicesSidebarSection, {
      servers: [server], catalogEntries: [catalog], selectedId: "disabled", query: "", collapsed: false,
      onSelect: () => {}, onQueryChange: () => {},
    })));
    expect(host.querySelector('[aria-current="true"]')?.textContent).toContain("已停用");
    const filters = host.querySelector('[aria-label="服务筛选"]')!;
    expect(filters.textContent).toContain("在线0");
    expect(filters.textContent).toContain("异常0");
    const online = [...filters.querySelectorAll("button")].find((button) => button.textContent?.includes("在线"))!;
    await act(async () => online.click());
    expect(host.querySelector('[aria-label="MCP 服务"]')?.textContent).not.toContain("Disabled MCP");
  } finally {
    await act(async () => root.unmount());
    host.remove();
  }
});
