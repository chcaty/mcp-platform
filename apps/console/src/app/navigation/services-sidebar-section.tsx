import { useDeferredValue, useEffect, useMemo, useState } from "react";
import { Search, Settings2, X } from "lucide-react";
import type { PlatformMode, ServerSnapshot, ServiceCatalogEntry } from "../../model";
import { cx } from "../../components/common";
import { matchesServiceQuery, matchesServiceSource, serviceItems, serviceSourceOptions, type ServiceItem } from "./service-discovery";
import { ServiceSourceFilter } from "./service-source-filter";
import {
  ServiceCapabilityIcon,
  serviceOriginLabel,
  serviceStatusLabel,
  sidebarIconClass,
  sidebarItemClass,
  statusDotClass,
} from "./sidebar-presenters";

type ServiceFilter = "all" | "online" | "error";

/**
 * "异常" is an operational alert filter, not the complement of "在线".
 * Repository-only discoveries, deliberately disabled entries, stopped history
 * and instances that are still starting are lifecycle states, not failures.
 */
function isAbnormal(item: ServiceItem) {
  return Boolean(item.catalog?.conflicts.length)
    || item.live?.status === "error"
    || item.catalog?.observedState === "error"
    || item.catalog?.observedState === "degraded";
}

function isOnline(item: ServiceItem) {
  return !isAbnormal(item)
    && (item.live?.status === "connected" || item.catalog?.observedState === "connected");
}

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
          "flex min-h-8 min-w-0 flex-1 items-center justify-center gap-1 whitespace-nowrap rounded-ui border-0 bg-transparent px-1 text-xs font-medium text-copy outline-none hover:text-ink focus-visible:ring-2 focus-visible:ring-accent/30",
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

function ServiceRow({ item, selected, collapsed, onSelect }: {
  item: ServiceItem;
  selected: boolean;
  collapsed: boolean;
  onSelect: (id: string) => void;
}) {
  const observed = item.catalog?.observedState;
  const status = observed === "error" || observed === "degraded"
    ? observed : item.live?.status ?? observed ?? "disabled";
  const origin = item.catalog?.origins[0]?.type;
  const conflict = Boolean(item.catalog?.conflicts.length);
  const statusTextClass = conflict || status === "error" ? "text-danger"
    : status === "connected" ? "text-success"
      : status === "starting" || status === "degraded" ? "text-warning" : "text-muted";

  return <button
    className={cx(
      sidebarItemClass,
      collapsed && "mx-auto mb-0 !min-h-10 !w-10 justify-center p-1",
      selected && "service-sidebar-item--selected text-ink shadow-sm",
      conflict && "border-warning-border",
    )}
    onClick={() => onSelect(item.id)}
    aria-current={selected ? "true" : undefined}
    title={collapsed ? `${item.displayName} · ${serviceStatusLabel(status, conflict)}` : item.catalog?.conflicts[0]}
  >
    <span className={cx(sidebarIconClass, "service-sidebar-item__icon relative", selected && "text-accent")}>
      <ServiceCapabilityIcon
        id={item.id}
        displayName={item.displayName}
        tools={item.live?.tools ?? item.catalog?.capabilities?.tools}
        resources={item.live?.resources ?? item.catalog?.capabilities?.resources}
        origin={origin}
        transport={item.live?.config.transport}
      />
      {collapsed && <span className={cx("absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full border-2 border-surface", statusDotClass(status, conflict))} />}
    </span>
    {!collapsed && <>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center justify-between gap-2">
          <strong className="truncate text-[13px] font-medium leading-5">{item.displayName}</strong>
          <span className={cx("inline-flex flex-none items-center gap-1 text-[10px] leading-4", statusTextClass)}>
            <span className={cx("size-1.5 rounded-full", statusDotClass(status, conflict))} />
            {serviceStatusLabel(status, conflict)}
          </span>
        </span>
        <small className="flex min-w-0 items-center gap-1.5 text-[11px] leading-4 text-muted">
          <span className="truncate font-mono">{item.id}</span>
          {origin && <em className="flex-none rounded bg-surface-muted px-1 py-0.5 text-xs not-italic leading-none">{serviceOriginLabel[origin]}</em>}
        </small>
      </span>
    </>}
  </button>;
}

