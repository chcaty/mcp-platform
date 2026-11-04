// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { GatewayAccessPanel } from "../../../src/features/service-detail/gateway-access-panel";

const { copyText } = vi.hoisted(() => ({ copyText: vi.fn() }));
vi.mock("../../../src/lib/clipboard", () => ({ copyText }));

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  copyText.mockReset().mockResolvedValue(true);
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

it("does not show an old address's copy failure for the newly selected service", async () => {
  let finishOldCopy!: (success: boolean) => void;
  copyText.mockReturnValueOnce(new Promise<boolean>((resolve) => { finishOldCopy = resolve; }));
  const render = async (serverId: string) => {
    await act(async () => root.render(React.createElement(GatewayAccessPanel, {
      serverId, publicBaseUrl: "https://gateway.example.com",
    })));
  };
  const button = () => host.querySelector<HTMLButtonElement>('button[aria-label^="复制服务地址："]')!;
  await render("old");
  await act(async () => button().click());
  await render("new");
  expect(button().textContent).toBe("复制");
  await act(async () => finishOldCopy(false));
  expect(button().textContent).toBe("复制");
  await act(async () => button().click());
  expect(copyText).toHaveBeenLastCalledWith("https://gateway.example.com/mcp/new");
  expect(button().textContent).toBe("已复制");
});
