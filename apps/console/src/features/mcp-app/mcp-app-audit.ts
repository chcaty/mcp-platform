import { Ajv2020, type ErrorObject } from "ajv/dist/2020.js";
import type { CallToolResult, ReadResourceResult } from "@modelcontextprotocol/client";
import { McpUiResourceMetaSchema } from "@modelcontextprotocol/ext-apps/app-bridge";
import type { Resource, Tool } from "../../model";
import { appResourceContent, appResourceDescriptor, appResourceUri, MCP_APP_MIME } from "../../lib/mcp-capabilities";

export type McpAppAuditIssue = { severity: "error" | "warning"; message: string };
export type McpAppAudit = { status: "complete" | "warning" | "error"; issues: McpAppAuditIssue[] };

function record(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

function baseUri(uri: string): string {
  return uri.split(/[?#]/, 1)[0] ?? uri;
}

export function auditMcpApp(tool: Tool | undefined, resources: Resource[], resource?: ReadResourceResult, result?: CallToolResult): McpAppAudit {
  const issues: McpAppAuditIssue[] = [];
  const add = (severity: McpAppAuditIssue["severity"], message: string) => issues.push({ severity, message });
  if (!tool) add("error", "没有可启动的 MCP App 工具。");
  const uri = appResourceUri(tool);
  if (!uri?.startsWith("ui://")) add("error", "工具必须通过 _meta.ui.resourceUri 引用 ui:// 资源。");
  const descriptor = tool ? appResourceDescriptor(tool, resources) : undefined;
  if (!descriptor) add("error", "resources/list 中没有与工具引用匹配的 UI 资源。");
  else if (descriptor.mimeType !== MCP_APP_MIME) add("error", `UI 资源 MIME 必须为 ${MCP_APP_MIME}。`);

  const content = appResourceContent(resource);
  if (!content) add("error", "resources/read 没有返回 HTML 文本内容。");
  else {
    if (content.mimeType !== MCP_APP_MIME) add("error", `读取结果 MIME 必须为 ${MCP_APP_MIME}。`);
    if (uri && baseUri(content.uri) !== baseUri(uri)) add("error", "读取结果 URI 与工具引用的 UI 资源不一致。");
    const ui = record(content._meta?.ui);
    if (!ui) add("warning", "UI 资源缺少 _meta.ui 安全与渲染元数据。");
    else {
      const parsed = McpUiResourceMetaSchema.safeParse(ui);
      if (!parsed.success) {
        const detail = parsed.error.issues.slice(0, 2).map((entry) => `${entry.path.join(".") || "ui"} ${entry.message}`).join("；");
        add("error", `_meta.ui 不符合 MCP Apps Schema${detail ? `：${detail}` : ""}。`);
      } else {
        if (!parsed.data.csp) add("warning", "UI 资源没有声明 CSP，Host 将应用禁止外部访问的默认策略。");
        if (typeof parsed.data.prefersBorder !== "boolean") add("warning", "建议显式声明 _meta.ui.prefersBorder，避免不同 Host 的边框表现不一致。");
      }
    }
  }

  if (tool?.outputSchema && result) {
    if (result.structuredContent === undefined) add("error", "工具声明了 outputSchema，但结果缺少 structuredContent。");
    else {
      try {
        const validate = new Ajv2020({ allErrors: true, strict: false }).compile(tool.outputSchema);
        if (!validate(result.structuredContent)) {
          const detail = validate.errors?.slice(0, 2).map((entry: ErrorObject) => `${entry.instancePath || "/"} ${entry.message}`).join("；");
          add("error", `structuredContent 不符合 outputSchema${detail ? `：${detail}` : ""}。`);
        }
      } catch (error) {
        add("error", `outputSchema 无法编译：${error instanceof Error ? error.message : String(error)}`);
      }
    }
  }

  const status = issues.some((issue) => issue.severity === "error") ? "error"
    : issues.length ? "warning" : "complete";
  return { status, issues };
}
