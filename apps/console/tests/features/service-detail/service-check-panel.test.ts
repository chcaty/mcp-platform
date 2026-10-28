// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ServiceCheckPanel } from "../../../src/features/service-detail/service-check-panel";
import type { ApiClient, McpServiceCheckReport, ServerSnapshot } from "../../../src/model";

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((yes) => { resolve = yes; });
  return { promise, resolve };
}

const server = (id: string) => ({ id } as ServerSnapshot);
const report = (serverId: string): McpServiceCheckReport => ({
  schemaVersion: 1,
  serverId,
  status: "pass",
  checkedAt: "2026-10-12T00:00:00Z",
  checks: [{ id: "connection", label: serverId, status: "pass", message: `${serverId} passed` }],
});

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

describe("service check request ownership", () => {
  it("aborts superseded and unmounted check requests", async () => {
    const signals: AbortSignal[] = [];
    const api = vi.fn((_path: string, options: RequestInit) => {
      signals.push(options.signal as AbortSignal);
      return new Promise<McpServiceCheckReport>(() => {});
    }) as unknown as ApiClient;
    await act(async () => root.render(React.createElement(ServiceCheckPanel, { server: server("first"), api })));
    await act(async () => { host.querySelector("button")?.click(); });
    expect(signals[0]!.aborted).toBe(true);
    await act(async () => root.render(React.createElement("div")));
    expect(signals[1]!.aborted).toBe(true);
  });
  it("ignores a previous server's result after selection changes", async () => {
    const first = deferred<McpServiceCheckReport>();
    const second = deferred<McpServiceCheckReport>();
    const api = vi.fn((path: string) => path.includes("/first/") ? first.promise : second.promise) as unknown as ApiClient;

    await act(async () => root.render(React.createElement(ServiceCheckPanel, { server: server("first"), api })));
    await act(async () => root.render(React.createElement(ServiceCheckPanel, { server: server("second"), api })));
    await act(async () => second.resolve(report("second")));
    expect(host.textContent).toContain("已完成 1 项检查");
    await act(async () => { [...host.querySelectorAll("button")].find((button) => button.textContent === "查看检查项")?.click(); });
    expect(host.textContent).toContain("second passed");
    await act(async () => first.resolve(report("first")));
    expect(host.textContent).toContain("second passed");
    expect(host.textContent).not.toContain("first passed");
  });

  it("keeps the manual check when the initial read finishes later", async () => {
    const initial = deferred<McpServiceCheckReport>();
    const manual = deferred<McpServiceCheckReport>();
    const api = vi.fn((_path: string, options?: RequestInit) => options?.method === "POST" ? manual.promise : initial.promise) as unknown as ApiClient;

    await act(async () => root.render(React.createElement(ServiceCheckPanel, { server: server("service"), api })));
    await act(async () => { host.querySelector("button")?.click(); });
    await act(async () => manual.resolve(report("manual")));
    await act(async () => { [...host.querySelectorAll("button")].find((button) => button.textContent === "查看检查项")?.click(); });
    expect(host.textContent).toContain("manual passed");
    await act(async () => initial.resolve(report("initial")));
    expect(host.textContent).toContain("manual passed");
    expect(host.textContent).not.toContain("initial passed");
  });

  it("keeps passing checks compact until their details are requested", async () => {
    const api = vi.fn(async () => report("service")) as unknown as ApiClient;
    await act(async () => root.render(React.createElement(ServiceCheckPanel, { server: server("service"), api })));
    expect(host.textContent).toContain("已完成 1 项检查");
    expect(host.textContent).not.toContain("service passed");
    await act(async () => { [...host.querySelectorAll("button")].find((button) => button.textContent === "查看检查项")?.click(); });
    expect(host.textContent).toContain("service passed");
  });
});
