import { Boxes, GitBranch, LogOut, PanelLeftClose, PanelLeftOpen, Server, Settings, UserRound, Users, X } from "lucide-react";
import type { PlatformMode, RepositoryView, ServerSnapshot, ServiceCatalogEntry, User } from "../model";
import { cx } from "./common";
import { PlatformLogo } from "./platform-logo";
import { RepositoriesSidebarSection } from "./sidebar/repositories-sidebar-section";
import { ServicesSidebarSection } from "./sidebar/services-sidebar-section";

export type ConsoleSection = "servers" | "publications" | "repositories" | "accounts" | "settings";

type ConsoleSidebarProps = {
  section: ConsoleSection;
  platformMode?: PlatformMode;
  servers: ServerSnapshot[];
  catalogEntries: ServiceCatalogEntry[];
  selectedId?: string;
  query: string;
  repos: RepositoryView[];
  filteredRepos: RepositoryView[];
  selectedRepoId?: string;
  repoQuery: string;
  collapsed?: boolean;
  onToggle?: () => void;
  onSectionChange: (section: ConsoleSection) => void;
  onSelectServer: (id: string) => void;
  onQueryChange: (value: string) => void;
  onSelectRepo: (id: string) => void;
  onRepoQueryChange: (value: string) => void;
  mobile?: boolean;
  simulatedUser?: User;
  onOpenSimulation: () => void;
  isAdmin: boolean;
  platformUsername: string;
  platformRole: "admin" | "project";
  onLogout: () => void;
};

const WORKSPACE_ITEMS = [
  ["servers", Server, "服务"],
  ["publications", Boxes, "发布集"],
  ["repositories", GitBranch, "仓库"],
  ["settings", Settings, "设置"],
  ["accounts", Users, "账号"],
] as const;

function SidebarHeader({ collapsed, mobile, onToggle }: { collapsed: boolean; mobile: boolean; onToggle?: () => void }) {
  if (collapsed) {
    return <div className="flex h-[var(--topbar-h)] flex-none items-center justify-center">
      <button className="group relative grid size-8 place-items-center rounded-ui border-0 bg-transparent hover:bg-surface-muted" onClick={onToggle} aria-label="展开侧边栏" title="展开侧边栏">
        <PlatformLogo className="size-6 transition-opacity group-hover:opacity-20 group-focus-visible:opacity-20 motion-reduce:transition-none" />
        <PanelLeftOpen aria-hidden="true" className="absolute opacity-0 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100 motion-reduce:transition-none" size={18} />
      </button>
    </div>;
  }

  return <div className="flex h-[var(--topbar-h)] flex-none items-center gap-2.5 px-3">
    <PlatformLogo className="size-7" />
    <div className="flex min-w-0 flex-1 flex-col">
      <strong className="truncate text-[13px] font-semibold tracking-[-0.01em]" translate="no">MCP Platform</strong>
    </div>
    {onToggle && <button className="grid size-8 flex-none place-items-center rounded-ui border-0 bg-transparent text-muted hover:bg-surface-muted hover:text-ink" onClick={onToggle} aria-label={mobile ? "关闭主导航" : "收起侧边栏"} title={mobile ? "关闭" : "收起侧边栏"}>
      {mobile ? <X aria-hidden="true" size={17} /> : <PanelLeftClose aria-hidden="true" size={17} />}
    </button>}
  </div>;
}

function WorkspaceNavigation({ section, gitMode, collapsed, isAdmin, onChange }: {
  section: ConsoleSection;
  gitMode: boolean;
  collapsed: boolean;
  isAdmin: boolean;
  onChange: (section: ConsoleSection) => void;
}) {
  const items = WORKSPACE_ITEMS.filter(([key]) => (key !== "repositories" || gitMode) && (isAdmin || !["publications","settings","accounts"].includes(key)));

  return <nav className={cx("mb-3 flex flex-col gap-0.5 border-b border-border-subtle pb-3", collapsed && "items-center")} aria-label="主导航">
    {items.map(([key, Icon, label]) => <button
      key={key}
      title={collapsed ? label : undefined}
      className={cx(
        "relative flex min-h-9 items-center rounded-ui border-0 bg-transparent text-left text-xs text-copy hover:bg-surface-muted hover:text-ink",
        collapsed ? "w-9 justify-center px-0" : "w-full gap-2.5 px-2.5",
        section === key && "bg-surface-muted font-medium text-ink",
      )}
      onClick={() => onChange(key)}
      aria-current={section === key ? "page" : undefined}
    >
      <Icon aria-hidden="true" size={16} />
      {!collapsed && <span>{label}</span>}
    </button>)}
  </nav>;
}

