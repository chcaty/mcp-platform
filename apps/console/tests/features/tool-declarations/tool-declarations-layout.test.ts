import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ToolDeclarationsView } from "../../../src/features/tool-declarations";
import type { Tool } from "../../../src/model";
import type { ToolDeclarationReport } from "../../../src/features/tool-declarations/audit";

const completeReport: ToolDeclarationReport = {
  tools: [{
    tool: { name: "query_data", title: "查询数据" } as Tool,
    status: "complete", issues: [], errorCount: 0, warningCount: 0,
    parameterCount: 2, requiredCount: 2, hasOutputSchema: true, hasAnnotations: true,
  }],
  total: 1, compliantCount: 1, completeCount: 1,
  errorToolCount: 0, warningToolCount: 0, errorCount: 0, warningCount: 0,
};

describe("tool declaration page layout", () => {
  it("uses full-width cards like the connection tab without nested status cards", () => {
    const html = renderToStaticMarkup(React.createElement(ToolDeclarationsView, { report: completeReport }));
    expect(html).toContain('aria-label="工具声明检查结果"');
    expect(html).toContain("panel flex items-center");
    expect(html).toContain("能力完整性检查");
    expect(html).toContain("查询数据");
    expect(html).toContain("panel min-w-0");
    expect(html).not.toContain("bg-success-soft");
    expect(html).not.toContain("名称、Schema、说明和行为注解均已声明");
  });

  it("keeps the section heading when there are no tools", () => {
    const html = renderToStaticMarkup(React.createElement(ToolDeclarationsView, {
      report: { ...completeReport, tools: [], total: 0 },
    }));
    expect(html).toContain("能力完整性检查");
    expect(html).toContain("没有可检查的工具");
  });
});
