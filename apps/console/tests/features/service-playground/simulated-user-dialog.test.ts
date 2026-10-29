// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SimulatedUserDialog } from "../../../src/features/service-playground/simulated-user-dialog";

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
const userResult = { structuredContent: { subject: "user-1", username: "Alice", roles: [], groups: [] } };
async function click(text: string) {
  const button = [...document.querySelectorAll("button")].find((item) => item.textContent === text);
  expect(button).toBeDefined();
  await act(async () => button!.click());
}
const props = () => ({
  open: true, draft: "candidate", currentIdentityLabel: "Current user",
  onDraftChange: vi.fn(), onClose: vi.fn(), onClear: vi.fn(), onSave: vi.fn(),
  onTestCurrentUser: vi.fn(async () => userResult),
});

it("masks the token, verifies without saving, and keeps raw details collapsed", async () => {
  const options = props();
  await act(async () => root.render(React.createElement(SimulatedUserDialog, options)));
  expect(document.querySelector<HTMLInputElement>("#simulated-user-token")?.type).toBe("password");
  await act(async () => document.querySelector<HTMLButtonElement>('[aria-label="显示 Token"]')!.click());
  expect(document.querySelector<HTMLInputElement>("#simulated-user-token")?.type).toBe("text");
  await click("验证身份");
  expect(options.onTestCurrentUser).toHaveBeenCalledWith("candidate");
  expect(document.querySelector('[role="status"]')?.textContent).toContain("Alice");
  expect(document.querySelector("details")?.open).toBe(false);
  expect(options.onSave).not.toHaveBeenCalled();
  await click("应用身份");
  expect(options.onSave).toHaveBeenCalledOnce();
});

it("ignores a verification result after editing the token", async () => {
  let resolve!: (value: typeof userResult) => void;
  const options = { ...props(), onTestCurrentUser: vi.fn(() => new Promise<typeof userResult>((done) => { resolve = done; })) };
  await act(async () => root.render(React.createElement(SimulatedUserDialog, options)));
  await click("验证身份");
  await act(async () => root.render(React.createElement(SimulatedUserDialog, { ...options, draft: "different" })));
  await act(async () => resolve(userResult));
  expect(document.querySelector('[role="status"]')).toBeNull();
  expect(document.querySelector("details")).toBeNull();
  expect([...document.querySelectorAll("button")].find((item) => item.textContent === "验证身份")?.disabled).toBe(false);
});

it("shows invalid gateway results as errors rather than verified identities", async () => {
  await act(async () => root.render(React.createElement(SimulatedUserDialog, {
    ...props(), onTestCurrentUser: async () => ({ structuredContent: {} }),
  })));
  await click("验证身份");
  expect(document.querySelector('[role="alert"]')?.textContent).toContain("有效的用户身份");
  expect(document.querySelector('[role="status"]')).toBeNull();
});
