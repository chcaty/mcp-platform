import { lazy, Suspense, useState } from "react";
import { Tab, TabGroup, TabPanel } from "@headlessui/react";
import { Cable, Code2, Database, FileCode2, MessageSquareText, Plus, ShieldCheck, Sparkles } from "lucide-react";
import type { ApiClient, PlatformMode, ServiceCatalogEntry } from "../../model";
import { cx, primaryTabClass, primaryTabCountClass } from "../../components/common";
import { EmptyState } from "../../components/empty-state";
import { PageTabBar, PageTabPanels } from "../../components/page-tabs";
import { InlineNotice } from "../../components/inline-notice";
import { ServiceCatalogDetail, catalogDeletionGuidance } from "../service-catalog";
import { ToolDeclarationsView } from "../tool-declarations";
import { PromptsPanel } from "../service-playground/prompts-panel";
import { ServiceCheckPanel } from "./service-check-panel";
import { ServiceConnectionView } from "./service-connection-view";
import { ServiceRemoval } from "./service-removal";
import { ToolWorkbench } from "./tool-workbench";
import { ResourceWorkbench } from "./resource-workbench";
import type { useServiceWorkspace } from "./use-service-workspace";
import { Button } from "../../components/button";

const McpAppFrame = lazy(() => import("../mcp-app/mcp-app-frame").then((module) => ({ default: module.McpAppFrame })));
const panelClass = "outline-none lg:h-full lg:min-h-0 lg:overflow-y-auto lg:overscroll-contain lg:pr-1";

