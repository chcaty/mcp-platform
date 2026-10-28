import { lazy, Suspense, useCallback, useEffect, useState } from "react";
import { Settings2, UserRound } from "lucide-react";
import { ExternalServersDialog } from "../features/external-servers";
import { SimulatedUserDialog } from "../features/service-playground/simulated-user-dialog";
import { usePlaygroundIdentity } from "../features/service-playground/use-playground-identity";
import { ServiceWorkspaceView } from "../features/service-detail/service-workspace";
import { useServiceWorkspace } from "../features/service-detail/use-service-workspace";
import { useServiceInventory } from "../features/service-catalog/inventory";
import { useRepositoryList } from "../features/repositories/use-repository-list";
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
import { usePlatformAuth } from "./platform-auth";
import "../styles.css";

const sections = {
  repositories: () => import("../features/repositories"), publications: () => import("../features/tool-publications"),
  observability: () => import("../features/observability"), settings: () => import("../features/settings"),
};
const RepositoriesView = lazy(() => sections.repositories().then((module) => ({ default: module.RepositoriesView })));
const ToolPublicationsView = lazy(() => sections.publications().then((module) => ({ default: module.ToolPublicationsView })));
const ObservabilityView = lazy(() => sections.observability().then((module) => ({ default: module.ObservabilityView })));
const SettingsView = lazy(() => sections.settings().then((module) => ({ default: module.SettingsView })));
const sectionTitles: Record<ConsoleSection, string> = {
  servers: "服务概览", publications: "工具发布集", repositories: "源码仓库", observability: "调用观测", settings: "平台设置",
};

