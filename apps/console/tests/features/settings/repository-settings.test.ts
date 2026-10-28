// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ApiClient } from "../../../src/model";
import { RepositorySettings } from "../../../src/features/settings/repository-settings";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });

it("distinguishes a failed repository read from an empty catalog and supports retry", async () => {
  let reject!: (reason: unknown) => void;
  const first = new Promise<never>((_yes, no) => { reject = no; });
  const api = vi.fn().mockImplementationOnce(() => first).mockResolvedValue([]);
  await act(async () => root.render(React.createElement(RepositorySettings, {
    api: api as ApiClient, repositoriesManaged: true, onRepositoriesChanged: () => undefined,
  })));
  expect(host.textContent).toContain("正在加载仓库");
  expect(host.textContent).not.toContain("配置文件中暂无仓库");
  await act(async () => reject(new Error("offline")));
  expect(host.textContent).toContain("仓库加载失败");
  expect(host.textContent).not.toContain("配置文件中暂无仓库");
  const retry = Array.from(host.querySelectorAll("button")).find((button) => button.textContent === "重试加载");
  await act(async () => retry!.click());
  expect(host.textContent).toContain("配置文件中暂无仓库");
  expect(host.textContent).not.toContain("仓库加载失败");
});
