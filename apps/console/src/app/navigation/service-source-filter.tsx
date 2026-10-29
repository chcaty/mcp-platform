import { useState } from "react";
import { Popover, PopoverButton, PopoverPanel } from "@headlessui/react";
import { Check, ListFilter, Search } from "lucide-react";
import { cx } from "../../components/common";

export type ServiceSourceOption = { value: string; label: string; count: number };

export function ServiceSourceFilter({ value, options, onChange }: {
  value: string;
  options: ServiceSourceOption[];
  onChange: (value: string) => void;
}) {
  const [query, setQuery] = useState("");
  const selected = options.find((option) => option.value === value);
  const repositories = options.filter((option) => option.value.startsWith("repo:"));
  const otherSources = options.filter((option) => option.value !== "all" && !option.value.startsWith("repo:"));
  const matchingRepositories = repositories.filter((option) => option.label.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()));

  return <Popover className="relative flex-none border-l border-border-subtle pl-1">{({ close, open }) => <>
    <PopoverButton
        aria-label={`按来源筛选服务，当前：${selected?.label ?? "全部来源"}`}
        title={`按来源筛选服务，当前：${selected?.label ?? "全部来源"}`}
        onClick={() => { if (!open) setQuery(""); }}
        className={cx("relative grid size-8 place-items-center rounded-ui border-0 bg-transparent text-muted hover:bg-surface-muted hover:text-ink data-open:bg-surface-muted", value !== "all" && "bg-accent-soft text-accent")}
    >
      <ListFilter aria-hidden="true" size={15} />
      {value !== "all" && <span aria-hidden="true" className="absolute right-1 top-1 size-1.5 rounded-full bg-accent" />}
    </PopoverButton>
    <PopoverPanel anchor="bottom end" className="z-[var(--ui-z-popover)] flex max-h-80 w-[min(280px,calc(100vw-24px))] flex-col rounded-overlay border border-border bg-[var(--ui-surface-overlay)] p-1 shadow-float outline-none [--anchor-gap:8px] [--anchor-padding:12px]">
        <div className="px-2 py-1.5 text-xs font-medium text-ink">按来源筛选</div>
        {repositories.length >= 6 && <label className="mx-1 mb-1 flex h-8 items-center gap-2 rounded-control border border-border bg-surface px-2 text-muted focus-within:border-border-strong focus-within:ring-2 focus-within:ring-accent/30">
          <Search aria-hidden="true" size={13} />
          <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索仓库…" aria-label="搜索来源仓库" className="min-w-0 flex-1 border-0 bg-transparent text-xs text-ink outline-none" />
        </label>}
        <div className="min-h-0 overflow-y-auto">
          <SourceOption option={options[0]!} active={value === "all"} onSelect={() => { onChange("all"); close(); }} />
          {repositories.length > 0 && <div className="mt-1 border-t border-border-subtle px-2 pt-2 text-[10px] font-medium text-muted">源码仓库</div>}
          {matchingRepositories.map((option) => <SourceOption key={option.value} option={option} active={value === option.value} onSelect={() => { onChange(option.value); close(); }} />)}
          {repositories.length > 0 && matchingRepositories.length === 0 && <p className="px-2 py-3 text-center text-xs text-muted">没有匹配的仓库</p>}
          {otherSources.length > 0 && <div className="mt-1 border-t border-border-subtle px-2 pt-2 text-[10px] font-medium text-muted">其他接入</div>}
          {otherSources.map((option) => <SourceOption key={option.value} option={option} active={value === option.value} onSelect={() => { onChange(option.value); close(); }} />)}
        </div>
    </PopoverPanel>
  </>}</Popover>;
}

function SourceOption({ option, active, onSelect }: { option: ServiceSourceOption; active: boolean; onSelect: () => void }) {
  return <button type="button" onClick={onSelect} aria-pressed={active} className={cx("flex min-h-9 w-full items-center gap-2 rounded-ui px-2 text-left text-xs text-copy hover:bg-surface-muted focus-visible:bg-surface-muted", active && "bg-surface-muted font-medium text-ink")}>
    <span className="min-w-0 flex-1 truncate" title={option.label}>{option.label}</span>
    <span className="text-[11px] tabular-nums text-muted">{option.count}</span>
    {active && <Check aria-hidden="true" size={14} className="flex-none text-accent" />}
  </button>;
}
