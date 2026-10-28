// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../../../src/api";
import type { InfraStatus } from "../../../src/model";
import { useInfrastructureStatus } from "../../../src/features/settings/infrastructure-status";

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  vi.useFakeTimers();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("infrastructure status polling", () => {
  it("does not overlap probes and pauses while the document is hidden", async () => {
    let resolveProbe!: (value: InfraStatus) => void;
    let calls = 0;
    const api = (async <T,>(): Promise<T> => {
      calls++;
      return new Promise<InfraStatus>((resolve) => { resolveProbe = resolve; }) as Promise<T>;
    }) as ApiClient;
    function Probe() {
      useInfrastructureStatus(api, true);
      return React.createElement("div");
    }

    await act(async () => root.render(React.createElement(Probe)));
    expect(calls).toBe(1);
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(calls).toBe(1);
    await act(async () => resolveProbe({ gateway: { nodes: [] }, buildkit: { builder: "test", status: "ok" } }));
    const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
    expect(calls).toBe(1);
    visibility.mockReturnValue("visible");
    await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
    expect(calls).toBe(2);
  });
});
