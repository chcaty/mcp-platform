import type { ReadResourceResult } from "@modelcontextprotocol/client";
import { getToolUiResourceUri } from "@modelcontextprotocol/ext-apps/app-bridge";
import type { Resource, Tool } from "../model";

export const MCP_APP_MIME = "text/html;profile=mcp-app";
export const PLATFORM_CURRENT_USER_TOOL_NAME = "platform_get_current_user";

function baseUri(uri: string): string {
  return uri.split(/[?#]/, 1)[0] ?? uri;
}

export function sameAppResourceUri(left: string, right: string): boolean {
  return baseUri(left) === baseUri(right);
}

export function appResourceUri(tool?: Tool): string | undefined {
  if (!tool?._meta) return undefined;
  try {
    const uri = getToolUiResourceUri(tool as Parameters<typeof getToolUiResourceUri>[0]);
    if (uri) return uri;
    // ChatGPT metadata is a separate compatibility surface, outside MCP Apps.
    const legacy = tool._meta["openai/outputTemplate"];
    return typeof legacy === "string" && legacy.startsWith("ui://") ? legacy : undefined;
  } catch {
    return undefined;
  }
}

export function isAppOnlyTool(tool: Tool): boolean {
  const ui = tool._meta?.ui as Record<string, unknown> | undefined;
  const visibility = Array.isArray(ui?.visibility)
    ? ui.visibility.filter((value): value is string => typeof value === "string")
    : undefined;
  if (visibility) return visibility.includes("app") && !visibility.includes("model");
  return tool._meta?.["openai/visibility"] === "private";
}

export function appResourceDescriptor(tool: Tool, resources: Resource[]): Resource | undefined {
  const uri = appResourceUri(tool);
  return uri ? resources.find((resource) => resource.uri === uri || baseUri(resource.uri) === baseUri(uri)) : undefined;
}

export function appResourceContent(resource?: ReadResourceResult, expectedUri?: string) {
  for (const item of resource?.contents ?? []) {
    if (expectedUri && !sameAppResourceUri(item.uri, expectedUri)) continue;
    if ("text" in item && typeof item.text === "string") return item;
    if ("blob" in item && typeof item.blob === "string") {
      try {
        const bytes = Uint8Array.from(atob(item.blob), (char) => char.charCodeAt(0));
        return { ...item, text: new TextDecoder("utf-8", { fatal: true }).decode(bytes) };
      } catch { /* Malformed base64 or UTF-8 is not renderable HTML. */ }
    }
  }
  return undefined;
}

