import type { Resource, Tool } from "../../model";
import { appResourceDescriptor, appResourceUri, MCP_APP_MIME } from "../../lib/mcp-capabilities";

export type DeclarationSeverity = "error" | "warning";
export type DeclarationStatus = "complete" | "warning" | "error";

export type DeclarationIssue = {
  code: string;
  severity: DeclarationSeverity;
  title: string;
  detail: string;
};

export type ToolDeclarationAudit = {
  tool: Tool;
  status: DeclarationStatus;
  issues: DeclarationIssue[];
  errorCount: number;
  warningCount: number;
  parameterCount: number;
  requiredCount: number;
  hasOutputSchema: boolean;
  hasAnnotations: boolean;
};

export type ToolDeclarationReport = {
  tools: ToolDeclarationAudit[];
  total: number;
  compliantCount: number;
  completeCount: number;
  errorToolCount: number;
  warningToolCount: number;
  errorCount: number;
  warningCount: number;
};

const TOOL_NAME = /^[A-Za-z0-9_.-]{1,128}$/;
const HTTP_TOKEN = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/;
const HEADER_VALUE_TYPES = new Set(["string", "integer", "boolean"]);
const ANNOTATION_HINTS = ["readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint"] as const;

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

function issue(code: string, severity: DeclarationSeverity, title: string, detail: string): DeclarationIssue {
  return { code, severity, title, detail };
}

function scanHeaderDeclarations(
  node: unknown,
  path: string[],
  staticallyReachable: boolean,
  headers: Map<string, string>,
  issues: DeclarationIssue[],
): void {
  if (!isRecord(node)) return;
  const header = node["x-mcp-header"];
  if (header !== undefined) {
    const location = path.length ? path.join(".") : "inputSchema";
    if (!staticallyReachable || path.length === 0) {
      issues.push(issue("header-unreachable", "error", "请求头参数位置无效", `${location} 的 x-mcp-header 必须位于可静态定位的 properties 属性链中。`));
    }
    if (typeof header !== "string" || !header || !HTTP_TOKEN.test(header)) {
      issues.push(issue("header-name", "error", "请求头名称无效", `${location} 的 x-mcp-header 必须是非空 HTTP token。`));
    } else {
      const normalized = header.toLowerCase();
      const previous = headers.get(normalized);
      if (previous) issues.push(issue("header-duplicate", "error", "请求头重复", `${location} 与 ${previous} 映射到同一个请求头 ${header}。`));
      else headers.set(normalized, location);
    }
    const declaredTypes = Array.isArray(node.type) ? node.type : [node.type];
    if (!declaredTypes.some((value) => typeof value === "string" && HEADER_VALUE_TYPES.has(value))) {
      issues.push(issue("header-type", "error", "请求头参数类型无效", `${location} 必须声明为 string、integer 或 boolean。`));
    }
  }

  const properties = node.properties;
  if (isRecord(properties)) {
    for (const [name, schema] of Object.entries(properties)) {
      scanHeaderDeclarations(schema, [...path, name], staticallyReachable, headers, issues);
    }
  }

  for (const [key, value] of Object.entries(node)) {
    if (key === "properties" || key === "x-mcp-header") continue;
    if (Array.isArray(value)) value.forEach((entry) => scanHeaderDeclarations(entry, path, false, headers, issues));
    else if (isRecord(value)) scanHeaderDeclarations(value, path, false, headers, issues);
  }
}

