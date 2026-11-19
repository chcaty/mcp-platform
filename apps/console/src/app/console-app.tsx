import { lazy, Suspense, useCallback, useEffect, useState } from "react";
import { ChevronDown, UserRound } from "lucide-react";
import { ExternalServersDialog } from "../features/external-servers";
import { SimulatedUserDialog } from "../features/service-playground/simulated-user-dialog";
import { usePlaygroundIdentity } from "../features/service-playground/use-playground-identity";
import { ServiceWorkspaceView } from "../features/service-detail/service-workspace";
import { useServiceWorkspace } from "../features/service-detail/use-service-workspace";
import { useServiceInventory } from "../features/service-catalog/inventory";
import { useRepositoryList } from "../features/repositories/use-repository-list";
import { defaultMarketplaceFilters, type MarketplaceFilters } from "../features/marketplace/model";
import { Button } from "../components/button";
import { ContentLoading } from "../components/content-loading";
import { InlineNotice } from "../components/inline-notice";
import { PageShell } from "../components/page-shell";
import { useToast } from "../components/toast";
import { ConsoleSidebar } from "./navigation/console-sidebar";
import { parseConsoleLocation, type ConsoleSection } from "./navigation/console-location";
import { useConsoleNavigation } from "./navigation/use-console-navigation";
import { ConsoleLayout, useConsoleLayout } from "./console-layout";
import { PlatformConnectionState } from "./platform-connection-state";
import { useApi } from "../api";
import "../styles.css";

const sections = {
  marketplace: () => import("../features/marketplace"),
  repositories: () => import("../features/repositories"), publications: () => import("../features/tool-publications"),
  observability: () => import("../features/observability"), settings: () => import("../features/settings"),
};
const RepositoriesView = lazy(() => sections.repositories().then((module) => ({ default: module.RepositoriesView })));
const ToolPublicationsView = lazy(() => sections.publications().then((module) => ({ default: module.ToolPublicationsView })));
const ObservabilityView = lazy(() => sections.observability().then((module) => ({ default: module.ObservabilityView })));
const SettingsView = lazy(() => sections.settings().then((module) => ({ default: module.SettingsView })));
const MarketplaceView = lazy(() => sections.marketplace().then((module) => ({ default: module.MarketplaceView })));
const sectionTitles: Record<ConsoleSection, string> = {
  servers: "服务概览", marketplace: "能力市场", publications: "工具组合", repositories: "源码仓库", observability: "调用观测", settings: "平台设置",
};

