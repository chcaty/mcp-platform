// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { FormDialog } from "../../src/components/form-dialog";
import { LogDialog } from "../../src/components/log-dialog";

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

const dialogs = [
  {
    name: "form",
    render: (description?: string) => React.createElement(FormDialog, {
      open: true, onClose: () => undefined, title: "编辑配置", description,
      children: React.createElement("input", { "aria-label": "名称" }),
    }),
  },
  {
    name: "log",
    render: (description?: string) => React.createElement(LogDialog, {
      open: true, onClose: () => undefined, title: "服务日志", description,
      kicker: "运行日志", lines: [], placeholder: "暂无日志",
    }),
  },
];

it.each(dialogs)("associates the $name dialog description and removes the association when absent", async ({ render }) => {
  const description = "只显示当前选择的记录。";
  await act(async () => root.render(render(description)));
  const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
  const descriptionIds = dialog.getAttribute("aria-describedby")?.split(/\s+/) ?? [];
  expect(descriptionIds.length).toBeGreaterThan(0);
  expect(descriptionIds.map((id) => document.getElementById(id)?.textContent).join(" ")).toBe(description);

  await act(async () => root.render(render()));
  expect(dialog.getAttribute("aria-describedby")).toBeNull();
  expect(document.body.textContent).not.toContain(description);
});
