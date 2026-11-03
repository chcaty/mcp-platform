import type { ReadResourceResult, Tool as McpTool } from "@modelcontextprotocol/client";
import {
  McpUiResourceMetaSchema, McpUiToolMetaSchema,
  type McpUiAppCapabilities, type McpUiDisplayMode, type McpUiHostContext, type McpUiResourceMeta,
} from "@modelcontextprotocol/ext-apps/app-bridge";
import type { Tool } from "../../model";
import { appResourceContent } from "../../lib/mcp-capabilities";

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

export function resourceMeta(resource: ReadResourceResult | undefined, expectedUri: string | undefined): { meta: McpUiResourceMeta; valid: boolean } {
  const ui = asRecord(appResourceContent(resource, expectedUri)?._meta?.ui);
  if (!ui) return { meta: {}, valid: true };
  const parsed = McpUiResourceMetaSchema.safeParse(ui);
  return parsed.success ? { meta: parsed.data, valid: true } : { meta: {}, valid: false };
}

export function sandboxUrl(baseUrl: string, hostOrigin: string): string {
  const url = new URL(baseUrl);
  if (!/^https?:$/.test(url.protocol) || url.username || url.password || url.origin === new URL(hostOrigin).origin) {
    throw new Error("MCP App 需要与 Console 不同的 HTTP(S) Gateway origin，请检查 GATEWAY_PUBLIC_BASE_URL。");
  }
  if (new URL(hostOrigin).protocol === "https:" && url.protocol !== "https:") {
    throw new Error("HTTPS Console 需要 HTTPS MCP App 沙箱入口。");
  }
  url.hash = "";
  return url.toString();
}

export function appSupportsDisplayMode(capabilities: McpUiAppCapabilities | undefined, mode: McpUiDisplayMode): boolean {
  return capabilities?.availableDisplayModes?.includes(mode) ?? true;
}

export function hostContext(tool: Tool, displayMode: McpUiDisplayMode, frame?: HTMLIFrameElement | null): McpUiHostContext {
  const touch = navigator.maxTouchPoints > 0;
  return {
    toolInfo: { tool: tool as unknown as McpTool },
    theme: window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light",
    displayMode,
    availableDisplayModes: ["inline", "fullscreen"],
    containerDimensions: { maxWidth: frame?.clientWidth || 1_200, maxHeight: displayMode === "fullscreen" ? frame?.clientHeight || window.innerHeight : 900 },
    locale: navigator.language,
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    userAgent: navigator.userAgent,
    platform: touch && window.innerWidth < 768 ? "mobile" : "web",
    deviceCapabilities: { touch, hover: window.matchMedia("(hover: hover)").matches },
  };
}

export function downloadName(uri: string): string {
  try { return decodeURIComponent(new URL(uri).pathname.split("/").pop() || "download"); }
  catch { return uri.split("/").pop() || "download"; }
}

export function isToolCallableByApp(tool: Tool): boolean {
  const ui = tool._meta?.ui;
  if (ui === undefined) return true;
  const parsed = McpUiToolMetaSchema.safeParse(ui);
  return parsed.success && (parsed.data.visibility?.includes("app") ?? true);
}
