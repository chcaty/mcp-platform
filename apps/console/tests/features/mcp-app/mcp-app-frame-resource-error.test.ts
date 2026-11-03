import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { McpAppFrame } from "../../../src/features/mcp-app/mcp-app-frame";
import type { ServerSnapshot, Tool } from "../../../src/model";

const appTool: Tool = {
  name: "render_invoice",
  _meta: { ui: { resourceUri: "ui://invoice/view.html" } },
};

/** The same App, but declaring an argument — which routes it to the launch pane. */
const appToolWithArgument: Tool = {
  ...appTool,
  inputSchema: { type: "object", properties: { invoiceId: { type: "string" } } },
};

const server: ServerSnapshot = {
  id: "billing",
  config: { displayName: "Billing", transport: "http", enabled: true, expose: false },
  status: "connected",
  tools: [appTool],
  resources: [{ uri: "ui://invoice/view.html", mimeType: "text/html;profile=mcp-app" }],
  prompts: [],
};

const api = async () => { throw new Error("not called during render"); };

const render = (resourceError?: string, tool: Tool = appTool) => renderToStaticMarkup(React.createElement(McpAppFrame, {
  resourceError,
  server: { ...server, tools: [tool] },
  api,
  tools: [tool],
  selectedTool: tool,
  onSelect: () => undefined,
}));

describe("MCP App panel resource-read failure", () => {
  it("offers an enabled manual launch for an idle zero-argument App", () => {
    // Stop returns the mounted panel to the same idle state. A zero-field App
    // must retain this action even after its one automatic launch was consumed.
    const html = renderToStaticMarkup(React.createElement(McpAppFrame, {
      server, api, tools: [appTool], selectedTool: appTool, onSelect: () => undefined,
      resource: { contents: [{ uri: "ui://invoice/view.html", mimeType: "text/html;profile=mcp-app", text: "<html><head></head><body>Invoice</body></html>" }] },
    }));
    const button = html.match(/<button[^>]*class="primary-button compact"[^>]*>[\s\S]*?启动 App<\/button>/)?.[0];
    expect(button).toBeDefined();
    expect(button).not.toContain("disabled");
  });

  it("offers the same launch action for valid blob HTML", () => {
    const html = renderToStaticMarkup(React.createElement(McpAppFrame, {
      server, api, tools: [appTool], selectedTool: appTool, onSelect: () => undefined,
      resource: { contents: [{ uri: "ui://invoice/view.html", mimeType: "text/html;profile=mcp-app", blob: Buffer.from("<html><body>Invoice</body></html>").toString("base64") }] },
    }));
    expect(html.match(/<button[^>]*class="primary-button compact"[^>]*>/)?.[0]).not.toContain("disabled");
  });

  it("shows the failure inline, without taking over the panel", () => {
    const html = render("MCP service not found");
    expect(html).toContain("UI 资源读取失败：");
    expect(html).toContain("MCP service not found");
    // The panel keeps its own status block: one server failing must not replace
    // the whole view (and must not reach the console-wide error banner). The
    // compatibility panel belongs to the launch/运行 panes, so it is not part of
    // this idle placeholder — the status strip is.
    expect(html).toContain("等待启动");
    expect(html).toContain('role="alert"');
  });

  it("renders no failure banner when the read succeeded", () => {
    expect(render()).not.toContain("UI 资源读取失败");
  });

  it("keeps the compatibility panel in the launch pane, next to the failure", () => {
    // An App that declares an argument opens the launch pane instead of the idle
    // placeholder, and that pane carries the compatibility verdict — so a failed
    // UI resource read never hides the audit the user needs to act on.
    const html = render("MCP service not found", appToolWithArgument);
    expect(html).toContain("启动参数");
    expect(html).toContain("兼容性检查");
    expect(html).toContain("UI 资源读取失败：");
  });
});
