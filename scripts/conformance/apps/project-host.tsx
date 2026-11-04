import React from "react";
import { createRoot } from "react-dom/client";
import { McpAppFrame } from "../../../apps/console/src/features/mcp-app/mcp-app-frame";
import type { ApiClient, ServerSnapshot, Tool } from "../../../apps/console/src/model";

type ObservedCall = { path: string; body?: unknown; hasAbortSignal: boolean };
declare global {
  interface Window {
    appsHostEvidence: { calls: ObservedCall[]; html: string };
  }
}

const evidence = window.appsHostEvidence;
const uri = "ui://get-time/mcp-app.html";
const tool: Tool = {
  name: "get-time",
  title: "Official integration App",
  description: "Official ext-apps integration fixture",
  inputSchema: { type: "object", properties: {} },
  outputSchema: { type: "object", properties: { time: { type: "string" } }, required: ["time"] },
  annotations: { readOnlyHint: true, idempotentHint: true, destructiveHint: false, openWorldHint: false },
  _meta: { ui: { resourceUri: uri } },
};
const server: ServerSnapshot = {
  id: "official-host/service",
  config: { displayName: "Official fixture", transport: "http", enabled: true, expose: false },
  status: "connected",
  tools: [tool],
  resources: [{ uri, name: "Official integration View", mimeType: "text/html;profile=mcp-app" }],
  prompts: [],
};
let calls = 0;

// Only the Manager HTTP edge is a fixture. The production frame, bridge,
// permission checks, display lifecycle and download confirmation remain real.
const api: ApiClient = async <T,>(path: string, init?: RequestInit): Promise<T> => {
  const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
  evidence.calls.push({ path, body, hasAbortSignal: init?.signal instanceof AbortSignal });
  if (path.endsWith("/tools/get-time/call")) {
    const time = `official-fixture-${++calls}`;
    return { content: [{ type: "text", text: JSON.stringify({ time }) }], structuredContent: { time } } as T;
  }
  if (path.endsWith("/resources/read") && body?.uri === "resource:///sample-report.txt") {
    return { contents: [{ uri: body.uri, mimeType: "text/plain", text: "Official fixture resource download" }] } as T;
  }
  throw new Error(`Unexpected fixture API request: ${path}`);
};

createRoot(document.getElementById("root")!).render(<McpAppFrame
  api={api}
  server={server}
  tools={[tool]}
  selectedTool={tool}
  onSelect={() => undefined}
  resource={{ contents: [{ uri, mimeType: "text/html;profile=mcp-app", text: evidence.html }] }}
/>);
