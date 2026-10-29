import { useMemo } from "react";
import { Tab, TabGroup, TabList, TabPanel, TabPanels } from "@headlessui/react";
import { Braces, Code2, Play } from "lucide-react";
import { EmptyState } from "../../components/empty-state";
import { SchemaArgumentsForm } from "./schema-arguments-form";
import { ToolPicker } from "./tool-picker";
import { ToolResultViewer } from "./tool-result-viewer";
import type { ServerSnapshot, Tool } from "../../model";
import { schemaProperties } from "../../lib/schema";

type ToolPlaygroundPanelProps = {
  server: ServerSnapshot;
  tools: Tool[];
  selectedTool?: Tool;
  onSelectTool: (name: string) => void;
  detailTab: number;
  onDetailTabChange: (index: number) => void;
  onCallTool: () => void;
  busy: boolean;
  toolBusy: boolean;
  argumentsText: string;
  onArgumentsChange: (value: string) => void;
  argumentMode: "form" | "json";
  onArgumentModeChange: (mode: "form" | "json") => void;
  onFormatArguments: () => void;
  result: string;
};

export function ToolPlaygroundPanel({
  server, tools, selectedTool, onSelectTool, detailTab, onDetailTabChange,
  onCallTool, busy, toolBusy, argumentsText, onArgumentsChange,
  argumentMode, onArgumentModeChange, onFormatArguments, result,
}: ToolPlaygroundPanelProps) {
  const properties = schemaProperties(selectedTool).properties;
  const hasSchemaFields = Object.keys(properties).length > 0;
  const parsedArguments = useMemo(() => {
    try {
      const value = JSON.parse(argumentsText);
      return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
    } catch { return {}; }
  }, [argumentsText]);

  if (!tools.length) {
    return <EmptyState icon={Code2} title="没有普通工具" text="该服务只提供 MCP App，或能力同步尚未完成。" />;
  }

  return <div className="grid grid-cols-1 items-stretch gap-4 lg:h-full lg:min-h-0">
    <TabGroup as="section" className="flex min-h-0 min-w-0 flex-col overflow-hidden rounded-card border border-border bg-surface p-0 shadow-card lg:static lg:max-h-none" selectedIndex={detailTab} onChange={onDetailTabChange}>
      <header className="flex items-start gap-3 border-b border-border p-5 max-md:flex-wrap max-sm:p-4">
        <span className="grid size-10 flex-none place-items-center rounded-ui bg-surface-muted text-copy"><Code2 size={18} /></span>
        <div className="min-w-0 flex-1 [&>h2]:truncate [&>h2]:text-base [&>h2]:font-semibold [&>code]:mt-0.5 [&>code]:block [&>code]:truncate [&>code]:font-mono [&>code]:text-xs [&>code]:text-muted [&>p]:mt-1 [&>p]:max-w-[760px] [&>p]:text-[13px] [&>p]:leading-5 [&>p]:text-copy">
          <h2>{selectedTool?.title ?? selectedTool?.name ?? "工具调试"}</h2>
          {selectedTool?.title && <code>{selectedTool.name}</code>}
          <p>{selectedTool?.description ?? "该工具没有提供描述。"}</p>
        </div>
        <div className="flex min-w-fit flex-none items-center gap-2 max-md:w-full max-md:min-w-0 max-md:flex-col max-md:items-stretch">
          {tools.length > 1 && <ToolPicker tools={tools} selectedName={selectedTool?.name} onSelect={onSelectTool} />}
          <button className="primary-button flex-none max-md:ml-0 max-md:w-full" onClick={onCallTool} disabled={busy}><Play size={15} fill="currentColor" />{toolBusy ? "调用中…" : "运行工具"}</button>
        </div>
      </header>
      <TabList className="flex gap-1 border-b border-border px-6 py-2">
        <Tab className="inline-flex min-h-8 items-center gap-2 rounded-ui border-0 bg-transparent px-3 text-[13px] font-medium text-copy hover:bg-surface-subtle hover:text-ink data-selected:bg-surface-muted data-selected:text-ink [&>span]:text-xs [&>span]:text-muted">参数<span>{Object.keys(properties).length}</span></Tab>
        <Tab className="inline-flex min-h-8 items-center gap-2 rounded-ui border-0 bg-transparent px-3 text-[13px] font-medium text-copy hover:bg-surface-subtle hover:text-ink data-selected:bg-surface-muted data-selected:text-ink [&>span]:text-xs [&>span]:text-muted">响应</Tab>
      </TabList>
      <TabPanels className="min-h-0 flex-1">
        <TabPanel className="h-full overflow-auto p-6">
          <div className="mb-2 flex min-h-8 items-center gap-3 border-b border-border-subtle pb-2 text-xs font-medium text-copy [&>span]:mr-auto">
            <span>调用参数</span>
            <div className="flex rounded-ui bg-surface-muted p-0.5 [&>button]:min-h-8 [&>button]:rounded-ui [&>button]:border-0 [&>button]:bg-transparent [&>button]:px-3 [&>button]:py-1 [&>button]:text-xs [&>button]:text-copy [&>button.active]:bg-surface [&>button.active]:text-ink">
              {hasSchemaFields && <button className={argumentMode === "form" ? "active" : ""} onClick={() => onArgumentModeChange("form")}>智能表单</button>}
              <button className={argumentMode === "json" ? "active" : ""} onClick={() => onArgumentModeChange("json")}>原始 JSON</button>
            </div>
            {argumentMode === "json" && <button className="inline-flex min-h-8 items-center gap-1 rounded-ui border-0 bg-transparent px-2 text-xs text-copy hover:bg-surface-muted hover:text-accent" onClick={onFormatArguments}><Braces size={13} />格式化</button>}
          </div>
          {argumentMode === "form" && hasSchemaFields
            ? <SchemaArgumentsForm tool={selectedTool} fileInputs={selectedTool ? server.playground?.tools[selectedTool.name]?.fileInputs : undefined} value={parsedArguments} onChange={(value) => onArgumentsChange(JSON.stringify(value, null, 2))} />
            : <textarea className="min-h-52 w-full resize-y rounded-ui border border-border bg-surface-subtle p-4 font-mono text-xs leading-5 text-ink outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent/30 [tab-size:2]" aria-label="工具参数 JSON" spellCheck={false} value={argumentsText} onChange={(event) => onArgumentsChange(event.target.value)} />}
          <div className="mt-3 flex items-center justify-between gap-2 [&>span]:font-mono [&>span]:text-xs [&>span]:text-muted"><span>{Object.keys(parsedArguments).length} 个参数 · {argumentsText.length} 字符</span></div>
        </TabPanel>
        <TabPanel className="h-full overflow-auto p-6 max-sm:p-4"><ToolResultViewer result={result} /></TabPanel>
      </TabPanels>
    </TabGroup>
  </div>;
}
