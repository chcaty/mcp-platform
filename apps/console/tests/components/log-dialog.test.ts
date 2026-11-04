import { readFileSync } from "node:fs";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { LOG_DIALOG_PANEL_CLASS, LogDialogBody } from "../../src/components/log-dialog";

const source = (relative: string) => readFileSync(new URL(relative, import.meta.url), "utf8");

const render = (props: Partial<React.ComponentProps<typeof LogDialogBody>> = {}) => renderToStaticMarkup(
  React.createElement(LogDialogBody, {
    kicker: "构建日志",
    title: "weather",
    lines: [],
    placeholder: "暂无日志输出。",
    onClose: () => undefined,
    ...props,
  }),
);

/** The pane's opening tag, i.e. the element that carries the log. */
const paneTag = (html: string) => {
  const start = html.indexOf('data-testid="log-dialog-pane"');
  return html.slice(start, html.indexOf(">", start));
};

describe("repository log popup", () => {
  it("prints the log inside the popup instead of the record card", () => {
    const html = render({ lines: ["[build] start registry.local/mcp/weather:1", "[build] done"], subtitle: "repo · commit abc123" });
    const pane = paneTag(html);
    expect(html).toContain("[build] start registry.local/mcp/weather:1");
    expect(html).toContain("[build] done");
    expect(html).toContain("repo · commit abc123");
    // The pane owns the scrolling so the popup keeps its shape.
    expect(pane).toContain("overflow-auto");
    expect(pane).toContain("whitespace-pre-wrap");
  });

  it("opens every log at one fixed size instead of sizing to the output", () => {
    // A single exported size is what makes the build log and the container log
    // indistinguishable; per-call dimensions would drift apart again. The exact
    // pixels are a design choice (`fix ui` last resized it), so pin the *shape*
    // — a fixed pixel size with viewport-relative caps — and let the call sites
    // below prove they all share it.
    expect(LOG_DIALOG_PANEL_CLASS).toMatch(/^h-\[\d+px\] w-\[\d+px\] max-h-\[calc\(100vh-\d+px\)\] max-w-\[calc\(100vw-\d+px\)\]$/);
    // …and it belongs to the modal panel, which the log pane then fills.
    const dialog = source("../../src/components/log-dialog.tsx");
    const panel = dialog.slice(dialog.indexOf("<DialogPanel"), dialog.indexOf(">", dialog.indexOf("<DialogPanel")));
    expect(panel).toContain("LOG_DIALOG_PANEL_CLASS");
    expect(dialog).toMatch(/className="[^"]*min-h-0 flex-1 overflow-auto/);
  });

  it("escapes log output and explains an empty pane", () => {
    const html = render({ lines: ["<script>alert(1)</script>"] });
    expect(html).not.toContain("<script>alert(1)</script>");
    expect(html).toContain("&lt;script&gt;");
    expect(render()).toContain("暂无日志输出。");
    expect(render({ busy: true })).toContain("读取中…");
  });

  it("keeps the deployment log's liveness and close affordances", () => {
    const html = render({ kicker: "容器日志", title: "weather", footer: "每 3 秒自动刷新（仅取最后 500 行）。" });
    expect(html).toContain("容器日志");
    expect(html).toContain("每 3 秒自动刷新（仅取最后 500 行）。");
    expect(html).toContain('aria-label="关闭容器日志"');
    expect(html).toContain("关闭");
  });

  it("keeps diagnostic details visible while refreshing", () => {
    const html = render({ busy: true, footer: "读取失败：connection reset · 仅显示最近 2000 行" });
    expect(html).toContain("读取中…");
    expect(html).toContain("读取失败：connection reset");
    expect(html).toContain("仅显示最近 2000 行");
  });

  it("keeps repository activity logs in their designated surfaces", () => {
    const builds = source("../../src/features/repositories/builds/builds-panel.tsx");
    expect(builds).toContain('from "../../../components/log-dialog"');
    expect(builds).toContain("<LogDialog");

    // Deployment records open the instance's runtime output in the shared log
    // popup rather than growing a second inline viewer (the `fix ui` rework
    // replaced the “连接与运行” pointer with this button).
    const deployments = source("../../src/features/repositories/deployments/deployments-panel.tsx");
    expect(source("../../src/features/repositories/deployments/deployment-record.tsx")).toContain("运行日志");
    expect(deployments).toContain("onOpenLog");
    for (const panel of [builds, deployments]) {
      expect(panel).not.toContain("max-h-96 w-full overflow-auto");
      expect(panel).not.toContain("收起日志");
    }
  });

  it("sizes the live task popup the same as the log viewers", () => {
    // 构建/部署开始时弹出的实时日志窗也属于同一类弹窗：三处共用一个尺寸，
    // 才不会出现“点部署弹出 860 宽、点查看日志弹出 880 宽”。
    const taskDialog = source("../../src/features/repositories/task-dialog.tsx");
    expect(taskDialog).toContain('from "../../components/log-dialog"');
    expect(taskDialog).toContain("<LogDialog");
    expect(taskDialog).not.toContain("<DialogPanel");
    expect(taskDialog).not.toContain("max-h-[min(84vh,760px)]");
  });

  it("opens build and deployment settings in a modal instead of below the roster", () => {
    // 选中服务后构建与部署设置在弹窗里打开：列表下方不再展开详情面板，
    // 弹窗尺寸与日志窗一致（共用一个 880×620）。
    const workspace = source("../../src/features/repositories/mcp-workspace.tsx");
    const publish = source("../../src/features/repositories/mcp-publish-dialog.tsx");
    expect(workspace).not.toContain("高级发布设置");
    expect(publish).toContain('closeLabel="关闭构建与部署设置"');
    expect(publish).toContain("panelClassName={LOG_DIALOG_PANEL_CLASS}");
    expect(publish).toContain("<FormDialog");
  });
});
