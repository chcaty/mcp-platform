import { Fragment, lazy, Suspense, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import type { ReadResourceResult } from "@modelcontextprotocol/client";
import {
  Dialog, DialogPanel,
  Tab, TabGroup, TabList, TabPanel, TabPanels, Transition, TransitionChild,
} from "@headlessui/react";
import {
  Activity, AlertTriangle, Braces, Cable, CircleAlert, Code2, Database, ExternalLink,
  FileCode2, Play, Plus,
  ShieldCheck, Sparkles,
} from "lucide-react";
import { appResourceUri, isAppOnlyTool } from "./mcp-capabilities";
import { ServiceCatalogDetail, catalogDeletionGuidance } from "./features/service-catalog";
import { ExternalServersDialog } from "./features/external-servers";
import { ToolDeclarationsView } from "./features/tool-declarations";
import { cx, primaryTabClass, primaryTabCountClass, primaryTabListClass, SelectBox } from "./components/common";
import { EmptyState } from "./components/empty-state";
import { SimulatedUserDialog } from "./components/auth-token-dialog";
import { ConsoleSidebar, type ConsoleSection } from "./components/console-sidebar";
import { SchemaArgumentsForm } from "./components/schema-arguments-form";
import { ToolPicker } from "./components/tool-picker";
import { ToolResultViewer } from "./components/tool-result-viewer";
import { PromptsPanel } from "./components/prompts-panel";
import { ResourceContentViewer } from "./components/resource-content-viewer";
import { ServiceCheckPanel, ServiceConnectionView } from "./components/service-connection-view";
import { RemoveServerPanel } from "./components/remove-server-panel";
import { PageHeader } from "./components/page-header";
import { InlineNotice } from "./components/inline-notice";
import { PlatformConnectionState } from "./components/platform-connection-state";
import type { DownstreamAuthentication, PlatformMode, RepositoryView, ServerDeleteResult, ServerProvenance, ServerSnapshot, ServiceCatalogEntry, User } from "./model";
import { initialArguments, schemaProperties } from "./schema";
import { auditToolDeclarations } from "./tool-declaration-audit";
import type { McpAppFrameHandle } from "./components/mcp-app-frame";
import { createApiClient, PLAYGROUND_AUTHORIZATION_HEADER, useApi } from "./api";
import { usePlatformAuth } from "./platform-auth";
import { createSelectionRequests } from "./selection-requests";
import { retainUnchangedEntries, retainUnchangedValue } from "./polling-state";
import "./styles.css";

const McpAppFrame = lazy(() => import("./components/mcp-app-frame").then((module) => ({ default: module.McpAppFrame })));
const RepositoriesView = lazy(() => import("./features/repositories").then((module) => ({ default: module.RepositoriesView })));
const ToolPublicationsView = lazy(() => import("./features/tool-publications").then((module) => ({ default: module.ToolPublicationsView })));
const SettingsView = lazy(() => import("./features/settings").then((module) => ({ default: module.SettingsView })));
const AccountsView = lazy(() => import("./features/accounts").then((module) => ({ default: module.AccountsView })));
type ServiceTab = "app" | "tools" | "resources" | "prompts" | "declarations" | "connection";
const serviceTabPanelClass = "outline-none lg:h-full lg:min-h-0 lg:overflow-y-auto lg:overscroll-contain lg:pr-1";

const SECTION_TITLES: Record<ConsoleSection, string> = {
  servers: "服务概览", publications: "工具发布集", repositories: "源码仓库", accounts: "账号管理", settings: "平台设置",
};
export default function App() {
  const { account, logout } = usePlatformAuth();
  const [simulationToken, setSimulationToken] = useState(() => localStorage.getItem("mcp-playground-token") ?? localStorage.getItem("mcp-token") ?? "");
  const [simulationTokenDraft, setSimulationTokenDraft] = useState(simulationToken);
  const [simulatedUser, setSimulatedUser] = useState<User>();
  const [platformMode, setPlatformMode] = useState<PlatformMode>();
  const [servers, setServers] = useState<ServerSnapshot[]>([]);
  const [catalogEntries, setCatalogEntries] = useState<ServiceCatalogEntry[]>([]);
  const [selectedId, setSelectedId] = useState<string>();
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
  const [connecting, setConnecting] = useState(true);
  const [connectionError, setConnectionError] = useState<string>();
  const [simulationOpen, setSimulationOpen] = useState(false);
  const [externalOpen, setExternalOpen] = useState(false);
  const [mobileOpen, setMobileOpen] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => localStorage.getItem("mcp-sidebar-collapsed") === "true");
  const [section, setSection] = useState<ConsoleSection>("servers");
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
  const stopApp = useCallback(() => appFrameRef.current?.stop() ?? Promise.resolve(), []);

  const api = useApi();
  const playgroundApi = useMemo(() => createApiClient(simulationToken, fetch, "/api", PLAYGROUND_AUTHORIZATION_HEADER), [simulationToken]);
  const connectionRequests = useMemo(createSelectionRequests, []);
  const repositoryRequests = useMemo(createSelectionRequests, []);

  const connect = useCallback(async (silent = false) => {
    const current = connectionRequests.begin();
    if (!silent) {
      setConnecting(true);
      setConnectionError(undefined);
    }
    try {
      const [list, mode, catalog] = await Promise.all([
        api<ServerSnapshot[]>("/api/servers"),
        api<PlatformMode>("/api/settings/mode"),
        api<ServiceCatalogEntry[]>("/api/service-catalog"),
      ]);
      if (!current()) return;
      setServers((previous) => retainUnchangedEntries(previous, list));
      setCatalogEntries((previous) => retainUnchangedEntries(previous, catalog));
      setPlatformMode((previous) => retainUnchangedValue(previous, mode));
      setSelectedId((current) => list.some((item) => item.id === current) || catalog.some((item) => item.id === current) ? current : list[0]?.id ?? catalog[0]?.id);
    } catch (reason) {
      if (current() && !silent) setConnectionError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      if (current() && !silent) setConnecting(false);
    }
  }, [api, connectionRequests]);

  useEffect(() => {
    void connect();
    return () => connectionRequests.invalidate();
  }, [connect, connectionRequests]);

  // Local source discovery and supervisor startup happen after Manager begins
  // serving. Refresh the inventory while viewing services so newly added MCPs
  // appear without leaving the page or reloading the browser.
  useEffect(() => {
    if (section !== "servers" || !platformMode || connecting) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void connect(true);
    }, 5_000);
    return () => window.clearInterval(timer);
  }, [connect, connecting, platformMode, section]);

  useEffect(() => {
    let active = true;
    void playgroundApi<{ structuredContent?: User }>("/api/platform/tools/platform_get_current_user/call", {
      method: "POST", body: "{}",
    }).then((result) => {
      if (active) setSimulatedUser(result.structuredContent);
    }).catch(() => {
      if (active) setSimulatedUser(undefined);
    });
    return () => { active = false; };
  }, [playgroundApi]);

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
      setRepos(list);
      setSelectedRepoId((current) => list.some((entry) => entry.spec.id === current) ? current : list[0]?.spec.id);
      setError(undefined);
    } catch (reason) { if (current()) setError(reason instanceof Error ? reason.message : String(reason)); }
  }, [api, platformMode?.capabilities.repositories, repositoryRequests]);

  useEffect(() => {
    if (platformMode && !platformMode.capabilities.repositories && section === "repositories") setSection("servers");
  }, [platformMode, section]);

  useEffect(() => {
    if (account.role !== "admin" && (["publications", "settings", "accounts"] as ConsoleSection[]).includes(section)) {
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

  const selected = servers.find((item) => item.id === selectedId);
  const selectedCatalog = catalogEntries.find((item) => item.id === selectedId);
  const tools = useMemo(() => selected?.tools.filter((tool) => !appResourceUri(tool) && !isAppOnlyTool(tool)) ?? [], [selected]);
  const appTools = useMemo(() => selected?.tools.filter((tool) => Boolean(appResourceUri(tool))) ?? [], [selected]);
  const declarationReport = useMemo(() => auditToolDeclarations(selected?.tools ?? [], selected?.resources ?? []), [selected?.tools, selected?.resources]);
  const selectedTool = tools.find((tool) => tool.name === selectedToolName) ?? tools[0];
  const selectedAppTool = appTools.find((tool) => tool.name === selectedAppToolName) ?? appTools[0];
  const selectedAppResourceUri = appResourceUri(selectedAppTool);
  const selectedResource = selected?.resources.find((resource) => resource.uri === selectedResourceUri) ?? selected?.resources[0];
  const deferredRepoQuery = useDeferredValue(repoQuery);
  const hasMcpApp = appTools.length > 0;
  const serviceTabs = useMemo<ServiceTab[]>(() => hasMcpApp
    ? ["app", "tools", "resources", "prompts", "declarations", "connection"]
    : ["tools", "resources", "prompts", "declarations", "connection"], [hasMcpApp]);
  const hasSchemaFields = Object.keys(schemaProperties(selectedTool).properties).length > 0;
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
  const parsedArguments = useMemo(() => {
    try {
      const value = JSON.parse(argumentsText);
      return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
    } catch { return {}; }
  }, [argumentsText]);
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
  }, [playgroundApi, selectedId, selectedAppResourceUri]);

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
  const sidebar = (collapsed: boolean, onToggle?: () => void, mobile = false) => <ConsoleSidebar
    section={section} platformMode={platformMode}
    servers={servers} catalogEntries={catalogEntries} selectedId={selectedId} query={query}
    repos={repos} filteredRepos={filteredRepos} selectedRepoId={selectedRepoId} repoQuery={repoQuery}
    collapsed={collapsed} onToggle={onToggle}
    mobile={mobile}
    simulatedUser={simulatedUser}
    isAdmin={account.role === "admin"}
    platformUsername={account.username}
    platformRole={account.role}
    onLogout={() => void logout()}
    onOpenSimulation={() => { setMobileOpen(false); setSimulationTokenDraft(simulationToken); setSimulationOpen(true); }}
    onSectionChange={selectSection}
    onSelectServer={(id) => { void selectServer(id); }}
    onQueryChange={setQuery}
    onSelectRepo={(id) => { setSelectedRepoId(id); setMobileOpen(false); }}
    onRepoQueryChange={setRepoQuery}
  />;
  return <div className="min-h-full bg-canvas">
    <a href="#main-content" className="fixed left-3 top-3 z-[calc(var(--ui-z-modal)+1)] -translate-y-20 rounded-control bg-accent px-3 py-2 text-sm font-medium text-[var(--ui-text-inverse)] shadow-float transition-transform focus:translate-y-0 motion-reduce:transition-none">跳到主要内容</a>
    <aside className={cx("fixed inset-y-0 left-0 z-[var(--ui-z-header)] hidden border-r border-border-subtle bg-surface-subtle transition-[width] duration-200 motion-reduce:transition-none lg:block", sidebarCollapsed ? "w-[var(--sidebar-collapsed-w)]" : "w-[var(--roster-w)]")}>{sidebar(sidebarCollapsed, toggleSidebar)}</aside>
    <Transition show={mobileOpen} as={Fragment}><Dialog onClose={setMobileOpen} className="relative z-[var(--ui-z-modal)]">
      <TransitionChild enter="transition-opacity duration-200" enterFrom="opacity-0" enterTo="opacity-100" leave="transition-opacity duration-150" leaveFrom="opacity-100" leaveTo="opacity-0"><div className="fixed inset-0 bg-[var(--ui-overlay)]" /></TransitionChild>
      <TransitionChild enter="transition duration-200 motion-reduce:transition-none" enterFrom="-translate-x-full" enterTo="translate-x-0" leave="transition duration-150 motion-reduce:transition-none" leaveFrom="translate-x-0" leaveTo="-translate-x-full"><DialogPanel className="fixed inset-y-0 left-0 w-[min(var(--roster-w),calc(100vw-32px))] bg-surface shadow-overlay">{sidebar(false, () => setMobileOpen(false), true)}</DialogPanel></TransitionChild>
    </Dialog></Transition>

    <main className={cx("min-h-screen transition-[padding] duration-200 motion-reduce:transition-none lg:h-screen lg:overflow-hidden", sidebarCollapsed ? "lg:pl-[var(--sidebar-collapsed-w)]" : "lg:pl-[var(--roster-w)]")}>
      <PageHeader
        title={section === "servers" ? selected?.config.displayName ?? selectedCatalog?.displayName ?? "服务概览" : SECTION_TITLES[section]}
        status={section === "servers" ? selected?.status : undefined}
        onOpenNavigation={() => setMobileOpen(true)}
      />
      <div id="main-content" tabIndex={-1} className={cx("m-0 w-full scroll-mt-[var(--topbar-h)] p-[var(--ui-page-gutter)] outline-none max-sm:p-4 lg:flex lg:h-[calc(100vh-var(--topbar-h))] lg:flex-col lg:overflow-hidden", section === "servers" ? "max-w-none" : "mx-auto max-w-[1280px]")}>
        <PlatformConnectionState connecting={connecting} error={connectionError} hasContent={servers.length > 0 || catalogEntries.length > 0} onRetry={() => void connect()} />
        {error && <InlineNotice className="mb-4" tone="danger" onDismiss={() => setError(undefined)}>{error}</InlineNotice>}
        {!(connecting && servers.length === 0 && catalogEntries.length === 0) && !(connectionError && servers.length === 0 && catalogEntries.length === 0) && (section === "servers" ? (!selected ? selectedCatalog ? <div className="flex min-h-0 flex-col gap-4 lg:h-full lg:overflow-y-auto"><ServiceCatalogDetail entry={selectedCatalog} onOpenRepository={(id) => { setSelectedRepoId(id); setSection("repositories"); }} onOpenSettings={() => { if (account.role === "admin") setSection("settings"); }} /><RemoveServerPanel provenance={provenance} armed={removeArmed} removing={removing} onRequest={() => void loadProvenance(selectedCatalog.id, true)} onConfirm={() => void removeServer(selectedCatalog.id)} onCancel={() => { setRemoveArmed(false); setPurgeStorage(false); }} guidance={catalogDeletionGuidance(selectedCatalog)} /></div> : <EmptyState icon={Database} title="还没有可访问的 MCP" text={account.role === "admin" ? "注册本平台构建部署的服务，或添加外部 MCP 服务。" : "请让平台管理员为当前项目账号分配 MCP。"} action={account.role === "admin" ? <button className="secondary-button" onClick={() => setExternalOpen(true)}><Plus size={15} />注册外部 MCP 服务</button> : undefined} /> : <>
          {selected.error && <div className="mb-3 flex items-center gap-2 text-[13px] text-danger"><CircleAlert size={16} /><span>{selected.error}</span></div>}
          {selected.catalog?.conflicts.map((conflict) => <div className="mb-3 flex items-center gap-2 rounded-ui border border-warning-border bg-warning-soft px-3 py-2 text-[13px] text-warning" key={conflict}><AlertTriangle size={16} /><span>{conflict}，请调整其中一个来源的服务 ID。</span></div>)}
          <TabGroup as="section" className="min-h-0 lg:flex lg:flex-1 lg:flex-col lg:overflow-hidden" selectedIndex={Math.max(0, serviceTabs.indexOf(serviceTab))} onChange={(index) => setServiceTab(serviceTabs[index] ?? "tools")}>
            <TabList className={`mb-3 ${primaryTabListClass}`} aria-label="服务能力">
              {hasMcpApp && <Tab className={primaryTabClass}><Sparkles size={15} />应用<span className={primaryTabCountClass}>{appTools.length}</span></Tab>}
              <Tab className={primaryTabClass}><Code2 size={15} />工具<span className={primaryTabCountClass}>{tools.length}</span></Tab>
              <Tab className={primaryTabClass}><FileCode2 size={15} />资源<span className={primaryTabCountClass}>{selected.resources.length}</span></Tab>
              <Tab className={primaryTabClass}><Activity size={15} />提示词<span className={primaryTabCountClass}>{selected.prompts.length}</span></Tab>
              <Tab className={primaryTabClass}><ShieldCheck size={15} />检查{declarationReport.errorToolCount + declarationReport.warningToolCount > 0 && <span className={cx(primaryTabCountClass, declarationReport.errorToolCount ? "bg-danger-soft text-danger" : "bg-warning-soft text-warning")}>{declarationReport.errorToolCount + declarationReport.warningToolCount}</span>}</Tab>
              <Tab className={primaryTabClass}><Cable size={15} />连接与运行</Tab>
            </TabList>
            <TabPanels className="lg:min-h-0 lg:flex-1 lg:overflow-hidden">
            {hasMcpApp && <TabPanel unmount={false} className={serviceTabPanelClass}><Suspense fallback={<div className="grid min-h-52 place-items-center rounded-card border border-border bg-surface text-sm text-muted">正在加载 MCP App Playground…</div>}><McpAppFrame ref={appFrameRef} key={`${selected.id}:${selectedAppTool?.name ?? "app"}`} resource={appResource} resourceError={appResourceError} server={selected} api={playgroundApi} tools={appTools} selectedTool={selectedAppTool} onSelect={(tool) => { void stopApp().then(() => setSelectedAppToolName(tool.name)); }} /></Suspense></TabPanel>}
            <TabPanel className={serviceTabPanelClass}>{!tools.length ? <EmptyState icon={Code2} title="没有普通工具" text="该服务只提供 MCP App，或能力同步尚未完成。" /> : <div className="grid grid-cols-1 items-stretch gap-4 lg:h-full lg:min-h-0">
              <TabGroup as="section" className="flex min-h-0 min-w-0 flex-col overflow-hidden rounded-card border border-border bg-surface p-0 shadow-card lg:static lg:max-h-none" selectedIndex={toolDetailTab} onChange={setToolDetailTab}>
                <header className="flex items-start gap-3 border-b border-border p-5 max-md:flex-wrap max-sm:p-4"><span className="grid size-10 flex-none place-items-center rounded-ui bg-surface-muted text-copy"><Code2 size={18} /></span><div className="min-w-0 flex-1 [&>h2]:truncate [&>h2]:text-base [&>h2]:font-semibold [&>code]:mt-0.5 [&>code]:block [&>code]:truncate [&>code]:font-mono [&>code]:text-xs [&>code]:text-muted [&>p]:mt-1 [&>p]:max-w-[760px] [&>p]:text-[13px] [&>p]:leading-5 [&>p]:text-copy"><h2>{selectedTool?.title ?? selectedTool?.name ?? "工具调试"}</h2>{selectedTool?.title && <code>{selectedTool.name}</code>}<p>{selectedTool?.description ?? "该工具没有提供描述。"}</p></div><div className="flex min-w-fit flex-none items-center gap-2 max-md:w-full">{tools.length > 1 && <ToolPicker tools={tools} selectedName={selectedTool?.name} onSelect={setSelectedToolName} />}<button className="primary-button flex-none max-md:ml-auto" onClick={callTool} disabled={playgroundBusy}><Play size={15} fill="currentColor" />{toolBusy ? "调用中…" : "运行工具"}</button></div></header>
                <TabList className="flex gap-1 border-b border-border px-6 py-2"><Tab className="inline-flex min-h-8 items-center gap-2 rounded-ui border-0 bg-transparent px-3 text-[13px] font-medium text-copy hover:bg-surface-subtle hover:text-ink data-selected:bg-surface-muted data-selected:text-ink [&>span]:text-xs [&>span]:text-muted">参数<span>{Object.keys(schemaProperties(selectedTool).properties).length}</span></Tab><Tab className="inline-flex min-h-8 items-center gap-2 rounded-ui border-0 bg-transparent px-3 text-[13px] font-medium text-copy hover:bg-surface-subtle hover:text-ink data-selected:bg-surface-muted data-selected:text-ink [&>span]:text-xs [&>span]:text-muted">响应</Tab></TabList>
                <TabPanels className="min-h-0 flex-1">
                  <TabPanel className="h-full overflow-auto p-6"><div className="mb-2 flex min-h-8 items-center gap-3 border-b border-border-subtle pb-2 text-xs font-medium text-copy [&>span]:mr-auto"><span>调用参数</span><div className="flex rounded-ui bg-surface-muted p-0.5 [&>button]:rounded-ui [&>button]:border-0 [&>button]:bg-transparent [&>button]:px-2 [&>button]:py-1 [&>button]:text-xs [&>button]:text-copy [&>button.active]:bg-surface [&>button.active]:text-ink">{hasSchemaFields && <button className={argumentMode === "form" ? "active" : ""} onClick={() => selectArgumentMode("form")}>智能表单</button>}<button className={argumentMode === "json" ? "active" : ""} onClick={() => selectArgumentMode("json")}>原始 JSON</button></div>{argumentMode === "json" && <button className="inline-flex items-center gap-1 border-0 bg-transparent p-0 text-xs text-copy hover:text-accent" onClick={formatArguments}><Braces size={13} />格式化</button>}</div>{argumentMode === "form" && hasSchemaFields ? <SchemaArgumentsForm tool={selectedTool} fileInputs={selectedTool ? selected?.playground?.tools[selectedTool.name]?.fileInputs : undefined} value={parsedArguments} onChange={(value) => setArgumentsText(JSON.stringify(value, null, 2))} /> : <textarea className="min-h-52 w-full resize-y rounded-ui border border-border bg-surface-subtle p-4 font-mono text-xs leading-5 text-ink outline-none [tab-size:2]" aria-label="工具参数 JSON" spellCheck={false} value={argumentsText} onChange={(event) => setArgumentsText(event.target.value)} />}<div className="mt-3 flex items-center justify-between gap-2 [&>span]:font-mono [&>span]:text-xs [&>span]:text-muted"><span>{Object.keys(parsedArguments).length} 个参数 · {argumentsText.length} 字符</span></div></TabPanel>
                  <TabPanel className="h-full overflow-auto p-6 max-sm:p-4"><ToolResultViewer result={result} /></TabPanel>
                </TabPanels>
              </TabGroup>
            </div>}</TabPanel>
            <TabPanel className={serviceTabPanelClass}>{!selected.resources.length ? <EmptyState icon={FileCode2} title="没有资源" text="该服务没有公开 Resource。" /> : <div className="grid min-h-0 grid-cols-[minmax(280px,0.75fr)_minmax(0,1.25fr)] items-start gap-4 max-lg:grid-cols-1"><section className="rounded-card border border-border bg-surface p-6 shadow-card max-sm:p-4"><div className="flex items-start justify-between gap-4 max-sm:flex-col"><div><span className="section-kicker">资源</span><h2 className="text-base font-semibold">读取资源</h2></div><SelectBox value={selectedResource} options={selected.resources} onChange={(resource) => { setSelectedResourceUri(resource.uri); setResourceResult(undefined); }} placeholder="选择资源" /></div><div className="mt-4 overflow-x-auto rounded-ui bg-surface-subtle px-3 py-2 font-mono text-xs leading-[18px] text-copy">{selectedResource?.uri}</div><p className="mt-3 text-[13px] leading-5 text-copy">{selectedResource?.description ?? "该资源没有提供说明。"}</p><div className="mt-2 text-xs text-muted">{selectedResource?.mimeType ?? "内容类型将在读取后识别"}</div><button className="primary-button mt-5" onClick={readResource} disabled={playgroundBusy}><ExternalLink size={16} />{resourceBusy ? "读取中…" : "读取资源"}</button></section><section className="min-h-[430px] rounded-card border border-border bg-surface p-6 shadow-card max-sm:p-4"><span className="section-kicker">内容</span><h2 className="mb-4 text-base font-semibold">资源预览</h2><ResourceContentViewer result={resourceResult} /></section></div>}</TabPanel>
            <TabPanel className={serviceTabPanelClass}><PromptsPanel serverId={selected.id} prompts={selected.prompts} api={playgroundApi} onError={setError} /></TabPanel>
            <TabPanel className={serviceTabPanelClass}><ToolDeclarationsView report={declarationReport} serviceCheck={<ServiceCheckPanel server={selected} api={api} />} /></TabPanel>
            <TabPanel className={serviceTabPanelClass}><ServiceConnectionView server={selected} api={api} platformMode={platformMode} authenticationType={downstreamAuthType} secretRef={downstreamSecretRef} header={downstreamHeader} busy={playgroundBusy} provenance={provenance} removeArmed={removeArmed} removing={removing} purgeStorage={purgeStorage} onPurgeStorageChange={setPurgeStorage} onAuthenticationTypeChange={setDownstreamAuthType} onSecretRefChange={setDownstreamSecretRef} onHeaderChange={setDownstreamHeader} onSaveAuthentication={() => void saveDownstreamAuthentication()} onRequestRemove={() => void loadProvenance(selected.id, true)} onConfirmRemove={() => void removeServer()} onCancelRemove={() => { setRemoveArmed(false); setPurgeStorage(false); }} /></TabPanel>
          </TabPanels></TabGroup>
        </>)
        : <Suspense fallback={<div className="grid min-h-52 place-items-center rounded-card border border-border bg-surface text-sm text-muted">正在加载页面…</div>}>
          {section === "publications" && <ToolPublicationsView api={api} servers={servers} platformMode={platformMode} onServersChanged={connect} />}
          {section === "repositories" && <RepositoriesView repos={repos} repoId={selectedRepoId} isAdmin={account.role === "admin"} onReposChanged={loadRepos} onOpenSettings={() => { if (account.role === "admin") setSection("settings"); }} />}
          {section === "accounts" && <AccountsView api={api} />}
          {section === "settings" && <SettingsView platformMode={platformMode} onOpenServices={() => setSection("servers")} onExternalServersChanged={async () => { await stopApp(); await connect(); }} onRepositoriesChanged={loadRepos} />}
        </Suspense>)}
      </div>
    </main>

    <SimulatedUserDialog
      open={simulationOpen}
      draft={simulationTokenDraft}
      onDraftChange={setSimulationTokenDraft}
      onClose={() => setSimulationOpen(false)}
      onClear={() => { void stopApp().then(() => { localStorage.removeItem("mcp-token"); localStorage.removeItem("mcp-playground-token"); setSimulationTokenDraft(""); setSimulationToken(""); setSimulationOpen(false); }); }}
      onSave={() => { void stopApp().then(() => { localStorage.removeItem("mcp-token"); if (simulationTokenDraft.trim()) localStorage.setItem("mcp-playground-token", simulationTokenDraft.trim()); else localStorage.removeItem("mcp-playground-token"); setSimulationToken(simulationTokenDraft.trim()); setSimulationOpen(false); }); }}
      onTestCurrentUser={(candidateToken) => createApiClient(candidateToken, fetch, "/api", PLAYGROUND_AUTHORIZATION_HEADER)<unknown>("/api/platform/tools/platform_get_current_user/call", {
        method: "POST", body: "{}",
      })}
    />
    <ExternalServersDialog open={externalOpen} onClose={() => setExternalOpen(false)} api={api} onChanged={async () => { await stopApp(); await connect(); }} />
  </div>;
}