/** Compose navigation and workspaces; forms and requests belong to their feature. */
export default function App() {
  const [initialLocation] = useState(() => parseConsoleLocation(window.location.search));
  const [section, setSection] = useState<ConsoleSection>(initialLocation.section);
  const [query, setQuery] = useState("");
  const [marketMcpId, setMarketMcpId] = useState<string | undefined>(initialLocation.mcpId);
  const [marketKind, setMarketKind] = useState<"mcp" | "skill">(initialLocation.marketKind ?? "mcp");
  const [skillId, setSkillId] = useState<string | undefined>(initialLocation.skillId);
  const [marketFilters, setMarketFilters] = useState<MarketplaceFilters>(defaultMarketplaceFilters);
  const [externalOpen, setExternalOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<"services" | "repositories" | "authorization-codes">("services");
  const [repositoryError, setRepositoryError] = useState<string>();
  const layout = useConsoleLayout();
  const toast = useToast();
  const reportError = useCallback((message?: string) => { if (message) toast({ tone: "danger", title: message }); }, [toast]);
  const api = useApi();
  const { platformMode, servers, catalogEntries, selectedId, setSelectedId, connecting, connectionError, connect } = useServiceInventory(api, section === "servers", initialLocation.serviceId);
  const identity = usePlaygroundIdentity(section === "servers" && !connecting);
  const workspace = useServiceWorkspace({ active: section === "servers", selectedId, selected: servers.find((item) => item.id === selectedId), playgroundApi: identity.api, identityKey: identity.token, initialTab: initialLocation.tab, onError: reportError });
  const { stop: stopApp } = workspace.app;
  const { repos, reposReady, selectedRepoId, setSelectedRepoId, repoQuery, setRepoQuery, filteredRepos, loadRepos, forgetRepository, eventsLive } = useRepositoryList(api, Boolean(platformMode?.capabilities.repositories), section === "repositories", setRepositoryError, initialLocation.repoId);
  const onNavigated = useCallback(() => layout.setMobileOpen(false), [layout.setMobileOpen]);
  const { selectSection, selectService, selectRepository, selectMarketEntry, selectSkill } = useConsoleNavigation({ section, setSection, platformMode,
    serviceId: selectedId, setServiceId: setSelectedId, serviceTab: workspace.urlTab, requestServiceTab: workspace.requestTab,
    repoId: selectedRepoId, setRepoId: setSelectedRepoId, mcpId: marketMcpId, setMcpId: setMarketMcpId, marketKind, setMarketKind, skillId, setSkillId,
    stopApp, refreshServices: connect, onNavigated, onError: reportError });

  useEffect(() => {
    const warm = () => { for (const load of Object.values(sections)) void load().catch(() => undefined); };
    if ("requestIdleCallback" in window) {
      const idle = window.requestIdleCallback(warm, { timeout: 3_000 });
      return () => window.cancelIdleCallback(idle);
    }
    const timer = setTimeout(warm, 1_500);
    return () => clearTimeout(timer);
  }, []);
  const refreshServices = useCallback(async () => { await stopApp(); await connect(); }, [stopApp, connect]);
  const serviceRemoved = useCallback(async (id: string) => {
    await stopApp(); setSelectedId((current) => current === id ? undefined : current); await connect();
  }, [stopApp, setSelectedId, connect]);
  const openSettings = (tab: typeof settingsTab = "services") => {
    setSettingsTab(tab); void selectSection("settings");
  };
  const changeIdentity = (change: () => void) => { void stopApp().then(change).catch((reason) => reportError(String(reason))); };
  const selectedCatalog = catalogEntries.find((item) => item.id === selectedId);
  const hasCatalog = servers.length > 0 || catalogEntries.length > 0;
  const hasSectionData = section === "servers" ? hasCatalog
    : section === "repositories" || section === "settings" ? Boolean(platformMode) : true;
  const showContent = section === "marketplace" || !((connecting || connectionError) && !hasSectionData);
  const sidebar = (collapsed: boolean, onToggle?: () => void, mobile = false) => <ConsoleSidebar
    section={section} platformMode={platformMode} servers={servers} catalogEntries={catalogEntries} selectedId={selectedId} query={query}
    repos={repos} filteredRepos={filteredRepos} selectedRepoId={selectedRepoId} repoQuery={repoQuery} collapsed={collapsed} onToggle={onToggle} mobile={mobile}
    onSectionChange={(next) => { if (next === "settings") openSettings(); else void selectSection(next); }}
    onSelectServer={(id) => { void selectService(id); }} onQueryChange={setQuery}
    onSelectRepo={(id) => { void selectRepository(id); }} onRepoQueryChange={setRepoQuery} onManageRepositories={() => openSettings("repositories")} />;
  return <>
    <ConsoleLayout layout={layout} sidebar={sidebar}>
      <PageShell kind={section === "servers" ? "workspace" : section === "repositories" || section === "marketplace" && (marketMcpId || skillId) ? "detail" : "hub"}
        title={section === "servers" ? workspace.selected?.config.displayName ?? selectedCatalog?.displayName ?? sectionTitles.servers : sectionTitles[section]}
        status={section === "servers" ? workspace.selected?.status : undefined} onOpenNavigation={() => layout.setMobileOpen(true)}
        actions={section === "servers" && workspace.selected && ["app", "tools", "resources", "prompts"].includes(workspace.serviceTab) ?
          <Button variant="ghost" size="sm" className="max-w-[min(320px,40vw)]" onClick={identity.openDialog} aria-label={`配置模拟用户，当前为 ${identity.label}`} aria-haspopup="dialog"
            title={identity.identity.status === "error" ? `身份查询失败：${identity.identity.message}` : "配置 Playground 模拟用户"}>
            <UserRound aria-hidden="true" size={15} className="flex-none text-muted" /><span className="flex-none text-xs text-muted max-sm:hidden">模拟用户</span><span className="min-w-0 truncate max-sm:hidden">{identity.label}</span>
            <ChevronDown aria-hidden="true" size={14} className="flex-none text-muted" />
          </Button> : undefined}>
        {section !== "marketplace" && <PlatformConnectionState connecting={connecting} error={connectionError} hasContent={hasSectionData} onRetry={() => void connect()} />}
        {section === "repositories" && repositoryError && <InlineNotice className="mb-4" tone="danger">刷新仓库失败：{repositoryError}<Button size="sm" className="ml-3" onClick={() => void loadRepos()}>重试</Button></InlineNotice>}
        {showContent && <Suspense fallback={<ContentLoading />}>
          {section === "marketplace" && <MarketplaceView api={api} platformMode={platformMode} selectedId={marketMcpId}
            kind={marketKind} skillId={skillId} onSelectSkill={(id) => { void selectSkill(id); }}
            onKindChange={(kind) => { if (kind === "skill") void selectSkill(); else void selectMarketEntry(); }} filters={marketFilters} onFiltersChange={setMarketFilters} onSelect={(id) => { void selectMarketEntry(id); }}
            onOpenService={(id, tab) => { void selectService(id, tab); }} onOpenRepository={(id) => { void selectRepository(id); }} />}
          {section === "servers" && <ServiceWorkspaceView workspace={workspace} selectedCatalog={selectedCatalog} api={api} playgroundApi={identity.api} platformMode={platformMode} canManage
            onServicesChanged={connect} onServiceRemoved={serviceRemoved} onOpenRepository={(id) => { void selectRepository(id); }}
            onOpenSettings={() => openSettings("services")} onManageRepositories={() => openSettings("repositories")} onOpenExternal={() => setExternalOpen(true)} />}
          {section === "publications" && <ToolPublicationsView api={api} servers={servers} platformMode={platformMode} onServersChanged={connect}
            onOpenServices={() => { void selectSection("servers"); }} onOpenRepositories={() => { void selectSection("repositories"); }} />}
          {section === "repositories" && (reposReady ? <RepositoriesView key={selectedRepoId} repos={repos} repoId={selectedRepoId} live={eventsLive} repositoriesManaged={platformMode?.repositoriesManaged} onReposChanged={loadRepos} onOpenSettings={() => openSettings("repositories")} onOpenSkill={(id) => { void selectSkill(id); }} onChooseRepository={() => setSelectedRepoId(undefined)} /> : !repositoryError && <ContentLoading label="正在读取仓库目录…" />)}
          {section === "observability" && <ObservabilityView api={api} servers={servers} />}
          {section === "settings" && <SettingsView platformMode={platformMode} initialTab={settingsTab} onOpenServices={() => { void selectSection("servers"); }} onExternalServersChanged={refreshServices} onRepositoryRemoved={forgetRepository} />}
        </Suspense>}
      </PageShell>
    </ConsoleLayout>
    <SimulatedUserDialog open={identity.open} draft={identity.draft} currentIdentityLabel={identity.label} identityError={identity.draft.trim() === identity.token && identity.identity.status === "error" ? identity.identity.message : undefined}
      onDraftChange={identity.setDraft} onClose={() => identity.setOpen(false)} onClear={() => changeIdentity(identity.clear)} onSave={() => changeIdentity(identity.save)} onTestCurrentUser={identity.testCurrentUser} />
    <ExternalServersDialog open={externalOpen} onClose={() => setExternalOpen(false)} api={api} onChanged={refreshServices} />
  </>;
}