export function ServicesSidebarSection({
  platformMode,
  servers,
  catalogEntries,
  selectedId,
  query,
  collapsed,
  onSelect,
  onQueryChange,
  onManage,
  canManage,
}: {
  platformMode?: PlatformMode;
  servers: ServerSnapshot[];
  catalogEntries: ServiceCatalogEntry[];
  selectedId?: string;
  query: string;
  collapsed: boolean;
  onSelect: (id: string) => void;
  onQueryChange: (value: string) => void;
  onManage: () => void;
  canManage: boolean;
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
    online: sourceItems.filter(isOnline).length,
    error: sourceItems.filter(isAbnormal).length,
  }), [sourceItems]);
  const filteredServices = useMemo(() => {
    return sourceItems.filter((item) => {
      if (!matchesServiceQuery(item, deferredQuery)) return false;
      if (filter === "online") return isOnline(item);
      if (filter === "error") return isAbnormal(item);
      return true;
    });
  }, [deferredQuery, filter, sourceItems]);
  const visibleServices = collapsed ? items : filteredServices;

  return <>
    {!collapsed && <>
      <div className="mb-3 flex min-w-0 items-center justify-between gap-2">
        <div className="min-w-0">
          <h2 className="text-sm font-semibold leading-5 tracking-[-0.01em] text-ink">MCP 服务</h2>
          <p className="text-xs leading-5 text-muted">{items.length} 个服务</p>
        </div>
        {canManage && <button className="grid size-8 flex-none place-items-center rounded-control border border-border bg-transparent text-copy hover:border-border-strong hover:bg-surface-muted hover:text-ink" onClick={onManage} aria-label="服务接入设置" title={platformMode?.capabilities.repositories ? "管理 Git 源码部署与外部接入" : "管理本地托管与外部接入"}><Settings2 aria-hidden="true" size={15} /></button>}
      </div>
      <div className="mb-2 flex items-center gap-2">
        <div role="search" className="flex h-10 min-w-0 flex-1 items-center gap-2 rounded-control border border-border bg-surface-subtle px-3 text-muted transition-[border-color,box-shadow] focus-within:border-accent/50 focus-within:ring-2 focus-within:ring-accent/20">
          <Search size={15} />
          <input className="min-w-0 flex-1 border-0 bg-transparent text-xs outline-none" value={query} onChange={(event) => onQueryChange(event.target.value)} placeholder="搜索服务或工具…" aria-label="搜索 MCP 服务和能力" />
          {query && <button type="button" className="grid size-6 flex-none place-items-center rounded text-muted hover:bg-surface-muted hover:text-ink" onClick={() => onQueryChange("")} aria-label="清除服务搜索" title="清除搜索"><X aria-hidden="true" size={14} /></button>}
        </div>
      </div>
      <ServiceFilters value={filter} counts={counts} onChange={setFilter} />
      <div className="mb-2"><ServiceSourceFilter value={source} options={sourceOptionsWithCounts} onChange={setSource} /></div>
      {source !== "all" && <div className="mb-2 flex h-7 min-w-0 items-center gap-1 rounded-ui bg-accent-soft px-2 text-[11px] text-accent">
        <span className="min-w-0 flex-1 truncate" title={selectedSourceLabel}>来源：{selectedSourceLabel}</span>
        <span className="flex-none tabular-nums">{filteredServices.length}</span>
        <button type="button" onClick={() => setSource("all")} aria-label="清除来源筛选" title="清除来源筛选" className="grid size-5 flex-none place-items-center rounded hover:bg-accent/10 focus-visible:outline-2 focus-visible:outline-accent"><X aria-hidden="true" size={12} /></button>
      </div>}
      {query.trim() && source === "all" && <div className="mb-1 px-1 text-[11px] text-muted">找到 {filteredServices.length} / {items.length} 个服务</div>}
    </>}
    <nav className={cx("min-h-0 flex-1 overflow-y-auto", collapsed && "space-y-1")} aria-label="MCP 服务" aria-busy={query !== deferredQuery}>
      {visibleServices.map((item) => <ServiceRow key={item.id} item={item} selected={selectedId === item.id} collapsed={collapsed} onSelect={onSelect} />)}
      {!collapsed && !filteredServices.length && <div className="px-3 py-8 text-center text-[13px] text-muted">
        <p>{!items.length ? "还没有可访问的服务" : filter === "error" && !query.trim() ? "当前没有异常服务" : "没有匹配的服务"}</p>
        {(query.trim() || filter !== "all" || source !== "all") && <button type="button" className="secondary-button compact mt-3" onClick={() => { onQueryChange(""); setFilter("all"); setSource("all"); }}>清除筛选</button>}
      </div>}
    </nav>
  </>;
}
