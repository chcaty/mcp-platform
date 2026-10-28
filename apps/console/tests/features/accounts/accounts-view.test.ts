// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../../../src/api";
import { AccountsView } from "../../../src/features/accounts";
import type { PlatformAccount } from "../../../src/app/platform-auth";

vi.mock("../../../src/app/platform-auth", () => ({ usePlatformAuth: () => ({ account: { id: "admin" } }) }));

const account: PlatformAccount = {
  id: "project-1", username: "project-one", displayName: "项目一", role: "project",
  enabled: true, mcpIds: ["weather"], createdAt: "2026-10-01T00:00:00Z", updatedAt: "2026-10-01T00:00:00Z",
};
let host: HTMLDivElement;
let root: Root;
const api: ApiClient = async <T,>() => [account] as T;

async function click(label: string) {
  const button = [...document.querySelectorAll("button")].find((item) => item.textContent?.trim() === label);
  expect(button).toBeDefined();
  await act(async () => { button!.click(); });
}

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

describe("account settings page", () => {
  it("keeps the account list visible and opens creation or editing in a dialog", async () => {
    await act(async () => root.render(React.createElement(AccountsView, { api })));
    expect(host.textContent).toContain("项目一");
    expect(host.textContent).toContain("可访问：weather");
    expect(document.querySelector('[role="dialog"]')).toBeNull();

    await click("新增账号");
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain("创建账号");
    expect(document.querySelector<HTMLInputElement>('[role="dialog"] input[placeholder="登录账号"]')?.value).toBe("");

    await click("取消");
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull());
    await click("编辑");
    expect(document.querySelector<HTMLInputElement>('[role="dialog"] input[placeholder="登录账号"]')?.value).toBe("project-one");
    expect(document.querySelector<HTMLInputElement>('[role="dialog"] input[placeholder="weather-mcp, order-mcp"]')?.value).toBe("weather");
  });
});
