// @vitest-environment jsdom
import React, { act, createRef } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { DEFAULT_SIDEBAR_WIDTH, MAX_SIDEBAR_WIDTH, MIN_SIDEBAR_WIDTH, SidebarResizer } from "../../../src/app/navigation/sidebar-resizer";

it("keeps keyboard resizing, bounds and double-click reset without a floating grip", async () => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const onChange = vi.fn();
  const rootRef = createRef<HTMLDivElement>();
  try {
    await act(async () => root.render(React.createElement(SidebarResizer, { width: DEFAULT_SIDEBAR_WIDTH, rootRef, onChange })));
    const separator = host.querySelector<HTMLElement>('[role="separator"]')!;
    expect(separator.tabIndex).toBe(0);
    expect(separator.getAttribute("aria-valuenow")).toBe(String(DEFAULT_SIDEBAR_WIDTH));
    expect(separator.querySelector("svg")).toBeNull();
    for (const [key, width] of [["ArrowLeft", 250], ["ArrowRight", 270], ["Home", MIN_SIDEBAR_WIDTH], ["End", MAX_SIDEBAR_WIDTH]] as const) {
      await act(async () => separator.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true })));
      expect(onChange).toHaveBeenLastCalledWith(width);
    }
    await act(async () => separator.dispatchEvent(new MouseEvent("dblclick", { bubbles: true })));
    expect(onChange).toHaveBeenLastCalledWith(DEFAULT_SIDEBAR_WIDTH);
  } finally {
    await act(async () => root.unmount());
    host.remove();
  }
});

it.each(["pointercancel", "lostpointercapture"])("restores the announced width when a drag ends with %s", async (eventType) => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const rootRef = createRef<HTMLDivElement>();
  const onChange = vi.fn();
  const originalUserSelect = document.body.style.userSelect;
  document.body.style.userSelect = "text";
  const pointer = (type: string, clientX: number) => {
    const event = new MouseEvent(type, { bubbles: true, button: 0, clientX });
    Object.defineProperties(event, { isPrimary: { value: true }, pointerId: { value: 1 } });
    return event;
  };
  try {
    await act(async () => root.render(React.createElement("div", { ref: rootRef }, React.createElement(SidebarResizer, {
      width: DEFAULT_SIDEBAR_WIDTH, rootRef, onChange,
    }))));
    const separator = host.querySelector<HTMLElement>('[role="separator"]')!;
    Object.defineProperty(separator, "setPointerCapture", { value: vi.fn() });
    await act(async () => separator.dispatchEvent(pointer("pointerdown", 500)));
    await act(async () => separator.dispatchEvent(pointer("pointermove", 650)));
    expect(separator.getAttribute("aria-valuenow")).toBe("410");
    expect(rootRef.current?.style.getPropertyValue("--sidebar-current-w")).toBe("410px");
    await act(async () => separator.dispatchEvent(pointer(eventType, 650)));
    expect(separator.getAttribute("aria-valuenow")).toBe(String(DEFAULT_SIDEBAR_WIDTH));
    expect(rootRef.current?.style.getPropertyValue("--sidebar-current-w")).toBe(`${DEFAULT_SIDEBAR_WIDTH}px`);
    expect(document.body.style.userSelect).toBe("text");
    expect(onChange).not.toHaveBeenCalled();
  } finally {
    await act(async () => root.unmount());
    host.remove();
    document.body.style.userSelect = originalUserSelect;
  }
});
