// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Resource } from "../../../src/model";
import { ResourcePlaygroundPanel } from "../../../src/features/service-playground/resource-panel";

let host: HTMLDivElement;
let root: Root;
const onSelect = vi.fn();
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  onSelect.mockReset();
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});
const resources: Resource[] = [{ name: "同名资源", uri: "data://first" }, { name: "同名资源", uri: "data://second" }];
async function render(items: Resource[]) {
  await act(async () => root.render(React.createElement(ResourcePlaygroundPanel, {
    resources: items, selectedResource: items[0], onSelectResource: onSelect,
    onReadResource: vi.fn(), busy: false, resourceBusy: false,
  })));
}
async function selectSecond() {
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="选择资源"]')!.click());
  const options = [...document.querySelectorAll<HTMLElement>('[role="option"]')];
  expect(options).toHaveLength(2);
  await act(async () => options[1]!.click());
}

it("distinguishes resources with the same name by URI", async () => {
  await render(resources);
  await selectSecond();
  expect(onSelect).toHaveBeenCalledExactlyOnceWith(resources[1]);
});

it("returns the current resource object after the capability list is refreshed", async () => {
  await render(resources);
  const current = resources.map((resource) => ({ ...resource, description: "最新快照" }));
  await render(current);
  await selectSecond();
  expect(onSelect.mock.calls[0]?.[0]).toBe(current[1]);
});
