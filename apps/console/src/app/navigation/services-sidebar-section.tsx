import { useDeferredValue, useEffect, useMemo, useState } from "react";
import { X } from "lucide-react";
import type { ServerSnapshot, ServiceCatalogEntry } from "../../model";
import { cx } from "../../lib/classnames";
import { matchesServiceQuery, matchesServiceSource, matchesServiceStatus, serviceItems, serviceSourceOptions, type ServiceFilter } from "./service-discovery";
import { ServiceSourceFilter } from "./service-source-filter";
import { ServiceSidebarRow } from "./service-sidebar-row";
import { Button } from "../../components/button";
import { SearchField } from "../../components/search-field";

function ServiceFilters({ value, counts, onChange }: {
  value: ServiceFilter;
  counts: Record<ServiceFilter, number>;
  onChange: (value: ServiceFilter) => void;
}) {
  return <div className="mb-2 flex gap-1 rounded-ui bg-surface-muted p-1" role="group" aria-label="服务筛选">
    {(["all", "online", "error"] as const).map((key) => {
      const active = value === key;
      return <button
        key={key}
        aria-pressed={active}
        className={cx(
          "flex min-h-8 min-w-0 flex-1 items-center justify-center gap-1 whitespace-nowrap rounded-ui border-0 bg-transparent px-1 text-xs font-medium text-copy hover:text-ink",
          active && "bg-surface text-accent shadow-sm",
        )}
        onClick={() => onChange(key)}
      >
        <span>{key === "all" ? "全部" : key === "online" ? "在线" : "异常"}</span>
        <span className={cx(
          "min-w-4 flex-none rounded-full px-1 text-center tabular-nums",
          active ? "bg-accent-soft text-accent" : "bg-transparent text-muted",
        )}>{counts[key]}</span>
      </button>;
    })}
  </div>;
}

export function ServicesSidebarSection({
  servers,
  catalogEntries,
  selectedId,
  query,
  collapsed,
  onSelect,
  onQueryChange,
}: {
  servers: ServerSnapshot[];
  catalogEntries: ServiceCatalogEntry[];
  selectedId?: string;
  query: string;
  collapsed: boolean;
  onSelect: (id: string) => void;
  onQueryChange: (value: string) => void;
}) {
  const [filter, setFilter] = useState<ServiceFilter>("all");
  const [source, setSource] = useState("all");
  const deferredQuery = useDeferredValue(query);
  const items = useMemo(() => serviceItems(servers, catalogEntries), [catalogEntries, servers]);
  const sourceOptions = useMemo(() => serviceSourceOptions(items), [items]);
  const selectedSourceLabel = sourceOptions.find((option) => option.value === source)?.label ?? source;
  const sourceOptionsWithCounts = useMemo(() => sourceOptions.map((option) => ({
    ...option, count: items.filter((item) => matchesServiceSource(item, option.value)).length,
  })), [items, sourceOptions]);
  useEffect(() => {
    if (!sourceOptions.some((option) => option.value === source)) setSource("all");
  }, [source, sourceOptions]);
  const sourceItems = useMemo(() => items.filter((item) => matchesServiceSource(item, source)), [items, source]);
  const counts = useMemo(() => ({
    all: sourceItems.length,
    online: sourceItems.filter((item) => matchesServiceStatus(item, "online")).length,
    error: sourceItems.filter((item) => matchesServiceStatus(item, "error")).length,
  }), [sourceItems]);
  const filteredServices = useMemo(() => {
    return sourceItems.filter((item) => {
      if (!matchesServiceQuery(item, deferredQuery)) return false;
      return matchesServiceStatus(item, filter);
    });
  }, [deferredQuery, filter, sourceItems]);
  const visibleServices = collapsed ? items : filteredServices;

  return <>
    {!collapsed && <>
      <div className="mb-2 flex items-center gap-2">
        <SearchField className="flex-1" label="搜索 MCP 服务和能力" value={query} onChange={(event) => onQueryChange(event.target.value)} placeholder="搜索服务或工具…" onClear={() => onQueryChange("")} clearLabel="清除服务搜索">
          <ServiceSourceFilter value={source} options={sourceOptionsWithCounts} onChange={setSource} />
        </SearchField>
      </div>
      <ServiceFilters value={filter} counts={counts} onChange={setFilter} />
      {source !== "all" && <div className="mb-2 flex h-7 min-w-0 items-center gap-1 rounded-ui bg-accent-soft px-2 text-[11px] text-accent">
        <span className="min-w-0 flex-1 truncate" title={selectedSourceLabel}>来源：{selectedSourceLabel}</span>
        <span className="flex-none tabular-nums">{filteredServices.length}</span>
        <Button variant="ghost" size="xs" iconOnly className="flex-none" onClick={() => setSource("all")} aria-label="清除来源筛选" title="清除来源筛选"><X aria-hidden="true" size={12} /></Button>
      </div>}
      {query.trim() && source === "all" && <div className="mb-1 px-1 text-[11px] text-muted">找到 {filteredServices.length} / {items.length} 个服务</div>}
    </>}
    <nav className={cx("min-h-0 flex-1 overflow-y-auto", collapsed && "space-y-1")} aria-label="MCP 服务" aria-busy={query !== deferredQuery}>
      {visibleServices.map((item) => <ServiceSidebarRow key={item.id} item={item} selected={selectedId === item.id} collapsed={collapsed} onSelect={onSelect} />)}
      {!collapsed && !filteredServices.length && <div className="px-3 py-8 text-center text-[13px] text-muted">
        <p>{!items.length ? "还没有可访问的服务" : filter === "error" && !query.trim() ? "当前没有异常服务" : "没有匹配的服务"}</p>
        {(query.trim() || filter !== "all" || source !== "all") && <Button type="button" size="sm" className="mt-3" onClick={() => { onQueryChange(""); setFilter("all"); setSource("all"); }}>清除筛选</Button>}
      </div>}
    </nav>
  </>;
}