export function ServiceWorkspaceView({ workspace, selectedCatalog, api, playgroundApi, platformMode, canManage,
  onOpenRepository, onOpenSettings, onManageRepositories, onOpenExternal, onServicesChanged, onServiceRemoved }: {
  workspace: ReturnType<typeof useServiceWorkspace>;
  selectedCatalog?: ServiceCatalogEntry;
  api: ApiClient;
  playgroundApi: ApiClient;
  platformMode?: PlatformMode;
  canManage: boolean;
  onOpenRepository: (id: string) => void;
  onOpenSettings: () => void;
  onManageRepositories?: () => void;
  onOpenExternal: () => void;
  onServicesChanged: () => Promise<void>;
  onServiceRemoved: (id: string) => Promise<void>;
}) {
  const { selected, tools, appTools, declarationReport, hasMcpApp, serviceTabs, serviceTab, setServiceTab,
    appFrameRef, selectedAppTool, selectedAppKey, appResource, appResourceError, autoLaunch, markAutoLaunched,
    stopApp, selectAppTool, identityKey, identityVersion, managementBusy, reportError } = workspace;
  if (!selected) {
    if (selectedCatalog) return <div className="flex min-h-0 flex-col gap-4 lg:h-full lg:overflow-y-auto">
      <ServiceCatalogDetail entry={selectedCatalog} canManage={canManage} onOpenRepository={onOpenRepository} onOpenSettings={onOpenSettings} />
      {canManage && <ServiceRemoval key={selectedCatalog.id} api={api} serviceId={selectedCatalog.id}
        onRemoved={onServiceRemoved} onError={reportError} guidance={catalogDeletionGuidance(selectedCatalog)} />}
    </div>;
    return <EmptyState icon={Database} title="还没有可访问的 MCP"
      text={canManage ? platformMode?.capabilities.repositories ? "同步仓库并构建部署 MCP，或注册外部 MCP 服务。" : "本地服务会自动发现，也可以注册外部 MCP 服务。" : "请先接入 MCP 服务。"}
      action={canManage ? <><Button onClick={onOpenExternal}><Plus size={15} />注册外部 MCP 服务</Button>{platformMode?.capabilities.repositories && <Button variant="primary" onClick={onManageRepositories ?? onOpenSettings}>{platformMode.repositoriesManaged ? "查看仓库配置" : "注册仓库"}</Button>}</> : undefined} />;
  }
  return <>
    {selected.error && <InlineNotice className="mb-3" tone="danger">{selected.error}</InlineNotice>}
    {selected.catalog?.conflicts.map((message) => <InlineNotice className="mb-3" tone="warning" key={message}>{message}，请调整其中一个来源的服务 ID。</InlineNotice>)}
    <TabGroup as="section" className="min-h-0 lg:flex lg:flex-1 lg:flex-col lg:overflow-hidden"
      selectedIndex={Math.max(0, serviceTabs.indexOf(serviceTab))} onChange={(index) => setServiceTab(serviceTabs[index] ?? "tools")}>
      <PageTabBar label="服务能力" className="!mb-3">
        {hasMcpApp && <Tab className={primaryTabClass}><Sparkles size={15} />应用<span className={primaryTabCountClass}>{appTools.length}</span></Tab>}
        <Tab className={primaryTabClass}><Code2 size={15} />工具<span className={primaryTabCountClass}>{tools.length}</span></Tab>
        <Tab className={primaryTabClass}><FileCode2 size={15} />资源<span className={primaryTabCountClass}>{selected.resources.length}</span></Tab>
        <Tab className={primaryTabClass}><MessageSquareText size={15} />提示词<span className={primaryTabCountClass}>{selected.prompts.length}</span></Tab>
        <Tab className={primaryTabClass}><ShieldCheck size={15} />检查{declarationReport.errorToolCount + declarationReport.warningToolCount > 0 && <span className={cx(primaryTabCountClass, declarationReport.errorToolCount ? "bg-danger-soft text-danger" : "bg-warning-soft text-warning")}>{declarationReport.errorToolCount + declarationReport.warningToolCount}</span>}</Tab>
        <Tab className={primaryTabClass}><Cable size={15} />连接与运行</Tab>
      </PageTabBar>
      <PageTabPanels className="lg:overflow-hidden">
        {hasMcpApp && <TabPanel unmount={false} className={panelClass}><Suspense fallback={<div className="grid min-h-52 place-items-center panel text-sm text-muted">正在加载 MCP App Playground…</div>}>
          <McpAppFrame ref={appFrameRef} key={`${selected.id}:${selectedAppTool?.name ?? "app"}:${identityVersion}`} resource={appResource} resourceError={appResourceError}
            server={selected} api={playgroundApi} tools={appTools} selectedTool={selectedAppTool} autoLaunch={autoLaunch}
            onAutoLaunch={() => { if (selectedAppKey) markAutoLaunched(selectedAppKey); }}
            onSelect={(tool) => { void stopApp().then(() => selectAppTool(tool.name)); }} />
        </Suspense></TabPanel>}
        <TabPanel unmount={false} className={panelClass}><ToolWorkbench key={`${selected.id}:${identityVersion}`} server={selected} tools={tools} api={playgroundApi} identityKey={identityKey} busy={managementBusy} /></TabPanel>
        <TabPanel unmount={false} className={panelClass}><ResourceWorkbench key={`${selected.id}:${identityVersion}`} server={selected} api={playgroundApi} identityKey={identityKey} busy={managementBusy} /></TabPanel>
        <TabPanel className={panelClass}><PromptWorkbench key={`${selected.id}:${identityVersion}`} serverId={selected.id} prompts={selected.prompts} api={playgroundApi} /></TabPanel>
        <TabPanel className={panelClass}><ToolDeclarationsView report={declarationReport} serviceCheck={<ServiceCheckPanel server={selected} api={api} />} /></TabPanel>
        <TabPanel className={panelClass}><ServiceConnectionView key={selected.id} server={selected} catalog={selectedCatalog} api={api} platformMode={platformMode} canManage={canManage}
          onChanged={onServicesChanged} onError={reportError} onRemoved={async (id) => { await stopApp(); await onServiceRemoved(id); }} /></TabPanel>
      </PageTabPanels>
    </TabGroup>
  </>;
}

function PromptWorkbench(props: Omit<Parameters<typeof PromptsPanel>[0], "onError">) {
  const [error, setError] = useState<string>();
  return <div className="flex flex-col gap-3">
    {error && <InlineNotice tone="danger" onDismiss={() => setError(undefined)}>{error}</InlineNotice>}
    <PromptsPanel {...props} onError={setError} />
  </div>;
}
