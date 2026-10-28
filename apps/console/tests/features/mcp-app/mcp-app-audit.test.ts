import { describe, expect, it } from "vitest";
import type { CallToolResult, ReadResourceResult } from "@modelcontextprotocol/client";
import type { Resource, Tool } from "../../../src/model";
import { auditMcpApp } from "../../../src/features/mcp-app/mcp-app-audit";
import { MCP_APP_MIME } from "../../../src/lib/mcp-capabilities";
import { cspPolicy, injectCsp, isToolCallableByApp } from "../../../src/features/mcp-app/mcp-app-host";

const uri = "ui://test/review.html?build=2";
const tool: Tool = {
  name: "open_review",
  title: "打开审核界面",
  description: "打开测试审核界面。",
  inputSchema: { type: "object", additionalProperties: false },
  outputSchema: {
    type: "object",
    properties: { ready: { type: "boolean" } },
    required: ["ready"],
    additionalProperties: false,
  },
  _meta: { ui: { resourceUri: uri, visibility: ["model", "app"] } },
};
const resources: Resource[] = [{
  uri: "ui://test/review.html",
  name: "review",
  title: "审核界面",
  description: "用于验证 MCP App Host 交互。",
  mimeType: MCP_APP_MIME,
}];
const readResult = {
  contents: [{
    uri: "ui://test/review.html",
    mimeType: MCP_APP_MIME,
    text: "<!doctype html><html><head></head><body>ready</body></html>",
    _meta: { ui: { csp: { connectDomains: [], resourceDomains: [], frameDomains: [], baseUriDomains: [] }, permissions: {}, prefersBorder: true } },
  }],
} as ReadResourceResult;

describe("MCP App declaration and runtime audit", () => {
  it("accepts a complete App resource and matching structured output", () => {
    const result = { content: [{ type: "text", text: "ready" }], structuredContent: { ready: true } } as CallToolResult;
    expect(auditMcpApp(tool, resources, readResult, result)).toEqual({ status: "complete", issues: [] });
  });

  it("reports resource and structured output problems", () => {
    const broken = {
      contents: [{ uri: "ui://test/other.html", mimeType: "text/html", text: "<p>bad</p>", _meta: { ui: { permissions: [] } } }],
    } as unknown as ReadResourceResult;
    const result = { content: [], structuredContent: { ready: "yes" } } as unknown as CallToolResult;
    const audit = auditMcpApp(tool, resources, broken, result);
    expect(audit.status).toBe("error");
    expect(audit.issues.map((issue) => issue.message).join("\n")).toMatch(/MIME|URI|permissions|outputSchema/);
  });

  it("rejects malformed resource security metadata", () => {
    const broken = {
      contents: [{ uri: "ui://test/review.html", mimeType: MCP_APP_MIME, text: "<p>bad</p>", _meta: { ui: { csp: { connectDomains: "https://api.example.com" } } } }],
    } as unknown as ReadResourceResult;
    expect(auditMcpApp(tool, resources, broken).issues.map((issue) => issue.message).join("\n")).toContain("MCP Apps Schema");
  });

  it("enforces tool visibility for App-originated calls", () => {
    expect(isToolCallableByApp({ ...tool, _meta: { ui: { visibility: ["model"] } } })).toBe(false);
    expect(isToolCallableByApp({ ...tool, _meta: { ui: { visibility: ["app"] } } })).toBe(true);
    expect(isToolCallableByApp({ ...tool, _meta: undefined })).toBe(true);
    expect(isToolCallableByApp({ ...tool, _meta: { ui: { visibility: ["private"] } } })).toBe(false);
  });
});

describe("MCP App iframe CSP", () => {
  it("denies undeclared connections and frames", () => {
    const policy = cspPolicy();
    expect(policy).toContain("default-src 'none'");
    expect(policy).toContain("connect-src 'none'");
    expect(policy).toContain("frame-src 'none'");
    expect(policy).toContain("base-uri 'self'");
  });

  it("includes only valid declared origins and injects the policy into head", () => {
    const policy = cspPolicy({
      connectDomains: ["https://api.example.com", "javascript:alert(1)"],
      resourceDomains: ["https://cdn.example.com"],
      frameDomains: [],
      baseUriDomains: [],
    });
    expect(policy).toContain("connect-src https://api.example.com");
    expect(policy).toContain("script-src 'unsafe-inline' https://cdn.example.com");
    expect(policy).not.toContain("javascript:");
    expect(injectCsp("<html><head><title>App</title></head></html>", {})).toMatch(/^<!doctype html><meta http-equiv="Content-Security-Policy"/);
  });

  it.each([
    '<!-- <head> --><html><head><script>fetch("https://undeclared.example")</script></head></html>',
    '<script>const tag = "<head>";</script><head></head>',
    '<img src="https://undeclared.example/pixel"><head></head>',
    '<!doctype html><html><head></head><body>App</body></html>',
  ])("places the enforced policy before any untrusted HTML: %s", (html) => {
    const secured = injectCsp(html);
    expect(secured).toMatch(/^<!doctype html><meta http-equiv="Content-Security-Policy" content="/);
    expect(secured).toContain("connect-src 'none'");
    expect(secured.indexOf(html)).toBeGreaterThan(secured.indexOf("<meta "));
    expect(secured.endsWith(html)).toBe(true);
  });
});
