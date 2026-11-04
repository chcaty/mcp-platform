// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { BuildJob } from "../../../src/model";
import { BuildsPanel } from "../../../src/features/repositories/builds/builds-panel";
import type { LogSlice } from "../../../src/features/repositories/log-tailing";

let root: Root;
let host: HTMLDivElement;
const job: BuildJob = { id: "build", repoId: "repo", mcpId: "service", ref: "main", imageRepository: "service", tag: "test", phase: "building", createdAt: "2026-10-29T00:00:00Z" };

beforeEach(() => {
  vi.useFakeTimers();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("exposes full validation details in a keyboard-accessible disclosure", async () => {
  await act(async () => root.render(React.createElement(BuildsPanel, {
    jobs: [{ ...job, checks: [{ id: "source", status: "passed", detail: "Full source commit" }, { id: "build", status: "failed", detail: "Complete build failure detail" }] }],
    busy: false, onDeploy: vi.fn(), readLog: vi.fn(),
  })));
  const details = host.querySelector<HTMLDetailsElement>('details[aria-label="构建校验"]')!;
  expect(details).not.toBeNull();
  expect(details.querySelector("summary")?.textContent).toContain("1 项通过");
  expect(details.querySelector("summary")?.textContent).toContain("存在失败项");
  expect(details.querySelector("dl")?.textContent).toContain("Complete build failure detail");
  expect(host.querySelector("time")?.dateTime).toBe(job.createdAt);
});

it.each([false, true])("clears a recovered read error without adding it to build output (previous output: %s)", async (hasOutput) => {
  const initial = hasOutput ? ["previous build output"] : [];
  const readLog = vi.fn<(...args: unknown[]) => Promise<LogSlice>>();
  if (hasOutput) readLog.mockResolvedValueOnce({ lines: initial, total: 1 });
  readLog.mockRejectedValueOnce(new Error("temporary log outage"));
  readLog.mockResolvedValue({ lines: ["recovered build output"], total: initial.length + 1 });

  await act(async () => root.render(React.createElement(BuildsPanel, { jobs: [job], busy: false, onDeploy: () => undefined, readLog })));
  const open = [...host.querySelectorAll("button")].find((button) => button.textContent?.includes("查看日志"));
  expect(open).toBeTruthy();
  await act(async () => open!.click());
  if (hasOutput) await act(async () => { await vi.advanceTimersByTimeAsync(1_200); });
  expect(document.body.textContent).toContain("temporary log outage");
  if (hasOutput) expect(document.querySelector('[data-testid="log-dialog-pane"]')?.textContent).toBe(initial[0]);

  await act(async () => { await vi.advanceTimersByTimeAsync(1_200); });
  expect(document.querySelector('[data-testid="log-dialog-pane"]')?.textContent).toBe([...initial, "recovered build output"].join("\n"));
  expect(document.body.textContent).not.toContain("temporary log outage");
  expect(readLog.mock.calls.at(-1)?.[1]).toBe(initial.length);
});