export function ConsoleSidebar({
  section,
  platformMode,
  servers,
  catalogEntries,
  selectedId,
  query,
  repos,
  filteredRepos,
  selectedRepoId,
  repoQuery,
  collapsed = false,
  onToggle,
  onSectionChange,
  onSelectServer,
  onQueryChange,
  onSelectRepo,
  onRepoQueryChange,
  mobile = false,
  simulatedUser,
  onOpenSimulation,
  isAdmin,
  platformUsername,
  platformRole,
  onLogout,
}: ConsoleSidebarProps) {
  const simulatedIdentity = simulatedUser?.username ?? simulatedUser?.subject ?? "匿名用户";
  return <div className="flex h-full flex-col bg-surface-subtle">
    <SidebarHeader collapsed={collapsed} mobile={mobile} onToggle={onToggle} />
    <div className={cx("flex min-h-0 flex-1 flex-col", collapsed ? "p-2.5" : "px-3 pb-3 pt-2")}>
      <WorkspaceNavigation section={section} gitMode={platformMode?.capabilities.repositories === true} collapsed={collapsed} isAdmin={isAdmin} onChange={onSectionChange} />
      {section === "servers" && <ServicesSidebarSection
        platformMode={platformMode}
        servers={servers}
        catalogEntries={catalogEntries}
        selectedId={selectedId}
        query={query}
        collapsed={collapsed}
        onSelect={onSelectServer}
        onQueryChange={onQueryChange}
        onManage={() => onSectionChange("settings")}
      />}
      {section === "repositories" && <RepositoriesSidebarSection
        repos={repos}
        filteredRepos={filteredRepos}
        selectedId={selectedRepoId}
        query={repoQuery}
        collapsed={collapsed}
        onSelect={onSelectRepo}
        onQueryChange={onRepoQueryChange}
      />}
      <div className={cx("mt-auto flex flex-none items-center border-t border-border-subtle pt-3", collapsed ? "justify-center" : "gap-2 px-2")}>
        {!collapsed && <span className="min-w-0 flex-1"><small className="block text-[10px] font-medium uppercase tracking-wide text-muted">平台账号</small><strong className="block truncate text-xs font-medium text-ink">{platformUsername}</strong><small className="text-[10px] leading-4 text-muted">{platformRole === "admin" ? "平台管理员" : "项目账号"}</small></span>}
        <button className="grid size-8 flex-none place-items-center rounded-ui border-0 bg-transparent text-muted hover:bg-surface-muted hover:text-ink" onClick={onLogout} aria-label={`退出平台账号 ${platformUsername}`} title="退出平台账号"><LogOut aria-hidden="true" size={15} /></button>
      </div>
      <button
        className={cx(
          "mt-1 flex flex-none items-center border-0 bg-transparent text-left text-copy hover:text-ink",
          collapsed ? "h-10 justify-center px-0" : "w-full gap-2.5 rounded-ui px-2 py-2 hover:bg-surface-muted",
        )}
        onClick={onOpenSimulation}
        aria-label={`设置 Playground 模拟用户：${simulatedIdentity}`}
        title={collapsed ? `模拟用户：${simulatedIdentity}` : "设置 Playground 模拟用户"}
      >
        <span className="grid size-7 flex-none place-items-center rounded-full border border-[var(--ui-avatar-border)] bg-[var(--ui-avatar-bg)] text-[var(--ui-avatar-text)]"><UserRound aria-hidden="true" size={13} /></span>
        {!collapsed && <span className="flex min-w-0 flex-1 flex-col"><small className="text-[10px] font-medium text-muted">Playground 模拟用户</small><strong className="truncate text-xs font-medium text-ink">{simulatedIdentity}</strong><small className="text-[10px] leading-4 text-muted">不影响平台账号权限</small></span>}
      </button>
    </div>
  </div>;
}
