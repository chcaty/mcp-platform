// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { SkillMarkdown } from "../../../src/features/skills/skill-markdown";
import { SkillFileViewer } from "../../../src/features/skills/skill-file-viewer";
import { HtmlPreview } from "../../../src/components/html-preview";
import type { SkillDetail } from "../../../src/model";
import { managementQueries } from "../../helpers/management-queries";

(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const host = document.createElement("div");
document.body.append(host);
let root = createRoot(host);
afterEach(async () => { await act(async () => root.unmount()); root = createRoot(host); vi.restoreAllMocks(); });
const detail: SkillDetail = { skill: { id: "id", source: "local", repoId: "local", path: "review", name: "review", description: "review", commit: "local-123" }, body: "", files: [{ path: "SKILL.md", size: 1 }, { path: "guide.md", size: 1 }] };
const api = async () => { throw Error("unexpected fetch"); };
async function renderHtml() {
  await act(async () => root.render(managementQueries(React.createElement(SkillFileViewer, { api, scope: "test", detail, file: "demo.html", body: "<h1>Example</h1>", onOpenFile: vi.fn() }))));
  await vi.waitFor(async () => {
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
    expect(host.querySelector("iframe")).not.toBeNull();
  });
}

it("builds searchable sections from rendered headings, with duplicate and Chinese anchors", async () => {
  await act(async () => root.render(React.createElement(SkillMarkdown, { api, scope: "test", detail, file: "SKILL.md", onOpenFile: vi.fn(),
    body: '# 介绍\n\n## 安装\n\n## 安装\n\n```python\n# Not a section\n```\n\n[跳转](#安装-1)' })));
  const headings = [...host.querySelectorAll("h1,h2")];
  expect(headings).toHaveLength(3);
  expect(new Set(headings.map((heading) => heading.id)).size).toBe(3);
  expect(host.querySelector("nav")?.textContent).not.toContain("Not a section");
  await act(async () => [...host.querySelectorAll("button")].find((button) => button.textContent === "跳转")!.click());
  expect(document.activeElement).toBe(headings[2]);
  const input = host.querySelector<HTMLInputElement>('input[aria-label="查找章节"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "介绍");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(host.querySelectorAll("nav button")).toHaveLength(1);
});

it("retains fragments when opening another document and locates its requested heading", async () => {
  const onOpenFile = vi.fn();
  await act(async () => root.render(React.createElement(SkillMarkdown, { api, scope: "test", detail, file: "SKILL.md", onOpenFile, body: '[参考](guide.md#用法)' })));
  await act(async () => host.querySelector("button")!.click());
  expect(onOpenFile).toHaveBeenCalledWith("guide.md", encodeURIComponent("用法"));
  await act(async () => root.render(React.createElement(SkillMarkdown, { api, scope: "test", detail, file: "guide.md", onOpenFile, body: '# 说明\n\n## 用法', fragment: encodeURIComponent("用法") })));
  expect(document.activeElement).toBe(host.querySelector("h2"));
});

it("opens interactive HTML with source and fullscreen controls", async () => {
  await renderHtml();
  expect(host.querySelector("iframe")?.getAttribute("srcdoc")).toContain("<h1>Example</h1>");
  expect([...host.querySelectorAll("button")].map((button) => button.textContent)).toEqual(["预览", "源码", "全屏"]);
  expect(host.querySelector('[aria-pressed="true"]')?.textContent).toBe("预览");
  expect(host.querySelector("iframe")?.getAttribute("sandbox")).toContain("allow-scripts");
  expect(host.querySelector("iframe")?.getAttribute("sandbox")).not.toContain("allow-same-origin");
});

it("keeps the HTML document mounted across fullscreen and exits with Escape", async () => {
  await renderHtml();
  const frame = host.querySelector("iframe");
  await act(async () => [...host.querySelectorAll("button")].find((button) => button.textContent === "全屏")!.click());
  expect(host.querySelector("iframe")).toBe(frame);
  expect(document.body.style.overflow).toBe("hidden");
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === "退出全屏")).toBe(true);
  await act(async () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(document.body.style.overflow).toBe("");
  expect(host.querySelector("iframe")).toBe(frame);
});

it("restricts static resource previews to the sizing bootstrap", async () => {
  await act(async () => root.render(React.createElement(HtmlPreview, { html: '<script>parent.location="/"</script>', title: "demo" })));
  expect(host.querySelector("iframe")?.getAttribute("sandbox")).toBe("allow-scripts");
  expect(host.querySelector("iframe")?.getAttribute("srcdoc")).toContain("script-src 'nonce-");
});

it("accepts height updates only from the current preview document", async () => {
  const render = (html: string) => act(async () => root.render(React.createElement(HtmlPreview, { html, title: "interactive", interactive: true })));
  await render("<h1>First</h1>");
  const frame = host.querySelector("iframe")!;
  const token = /nonce="([^"]+)"/.exec(frame.getAttribute("srcdoc")!)![1];
  const message = (source: Window | null, documentToken: string, height: number) => act(async () => {
    window.dispatchEvent(new MessageEvent("message", { source, data: { type: "html-preview:size", token: documentToken, height } }));
  });
  await message(window, token!, 2000);
  await message(frame.contentWindow, "unrelated-document", 2000);
  await message(frame.contentWindow, token!, Number.NaN);
  expect(frame.style.height).toBe("520px");
  await message(frame.contentWindow, token!, 1400);
  expect(frame.style.height).toBe("1400px");
  await render("<h1>Second</h1>");
  await message(frame.contentWindow, token!, 3000);
  expect(frame.style.height).toBe("520px");
});
