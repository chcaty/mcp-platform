// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ServiceCatalogEntry } from "../../../src/model";
import { ServicesSidebarSection } from "../../../src/app/navigation/services-sidebar-section";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

function entry(id: string, source: string, observedState = "connected"): ServiceCatalogEntry {
  return { id, displayName: id, observedState, conflicts: [], origins: source === "local" ? [{ type: "local" }]
    : [{ type: "repository", repoId: source, mcpId: id, subdir: "." }] } as unknown as ServiceCatalogEntry;
}
async function render(catalogEntries: ServiceCatalogEntry[], query = "", onSelect = vi.fn()) {
  await act(async () => root.render(React.createElement(ServicesSidebarSection, {
    servers: [], catalogEntries, query, selectedId: "invoice-ready", collapsed: false,
    onSelect, onQueryChange: () => {},
  })));
}
function button(text: string): HTMLButtonElement {
  const result = Array.from(document.querySelectorAll("button")).find((node) => node.textContent?.includes(text));
  if (!result) throw new Error(`Missing button: ${text}`);
  return result;
}
async function chooseSource(label: string) {
  const trigger = host.querySelector<HTMLButtonElement>('[aria-label^="按来源筛选服务"]')!;
  await act(async () => trigger.click());
  await act(async () => button(label).click());
}
function visibleServices() {
  return host.querySelector('[aria-label="MCP 服务"]')!.textContent;
}

it.each(["local", "business"])("keeps source selection discoverable with only the %s source", async (source) => {
  await render([entry("only-service", source)]);
  const trigger = host.querySelector<HTMLButtonElement>('[aria-label^="按来源筛选服务"]');
  expect(trigger?.getAttribute("aria-label")).toBe("按来源筛选服务，当前：全部来源");
  expect(host.querySelector('[role="search"]')?.contains(trigger)).toBe(true);
  await chooseSource(source === "local" ? "本地源码" : "仓库 · business");
  expect(trigger?.getAttribute("aria-label")).toContain(source === "local" ? "本地源码" : "仓库 · business");
  expect(host.querySelector('[aria-label="清除来源筛选"]')).not.toBeNull();
  expect(visibleServices()).toContain("only-service");
});

it("combines search, status and source filters while preserving the active service", async () => {
  const onSelect = vi.fn();
  await render([entry("invoice-ready", "business"), entry("invoice-error", "business", "error"),
    entry("weather", "other-repo"), entry("local-service", "local")], "invoice", onSelect);
  await chooseSource("仓库 · business");
  expect(visibleServices()).toContain("invoice-ready");
  expect(visibleServices()).toContain("invoice-error");
  await act(async () => button("在线").click());
  expect(visibleServices()).toContain("invoice-ready");
  expect(visibleServices()).not.toContain("invoice-error");
  await chooseSource("仓库 · other-repo");
  expect(visibleServices()).not.toContain("weather");
  expect(visibleServices()).toContain("没有匹配的服务");
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="清除来源筛选"]')!.click());
  expect(visibleServices()).toContain("invoice-ready");
  expect(visibleServices()).not.toContain("invoice-error");
  expect(onSelect).not.toHaveBeenCalled();
});

it("falls back to all sources when the selected repository disappears", async () => {
  await render([entry("invoice-ready", "business"), entry("weather", "other-repo")]);
  await chooseSource("仓库 · business");
  await render([entry("weather", "other-repo")]);
  expect(host.querySelector('[aria-label^="按来源筛选服务"]')?.getAttribute("aria-label")).toBe("按来源筛选服务，当前：全部来源");
  expect(visibleServices()).toContain("weather");
});

it("clears the search, status and source together after no results match", async () => {
  const catalogEntries = [entry("invoice-ready", "business"), entry("weather", "other-repo")];
  const onSelect = vi.fn();
  function Sidebar() {
    const [query, setQuery] = React.useState("missing");
    return React.createElement(ServicesSidebarSection, {
      servers: [], catalogEntries, query, collapsed: false, selectedId: "invoice-ready",
      onSelect, onQueryChange: setQuery,
    });
  }
  await act(async () => root.render(React.createElement(Sidebar)));
  await chooseSource("仓库 · business");
  await act(async () => button("异常").click());
  await act(async () => button("清除筛选").click());
  expect(host.querySelector<HTMLInputElement>('[aria-label="搜索 MCP 服务和能力"]')?.value).toBe("");
  expect(host.querySelector('[aria-label^="按来源筛选服务"]')?.getAttribute("aria-label")).toBe("按来源筛选服务，当前：全部来源");
  expect(host.querySelector('[aria-label="服务筛选"] [aria-pressed="true"]')?.textContent).toContain("全部");
  expect(visibleServices()).toContain("invoice-ready");
  expect(visibleServices()).toContain("weather");
  expect(onSelect).not.toHaveBeenCalled();
});

it("clears only the service search from its inline clear button", async () => {
  const catalogEntries = [entry("invoice-ready", "business"), entry("weather", "other-repo")];
  function Sidebar() {
    const [query, setQuery] = React.useState("invoice");
    return React.createElement(ServicesSidebarSection, {
      servers: [], catalogEntries, query, collapsed: false, onSelect: () => {},
      onQueryChange: setQuery,
    });
  }
  await act(async () => root.render(React.createElement(Sidebar)));
  expect(visibleServices()).toContain("invoice-ready");
  expect(visibleServices()).not.toContain("weather");
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="清除服务搜索"]')!.click());
  expect(host.querySelector<HTMLInputElement>('[aria-label="搜索 MCP 服务和能力"]')?.value).toBe("");
  expect(visibleServices()).toContain("invoice-ready");
  expect(visibleServices()).toContain("weather");
});

it("does not keep a hidden source query after the live repository list becomes too short to search", async () => {
  const catalogEntries = Array.from({ length: 6 }, (_, index) => entry(`service-${index}`, `repo-${index}`));
  await render(catalogEntries);
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label^="按来源筛选服务"]')!.click());
  const input = document.querySelector<HTMLInputElement>('[aria-label="搜索来源仓库"]')!;
  expect(input).not.toBeNull();
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "missing");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(document.body.textContent).toContain("没有匹配的仓库");
  await render(catalogEntries.slice(0, 5));
  expect(document.querySelector('[aria-label="搜索来源仓库"]')).toBeNull();
  expect(document.body.textContent).not.toContain("没有匹配的仓库");
  expect(button("仓库 · repo-0")).toBeDefined();
  expect(button("仓库 · repo-4")).toBeDefined();
});
