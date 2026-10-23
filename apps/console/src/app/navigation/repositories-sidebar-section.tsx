import { GitBranch, Search, Settings2 } from "lucide-react";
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
      <div className="mb-2 flex items-center justify-between px-2 text-xs font-medium text-copy">
        <span>仓库注册表</span>
        <span className="min-w-5 rounded-full bg-surface-muted px-1 text-center">{repos.length}</span>
      </div>
      <div className="mb-3 flex items-center gap-2"><label className="flex h-10 min-w-0 flex-1 items-center gap-2 rounded-control border border-border bg-surface px-3 text-muted focus-within:border-border-strong focus-within:ring-2 focus-within:ring-accent/30">
        <Search size={15} />
        <input className="min-w-0 flex-1 border-0 bg-transparent text-[13px] outline-none" value={query} onChange={(event) => onQueryChange(event.target.value)} placeholder="搜索仓库…" aria-label="搜索仓库" />
      </label>{canManage && <button className="grid size-10 flex-none place-items-center rounded-control border border-border bg-transparent text-copy hover:border-border-strong hover:bg-surface-muted hover:text-ink" onClick={onManage} aria-label="仓库接入设置" title="仓库接入设置"><Settings2 aria-hidden="true" size={15} /></button>}</div>
    </>}
    <nav className="min-h-0 flex-1 overflow-y-auto" aria-label="Git 仓库">
      {filteredRepos.map(({ spec, checkout }) => {
        const mcpCount = checkout?.mcps?.length ?? 0;
        const synced = Boolean(checkout && !checkout.error);
        const status = synced ? "connected" : checkout ? "error" : "pending";
        return <button
          key={spec.id}
          title={collapsed ? spec.displayName ?? spec.id : undefined}
          className={cx(sidebarItemClass, collapsed && "mx-auto !min-h-10 !w-10 justify-center p-1", selectedId === spec.id && selectedSidebarItemClass)}
          onClick={() => onSelect(spec.id)}
          aria-current={selectedId === spec.id ? "true" : undefined}
        >
          <span className={cx(sidebarIconClass, "relative")}>
            <GitBranch size={17} />
            {collapsed && <span className={cx("absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full border-2 border-surface", statusDotClass(status))} />}
          </span>
          {!collapsed && <>
            <span className="flex min-w-0 flex-1 flex-col">
              <strong className="truncate text-[13px] font-medium leading-5">{spec.displayName ?? spec.id}</strong>
              <small className="truncate font-mono text-xs text-muted">{checkout?.commit ? `${spec.ref} · ${checkout.commit.slice(0, 8)}` : `${spec.id} · ${spec.auth}`}</small>
            </span>
            <span className="flex flex-none flex-col items-end gap-1">
              <em className="whitespace-nowrap text-xs not-italic text-muted">{mcpCount} MCP</em>
              <span className={cx("size-2 flex-none rounded-full", statusDotClass(status))} />
            </span>
          </>}
        </button>;
      })}
      {!filteredRepos.length && <p className="px-3 py-8 text-center text-[13px] text-muted">没有匹配的仓库</p>}
    </nav>
  </>;
}
