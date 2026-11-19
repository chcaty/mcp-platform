// @vitest-environment jsdom
import React, { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { McpUiDisplayMode } from "@modelcontextprotocol/ext-apps/app-bridge";
import { useAppFullscreen } from "../../../src/features/mcp-app/use-app-fullscreen";

let host: HTMLDivElement, root: Root;
let fullscreenElement: Element | null;
const exit = vi.fn(async () => { fullscreenElement = null; document.dispatchEvent(new Event("fullscreenchange")); });
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  fullscreenElement = null;
  Object.defineProperty(document, "fullscreenElement", { configurable: true, get: () => fullscreenElement });
  Object.defineProperty(document, "exitFullscreen", { configurable: true, value: exit });
  exit.mockClear();
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount()); host.remove(); vi.restoreAllMocks(); vi.unstubAllGlobals();
  delete (document.documentElement as Partial<HTMLElement>).requestFullscreen;
  Reflect.deleteProperty(document, "fullscreenElement");
  delete (document as Partial<Document>).exitFullscreen;
});
function Harness() {
  const [mode, setMode] = useState<McpUiDisplayMode>("inline");
  const toggle = useAppFullscreen(mode, setMode);
  return React.createElement("div", null, React.createElement("button", { onClick: toggle }, mode), React.createElement("iframe", { title: "persistent app" }), React.createElement("button", { onClick: () => setMode("inline") }, "stop"));
}
async function render() { await act(async () => root.render(React.createElement(Harness))); }
async function toggle() { await act(async () => host.querySelector("button")!.click()); }

it("falls back to a window overlay, locks scrolling and supports Escape without remounting the App", async () => {
  await render();
  const frame = host.querySelector("iframe");
  await toggle();
  expect(host.querySelector("button")?.textContent).toBe("fullscreen");
  expect(document.body.style.overflow).toBe("hidden");
  expect(host.querySelector("iframe")).toBe(frame);
  await act(async () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(host.querySelector("button")?.textContent).toBe("inline");
  expect(document.body.style.overflow).toBe("");
});

it("uses native fullscreen and follows the browser's exit event", async () => {
  const request = vi.fn(async () => { fullscreenElement = document.documentElement; document.dispatchEvent(new Event("fullscreenchange")); });
  document.documentElement.requestFullscreen = request;
  await render(); await toggle();
  expect(request).toHaveBeenCalledOnce();
  await act(async () => { fullscreenElement = null; document.dispatchEvent(new Event("fullscreenchange")); });
  expect(host.querySelector("button")?.textContent).toBe("inline");
  expect(document.body.style.overflow).toBe("");
});

it("retains window fullscreen if the browser rejects native fullscreen", async () => {
  document.documentElement.requestFullscreen = vi.fn(async () => { throw Error("not permitted"); });
  await render(); await toggle();
  expect(host.querySelector("button")?.textContent).toBe("fullscreen");
  await toggle();
  expect(host.querySelector("button")?.textContent).toBe("inline");
});

it("exits native fullscreen when stopping the App", async () => {
  document.documentElement.requestFullscreen = vi.fn(async () => { fullscreenElement = document.documentElement; });
  await render(); await toggle();
  await act(async () => host.querySelectorAll("button")[1]!.click());
  expect(exit).toHaveBeenCalledOnce();
  expect(document.body.style.overflow).toBe("");
});

it("cleans up a pending fullscreen request if the App unmounts", async () => {
  let finish!: () => void;
  document.documentElement.requestFullscreen = vi.fn(() => new Promise<void>((resolve) => { finish = () => { fullscreenElement = document.documentElement; resolve(); }; }));
  await render(); await toggle();
  await act(async () => root.render(null));
  await act(async () => finish());
  expect(exit).toHaveBeenCalledOnce();
  expect(document.body.style.overflow).toBe("");
});
