import { describe, expect, it } from "vitest";
import type { Tool } from "../../../src/model";
import { auditToolDeclarations } from "../../../src/features/tool-declarations/audit";

const completeTool = (overrides: Partial<Tool> = {}): Tool => ({
  name: "inventory.lookup",
  title: "查询库存",
  description: "按 SKU 查询可用库存。",
  inputSchema: {
    type: "object",
    properties: { sku: { type: "string", description: "商品 SKU" } },
    required: ["sku"],
    additionalProperties: false,
  },
  outputSchema: {
    type: "object",
    properties: { available: { type: "integer" } },
    required: ["available"],
    additionalProperties: false,
  },
  annotations: {
    readOnlyHint: true,
    destructiveHint: false,
    idempotentHint: true,
    openWorldHint: false,
  },
  ...overrides,
});

describe("hosted tool declaration audit", () => {
  it("recognizes a complete declaration", () => {
    const report = auditToolDeclarations([completeTool()]);
    expect(report).toMatchObject({ total: 1, compliantCount: 1, completeCount: 1, errorCount: 0, warningCount: 0 });
    expect(report.tools[0]?.status).toBe("complete");
  });

  it("separates protocol errors from optional completeness advice", () => {
    const report = auditToolDeclarations([{
      name: "bad tool name",
      inputSchema: {
        type: "array",
        properties: { value: { type: "string" } },
        required: ["missing"],
      },
    }]);
    const codes = report.tools[0]?.issues.map((entry) => entry.code);
    expect(codes).toEqual(expect.arrayContaining(["tool-name", "input-schema-type", "required-property", "tool-title", "tool-description", "output-schema", "annotations"]));
    expect(report).toMatchObject({ compliantCount: 0, completeCount: 0, errorToolCount: 1 });
  });

  it("detects duplicate tool names across the service", () => {
    const report = auditToolDeclarations([completeTool(), completeTool({ title: "另一个工具" })]);
    expect(report.errorToolCount).toBe(2);
    expect(report.tools.every((entry) => entry.issues.some((issue) => issue.code === "tool-name-duplicate"))).toBe(true);
  });

  it("validates x-mcp-header names, primitive types and uniqueness", () => {
    const report = auditToolDeclarations([completeTool({
      inputSchema: {
        type: "object",
        additionalProperties: false,
        properties: {
          tenant: { type: "string", description: "租户", "x-mcp-header": "X-Tenant" },
          duplicate: { type: "integer", description: "重复请求头", "x-mcp-header": "x-tenant" },
          invalid: { type: "object", description: "无效请求头", "x-mcp-header": "Bad Header" },
          nested: { type: "array", description: "数组", items: { type: "string", "x-mcp-header": "X-Item" } },
        },
      },
    })]);
    const codes = report.tools[0]?.issues.map((entry) => entry.code);
    expect(codes).toEqual(expect.arrayContaining(["header-duplicate", "header-name", "header-type", "header-unreachable"]));
  });

  it("validates MCP App metadata when it is declared", () => {
    const report = auditToolDeclarations([completeTool({
      _meta: { ui: { resourceUri: "https://example.com/app", visibility: ["model", "private"] } },
    })]);
    const codes = report.tools[0]?.issues.map((entry) => entry.code);
    expect(codes).toEqual(expect.arrayContaining(["app-resource-uri", "app-visibility"]));
  });
});
