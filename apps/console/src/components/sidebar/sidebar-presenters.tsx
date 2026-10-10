import {
  Boxes, Cable, Calculator, ChartNoAxesCombined, ClipboardList, Database,
  FileSpreadsheet, FileText, GitBranch, HardDrive, Image, Server, TerminalSquare,
} from "lucide-react";
import type { Resource, ServerSnapshot, ServiceCatalogEntry, Tool } from "../../model";

export const sidebarItemClass = "relative mb-0.5 flex min-h-12 w-full items-center gap-2.5 overflow-hidden rounded-ui border border-transparent bg-transparent px-2 py-1.5 text-left text-copy transition-colors hover:bg-surface-muted hover:text-ink [content-visibility:auto] [contain-intrinsic-size:auto_48px]";
export const selectedSidebarItemClass = "border-transparent bg-surface-muted text-ink";
export const sidebarIconClass = "grid size-7 flex-none place-items-center rounded-ui bg-surface-muted text-copy";

export function statusDotClass(status: string, conflicts = false) {
  if (conflicts || status === "error") return "bg-danger";
  if (status === "connected") return "bg-success";
  if (status === "starting" || status === "degraded") return "bg-warning";
  return "bg-disabled";
}

export function serviceStatusLabel(status: string, conflicts: boolean) {
  if (conflicts) return "冲突";
  if (status === "connected") return "在线";
  if (status === "error") return "异常";
  if (status === "starting") return "启动中";
  if (status === "degraded") return "待连接";
  if (status === "discovered") return "未部署";
  if (status === "stopped") return "已停止";
  return "已停用";
}

export const serviceOriginLabel: Record<ServiceCatalogEntry["origins"][number]["type"], string> = {
  repository: "仓库",
  deployment: "托管",
  local: "本地",
  external: "外部",
  registry: "Registry",
  unknown: "未知",
};

export function ServiceOriginIcon({ origin, transport }: {
  origin?: ServiceCatalogEntry["origins"][number]["type"];
  transport?: ServerSnapshot["config"]["transport"];
}) {
  if (transport === "stdio") return <TerminalSquare size={17} />;
  if (origin === "repository") return <GitBranch size={17} />;
  if (origin === "deployment") return <Boxes size={17} />;
  if (origin === "local") return <HardDrive size={17} />;
  if (origin === "external") return <Cable size={17} />;
  return <Server size={17} />;
}

/**
 * Prefer an icon describing what the MCP does. Origin remains visible as the
 * adjacent 本地/仓库/外部 badge, so repeating the origin icon for every local
 * service adds little scanning value.
 */
export function ServiceCapabilityIcon({ id, displayName, tools = [], resources = [], origin, transport }: {
  id: string;
  displayName: string;
  tools?: Tool[];
  resources?: Resource[];
  origin?: ServiceCatalogEntry["origins"][number]["type"];
  transport?: ServerSnapshot["config"]["transport"];
}) {
  const identity = `${id} ${displayName}`.toLowerCase();
  const capabilities = [
    ...tools.flatMap((tool) => [tool.name, tool.title, tool.description]),
    ...resources.flatMap((resource) => [resource.name, resource.title, resource.description, resource.mimeType]),
  ].filter((value): value is string => Boolean(value)).join(" ").toLowerCase();
  const category = (value: string) => {
    if (/\bpdf\b|pdf[-_ ]?edit|便携式文档/.test(value)) return "pdf";
    if (/excel|xlsx|spreadsheet|workbook|电子表格/.test(value)) return "spreadsheet";
    if (/data[-_ ]?entry|form|input|录入|填报|表单/.test(value)) return "entry";
    if (/progress|dashboard|tracking|进度|看板|跟踪/.test(value)) return "progress";
    if (/material[-_ ]?ratio|ratio|物料|配比|比例/.test(value)) return "calculation";
    if (/database|\bsql\b|query|数据库|数据查询/.test(value)) return "database";
    if (/image|photo|picture|图片|图像/.test(value)) return "image";
    return undefined;
  };
  const kind = category(identity) ?? category(capabilities);

  if (kind === "pdf") return <FileText size={17} />;
  if (kind === "spreadsheet") return <FileSpreadsheet size={17} />;
  if (kind === "entry") return <ClipboardList size={17} />;
  if (kind === "progress") return <ChartNoAxesCombined size={17} />;
  if (kind === "database") return <Database size={17} />;
  if (kind === "calculation") return <Calculator size={17} />;
  if (kind === "image") return <Image size={17} />;
  return <ServiceOriginIcon origin={origin} transport={transport} />;
}
