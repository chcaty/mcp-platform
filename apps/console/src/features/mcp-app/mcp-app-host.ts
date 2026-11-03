import type { ReadResourceResult, Tool as McpTool } from "@modelcontextprotocol/client";
import {
  McpUiResourceMetaSchema, McpUiToolMetaSchema,
  type McpUiAppCapabilities, type McpUiDisplayMode, type McpUiHostContext, type McpUiResourceCsp, type McpUiResourceMeta,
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

function safeCspSources(values?: string[]): string[] {
  return Array.isArray(values) ? values.filter((value) => /^(https?|wss?):\/\/(\*\.)?[a-z0-9.-]+(?::\d+)?$/i.test(value)) : [];
}

export function cspPolicy(csp?: McpUiResourceCsp): string {
  const resources = safeCspSources(csp?.resourceDomains);
  const connect = safeCspSources(csp?.connectDomains);
  const frames = safeCspSources(csp?.frameDomains);
  const bases = safeCspSources(csp?.baseUriDomains);
  const sources = (values: string[]) => values.length ? values.join(" ") : "'none'";
  return [
    "default-src 'none'",
    `connect-src ${sources(connect)}`,
    `script-src 'unsafe-inline' ${resources.join(" ")}`.trim(),
    `style-src 'unsafe-inline' ${resources.join(" ")}`.trim(),
    `img-src data: blob: ${resources.join(" ")}`.trim(),
    `font-src data: ${resources.join(" ")}`.trim(),
    `media-src blob: ${resources.join(" ")}`.trim(),
    `frame-src ${sources(frames)}`,
    `base-uri ${bases.length ? bases.join(" ") : "'self'"}`,
    "object-src 'none'",
    "form-action 'none'",
  ].join("; ");
}

export function injectCsp(html: string, csp?: McpUiResourceCsp): string {
  const content = cspPolicy(csp).replaceAll("&", "&amp;").replaceAll('"', "&quot;");
  const meta = `<meta http-equiv="Content-Security-Policy" content="${content}">`;
  // Establish the policy before parsing any App-supplied markup or script.
  return `<!doctype html>${meta}${html}`;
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
