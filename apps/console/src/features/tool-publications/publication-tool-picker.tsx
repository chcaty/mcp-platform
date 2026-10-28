import { useDeferredValue, useMemo } from "react";
import { Check, ChevronDown, Code2, RefreshCw, Search, Sparkles } from "lucide-react";
import type { ServerSnapshot, ToolPublicationDraftBinding } from "../../model";
import { appResourceUri } from "../../lib/mcp-capabilities";
import { cx } from "../../components/common";
import { EmptyState } from "../../components/empty-state";

const inputClass = "h-10 w-full rounded-control border border-border bg-surface px-3 text-[13px] text-ink outline-none focus-visible:border-border-strong focus-visible:ring-2 focus-visible:ring-accent/30";

export function PublicationToolPicker({ servers, draft, query, selectedOnly, busy, onQueryChange, onSelectedOnlyChange, onRefresh, onToggle }: {
  servers: ServerSnapshot[];
  draft: ToolPublicationDraftBinding[];
  query: string;
  selectedOnly: boolean;
  busy: boolean;
  onQueryChange: (query: string) => void;
  onSelectedOnlyChange: () => void;
  onRefresh: () => void;
  onToggle: (serverId: string, toolName: string, title?: string, description?: string) => void;
}) {
  const deferredQuery = useDeferredValue(query);
  const bindingIndex = (serverId: string, toolName: string) => draft.findIndex((binding) =>
    binding.sourceServerId === serverId && binding.sourceToolName === toolName);
  const visibleServers = useMemo(() => {
    const search = deferredQuery.trim().toLowerCase();
    return servers.map((server) => ({
      ...server,
      tools: server.tools.filter((tool) => {
        const selected = draft.some((binding) => binding.sourceServerId === server.id && binding.sourceToolName === tool.name);
        if (selectedOnly && !selected) return false;
        return !search || `${server.config.displayName} ${server.id} ${tool.title ?? ""} ${tool.name} ${tool.description ?? ""}`.toLowerCase().includes(search);
      }),
    })).filter((server) => server.tools.length > 0);
  }, [deferredQuery, draft, servers, selectedOnly]);

  return <div>
    <div className="mb-3 flex items-end justify-between gap-4"><div><span className="section-kicker">工具来源</span><h3 className="text-sm font-semibold">选择 MCP 工具</h3></div><button className="secondary-button compact" onClick={onRefresh} disabled={busy}><RefreshCw aria-hidden="true" size={13} />刷新能力</button></div>
    {servers.length === 0 ? <EmptyState icon={Code2} title="没有可选择的工具" text="请先连接至少一个包含普通工具的 MCP 服务，然后刷新能力。" />
      : <><div className="mb-3 flex flex-wrap items-center gap-2"><label className="relative min-w-0 basis-56 flex-1"><Search aria-hidden="true" className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" size={14} /><input className={`${inputClass} pl-9`} name="publication-tool-search" autoComplete="off" value={query} onChange={(event) => onQueryChange(event.target.value)} placeholder="搜索服务、工具名称或说明…" aria-label="搜索可发布工具" disabled={busy} /></label><button className={cx("secondary-button", selectedOnly && "border-accent text-accent")} onClick={onSelectedOnlyChange} aria-pressed={selectedOnly} disabled={busy}><Check aria-hidden="true" size={14} />仅看已选 ({draft.length})</button></div>
      {visibleServers.length === 0 ? <EmptyState className="py-8" title="没有匹配的工具" text="当前搜索或已选范围内没有工具。" action={<button className="secondary-button compact" onClick={() => { onQueryChange(""); if (selectedOnly) onSelectedOnlyChange(); }} disabled={busy}>清除筛选</button>} />
        : <div className="space-y-2" aria-busy={query !== deferredQuery}>{visibleServers.map((server) => {
          const sourceServer = servers.find((item) => item.id === server.id)!;
          const selectedCount = sourceServer.tools.filter((tool) => bindingIndex(server.id, tool.name) >= 0).length;
          return <details key={server.id} className="group overflow-hidden rounded-ui border border-border-subtle [content-visibility:auto] [contain-intrinsic-size:auto_56px]" open={deferredQuery.trim() || selectedOnly ? true : undefined}>
            <summary className="flex cursor-pointer list-none items-center gap-3 bg-surface-subtle px-4 py-3"><ChevronDown className="flex-none text-muted transition-transform group-open:rotate-180" size={15} /><strong className="min-w-0 flex-1 truncate text-[13px] font-medium">{server.config.displayName}</strong><code className="truncate text-[11px] text-muted">{server.id}</code><span className="flex-none rounded-full bg-surface-strong px-2 py-0.5 text-[11px] text-copy">{selectedCount}/{sourceServer.tools.length}</span></summary>
            <div className="max-h-72 divide-y divide-border-subtle overflow-y-auto">{server.tools.map((tool) => {
              const index = bindingIndex(server.id, tool.name);
              const appKind = appResourceUri(tool) ? "MCP App" : undefined;
              return <label key={tool.name} className="flex cursor-pointer items-start gap-3 px-4 py-3 hover:bg-surface-subtle">
                <input type="checkbox" className="mt-1 size-4 accent-[var(--ui-accent)]" checked={index >= 0} onChange={() => onToggle(server.id, tool.name, tool.title, tool.description)} disabled={busy} />
                <span className="min-w-0 flex-1"><span className="flex min-w-0 items-center gap-2"><span className="truncate text-[13px] font-medium text-ink">{tool.title ?? tool.name}</span>{appKind && <span className="inline-flex flex-none items-center gap-1 rounded-full bg-accent-soft px-2 py-0.5 text-[10px] font-medium text-accent"><Sparkles aria-hidden="true" size={10} />{appKind}</span>}</span><code className="block truncate text-[11px] text-muted">{tool.name}</code>{tool.description && <span className="mt-1 block truncate text-xs leading-5 text-copy" title={tool.description}>{tool.description}</span>}</span>
              </label>;
            })}</div>
          </details>;
        })}</div>}</>}
  </div>;
}
