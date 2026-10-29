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

  it("collapses optional suggestions without repeating the tool name or using warning colors", () => {
    const audit = completeReport.tools[0]!;
    const html = renderToStaticMarkup(React.createElement(ToolDeclarationsView, {
      report: { ...completeReport, warningCount: 1, warningToolCount: 1, tools: [{
        ...audit, tool: { name: "echo" }, status: "warning", warningCount: 1,
        issues: [{ code: "title", severity: "warning", title: "缺少显示标题", detail: "建议提供 title" }],
      }] },
    }));
    expect(html).toContain("1 项完善建议");
    expect(html).toContain("<details");
    expect(html).not.toContain('open=""');
    expect(html).not.toContain("<code");
    expect(html).not.toContain("text-warning");
    expect(html).toContain("建议提供 title");
    expect(html).toContain("不影响协议合规");
  });

  it("expands protocol errors by default", () => {
    const html = renderToStaticMarkup(React.createElement(ToolDeclarationsView, {
      report: { ...completeReport, errorCount: 1, tools: [{
        ...completeReport.tools[0]!, status: "error", errorCount: 1,
        issues: [{ code: "schema", severity: "error", title: "Schema 无效", detail: "必须提供对象 Schema" }],
      }] },
    }));
    expect(html).toContain('open=""');
    expect(html).toContain("1 项待修复");
    expect(html).toContain("Schema 无效");
  });
});
