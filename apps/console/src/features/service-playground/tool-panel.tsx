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

  return <div className="flex min-h-0 flex-col">
    <TabGroup as="section" className="flex min-h-0 min-w-0 flex-col overflow-hidden rounded-card border border-border bg-surface shadow-card" selectedIndex={detailTab} onChange={onDetailTabChange}>
      <header className="flex flex-none items-start gap-4 px-5 py-4 max-sm:flex-wrap max-sm:px-4">
        <div className="min-w-0 flex-1 [&>h2]:truncate [&>h2]:text-base [&>h2]:font-semibold [&>code]:mt-0.5 [&>code]:block [&>code]:truncate [&>code]:font-mono [&>code]:text-xs [&>code]:text-muted [&>p]:mt-1 [&>p]:max-w-[760px] [&>p]:text-[13px] [&>p]:leading-5 [&>p]:text-copy">
          {tools.length > 1
            ? <ToolPicker tools={tools} selectedName={selectedTool?.name} onSelect={onSelectTool} />
            : <h2>{selectedTool?.title ?? selectedTool?.name ?? "工具调试"}</h2>}
          {selectedTool?.title && <code>{selectedTool.name}</code>}
          <p>{selectedTool?.description ?? "该工具没有提供描述。"}</p>
        </div>
        <button className="primary-button flex-none max-sm:w-full" onClick={onCallTool} disabled={busy}><Play aria-hidden="true" size={15} fill="currentColor" />{toolBusy ? "调用中…" : "运行工具"}</button>
      </header>
      <TabList aria-label="工具调试" className="flex flex-none gap-1 border-b border-border-subtle px-5 pb-2 max-sm:px-4">
        <Tab className="inline-flex min-h-8 items-center gap-2 rounded-ui border-0 bg-transparent px-3 text-[13px] font-medium text-copy hover:bg-surface-subtle hover:text-ink data-selected:bg-surface-muted data-selected:text-ink [&>span]:text-xs [&>span]:text-muted">参数<span>{Object.keys(properties).length}</span></Tab>
        <Tab className="inline-flex min-h-8 items-center gap-2 rounded-ui border-0 bg-transparent px-3 text-[13px] font-medium text-copy hover:bg-surface-subtle hover:text-ink data-selected:bg-surface-muted data-selected:text-ink [&>span]:text-xs [&>span]:text-muted">响应</Tab>
      </TabList>
      <TabPanels className="flex min-h-0 flex-col">
        <TabPanel className="overflow-auto p-5 max-sm:p-4">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
            <span>{Object.keys(parsedArguments).length} 个参数已填写</span>
            <div className="flex rounded-ui bg-surface-muted p-0.5 [&>button]:min-h-8 [&>button]:rounded-ui [&>button]:border-0 [&>button]:bg-transparent [&>button]:px-3 [&>button]:py-1 [&>button]:text-xs [&>button]:text-copy [&>button.active]:bg-surface [&>button.active]:text-ink">
              {hasSchemaFields && <button aria-pressed={argumentMode === "form"} className={argumentMode === "form" ? "active" : ""} onClick={() => onArgumentModeChange("form")}>智能表单</button>}
              <button aria-pressed={argumentMode === "json"} className={argumentMode === "json" ? "active" : ""} onClick={() => onArgumentModeChange("json")}>原始 JSON</button>
            </div>
          </div>
          {argumentMode === "form" && hasSchemaFields
            ? <SchemaArgumentsForm tool={selectedTool} fileInputs={selectedTool ? server.playground?.tools[selectedTool.name]?.fileInputs : undefined} value={parsedArguments} onChange={(value) => onArgumentsChange(JSON.stringify(value, null, 2))} />
            : <textarea className="min-h-52 w-full resize-y rounded-ui border border-border bg-surface-subtle p-4 font-mono text-xs leading-5 text-ink outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent/30 [tab-size:2]" aria-label="工具参数 JSON" spellCheck={false} value={argumentsText} onChange={(event) => onArgumentsChange(event.target.value)} />}
          {argumentMode === "json" && <div className="mt-2 flex items-center justify-between gap-2 text-xs text-muted">
            <span className="font-mono">{argumentsText.length} 字符</span>
            <button className="secondary-button compact" onClick={onFormatArguments}><Braces aria-hidden="true" size={13} />格式化</button>
          </div>}
        </TabPanel>
        <TabPanel className="overflow-auto p-5 max-sm:p-4"><ToolResultViewer result={result} /></TabPanel>
      </TabPanels>
    </TabGroup>
  </div>;
}
