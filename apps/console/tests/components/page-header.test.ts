import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { PageHeader } from "../../src/components/page-header";

const renderHeader = (overrides: Partial<React.ComponentProps<typeof PageHeader>> = {}) => renderToStaticMarkup(
  React.createElement(PageHeader, {
    title: "Excel Template Export",
    kind: "workspace",
    status: "connected",
    onOpenNavigation: () => undefined,
    ...overrides,
  }),
);

describe("console navigation chrome", () => {
  it("keeps the top bar compact and exposes only the current page context", () => {
    const html = renderHeader();
    expect(html).toContain("Excel Template Export");
    expect(html).toContain("已连接");
    expect(html).toContain("h-[var(--topbar-h)]");
    expect(html).not.toContain("MCP 服务");
    expect(html).not.toContain("同步能力");
    expect(html).not.toContain("max-w-[var(--ui-content-max)]");
    expect(html).not.toContain("mx-auto");
  });

  it("keeps global identity controls out of the page header", () => {
    const html = renderHeader();
    expect(html).toContain('aria-label="打开主导航"');
    expect(html).not.toContain("设置 MCP 调用身份");
  });
});
