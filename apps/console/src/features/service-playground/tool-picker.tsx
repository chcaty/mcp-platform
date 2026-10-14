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

  return <Popover className="relative min-w-0 max-md:flex-1">{({ close }) => <>
    <PopoverButton className="secondary-button max-w-72 max-md:w-full max-md:max-w-none"><Code2 size={15} /><span className="truncate">{selected?.title ?? selected?.name ?? "选择工具"}</span><span className="rounded-full bg-surface-strong px-1.5 text-xs tabular-nums text-copy">{tools.length}</span><ChevronDown size={15} /></PopoverButton>
    <PopoverPanel anchor="bottom end" className="z-[var(--ui-z-popover)] mt-2 flex max-h-[min(520px,calc(100vh-var(--topbar-h)-48px))] w-[min(680px,calc(100vw-32px))] flex-col rounded-overlay border border-border bg-[var(--ui-surface-overlay)] p-3 shadow-float outline-none">
      <div className="mb-3 flex items-center justify-between px-1"><div className="flex flex-col"><strong className="text-sm font-medium">选择工具</strong><span className="text-xs text-muted">搜索并切换当前调试工具</span></div><span className="text-xs text-muted">{tools.length} 个</span></div>
      <label className="mb-3 flex h-10 items-center gap-2 rounded-control border border-border bg-surface px-3 text-muted focus-within:border-border-strong focus-within:ring-2 focus-within:ring-accent/30"><Search size={14} /><input className="min-w-0 flex-1 border-0 bg-transparent text-[13px] outline-none" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索名称或说明…" aria-label="搜索工具" /></label>
      <nav className="grid min-h-0 flex-1 grid-cols-2 content-start gap-1 overflow-y-auto max-sm:grid-cols-1" aria-label="工具列表">
        {filteredTools.map((tool) => <button key={tool.name} className={cx("mb-1 flex min-h-10 w-full items-center gap-3 rounded-ui border-0 px-2 py-1 text-left text-copy hover:bg-surface-muted hover:text-ink", selectedName === tool.name && "bg-surface-strong text-ink")} onClick={() => { onSelect(tool.name); close(); }} title={tool.description}>
          <span className="grid size-8 flex-none place-items-center rounded-ui bg-surface-muted text-copy"><Code2 size={14} /></span>
          <span className="flex min-w-0 flex-1 flex-col"><strong className="truncate text-[13px] font-medium leading-5">{tool.title ?? tool.name}</strong>{tool.title && <small className="truncate font-mono text-xs text-muted">{tool.name}</small>}</span>
          {selectedName === tool.name && <Check size={15} />}
        </button>)}
        {!filteredTools.length && <p className="col-span-full px-3 py-8 text-center text-[13px] text-muted">没有匹配的工具</p>}
      </nav>
    </PopoverPanel>
  </>}</Popover>;
}
