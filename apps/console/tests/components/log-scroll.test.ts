// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { LogDialogBody } from "../../src/components/log-dialog";
import { TaskDialog } from "../../src/features/repositories/task-dialog";
import { useTaskProgress } from "../../src/features/repositories/use-task-progress";

vi.mock("../../src/features/repositories/use-task-progress", () => ({ useTaskProgress: vi.fn() }));

let root: Root;
let host: HTMLDivElement;
let height: number;
const viewportHeight = 200;

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  height = 1_000;
  const positions = new WeakMap<Element, number>();
  vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(() => height);
  vi.spyOn(Element.prototype, "clientHeight", "get").mockImplementation(() => viewportHeight);
  vi.spyOn(Element.prototype, "scrollTop", "get").mockImplementation(function (this: Element) { return positions.get(this) ?? 0; });
  // Model the browser's clamping so setting scrollHeight really reaches the
  // bottom, rather than letting jsdom store an impossible scroll position.
  vi.spyOn(Element.prototype, "scrollTop", "set").mockImplementation(function (this: Element, value: number) {
    positions.set(this, Math.max(0, Math.min(value, this.scrollHeight - this.clientHeight)));
  });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount()); host.remove(); vi.restoreAllMocks(); vi.unstubAllGlobals();
});

describe.each(["public", "task"] as const)("%s log scrolling", (surface) => {
  const render = async (lines: string[]) => {
    vi.mocked(useTaskProgress).mockReturnValue({
      phase: "building", statusText: "构建中", phaseState: "run", lines,
      retryAllowed: false, cancelAllowed: false, cancelingRequest: false, errorText: undefined, cancelTask: vi.fn(),
    });
    const element = surface === "public"
      ? React.createElement(LogDialogBody, { kicker: "构建日志", title: "build", placeholder: "等待日志输出…", lines, onClose: vi.fn() })
      : React.createElement(TaskDialog, { task: { kind: "build", id: "build", title: "build" }, api: vi.fn(), onClose: vi.fn() });
    await act(async () => root.render(element));
    return document.querySelector<HTMLPreElement>(`[data-testid="${surface === "public" ? "log-dialog-pane" : "task-log-pane"}"]`)!;
  };
  const scroll = async (pane: HTMLPreElement, position: number) => {
    await act(async () => { pane.scrollTop = position; pane.dispatchEvent(new Event("scroll")); });
  };

  it("opens at the bottom and follows appended output", async () => {
    const pane = await render(["first"]);
    expect(pane.scrollTop).toBe(800);
    height = 1_200;
    await render(["first", "next"]);
    expect(pane.scrollTop).toBe(1_000);
    expect(pane.textContent).toBe("first\nnext");
  });

  it("preserves history while output grows and resumes after returning to the bottom", async () => {
    const pane = await render(["first"]);
    await scroll(pane, 120);
    height = 1_400;
    await render(["first", "second"]);
    expect(pane.scrollTop).toBe(120);
    await scroll(pane, height - viewportHeight);
    height = 1_600;
    await render(["first", "second", "third"]);
    expect(pane.scrollTop).toBe(1_400);
  });

  it("keeps following near the bottom but pauses beyond the tolerance", async () => {
    const pane = await render(["first"]);
    await scroll(pane, height - viewportHeight - 23);
    height = 1_200;
    await render(["first", "second"]);
    expect(pane.scrollTop).toBe(1_000);
    await scroll(pane, height - viewportHeight - 24);
    height = 1_400;
    await render(["first", "second", "third"]);
    expect(pane.scrollTop).toBe(976);
  });
});