/** Compose navigation and workspaces; forms and requests belong to their feature. */
export default function App() {
  const { account, logout } = usePlatformAuth();
  const canManage = account.role === "admin";
  const [initialLocation] = useState(() => parseConsoleLocation(window.location.search));
  const [section, setSection] = useState<ConsoleSection>(() => !canManage && ["publications", "observability", "settings"].includes(initialLocation.section) ? "servers" : initialLocation.section);
  const [query, setQuery] = useState("");
  const [externalOpen, setExternalOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<"services" | "repositories" | "accounts">("services");
  const [repositoryError, setRepositoryError] = useState<string>();
  const layout = useConsoleLayout();
  const toast = useToast();
  const reportError = useCallback((message?: string) => { if (message) toast({ tone: "danger", title: message }); }, [toast]);
  const api = useApi();
  const { platformMode, servers, catalogEntries, selectedId, setSelectedId, connecting, connectionError, connect } = useServiceInventory(api, section === "servers", initialLocation.serviceId);
  const identity = usePlaygroundIdentity(connecting);
  const workspace = useServiceWorkspace({ selectedId, selected: servers.find((item) => item.id === selectedId), playgroundApi: identity.api, identityKey: identity.token, initialTab: initialLocation.tab, onError: reportError });
  const { stopApp } = workspace;
  const { repos, selectedRepoId, setSelectedRepoId, repoQuery, setRepoQuery, filteredRepos, loadRepos, eventsLive } = useRepositoryList(api, Boolean(platformMode?.capabilities.repositories), section === "repositories", setRepositoryError, initialLocation.repoId);
  const onNavigated = useCallback(() => layout.setMobileOpen(false), [layout.setMobileOpen]);
  const { selectSection, selectService, selectRepository } = useConsoleNavigation({ section, setSection, platformMode, isAdmin: canManage,
    serviceId: selectedId, setServiceId: setSelectedId, serviceTab: workspace.urlTab, requestServiceTab: workspace.requestTab,
    repoId: selectedRepoId, setRepoId: setSelectedRepoId, stopApp, refreshServices: connect, onNavigated, onError: reportError });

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
    if (!canManage) return;
    setSettingsTab(tab); void selectSection("settings");
  };
  const changeIdentity = (change: () => void) => { void stopApp().then(change).catch((reason) => reportError(String(reason))); };
  const selectedCatalog = catalogEntries.find((item) => item.id === selectedId);
  const hasCatalog = servers.length > 0 || catalogEntries.length > 0;
  const showContent = !((connecting || connectionError) && !hasCatalog);
  const sidebar = (collapsed: boolean, onToggle?: () => void, mobile = false) => <ConsoleSidebar
    section={section} platformMode={platformMode} servers={servers} catalogEntries={catalogEntries} selectedId={selectedId} query={query}
    repos={repos} filteredRepos={filteredRepos} selectedRepoId={selectedRepoId} repoQuery={repoQuery} collapsed={collapsed} onToggle={onToggle} mobile={mobile}
    isAdmin={canManage} platformUsername={account.username} platformRole={account.role}
    onLogout={() => { void logout().catch((reason) => reportError(String(reason))); }}
    onSectionChange={(next) => { if (next === "settings") openSettings(); else void selectSection(next); }}
    onSelectServer={(id) => { void selectService(id); }} onQueryChange={setQuery}
    onSelectRepo={(id) => { void selectRepository(id); }} onRepoQueryChange={setRepoQuery} onManageRepositories={() => openSettings("repositories")} />;
  return <>
    <ConsoleLayout layout={layout} sidebar={sidebar}>
      <PageShell kind={section === "servers" ? "workspace" : section === "repositories" ? "detail" : "hub"}
        title={section === "servers" ? workspace.selected?.config.displayName ?? selectedCatalog?.displayName ?? sectionTitles.servers : sectionTitles[section]}
        status={section === "servers" ? workspace.selected?.status : undefined} onOpenNavigation={() => layout.setMobileOpen(true)}
        actions={section === "servers" && workspace.selected && ["app", "tools", "resources", "prompts"].includes(workspace.serviceTab) ?
          <Button size="sm" className="border-border-strong bg-surface max-sm:px-2" onClick={identity.openDialog} aria-label={`配置模拟用户，当前为 ${identity.label}`}
            title={identity.identity.status === "error" ? `身份查询失败：${identity.identity.message}` : "配置 Playground 模拟用户"}>
            <UserRound aria-hidden="true" size={15} /><span className="max-sm:hidden">模拟用户：{identity.label}</span>
            <span className="flex items-center gap-1 border-l border-border-subtle pl-2 text-copy max-sm:border-0 max-sm:pl-0"><Settings2 aria-hidden="true" size={14} /><span className="max-sm:hidden">配置</span></span>
          </Button> : undefined}>
        <PlatformConnectionState connecting={connecting} error={connectionError} hasContent={hasCatalog} onRetry={() => void connect()} />
        {section === "repositories" && repositoryError && <InlineNotice className="mb-4" tone="danger">刷新仓库失败：{repositoryError}<Button size="sm" className="ml-3" onClick={() => void loadRepos()}>重试</Button></InlineNotice>}
        {showContent && <Suspense fallback={<ContentLoading />}>
          {section === "servers" && <ServiceWorkspaceView workspace={workspace} selectedCatalog={selectedCatalog} api={api} playgroundApi={identity.api} platformMode={platformMode} canManage={canManage}
            onServicesChanged={connect} onServiceRemoved={serviceRemoved} onOpenRepository={(id) => { void selectRepository(id); }}
            onOpenSettings={() => openSettings("services")} onManageRepositories={() => openSettings("repositories")} onOpenExternal={() => setExternalOpen(true)} />}
          {section === "publications" && <ToolPublicationsView api={api} servers={servers} platformMode={platformMode} onServersChanged={connect}
            onOpenServices={() => { void selectSection("servers"); }} onOpenRepositories={() => { void selectSection("repositories"); }} />}
          {section === "repositories" && <RepositoriesView key={selectedRepoId} repos={repos} repoId={selectedRepoId} live={eventsLive} isAdmin={canManage} repositoriesManaged={platformMode?.repositoriesManaged} onReposChanged={loadRepos} onOpenSettings={() => openSettings("repositories")} />}
          {section === "observability" && <ObservabilityView api={api} servers={servers} />}
          {section === "settings" && <SettingsView platformMode={platformMode} initialTab={settingsTab} onOpenServices={() => { void selectSection("servers"); }} onExternalServersChanged={refreshServices} onRepositoriesChanged={loadRepos} />}
        </Suspense>}
      </PageShell>
    </ConsoleLayout>
    <SimulatedUserDialog open={identity.open} draft={identity.draft} identityError={identity.draft.trim() === identity.token && identity.identity.status === "error" ? identity.identity.message : undefined}
      onDraftChange={identity.setDraft} onClose={() => identity.setOpen(false)} onClear={() => changeIdentity(identity.clear)} onSave={() => changeIdentity(identity.save)} onTestCurrentUser={identity.testCurrentUser} />
    <ExternalServersDialog open={externalOpen} onClose={() => setExternalOpen(false)} api={api} onChanged={refreshServices} />
  </>;
}
