// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ApiClient } from "../../../src/model";
import { useRuntimeLogs } from "../../../src/features/service-detail/runtime-logs";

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
});

it("ignores an old service response and polls without a busy flash or overlapping requests", async () => {
  const pending: Array<(result: { available: boolean; lines: string[] }) => void> = [];
  const api = (<T,>() => new Promise<T>((resolve) => {
    pending.push(resolve as (result: { available: boolean; lines: string[] }) => void);
  })) as ApiClient;
  let state!: ReturnType<typeof useRuntimeLogs>;
  function Probe({ id }: { id: string }) {
    state = useRuntimeLogs(api, id, "healthy", true);
    return React.createElement("div");
  }

  await act(async () => root.render(React.createElement(Probe, { id: "old" })));
  expect(pending).toHaveLength(1);
  await act(async () => root.render(React.createElement(Probe, { id: "new" })));
  expect(pending).toHaveLength(2);
  await act(async () => pending[1]!({ available: true, lines: ["new log"] }));
  await act(async () => pending[0]!({ available: true, lines: ["old log"] }));
  expect(state.logLines).toEqual(["new log"]);

  await act(async () => { await vi.advanceTimersByTimeAsync(3_000); });
  expect(pending).toHaveLength(3);
  expect(state.logBusy).toBe(false);
  await act(async () => { await vi.advanceTimersByTimeAsync(3_000); });
  expect(pending).toHaveLength(3);
  await act(async () => pending[2]!({ available: true, lines: ["new log"] }));
  expect(state.logLines).toEqual(["new log"]);
});
