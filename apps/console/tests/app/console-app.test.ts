// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import App from "../../src/app/console-app";
import { managementQueries } from "../helpers/management-queries";

const { api } = vi.hoisted(() => ({ api: vi.fn() }));
vi.mock("../../src/api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../src/api")>(),
  useApi: () => api,
  createApiClient: () => api,
}));
// These sections own their reads; this test exercises the app's navigation boundary.
vi.mock("../../src/features/settings", () => ({ SettingsView: () => React.createElement("p", null, "设置内容") }));
vi.mock("../../src/features/observability", () => ({ ObservabilityView: () => React.createElement("p", null, "观测内容") }));

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  api.mockReset().mockImplementation(async (path: string) => {
    if (path === "/api/servers") throw new Error("服务目录暂时不可用");
    if (path === "/api/settings/mode") return { mode: "local", capabilities: { repositories: false } };
    return [];
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

it.each([["settings", "设置内容"], ["observability", "观测内容"]])("keeps %s accessible when only the service directory fails", async (section, content) => {
  window.history.replaceState(null, "", `/?section=${section}`);
  await act(async () => root.render(managementQueries(React.createElement(App))));
  await vi.waitFor(() => expect(host.textContent).toContain(content));
  expect(host.textContent).toContain("服务目录暂时不可用");
});

it("opens settings as soon as the mode is known without waiting on the service directory", async () => {
  const respond = api.getMockImplementation()!;
  let finishDirectory!: (items: unknown[]) => void;
  api.mockImplementation((path: string) => path === "/api/servers"
    ? new Promise((resolve) => { finishDirectory = resolve; }) : respond(path));
  window.history.replaceState(null, "", "/?section=settings");
  await act(async () => root.render(managementQueries(React.createElement(App))));
  await vi.waitFor(() => expect(host.textContent).toContain("设置内容"));
  expect(host.textContent).not.toContain("正在连接 MCP Platform");
  await act(async () => finishDirectory([]));
});
