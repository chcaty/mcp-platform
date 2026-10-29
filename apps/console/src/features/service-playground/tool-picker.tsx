import { useMemo, useState } from "react";
import { Popover, PopoverButton, PopoverPanel } from "@headlessui/react";
import { Check, ChevronDown, Code2, Search } from "lucide-react";
import type { Tool } from "../../model";
import { cx } from "../../components/common";

export function ToolPicker({ tools, selectedName, onSelect }: { tools: Tool[]; selectedName?: string; onSelect: (name: string) => void }) {
  const [query, setQuery] = useState("");
  const selected = tools.find((tool) => tool.name === selectedName);
  const filteredTools = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    if (!keyword) return tools;
    return tools.filter((tool) => `${tool.title ?? ""} ${tool.name} ${tool.description ?? ""}`.toLowerCase().includes(keyword));
  }, [query, tools]);

  return <Popover className="relative min-w-0">{({ close }) => <>
    <PopoverButton onClick={() => setQuery("")} aria-label={`选择工具：${selected?.title ?? selected?.name ?? "未选择"}`} className="inline-flex min-h-8 max-w-full items-center gap-2 rounded-ui border-0 bg-transparent px-2 py-1 text-left text-base font-semibold text-ink hover:bg-surface-muted"><Code2 aria-hidden="true" size={16} className="flex-none text-copy" /><span className="truncate">{selected?.title ?? selected?.name ?? "选择工具"}</span><span className="rounded-full bg-surface-muted px-1.5 text-xs font-normal tabular-nums text-copy">{tools.length}</span><ChevronDown aria-hidden="true" size={15} className="flex-none text-muted" /></PopoverButton>
    <PopoverPanel focus anchor="bottom start" className="z-[var(--ui-z-popover)] flex max-h-[min(400px,calc(100dvh-32px))] w-[min(360px,calc(100vw-32px))] flex-col rounded-overlay border border-border bg-[var(--ui-surface-overlay)] p-2 shadow-float outline-none [--anchor-gap:8px] [--anchor-padding:16px]">
      <label className="mb-2 flex h-9 flex-none items-center gap-2 rounded-control border border-border bg-surface px-2.5 text-muted focus-within:border-border-strong focus-within:ring-2 focus-within:ring-accent/30"><Search aria-hidden="true" size={14} /><input className="min-w-0 flex-1 border-0 bg-transparent text-[13px] outline-none" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索工具…" aria-label="搜索工具" /></label>
      <nav className="min-h-0 overflow-y-auto" aria-label="工具列表">
        {filteredTools.map((tool) => <button key={tool.name} aria-current={selectedName === tool.name ? "true" : undefined} className={cx("flex min-h-10 w-full items-center gap-2 rounded-ui border-0 px-2.5 py-2 text-left text-copy hover:bg-surface-muted hover:text-ink", selectedName === tool.name && "bg-accent-soft text-accent")} onClick={() => { onSelect(tool.name); close(); }} title={tool.description}>
          <span className="flex min-w-0 flex-1 flex-col"><strong className="truncate text-[13px] font-medium leading-5">{tool.title ?? tool.name}</strong>{tool.title && <small className="truncate font-mono text-xs text-muted">{tool.name}</small>}</span>
          {selectedName === tool.name && <Check aria-hidden="true" size={15} className="flex-none" />}
        </button>)}
        {!filteredTools.length && <p className="px-3 py-6 text-center text-[13px] text-muted">没有匹配的工具</p>}
      </nav>
    </PopoverPanel>
  </>}</Popover>;
}
