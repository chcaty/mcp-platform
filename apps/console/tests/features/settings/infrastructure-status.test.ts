// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../../../src/api";
import type { InfraStatus } from "../../../src/model";
import { useInfrastructureStatus } from "../../../src/features/settings/infrastructure-status";

let root: Root | undefined;
let host: HTMLDivElement;

beforeEach(() => {
  vi.useFakeTimers();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root?.unmount());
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

    await act(async () => root!.render(React.createElement(Probe)));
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

  it("cancels a previous API probe without blocking the new API or replacing its status", async () => {
    let finishOld!: (value: InfraStatus) => void;
    let finishNew!: (value: InfraStatus) => void;
    let oldSignal: AbortSignal | undefined;
    const oldApi = vi.fn((_path: string, options?: RequestInit) => {
      oldSignal = options?.signal as AbortSignal;
      return new Promise<InfraStatus>((resolve) => { finishOld = resolve; });
    });
    const newApi = vi.fn(() => new Promise<InfraStatus>((resolve) => { finishNew = resolve; }));
    let current!: ReturnType<typeof useInfrastructureStatus>;
    function Probe({ api }: { api: ApiClient }) {
      current = useInfrastructureStatus(api, true);
      return React.createElement("span", null, current.infra?.buildkit?.builder);
    }
    await act(async () => root!.render(React.createElement(Probe, { api: oldApi as ApiClient })));
    await act(async () => root!.render(React.createElement(Probe, { api: newApi as ApiClient })));
    expect(oldSignal?.aborted).toBe(true);
    expect(newApi).toHaveBeenCalledOnce();
    await act(async () => finishOld({ gateway: { nodes: [] }, buildkit: { builder: "old", status: "ok" } }));
    expect(host.textContent).not.toContain("old");
    await act(async () => current.loadInfra(true));
    expect(newApi).toHaveBeenCalledOnce();
    await act(async () => finishNew({ gateway: { nodes: [] }, buildkit: { builder: "new", status: "ok" } }));
    expect(host.textContent).toBe("new");
  });

  it.each(["disabled", "unmounted"])("cancels in-flight work when %s and ignores a late failure", async (stop) => {
    let fail!: (reason: unknown) => void;
    let signal: AbortSignal | undefined;
    const api = vi.fn((_path: string, options?: RequestInit) => {
      signal = options?.signal as AbortSignal;
      return new Promise<InfraStatus>((_resolve, reject) => { fail = reject; });
    });
    function Probe({ enabled }: { enabled: boolean }) {
      const state = useInfrastructureStatus(api as ApiClient, enabled);
      return React.createElement("span", null, state.infraError);
    }
    await act(async () => root!.render(React.createElement(Probe, { enabled: true })));
    if (stop === "disabled") await act(async () => root!.render(React.createElement(Probe, { enabled: false })));
    else await act(async () => { root!.unmount(); root = undefined; });
    expect(signal?.aborted).toBe(true);
    await act(async () => fail(new Error("late failure")));
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(host.textContent).not.toContain("late failure");
    expect(api).toHaveBeenCalledOnce();
  });
});
