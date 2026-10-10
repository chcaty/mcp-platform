import { useDeferredValue, useMemo, useState } from "react";
import { Plus, Search } from "lucide-react";
import type { PlatformMode, ServerSnapshot, ServiceCatalogEntry } from "../../model";
import { cx } from "../common";
import {
  selectedSidebarItemClass,
  ServiceCapabilityIcon,
  serviceOriginLabel,
  serviceStatusLabel,
  sidebarIconClass,
  sidebarItemClass,
  statusDotClass,
} from "./sidebar-presenters";

type ServiceFilter = "all" | "online" | "error";

type ServiceItem = {
  id: string;
  displayName: string;
  live?: ServerSnapshot;
  catalog?: ServiceCatalogEntry;
};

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
  return <div className="mb-2 flex gap-3 border-b border-border-subtle px-1" role="group" aria-label="服务筛选">
    {(["all", "online", "error"] as const).map((key) => {
      const active = value === key;
      return <button
        key={key}
        aria-pressed={active}
        className={cx(
          "relative flex min-h-8 min-w-0 items-center justify-center gap-1 whitespace-nowrap border-0 bg-transparent px-0 text-[11px] font-medium text-copy outline-none after:absolute after:inset-x-0 after:bottom-0 after:h-px after:scale-x-0 after:bg-ink after:transition-transform hover:text-ink focus-visible:ring-2 focus-visible:ring-accent/30",
          active && "text-ink after:scale-x-100",
        )}
        onClick={() => onChange(key)}
      >
        <span>{key === "all" ? "全部" : key === "online" ? "在线" : "异常"}</span>
        <span className={cx(
          "min-w-4 flex-none rounded-full px-1 text-center tabular-nums",
          "bg-transparent text-muted",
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
  const status = item.live?.status ?? item.catalog?.observedState ?? "disabled";
  const origin = item.catalog?.origins[0]?.type;
  const conflict = Boolean(item.catalog?.conflicts.length);

  return <button
    className={cx(
      sidebarItemClass,
      collapsed && "mx-auto mb-0 !min-h-10 !w-10 justify-center p-1",
      selected && selectedSidebarItemClass,
      conflict && "border-warning-border",
    )}
    onClick={() => onSelect(item.id)}
    aria-current={selected ? "true" : undefined}
    title={collapsed ? `${item.displayName} · ${serviceStatusLabel(status, conflict)}` : item.catalog?.conflicts[0]}
  >
    <span className={cx(sidebarIconClass, "relative", selected && "bg-accent-soft text-accent")}>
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
      <span className="flex min-w-0 flex-1 flex-col">
        <strong className="truncate text-[13px] font-medium leading-5">{item.displayName}</strong>
        <small className="flex min-w-0 items-center gap-1.5 text-xs text-muted">
          <span className="truncate font-mono">{item.id}</span>
          {origin && <em className="flex-none rounded bg-surface-muted px-1 py-0.5 text-[10px] not-italic leading-none">{serviceOriginLabel[origin]}</em>}
        </small>
      </span>
      <span className={cx("size-2 flex-none rounded-full", statusDotClass(status, conflict))} title={serviceStatusLabel(status, conflict)} aria-label={serviceStatusLabel(status, conflict)} />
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
}) {
  const [filter, setFilter] = useState<ServiceFilter>("all");
  const deferredQuery = useDeferredValue(query);
  const serviceItems = useMemo<ServiceItem[]>(() => {
    const liveById = new Map(servers.map((server) => [server.id, server]));
    const catalogById = new Map(catalogEntries.map((entry) => [entry.id, entry]));
    return [
      ...catalogEntries.map((catalog) => ({ id: catalog.id, displayName: catalog.displayName, live: liveById.get(catalog.id), catalog })),
      ...servers.filter((server) => !catalogById.has(server.id)).map((server) => ({ id: server.id, displayName: server.config.displayName, live: server })),
    ].sort((left, right) => left.displayName.localeCompare(right.displayName, "zh-CN"));
  }, [catalogEntries, servers]);
  const counts = useMemo(() => ({
    all: serviceItems.length,
    online: serviceItems.filter(isOnline).length,
    error: serviceItems.filter(isAbnormal).length,
  }), [serviceItems]);
  const filteredServices = useMemo(() => {
    const normalizedQuery = deferredQuery.trim().toLowerCase();
    return serviceItems.filter((item) => {
      if (!`${item.id} ${item.displayName}`.toLowerCase().includes(normalizedQuery)) return false;
      if (filter === "online") return isOnline(item);
      if (filter === "error") return isAbnormal(item);
      return true;
    });
  }, [deferredQuery, filter, serviceItems]);
  const visibleServices = collapsed ? serviceItems : filteredServices;

  return <>
    {!collapsed && <>
      <div className="mb-2 flex items-center gap-2">
        <label className="flex h-9 min-w-0 flex-1 items-center gap-2 rounded-control border border-border bg-transparent px-2.5 text-muted focus-within:border-border-strong focus-within:ring-2 focus-within:ring-accent/30">
          <Search size={15} />
          <input className="min-w-0 flex-1 border-0 bg-transparent text-xs outline-none" value={query} onChange={(event) => onQueryChange(event.target.value)} placeholder={`搜索 ${counts.all} 个服务…`} aria-label="搜索 MCP 服务" />
        </label>
        <button className="grid size-9 flex-none place-items-center rounded-control border border-border bg-transparent text-copy hover:border-border-strong hover:bg-surface-muted hover:text-ink" onClick={onManage} aria-label="添加或管理服务" title={platformMode?.capabilities.repositories ? "管理 Git 源码部署与外部接入" : "管理本地托管与外部接入"}><Plus size={15} /></button>
      </div>
      <ServiceFilters value={filter} counts={counts} onChange={setFilter} />
    </>}
    <nav className={cx("min-h-0 flex-1 overflow-y-auto", collapsed && "space-y-1")} aria-label="MCP 服务" aria-busy={query !== deferredQuery}>
      {visibleServices.map((item) => <ServiceRow key={item.id} item={item} selected={selectedId === item.id} collapsed={collapsed} onSelect={onSelect} />)}
      {!collapsed && !filteredServices.length && <p className="px-3 py-8 text-center text-[13px] text-muted">{filter === "error" && !query.trim() ? "当前没有异常服务" : "没有匹配的服务"}</p>}
    </nav>
  </>;
}
