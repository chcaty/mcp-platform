import { GitBranch, Search, Settings2, X } from "lucide-react";
import type { RepositoryView } from "../../model";
import { cx } from "../../components/common";
import { selectedSidebarItemClass, sidebarIconClass, sidebarItemClass, statusDotClass } from "./sidebar-presenters";

export function RepositoriesSidebarSection({
  repos,
  filteredRepos,
  selectedId,
  query,
  collapsed,
  onSelect,
  onQueryChange,
  onManage,
  canManage,
}: {
  repos: RepositoryView[];
  filteredRepos: RepositoryView[];
  selectedId?: string;
  query: string;
  collapsed: boolean;
  onSelect: (id: string) => void;
  onQueryChange: (value: string) => void;
  onManage: () => void;
  canManage: boolean;
}) {
  return <>
    {!collapsed && <>
      <div className="mb-3 flex items-center justify-between gap-2">
        <div><h2 className="text-sm font-semibold leading-5 text-ink">Git 仓库</h2><p className="text-xs leading-5 text-muted">{repos.length} 个仓库</p></div>
        {canManage && <button className="grid size-8 flex-none place-items-center rounded-ui border-0 bg-transparent text-muted hover:bg-surface-muted hover:text-ink" onClick={onManage} aria-label="仓库接入设置" title="仓库接入设置"><Settings2 aria-hidden="true" size={15} /></button>}
      </div>
      <div role="search" className="mb-3 flex h-10 min-w-0 items-center gap-2 rounded-control border border-border bg-surface-subtle px-3 text-muted focus-within:border-accent/50 focus-within:ring-2 focus-within:ring-accent/20">
        <Search aria-hidden="true" size={15} />
        <input className="min-w-0 flex-1 border-0 bg-transparent text-xs outline-none" value={query} onChange={(event) => onQueryChange(event.target.value)} placeholder="搜索仓库…" aria-label="搜索仓库" />
        {query && <button type="button" className="grid size-6 flex-none place-items-center rounded text-muted hover:bg-surface-muted hover:text-ink" onClick={() => onQueryChange("")} aria-label="清除仓库搜索"><X aria-hidden="true" size={14} /></button>}
      </div>
    </>}
    <nav className="min-h-0 flex-1 overflow-y-auto" aria-label="Git 仓库">
      {filteredRepos.map(({ spec, checkout }) => {
        const mcpCount = checkout?.mcps?.length ?? 0;
        const synced = Boolean(checkout && !checkout.error);
        const status = !spec.enabled ? "disabled" : synced ? "connected" : checkout ? "error" : "pending";
        const statusLabel = !spec.enabled ? "已停用" : synced ? "已同步" : checkout ? "同步失败" : "待同步";
        return <button
          key={spec.id}
          title={collapsed ? spec.displayName ?? spec.id : undefined}
          className={cx(sidebarItemClass, collapsed && "mx-auto !min-h-10 !w-10 justify-center p-1", selectedId === spec.id && selectedSidebarItemClass)}
          onClick={() => onSelect(spec.id)}
          aria-current={selectedId === spec.id ? "true" : undefined}
        >
          <span className={cx(sidebarIconClass, "relative")}>
            <GitBranch aria-hidden="true" size={17} />
            {collapsed && <span className={cx("absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full border-2 border-surface", statusDotClass(status))} />}
          </span>
          {!collapsed && <>
            <span className="flex min-w-0 flex-1 flex-col">
              <strong title={spec.displayName ?? spec.id} className="truncate text-[13px] font-medium leading-5">{spec.displayName ?? spec.id}</strong>
              <small className="truncate font-mono text-xs text-muted">{checkout?.commit ? `${spec.ref} · ${checkout.commit.slice(0, 8)}` : `${spec.id} · ${spec.auth}`}</small>
            </span>
            <span className="flex flex-none flex-col items-end gap-1">
              <span className="flex items-center gap-1 whitespace-nowrap text-[11px] text-muted"><span aria-hidden="true" className={cx("size-1.5 flex-none rounded-full", statusDotClass(status))} />{statusLabel}</span>
              <em className="whitespace-nowrap text-[11px] not-italic text-muted">{mcpCount} 个服务</em>
            </span>
          </>}
        </button>;
      })}
      {!filteredRepos.length && <div className="px-3 py-8 text-center text-[13px] text-muted"><p>{repos.length ? "没有匹配的仓库" : "还没有可访问的仓库"}</p>{query && <button type="button" className="secondary-button compact mt-3" onClick={() => onQueryChange("")}>清除搜索</button>}</div>}
    </nav>
  </>;
}