function auditTool(tool: Tool, duplicateName: boolean, resources: Resource[]): ToolDeclarationAudit {
  const issues: DeclarationIssue[] = [];
  const name = typeof tool.name === "string" ? tool.name : "";
  if (!TOOL_NAME.test(name)) {
    issues.push(issue("tool-name", "error", "工具名称无效", "name 应为 1–128 个字符，且只能包含字母、数字、下划线、连字符和点。"));
  }
  if (duplicateName) issues.push(issue("tool-name-duplicate", "error", "工具名称重复", `服务中存在多个名为 ${name || "<empty>"} 的工具。`));

  const displayTitle = tool.title ?? tool.annotations?.title;
  if (!displayTitle?.trim()) issues.push(issue("tool-title", "warning", "缺少显示标题", "建议提供 title，便于 Host 在界面中显示稳定、易读的工具名称。"));
  if (!tool.description?.trim()) issues.push(issue("tool-description", "warning", "缺少工具说明", "建议说明工具用途、输入和主要行为，帮助模型正确选择工具。"));

  let parameterCount = 0;
  let requiredCount = 0;
  if (!isRecord(tool.inputSchema)) {
    issues.push(issue("input-schema", "error", "缺少 inputSchema", "每个工具都应声明一个根类型为 object 的 JSON Schema。"));
  } else {
    if (tool.inputSchema.type !== "object") issues.push(issue("input-schema-type", "error", "inputSchema 根类型无效", "inputSchema.type 必须明确声明为 object。"));
    const properties = tool.inputSchema.properties;
    if (properties !== undefined && !isRecord(properties)) {
      issues.push(issue("input-properties", "error", "properties 格式无效", "inputSchema.properties 必须是对象。"));
    }
    const propertyMap = isRecord(properties) ? properties : {};
    parameterCount = Object.keys(propertyMap).length;
    const required = tool.inputSchema.required;
    if (required !== undefined && (!Array.isArray(required) || required.some((value) => typeof value !== "string"))) {
      issues.push(issue("input-required", "error", "required 格式无效", "inputSchema.required 必须是字符串数组。"));
    } else if (Array.isArray(required)) {
      requiredCount = required.length;
      const missing = required.filter((value) => !Object.hasOwn(propertyMap, value));
      if (missing.length) issues.push(issue("required-property", "error", "必填参数没有定义", `required 中的 ${missing.join("、")} 未出现在 properties。`));
    }
    if (tool.inputSchema.additionalProperties !== false) {
      issues.push(issue("additional-properties", "warning", "未限制额外参数", "建议设置 additionalProperties: false，使调用参数边界更明确。"));
    }
    const undocumented = Object.entries(propertyMap).filter(([, value]) => isRecord(value) && typeof value.description !== "string").map(([key]) => key);
    if (undocumented.length) {
      const preview = undocumented.slice(0, 4).join("、");
      issues.push(issue("parameter-description", "warning", "部分参数缺少说明", `${preview}${undocumented.length > 4 ? ` 等 ${undocumented.length} 项` : ""} 没有 description。`));
    }
    scanHeaderDeclarations(tool.inputSchema, [], true, new Map(), issues);
  }

  const hasOutputSchema = tool.outputSchema !== undefined;
  if (!hasOutputSchema) issues.push(issue("output-schema", "warning", "缺少 outputSchema", "如果工具返回结构化数据，建议声明 outputSchema，便于 Host 校验和展示结果。"));
  else if (!isRecord(tool.outputSchema)) issues.push(issue("output-schema-invalid", "error", "outputSchema 格式无效", "outputSchema 必须是 JSON Schema 对象。"));

  const hasAnnotations = tool.annotations !== undefined;
  if (!hasAnnotations) {
    issues.push(issue("annotations", "warning", "缺少行为注解", "建议声明只读、破坏性、幂等性和外部交互提示，供 Host 做风险提示。"));
  } else if (!isRecord(tool.annotations)) {
    issues.push(issue("annotations-invalid", "error", "annotations 格式无效", "annotations 必须是对象。"));
  } else {
    const invalid = ANNOTATION_HINTS.filter((key) => tool.annotations?.[key] !== undefined && typeof tool.annotations[key] !== "boolean");
    if (invalid.length) issues.push(issue("annotation-types", "error", "行为注解类型无效", `${invalid.join("、")} 必须是 boolean。`));
    const missing = ANNOTATION_HINTS.filter((key) => tool.annotations?.[key] === undefined);
    if (missing.length) issues.push(issue("annotation-coverage", "warning", "行为注解不完整", `尚未声明：${missing.join("、")}。`));
  }

  const ui = isRecord(tool._meta?.ui) ? tool._meta.ui : undefined;
  if (ui?.resourceUri !== undefined && (typeof ui.resourceUri !== "string" || !ui.resourceUri.startsWith("ui://"))) {
    issues.push(issue("app-resource-uri", "error", "MCP App 资源 URI 无效", "_meta.ui.resourceUri 应为 ui:// URI。"));
  }
  if (ui?.visibility !== undefined && (!Array.isArray(ui.visibility) || ui.visibility.some((value) => value !== "model" && value !== "app"))) {
    issues.push(issue("app-visibility", "error", "MCP App 可见性无效", "_meta.ui.visibility 只能包含 model 或 app。"));
  }
  if (ui?.csp !== undefined || ui?.permissions !== undefined) {
    issues.push(issue("app-security-location", "error", "MCP App 安全元数据位置无效", "csp 和 permissions 应声明在 resources/read 返回内容的 _meta.ui 中，而不是工具元数据中。"));
  }
  const appUri = appResourceUri(tool);
  if (appUri) {
    const descriptor = appResourceDescriptor(tool, resources);
    if (!descriptor) issues.push(issue("app-resource-missing", "error", "MCP App 资源未注册", `${appUri} 未出现在 resources/list 中。`));
    else {
      if (descriptor.mimeType !== MCP_APP_MIME) issues.push(issue("app-resource-mime", "error", "MCP App MIME 无效", `资源 MIME 必须为 ${MCP_APP_MIME}。`));
      if (!(descriptor.title ?? descriptor.name)?.trim()) issues.push(issue("app-resource-title", "warning", "MCP App 资源缺少标题", "建议为 UI 资源声明 title 或 name。"));
      if (!descriptor.description?.trim()) issues.push(issue("app-resource-description", "warning", "MCP App 资源缺少说明", "建议说明界面用途，便于 Host 审核与展示。"));
    }
  }

  const errorCount = issues.filter((entry) => entry.severity === "error").length;
  const warningCount = issues.length - errorCount;
  return {
    tool,
    status: errorCount ? "error" : warningCount ? "warning" : "complete",
    issues,
    errorCount,
    warningCount,
    parameterCount,
    requiredCount,
    hasOutputSchema,
    hasAnnotations,
  };
}

export function auditToolDeclarations(tools: Tool[], resources: Resource[] = []): ToolDeclarationReport {
  const counts = new Map<string, number>();
  for (const tool of tools) counts.set(tool.name, (counts.get(tool.name) ?? 0) + 1);
  const audited = tools.map((tool) => auditTool(tool, (counts.get(tool.name) ?? 0) > 1, resources));
  const errorToolCount = audited.filter((entry) => entry.status === "error").length;
  const warningToolCount = audited.filter((entry) => entry.status === "warning").length;
  return {
    tools: audited,
    total: audited.length,
    compliantCount: audited.length - errorToolCount,
    completeCount: audited.filter((entry) => entry.status === "complete").length,
    errorToolCount,
    warningToolCount,
    errorCount: audited.reduce((sum, entry) => sum + entry.errorCount, 0),
    warningCount: audited.reduce((sum, entry) => sum + entry.warningCount, 0),
  };
}
