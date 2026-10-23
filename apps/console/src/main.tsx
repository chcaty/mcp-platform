import { Fragment, lazy, Suspense, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import type { ReadResourceResult } from "@modelcontextprotocol/client";
import {
  Dialog, DialogPanel,
  Tab, TabGroup, TabPanel, Transition, TransitionChild,
} from "@headlessui/react";
import {
  Activity, AlertTriangle, Cable, CircleAlert, Code2, Database,
  FileCode2, Plus, Settings2, UserRound,
  ShieldCheck, Sparkles,
} from "lucide-react";
import { appResourceUri, isAppOnlyTool } from "./mcp-capabilities";
import { ServiceCatalogDetail, catalogDeletionGuidance } from "./features/service-catalog";
import { ExternalServersDialog } from "./features/external-servers";
import { ResourcePlaygroundPanel } from "./features/service-playground/resource-panel";
import { ToolPlaygroundPanel } from "./features/service-playground/tool-panel";
import { ToolDeclarationsView } from "./features/tool-declarations";
import { cx, primaryTabClass, primaryTabCountClass } from "./components/common";
import { EmptyState } from "./components/empty-state";
import { SimulatedUserDialog } from "./components/auth-token-dialog";
import { ConsoleSidebar, type ConsoleSection } from "./components/console-sidebar";
import { clampSidebarWidth, DEFAULT_SIDEBAR_WIDTH, SidebarResizer } from "./components/sidebar/sidebar-resizer";
import { PromptsPanel } from "./features/service-playground/prompts-panel";
import { ServiceCheckPanel, ServiceConnectionView } from "./features/service-detail/service-connection-view";
import { RemoveServerPanel } from "./features/service-detail/remove-server-panel";
import { PageShell } from "./components/page-shell";
import { PageTabBar, PageTabPanels } from "./components/page-tabs";
import { InlineNotice } from "./components/inline-notice";
import { PlatformConnectionState } from "./components/platform-connection-state";
import type { DownstreamAuthentication, RepositoryView, ServerDeleteResult, ServerProvenance, ServerSnapshot } from "./model";
import { initialArguments, schemaProperties } from "./schema";
import { auditToolDeclarations } from "./tool-declaration-audit";
import type { McpAppFrameHandle } from "./features/mcp-app/mcp-app-frame";
import { createApiClient, PLAYGROUND_AUTHORIZATION_HEADER, useApi } from "./api";
import { usePlatformAuth } from "./platform-auth";
import { createSelectionRequests } from "./selection-requests";
import { retainUnchangedValue } from "./polling-state";
import { playgroundIdentityLabel, resolvedPlaygroundUser, type PlaygroundIdentity } from "./playground-identity";
import { useServiceInventory } from "./features/service-catalog/inventory";
import "./styles.css";

const McpAppFrame = lazy(() => import("./features/mcp-app/mcp-app-frame").then((module) => ({ default: module.McpAppFrame })));
const RepositoriesView = lazy(() => import("./features/repositories").then((module) => ({ default: module.RepositoriesView })));
const ToolPublicationsView = lazy(() => import("./features/tool-publications").then((module) => ({ default: module.ToolPublicationsView })));
const ObservabilityView = lazy(() => import("./features/observability").then((module) => ({ default: module.ObservabilityView })));
const SettingsView = lazy(() => import("./features/settings").then((module) => ({ default: module.SettingsView })));
type ServiceTab = "app" | "tools" | "resources" | "prompts" | "declarations" | "connection";
const serviceTabPanelClass = "outline-none lg:h-full lg:min-h-0 lg:overflow-y-auto lg:overscroll-contain lg:pr-1";

const SECTION_TITLES: Record<ConsoleSection, string> = {
  servers: "服务概览", publications: "工具发布集", repositories: "源码仓库", observability: "调用观测", settings: "平台设置",
};
export default function App() {
  const { account, logout } = usePlatformAuth();
  const [simulationToken, setSimulationToken] = useState(() => localStorage.getItem("mcp-playground-token") ?? localStorage.getItem("mcp-token") ?? "");
  const [simulationTokenDraft, setSimulationTokenDraft] = useState(simulationToken);
  const [playgroundIdentity, setPlaygroundIdentity] = useState<PlaygroundIdentity>({ status: "loading" });
  const [identityRevision, setIdentityRevision] = useState(0);
  const identityRequest = useRef(0);
  const [repos, setRepos] = useState<RepositoryView[]>([]);
  const [selectedRepoId, setSelectedRepoId] = useState<string>();
  const [repoQuery, setRepoQuery] = useState("");
  const [selectedToolName, setSelectedToolName] = useState<string>();
  const [selectedAppToolName, setSelectedAppToolName] = useState<string>();
  const [selectedResourceUri, setSelectedResourceUri] = useState<string>();
  const [query, setQuery] = useState("");
  const [argumentsText, setArgumentsText] = useState("{}");
  const [argumentMode, setArgumentMode] = useState<"form" | "json">("json");
  const [toolDetailTab, setToolDetailTab] = useState(0);
  const [result, setResult] = useState("等待调用工具…");
  const [resourceResult, setResourceResult] = useState<ReadResourceResult>();
  const [serviceTab, setServiceTab] = useState<ServiceTab>("tools");
  const [appResource, setAppResource] = useState<ReadResourceResult>();
  const [appResourceError, setAppResourceError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [toolBusy, setToolBusy] = useState(false);
  const [resourceBusy, setResourceBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [simulationOpen, setSimulationOpen] = useState(false);
  const [externalOpen, setExternalOpen] = useState(false);
  const [mobileOpen, setMobileOpen] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => localStorage.getItem("mcp-sidebar-collapsed") === "true");
  const [sidebarWidth, setSidebarWidth] = useState(() => {
    const saved = Number(localStorage.getItem("mcp-sidebar-width"));
    return Number.isFinite(saved) && saved > 0 ? clampSidebarWidth(saved) : DEFAULT_SIDEBAR_WIDTH;
  });
  const [section, setSection] = useState<ConsoleSection>("servers");
  const [settingsTab, setSettingsTab] = useState<"services" | "repositories" | "accounts">("services");
  const [downstreamAuthType, setDownstreamAuthType] = useState<"none" | "bearer" | "api-key">("none");
  const [downstreamSecretRef, setDownstreamSecretRef] = useState("");
  const [downstreamHeader, setDownstreamHeader] = useState("X-API-Key");
  const [provenance, setProvenance] = useState<ServerProvenance>();
  const [removeArmed, setRemoveArmed] = useState(false);
  // Opt-in, and reset every time the confirm step is (re)armed: destroying the
  // instance's volumes must never be a remembered default.
  const [purgeStorage, setPurgeStorage] = useState(false);
  const [removing, setRemoving] = useState(false);
  const appFrameRef = useRef<McpAppFrameHandle>(null);
  const autoLaunchedAppsRef = useRef(new Set<string>());
  const layoutRef = useRef<HTMLDivElement>(null);
  const stopApp = useCallback(() => appFrameRef.current?.stop() ?? Promise.resolve(), []);

  const api = useApi();
  const { platformMode, servers, catalogEntries, selectedId, setSelectedId, connecting, connectionError, connect } =
    useServiceInventory(api, section === "servers");
  const playgroundApi = useMemo(() => createApiClient(simulationToken, fetch, "/api", PLAYGROUND_AUTHORIZATION_HEADER), [simulationToken]);
  const repositoryRequests = useMemo(createSelectionRequests, []);
  const simulatedUserLabel = playgroundIdentityLabel(playgroundIdentity, Boolean(simulationToken));

  useEffect(() => {
    if (connecting) return;
    const request = ++identityRequest.current;
    setPlaygroundIdentity({ status: "loading" });
    void playgroundApi<unknown>("/api/platform/tools/platform_get_current_user/call", {
      method: "POST", body: "{}",
    }).then((result) => {
      if (request === identityRequest.current) setPlaygroundIdentity({ status: "ready", user: resolvedPlaygroundUser(result) });
    }).catch((reason: unknown) => {
      if (request === identityRequest.current) setPlaygroundIdentity({ status: "error", message: reason instanceof Error ? reason.message : String(reason) });
    });
    return () => { identityRequest.current++; };
  }, [connecting, identityRevision, playgroundApi]);

  const loadRepos = useCallback(async () => {
    const current = repositoryRequests.begin();
    if (!platformMode?.capabilities.repositories) {
      setRepos([]);
      setSelectedRepoId(undefined);
      return;
    }
    try {
      const list = await api<RepositoryView[]>("/api/repositories");
      if (!current()) return;
      setRepos((previous) => retainUnchangedValue(previous, list));
      setSelectedRepoId((current) => list.some((entry) => entry.spec.id === current) ? current : list[0]?.spec.id);
      setError(undefined);
    } catch (reason) { if (current()) setError(reason instanceof Error ? reason.message : String(reason)); }
  }, [api, platformMode?.capabilities.repositories, repositoryRequests]);

  useEffect(() => {
    if (platformMode && !platformMode.capabilities.repositories && section === "repositories") setSection("servers");
  }, [platformMode, section]);

  useEffect(() => {
    if (account.role !== "admin" && (["publications", "observability", "settings"] as ConsoleSection[]).includes(section)) {
      setSection("servers");
    }
  }, [account.role, section]);

  // Re-read the list whenever the repository section is entered: repositories can
  // also be registered or removed from the settings page, the management API or
  // another console tab, and a stale list is indistinguishable from an empty one.
  // The current list stays on screen until the new one arrives.
  useEffect(() => {
    if (section === "repositories") void loadRepos();
    else if (!platformMode?.capabilities.repositories) void loadRepos();
    return () => repositoryRequests.invalidate();
  }, [section, loadRepos, platformMode?.capabilities.repositories, repositoryRequests]);

  // A background Git scan updates the repository snapshot without navigation.
  useEffect(() => {
    if (section !== "repositories" || !platformMode?.capabilities.repositories) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void loadRepos();
    }, 30_000);
    return () => window.clearInterval(timer);
  }, [section, platformMode?.capabilities.repositories, loadRepos]);

  const selected = servers.find((item) => item.id === selectedId);
  const selectedCatalog = catalogEntries.find((item) => item.id === selectedId);
  const tools = useMemo(() => selected?.tools.filter((tool) => !appResourceUri(tool) && !isAppOnlyTool(tool)) ?? [], [selected]);
  const appTools = useMemo(() => selected?.tools.filter((tool) => Boolean(appResourceUri(tool))) ?? [], [selected]);
  const declarationReport = useMemo(() => auditToolDeclarations(selected?.tools ?? [], selected?.resources ?? []), [selected?.tools, selected?.resources]);
  const selectedTool = tools.find((tool) => tool.name === selectedToolName) ?? tools[0];
  const selectedAppTool = appTools.find((tool) => tool.name === selectedAppToolName) ?? appTools[0];
  const selectedAppKey = selected && selectedAppTool ? `${selected.id}\u0000${selectedAppTool.name}` : undefined;
  const selectedAppResourceUri = appResourceUri(selectedAppTool);
  const selectedConnectionAt = selected?.protocol?.connectedAt;
  const selectedResource = selected?.resources.find((resource) => resource.uri === selectedResourceUri) ?? selected?.resources[0];
  const deferredRepoQuery = useDeferredValue(repoQuery);
  const hasMcpApp = appTools.length > 0;
  const serviceTabs = useMemo<ServiceTab[]>(() => hasMcpApp
    ? ["app", "tools", "resources", "prompts", "declarations", "connection"]
    : ["tools", "resources", "prompts", "declarations", "connection"], [hasMcpApp]);
  const selectedToolSchemaKey = JSON.stringify([selectedTool?.name, selectedTool?.inputSchema]);
  const toolRequests = useMemo(createSelectionRequests, []);
  const resourceRequests = useMemo(createSelectionRequests, []);
  const toolSelectionKey = JSON.stringify([selected?.id, selectedToolSchemaKey, simulationToken]);
  const resourceSelectionKey = JSON.stringify([selected?.id, selectedResource?.uri, simulationToken]);
  toolRequests.select(toolSelectionKey);
  resourceRequests.select(resourceSelectionKey);
  const playgroundBusy = busy || toolBusy || resourceBusy;
  useEffect(() => { setToolBusy(false); setResult("等待调用工具…"); setToolDetailTab(0); }, [toolSelectionKey]);
  useEffect(() => { setResourceBusy(false); setResourceResult(undefined); }, [resourceSelectionKey]);
  useEffect(() => () => { toolRequests.invalidate(); resourceRequests.invalidate(); }, [toolRequests, resourceRequests]);
  const filteredRepos = useMemo(() => repos.filter((entry) =>
    `${entry.spec.id} ${entry.spec.displayName ?? ""} ${entry.spec.url}`.toLowerCase().includes(deferredRepoQuery.toLowerCase())), [deferredRepoQuery, repos]);

  useEffect(() => {
    setSelectedToolName(tools[0]?.name); setSelectedAppToolName(appTools[0]?.name); setSelectedResourceUri(selected?.resources[0]?.uri);
    setArgumentsText("{}"); setResult("等待调用工具…"); setResourceResult(undefined); setAppResource(undefined);
    setServiceTab(appTools.length ? "app" : "tools");
    setProvenance(undefined); setRemoveArmed(false);
    if (selectedId) void loadProvenance(selectedId, false);
  }, [selectedId]);

  useEffect(() => {
    const authentication = selected?.config.authentication;
    setDownstreamAuthType(authentication?.type ?? "none");
    setDownstreamSecretRef(authentication?.secretRef ?? "");
    setDownstreamHeader(authentication?.type === "api-key" ? authentication.header : "X-API-Key");
  }, [selectedId, selected?.config.authentication?.type, selected?.config.authentication?.secretRef]);

  useEffect(() => {
    const values = initialArguments(selectedTool);
    setArgumentsText(JSON.stringify(values, null, 2));
    setArgumentMode(Object.keys(schemaProperties(selectedTool).properties).length ? "form" : "json");
    setResult("等待调用工具…");
    setToolDetailTab(0);
  }, [selectedToolSchemaKey]);

  useEffect(() => {
    const uri = selectedAppResourceUri; setAppResource(undefined); setAppResourceError(undefined);
    if (!uri || !selectedId) return;
    let active = true;
    void playgroundApi<ReadResourceResult>(`/api/playground/${encodeURIComponent(selectedId)}/resources/read`, {
      method: "POST", body: JSON.stringify({ uri }),
    }).then((value) => { if (active) setAppResource(value); }).catch((reason) => {
      // Scoped to the MCP App panel: a single server's failure (e.g. the
      // Gateway reports "MCP service not found") must not pin the global
      // error banner across every console page.
      if (active) setAppResourceError(reason instanceof Error ? reason.message : String(reason));
    });
    return () => { active = false; };
  }, [playgroundApi, selectedId, selectedConnectionAt, selectedAppResourceUri]);

  const callTool = async () => {
    if (!selected || !selectedTool) return;
    const current = toolRequests.begin();
    setToolBusy(true); setError(undefined);
    try {
      const args = JSON.parse(argumentsText) as Record<string, unknown>;
      const response = await playgroundApi<unknown>(`/api/playground/${encodeURIComponent(selected.id)}/tools/${encodeURIComponent(selectedTool.name)}/call`, {
        method: "POST", body: JSON.stringify({ arguments: args }),
      });
      if (!current()) return;
      setResult(JSON.stringify(response, null, 2));
      setToolDetailTab(1);
    } catch (reason) { if (current()) setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (current()) setToolBusy(false); }
  };

  const formatArguments = () => {
    try { setArgumentsText(JSON.stringify(JSON.parse(argumentsText), null, 2)); setError(undefined); }
    catch { setError("Arguments 不是有效的 JSON，请检查逗号、引号和括号。"); }
  };

  const selectArgumentMode = (mode: "form" | "json") => {
    if (mode === "form") {
      try {
        const parsed = JSON.parse(argumentsText);
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error();
      } catch {
        setError("当前 JSON 无法转换为参数表单，请先修正格式。");
        return;
      }
    }
    setArgumentMode(mode); setError(undefined);
  };

  const readResource = async () => {
    if (!selected || !selectedResource) return;
    const current = resourceRequests.begin();
    setResourceBusy(true); setError(undefined);
    try {
      const response = await playgroundApi<ReadResourceResult>(`/api/playground/${encodeURIComponent(selected.id)}/resources/read`, {
        method: "POST", body: JSON.stringify({ uri: selectedResource.uri }),
      });
      if (current()) setResourceResult(response);
    } catch (reason) { if (current()) setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (current()) setResourceBusy(false); }
  };

  const saveDownstreamAuthentication = async () => {
    if (!selected || selected.config.transport !== "http") return;
    if (downstreamAuthType !== "none" && !downstreamSecretRef.trim()) {
      setError("请填写 Secret 引用。");
      return;
    }
    if (downstreamAuthType === "api-key" && !downstreamHeader.trim()) {
      setError("请填写 API Key Header 名称。");
      return;
    }
    const authentication: DownstreamAuthentication | null = downstreamAuthType === "none" ? null
      : downstreamAuthType === "bearer" ? { type: "bearer", secretRef: downstreamSecretRef.trim() }
        : { type: "api-key", secretRef: downstreamSecretRef.trim(), header: downstreamHeader.trim() };
    setBusy(true); setError(undefined);
    try {
      const snapshot = await api<ServerSnapshot>(`/api/servers/${encodeURIComponent(selected.id)}/authentication`, {
        method: "PUT", body: JSON.stringify(authentication),
      });
      await connect();
      if (snapshot.status === "error") setError(snapshot.error ?? "认证配置已保存，但 MCP 连接测试失败。");
    } catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setBusy(false); }
  };

  const provenanceTicket = useRef(0);
  // The links tab shows the deployment's in-cluster address, so provenance is
  // refreshed on selection too, not only when removal is armed. A slow response
  // must not overwrite a newer selection, hence the ticket.
  const loadProvenance = useCallback(async (id: string, armRemove: boolean) => {
    const ticket = ++provenanceTicket.current;
    try {
      const next = await api<ServerProvenance>(`/api/servers/${encodeURIComponent(id)}/origin`);
      if (ticket !== provenanceTicket.current) return;
      setProvenance(next);
      if (armRemove) { setRemoveArmed(true); setPurgeStorage(false); }
    } catch (reason) {
      if (ticket !== provenanceTicket.current) return;
      setProvenance(undefined);
      // Arming removal is an explicit action and must say why it failed; the
      // links tab simply omits the internal address.
      if (armRemove) setError(reason instanceof Error ? reason.message : String(reason));
    }
  }, [api]);

  const removeServer = async (id = selected?.id) => {
    if (!id) return;
    setRemoving(true); setError(undefined);
    try {
      // Service-level delete is a purge: the platform forgets the deployment
      // record and its operation log, so an offline service cannot stay listed.
      // `purgeStorage` is separate and opt-in: it deletes the PVCs / named
      // volumes, which the default delete keeps so a re-deploy finds its data.
      const result = await api<ServerDeleteResult>(`/api/servers/${encodeURIComponent(id)}${purgeStorage ? "?purgeStorage=true" : ""}`, { method: "DELETE" });
      if (result.error) setError(`服务注册与部署记录已清除，但运行实例清理失败：${result.error}`);
      await stopApp();
      setSelectedId((current) => (current === id ? undefined : current));
      await connect();
    } catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setRemoving(false); setRemoveArmed(false); setPurgeStorage(false); }
  };

  const selectSection = async (next: ConsoleSection) => { await stopApp(); if (next === "servers" && section !== "servers") await connect(); setSection(next); setMobileOpen(false); };
  const selectServer = async (id: string) => { if (id !== selectedId) await stopApp(); setSelectedId(id); setMobileOpen(false); };
  const toggleSidebar = () => setSidebarCollapsed((current) => {
    localStorage.setItem("mcp-sidebar-collapsed", String(!current));
    return !current;
  });
  const resizeSidebar = (width: number) => {
    const next = clampSidebarWidth(width);
    setSidebarWidth(next);
    localStorage.setItem("mcp-sidebar-width", String(next));
  };
  const sidebar = (collapsed: boolean, onToggle?: () => void, mobile = false) => <ConsoleSidebar
    section={section} platformMode={platformMode}
    servers={servers} catalogEntries={catalogEntries} selectedId={selectedId} query={query}
    repos={repos} filteredRepos={filteredRepos} selectedRepoId={selectedRepoId} repoQuery={repoQuery}
    collapsed={collapsed} onToggle={onToggle}
    mobile={mobile}
    isAdmin={account.role === "admin"}
    platformUsername={account.username}
    platformRole={account.role}
    onLogout={() => void logout()}
    onSectionChange={(next) => { if (next === "settings") setSettingsTab("services"); void selectSection(next); }}
    onSelectServer={(id) => { void selectServer(id); }}
    onQueryChange={setQuery}
    onSelectRepo={(id) => { setSelectedRepoId(id); setMobileOpen(false); }}
    onRepoQueryChange={setRepoQuery}
    onManageRepositories={() => { if (account.role !== "admin") return; setSettingsTab("repositories"); setSection("settings"); setMobileOpen(false); }}
  />;
  return <div ref={layoutRef} className="min-h-full bg-canvas" style={{ "--sidebar-current-w": `${sidebarWidth}px` } as CSSProperties}>
    <a href="#main-content" className="fixed left-3 top-3 z-[calc(var(--ui-z-modal)+1)] -translate-y-20 rounded-control bg-accent px-3 py-2 text-sm font-medium text-[var(--ui-text-inverse)] shadow-float transition-transform focus:translate-y-0 motion-reduce:transition-none">跳到主要内容</a>
    <aside id="console-sidebar" className={cx("fixed inset-y-0 left-0 z-[var(--ui-z-header)] hidden border-r border-border-subtle bg-surface-subtle transition-[width] duration-200 motion-reduce:transition-none lg:block", sidebarCollapsed ? "w-[var(--sidebar-collapsed-w)]" : "w-[var(--sidebar-current-w)]")}>{sidebar(sidebarCollapsed, toggleSidebar)}{!sidebarCollapsed && <SidebarResizer width={sidebarWidth} rootRef={layoutRef} onChange={resizeSidebar} />}</aside>
    <Transition show={mobileOpen} as={Fragment}><Dialog onClose={setMobileOpen} className="relative z-[var(--ui-z-modal)]">
      <TransitionChild enter="transition-opacity duration-200" enterFrom="opacity-0" enterTo="opacity-100" leave="transition-opacity duration-150" leaveFrom="opacity-100" leaveTo="opacity-0"><div className="fixed inset-0 bg-[var(--ui-overlay)]" /></TransitionChild>
      <TransitionChild enter="transition duration-200 motion-reduce:transition-none" enterFrom="-translate-x-full" enterTo="translate-x-0" leave="transition duration-150 motion-reduce:transition-none" leaveFrom="translate-x-0" leaveTo="-translate-x-full"><DialogPanel className="fixed inset-y-0 left-0 w-[min(var(--roster-w),calc(100vw-32px))] bg-surface shadow-overlay">{sidebar(false, () => setMobileOpen(false), true)}</DialogPanel></TransitionChild>
    </Dialog></Transition>

    <main id="console-main" className={cx("min-h-screen transition-[padding] duration-200 motion-reduce:transition-none lg:h-screen lg:overflow-hidden", sidebarCollapsed ? "lg:pl-[var(--sidebar-collapsed-w)]" : "lg:pl-[var(--sidebar-current-w)]")}>
      <PageShell
        kind={section === "servers" ? "workspace" : section === "repositories" ? "detail" : "hub"}
        title={section === "servers" ? selected?.config.displayName ?? selectedCatalog?.displayName ?? "服务概览" : SECTION_TITLES[section]}
        status={section === "servers" ? selected?.status : undefined}
        actions={section === "servers" ? <>
          {selected && ["app", "tools", "resources", "prompts"].includes(serviceTab) && <button type="button" className="secondary-button compact cursor-pointer border-border-strong bg-surface max-sm:px-2" onClick={() => { setSimulationTokenDraft(simulationToken); setSimulationOpen(true); setIdentityRevision((value) => value + 1); }} aria-label={`配置模拟用户，当前为 ${simulatedUserLabel}`} title={playgroundIdentity.status === "error" ? `身份查询失败：${playgroundIdentity.message}` : "配置 Playground 模拟用户"}><UserRound aria-hidden="true" size={15} /><span className="max-sm:hidden">模拟用户：{simulatedUserLabel}</span><span className="flex items-center gap-1 border-l border-border-subtle pl-2 text-copy max-sm:border-0 max-sm:pl-0"><Settings2 aria-hidden="true" size={14} /><span className="max-sm:hidden">配置</span></span></button>}
        </> : undefined}
        onOpenNavigation={() => setMobileOpen(true)}
      >
        <PlatformConnectionState connecting={connecting} error={connectionError} hasContent={servers.length > 0 || catalogEntries.length > 0} onRetry={() => void connect()} />
        {error && <InlineNotice className="mb-4" tone="danger" onDismiss={() => setError(undefined)}>{error}</InlineNotice>}
        {!(connecting && servers.length === 0 && catalogEntries.length === 0) && !(connectionError && servers.length === 0 && catalogEntries.length === 0) && (section === "servers" ? (!selected ? selectedCatalog ? <div className="flex min-h-0 flex-col gap-4 lg:h-full lg:overflow-y-auto"><ServiceCatalogDetail entry={selectedCatalog} canManage={account.role === "admin"} onOpenRepository={(id) => { setSelectedRepoId(id); setSection("repositories"); }} onOpenSettings={() => { if (account.role === "admin") { setSettingsTab("services"); setSection("settings"); } }} />{account.role === "admin" && <RemoveServerPanel provenance={provenance} armed={removeArmed} removing={removing} onRequest={() => void loadProvenance(selectedCatalog.id, true)} onConfirm={() => void removeServer(selectedCatalog.id)} onCancel={() => { setRemoveArmed(false); setPurgeStorage(false); }} guidance={catalogDeletionGuidance(selectedCatalog)} />}</div> : <EmptyState icon={Database} title="还没有可访问的 MCP" text={account.role === "admin" ? platformMode?.capabilities.repositories ? platformMode.repositoriesManaged ? "仓库由配置文件管理。同步仓库并构建部署 MCP，或直接接入外部服务。" : "先注册并同步仓库、构建部署 MCP，或直接接入外部服务。" : "本地服务会自动发现，也可以注册外部 MCP 服务。" : "请让平台管理员为当前项目账号分配 MCP。"} action={account.role === "admin" ? <><button className="secondary-button" onClick={() => setExternalOpen(true)}><Plus size={15} />注册外部 MCP 服务</button>{platformMode?.capabilities.repositories && <button className="primary-button" onClick={() => { setSettingsTab("repositories"); setSection("settings"); }}>{platformMode.repositoriesManaged ? "查看仓库配置" : "注册仓库"}</button>}</> : undefined} /> : <>
          {selected.error && <div className="mb-3 flex items-center gap-2 text-[13px] text-danger"><CircleAlert size={16} /><span>{selected.error}</span></div>}
          {selected.catalog?.conflicts.map((conflict) => <div className="mb-3 flex items-center gap-2 rounded-ui border border-warning-border bg-warning-soft px-3 py-2 text-[13px] text-warning" key={conflict}><AlertTriangle size={16} /><span>{conflict}，请调整其中一个来源的服务 ID。</span></div>)}
          <TabGroup as="section" className="min-h-0 lg:flex lg:flex-1 lg:flex-col lg:overflow-hidden" selectedIndex={Math.max(0, serviceTabs.indexOf(serviceTab))} onChange={(index) => setServiceTab(serviceTabs[index] ?? "tools")}>
            <PageTabBar label="服务能力" className="!mb-3">
              {hasMcpApp && <Tab className={primaryTabClass}><Sparkles size={15} />应用<span className={primaryTabCountClass}>{appTools.length}</span></Tab>}
              <Tab className={primaryTabClass}><Code2 size={15} />工具<span className={primaryTabCountClass}>{tools.length}</span></Tab>
              <Tab className={primaryTabClass}><FileCode2 size={15} />资源<span className={primaryTabCountClass}>{selected.resources.length}</span></Tab>
              <Tab className={primaryTabClass}><Activity size={15} />提示词<span className={primaryTabCountClass}>{selected.prompts.length}</span></Tab>
              <Tab className={primaryTabClass}><ShieldCheck size={15} />检查{declarationReport.errorToolCount + declarationReport.warningToolCount > 0 && <span className={cx(primaryTabCountClass, declarationReport.errorToolCount ? "bg-danger-soft text-danger" : "bg-warning-soft text-warning")}>{declarationReport.errorToolCount + declarationReport.warningToolCount}</span>}</Tab>
              <Tab className={primaryTabClass}><Cable size={15} />连接与运行</Tab>
            </PageTabBar>
            <PageTabPanels className="lg:overflow-hidden">
            {hasMcpApp && <TabPanel unmount={false} className={serviceTabPanelClass}><Suspense fallback={<div className="grid min-h-52 place-items-center rounded-card border border-border bg-surface text-sm text-muted">正在加载 MCP App Playground…</div>}><McpAppFrame ref={appFrameRef} key={`${selected.id}:${selectedAppTool?.name ?? "app"}`} resource={appResource} resourceError={appResourceError} server={selected} api={playgroundApi} tools={appTools} selectedTool={selectedAppTool} autoLaunch={Boolean(selectedAppKey && !autoLaunchedAppsRef.current.has(selectedAppKey))} onAutoLaunch={() => { if (selectedAppKey) autoLaunchedAppsRef.current.add(selectedAppKey); }} onSelect={(tool) => { void stopApp().then(() => setSelectedAppToolName(tool.name)); }} /></Suspense></TabPanel>}
            <TabPanel className={serviceTabPanelClass}><ToolPlaygroundPanel
              server={selected} tools={tools} selectedTool={selectedTool} onSelectTool={setSelectedToolName}
              detailTab={toolDetailTab} onDetailTabChange={setToolDetailTab} onCallTool={() => void callTool()}
              busy={playgroundBusy} toolBusy={toolBusy} argumentsText={argumentsText} onArgumentsChange={setArgumentsText}
              argumentMode={argumentMode} onArgumentModeChange={selectArgumentMode} onFormatArguments={formatArguments} result={result}
            /></TabPanel>
            <TabPanel className={serviceTabPanelClass}><ResourcePlaygroundPanel
              resources={selected.resources} selectedResource={selectedResource}
              onSelectResource={(resource) => { setSelectedResourceUri(resource.uri); setResourceResult(undefined); }}
              onReadResource={() => void readResource()} result={resourceResult} busy={playgroundBusy} resourceBusy={resourceBusy}
            /></TabPanel>
            <TabPanel className={serviceTabPanelClass}><PromptsPanel serverId={selected.id} prompts={selected.prompts} api={playgroundApi} onError={setError} /></TabPanel>
            <TabPanel className={serviceTabPanelClass}><ToolDeclarationsView report={declarationReport} serviceCheck={<ServiceCheckPanel server={selected} api={api} />} /></TabPanel>
            <TabPanel className={serviceTabPanelClass}><ServiceConnectionView server={selected} api={api} platformMode={platformMode} canManage={account.role === "admin"} authenticationType={downstreamAuthType} secretRef={downstreamSecretRef} header={downstreamHeader} busy={playgroundBusy} provenance={provenance} removeArmed={removeArmed} removing={removing} purgeStorage={purgeStorage} onPurgeStorageChange={setPurgeStorage} onAuthenticationTypeChange={setDownstreamAuthType} onSecretRefChange={setDownstreamSecretRef} onHeaderChange={setDownstreamHeader} onSaveAuthentication={() => void saveDownstreamAuthentication()} onRequestRemove={() => void loadProvenance(selected.id, true)} onConfirmRemove={() => void removeServer()} onCancelRemove={() => { setRemoveArmed(false); setPurgeStorage(false); }} /></TabPanel>
          </PageTabPanels></TabGroup>
        </>)
        : <Suspense fallback={<div className="grid min-h-52 place-items-center rounded-card border border-border bg-surface text-sm text-muted">正在加载页面…</div>}>
          {section === "publications" && <ToolPublicationsView api={api} servers={servers} platformMode={platformMode} onServersChanged={connect} onOpenServices={() => void selectSection("servers")} onOpenRepositories={() => void selectSection("repositories")} />}
          {section === "repositories" && <RepositoriesView repos={repos} repoId={selectedRepoId} isAdmin={account.role === "admin"} repositoriesManaged={platformMode?.repositoriesManaged} onReposChanged={loadRepos} onOpenSettings={() => { if (account.role === "admin") { setSettingsTab("repositories"); setSection("settings"); } }} />}
          {section === "observability" && <ObservabilityView api={api} servers={servers} />}
          {section === "settings" && <SettingsView platformMode={platformMode} initialTab={settingsTab} onOpenServices={() => setSection("servers")} onExternalServersChanged={async () => { await stopApp(); await connect(); }} onRepositoriesChanged={loadRepos} />}
        </Suspense>)}
      </PageShell>
    </main>

    <SimulatedUserDialog
      open={simulationOpen}
      draft={simulationTokenDraft}
      identityError={simulationTokenDraft.trim() === simulationToken && playgroundIdentity.status === "error" ? playgroundIdentity.message : undefined}
      onDraftChange={setSimulationTokenDraft}
      onClose={() => setSimulationOpen(false)}
      onClear={() => { void stopApp().then(() => { localStorage.removeItem("mcp-token"); localStorage.removeItem("mcp-playground-token"); setSimulationTokenDraft(""); setSimulationToken(""); setIdentityRevision((value) => value + 1); setSimulationOpen(false); }); }}
      onSave={() => { void stopApp().then(() => { localStorage.removeItem("mcp-token"); if (simulationTokenDraft.trim()) localStorage.setItem("mcp-playground-token", simulationTokenDraft.trim()); else localStorage.removeItem("mcp-playground-token"); setSimulationToken(simulationTokenDraft.trim()); setIdentityRevision((value) => value + 1); setSimulationOpen(false); }); }}
      onTestCurrentUser={async (candidateToken) => {
        try {
          const result = await createApiClient(candidateToken, fetch, "/api", PLAYGROUND_AUTHORIZATION_HEADER)<unknown>("/api/platform/tools/platform_get_current_user/call", {
            method: "POST", body: "{}",
          });
          const user = resolvedPlaygroundUser(result);
          if (candidateToken === simulationToken) {
            identityRequest.current++;
            setPlaygroundIdentity({ status: "ready", user });
          }
          return result;
        } catch (reason) {
          if (candidateToken === simulationToken) {
            identityRequest.current++;
            setPlaygroundIdentity({ status: "error", message: reason instanceof Error ? reason.message : String(reason) });
          }
          throw reason;
        }
      }}
    />
    <ExternalServersDialog open={externalOpen} onClose={() => setExternalOpen(false)} api={api} onChanged={async () => { await stopApp(); await connect(); }} />
  </div>;
}
