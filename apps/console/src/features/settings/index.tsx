import { lazy, Suspense, useEffect, useState } from "react";
import { Tab } from "@headlessui/react";
import { ArrowRight, Cloud, FolderCog, GitBranch, KeyRound, RefreshCw } from "lucide-react";
import { useApi } from "../../api";
import { primaryTabClass } from "../../components/common";
import { PageBody } from "../../components/page-shell";
import { PageTabBar, PageTabGroup, PageTabPanel, PageTabPanels } from "../../components/page-tabs";
import { RuntimeStatusStrip } from "./runtime-status-strip";
import { ExternalServersPanel } from "../external-servers";
import type { PlatformMode } from "../../model";
import { useInfrastructureStatus } from "./infrastructure-status";

import { RepositorySettings } from "./repository-settings";
import { Button } from "../../components/button";

const AuthorizationCodesView = lazy(() => import("../authorization-codes").then((module) => ({ default: module.AuthorizationCodesView })));

export function SettingsView({ platformMode, initialTab = "services", onOpenServices, onExternalServersChanged, onRepositoriesChanged, onRepositoryRemoved }: {
  platformMode?: PlatformMode;
  initialTab?: "services" | "repositories" | "authorization-codes";
  onOpenServices: () => void;
  /**
   * Refresh the console's service overview after an external service is saved or
   * deleted here — the management list is inline on this page now, so the
   * settings page owns those writes.
   */
  onExternalServersChanged: () => void | Promise<void>;
  /**
   * Refresh the console-wide repository list after a repository is registered,
   * synced or deleted here. That list is owned by main.tsx, which renders it on
   * the 仓库页 and filters it for the sidebar, so without this callback a newly
   * added repository only shows up after a full page reload.
   */
  onRepositoriesChanged: () => void | Promise<void>;
  onRepositoryRemoved?: (id: string) => void | Promise<void>;
}) {
  const api = useApi();
  const [activeTab, setActiveTab] = useState(initialTab);

  const repositoryEnabled = platformMode?.capabilities.repositories === true;
  const repositoriesManaged = platformMode?.repositoriesManaged === true;
  const localSupervisorEnabled = platformMode?.capabilities.localSupervisor === true;
  const runtimeInfrastructureEnabled = platformMode?.capabilities.runtimeInfrastructure === true;
  const { infra, infraBusy, infraError, loadInfra } = useInfrastructureStatus(api, runtimeInfrastructureEnabled);
  useEffect(() => setActiveTab(initialTab), [initialTab]);
  const tabs = repositoryEnabled ? ["services", "repositories", "authorization-codes"] as const : ["services", "authorization-codes"] as const;
  return <PageBody>
    {!platformMode && <div className="flex min-w-0 items-center gap-2 rounded-card border border-border bg-surface p-6 text-copy shadow-card"><RefreshCw size={17} className="spin" /><span>正在识别平台部署模式…</span></div>}

    {platformMode && <>
    {/* Runtime status is pinned above the tabs: it is platform-wide health, not a
        settings category, and hiding it behind a tab also hid the failures it
        exists to surface. */}
    {runtimeInfrastructureEnabled && <RuntimeStatusStrip
      infra={infra}
      busy={infraBusy}
      error={infraError}
      onRefresh={() => void loadInfra(true)}
    />}
    <PageTabGroup selectedIndex={Math.max(0, (tabs as readonly string[]).indexOf(activeTab))} onChange={(index) => setActiveTab(tabs[index] ?? "services")}>
      <div className="mb-4 flex flex-none items-center gap-3 max-sm:items-stretch">
        <PageTabBar className="!mb-0 min-w-0 flex-1" label="平台设置分类">
          <Tab className={primaryTabClass}><Cloud size={15} />服务接入</Tab>
          {repositoryEnabled && <Tab className={primaryTabClass}><GitBranch size={15} />Git 仓库</Tab>}
          <Tab className={primaryTabClass}><KeyRound size={15} />模型授权码</Tab>
        </PageTabBar>
        <span aria-label="平台部署模式" className="flex-none self-center text-xs text-muted max-sm:hidden">{platformMode.mode === "git" ? "镜像部署模式" : "本地托管模式"}</span>
      </div>
      <PageTabPanels>
      <PageTabPanel className="pb-1">
      <ExternalServersPanel
        api={api}
        onChanged={onExternalServersChanged}
        leading={localSupervisorEnabled ? <div className="mb-3 flex min-w-0 items-center gap-3 rounded-card border border-border bg-surface px-5 py-4 shadow-card max-sm:flex-wrap">
          <span className="grid size-9 flex-none place-items-center rounded-ui border border-border bg-surface-subtle text-copy"><FolderCog aria-hidden="true" size={17} /></span>
          <div className="min-w-0 flex-1"><strong className="text-sm font-semibold">本地源码</strong><p className="mt-0.5 text-xs leading-5 text-copy">平台从本机目录扫描得到的服务。</p></div>
          <Button className="max-sm:w-full" onClick={onOpenServices}>查看服务<ArrowRight aria-hidden="true" size={15} /></Button>
        </div> : undefined}
      />
    </PageTabPanel>

    {repositoryEnabled && <>
    <PageTabPanel className="pb-1">

    <RepositorySettings api={api} repositoriesManaged={repositoriesManaged} onRepositoriesChanged={onRepositoriesChanged} onRepositoryRemoved={onRepositoryRemoved} />
    </PageTabPanel></>}
    <PageTabPanel className="pb-1">
      <Suspense fallback={<div className="grid min-h-52 place-items-center rounded-card border border-border bg-surface text-sm text-muted">正在加载模型授权码…</div>}>
        <AuthorizationCodesView api={api} repositoriesEnabled={repositoryEnabled} />
      </Suspense>
    </PageTabPanel>
    </PageTabPanels>
    </PageTabGroup>
    </>}
  </PageBody>;
}
