import type { ReadResourceResult } from "@modelcontextprotocol/client";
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
  const ui = tool._meta.ui as Record<string, unknown> | undefined;
  if (typeof ui?.resourceUri === "string") return ui.resourceUri;
  const modern = tool._meta["ui/resourceUri"];
  const legacy = tool._meta["openai/outputTemplate"];
  return typeof modern === "string" ? modern : typeof legacy === "string" ? legacy : undefined;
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
  const contents = resource?.contents.filter((item): item is Extract<typeof item, { text: string }> => "text" in item && typeof item.text === "string") ?? [];
  return expectedUri ? contents.find((item) => sameAppResourceUri(item.uri, expectedUri)) : contents[0];
}

