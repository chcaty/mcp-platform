import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { InlineNotice } from "../../src/components/inline-notice";
import { PageIntro } from "../../src/components/page-intro";

describe("shared console UI primitives", () => {
  it("keeps page identity and actions in one semantic header", () => {
    const html = renderToStaticMarkup(React.createElement(PageIntro, {
      eyebrow: "工具发布",
      title: "独立 MCP 入口",
      description: "组合已注册工具",
      actions: React.createElement("button", null, "新建"),
    }));
    expect(html).toContain("<header");
    expect(html).toContain("工具发布");
    expect(html).toContain("独立 MCP 入口");
    expect(html).toContain("新建");
  });

  it("announces errors immediately and gives dismissible notices a label", () => {
    const danger = renderToStaticMarkup(React.createElement(InlineNotice, { tone: "danger", children: "保存失败" }));
    const success = renderToStaticMarkup(React.createElement(InlineNotice, { tone: "success", onDismiss: () => undefined, children: "保存成功" }));
    expect(danger).toContain('role="alert"');
    expect(danger).toContain('aria-live="assertive"');
    expect(success).toContain('role="status"');
    expect(success).toContain('aria-label="关闭通知"');
  });
});
