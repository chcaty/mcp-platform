// @vitest-environment jsdom
import React, { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { LogDialog } from "../../src/components/log-dialog";
import { RuntimeLogControls } from "../../src/components/runtime-log-controls";

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

it("changes the numeric line limit through the dropdown inside the log dialog", async () => {
  const changed = vi.fn();
  const close = vi.fn();
  function Viewer() {
    const [limit, setLimit] = useState(500);
    return React.createElement(LogDialog, {
      open: true, onClose: close, kicker: "运行日志", title: "weather", lines: [], placeholder: "暂无日志",
      controls: React.createElement(RuntimeLogControls, {
        lineLimit: limit, onLineLimitChange: (next) => { changed(next); setLimit(next); },
        autoRefresh: true, onAutoRefreshChange: vi.fn(), busy: false, onRefresh: vi.fn(),
        copied: false, hasLogs: false, onCopy: vi.fn(),
      }),
    });
  }
  await act(async () => root.render(React.createElement(Viewer)));
  const trigger = document.querySelector<HTMLButtonElement>('[aria-label="日志行数"]')!;
  await act(async () => trigger.click());
  const option = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find((item) => item.textContent === "最近 1000 行");
  expect(option).toBeDefined();
  await act(async () => option!.click());
  expect(changed).toHaveBeenCalledExactlyOnceWith(1000);
  expect(trigger.textContent).toContain("最近 1000 行");
  expect(close).not.toHaveBeenCalled();
  expect(document.querySelector('[role="dialog"]')).not.toBeNull();
});
