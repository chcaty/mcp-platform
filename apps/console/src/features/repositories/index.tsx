import { SkillRepositoryView } from "./skill-repository";
import { SkillsView } from "../skills";
import { useApi } from "../../api";
import { useState } from "react";
import { Tab } from "@headlessui/react";
import { BookOpen, Boxes, Hammer, RefreshCw, Rocket, Settings2 } from "lucide-react";
import { primaryTabClass, primaryTabCountClass, PageTabBar, PageTabGroup, PageTabPanel, PageTabPanels } from "../../components/page-tabs";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { Button } from "../../components/button";
import { PageBody } from "../../components/page-shell";
import { EmptyState } from "../../components/empty-state";
import { SectionHeading } from "../../components/section-heading";
import { MetricStrip } from "../../components/metric-strip";
import type { RepositoryView } from "../../model";
import { BuildsPanel } from "./builds/builds-panel";
import { invalidVolumeSizes } from "./deployment-inputs";
import { DeploymentsPanel } from "./deployments/deployments-panel";
import { HistoryPagination } from "./history-pagination";
import { McpPublishDialog } from "./mcp-publish-dialog";
import { McpWorkspace } from "./mcp-workspace";
import { RepositorySpecDialog } from "./repository-spec-dialog";
import { TaskDialog } from "./task-dialog";
import { BUILD_PAGE_SIZE, DEPLOYMENT_PAGE_SIZE } from "./use-repository-runtime";
import { useRepositoryWorkspace } from "./use-repository-workspace";

/**
 * Detail view for a single selected repository. The repository registry lives
 * in the left sidebar (managed by the shell); this component renders the
 * selected repository's MCP list, builds and deployments.
 */
type RepositoryProps = {
  repos: RepositoryView[];
  repoId?: string;
  repositoriesManaged?: boolean;
  live?: boolean;
  onReposChanged: () => Promise<void>;
  onOpenSettings: () => void;
  onChooseRepository?: () => void;
  onOpenSkill?: (id: string) => void;
};

export function RepositoriesView(props: RepositoryProps) {
  const repository = props.repos.find((item) => item.spec.id === props.repoId);
  if (repository?.spec.content === "skill") return <SkillRepositoryView key={repository.spec.id} repository={repository} onReposChanged={props.onReposChanged}
    onOpenSettings={props.onOpenSettings} onOpenSkill={props.onOpenSkill} />;
  return <McpRepositoryView {...props} />;
}

function McpRepositoryView({ repos, repoId, repositoriesManaged = false, live = false, onReposChanged, onOpenSettings, onChooseRepository, onOpenSkill }: RepositoryProps) {
  const skillsApi = useApi();
  const workspace = useRepositoryWorkspace({ repos, repoId, live, onReposChanged });
  const [specOpen, setSpecOpen] = useState(false);
  const { api, data, feedback, publish, taskState, actions } = workspace;
  const { selected, repoMcps, currentCommit, overview, overviewUnavailable, canManage,
    visibleBuilds, visibleDeployments, buildPage, deploymentPage,
    setBuildPage, setDeploymentPage, runtimeBusy, buildsLoaded, deploymentsLoaded, runtimeError, loadRuntime } = data;
  const { error, busy, syncing, syncNotice, dismissSyncNotice } = feedback;
  const { selectedMcpId, openPublish, publishOpen, setPublishOpen, publishMcp, publishLoading,
    pipIndexPreset, setPipIndexPreset, mcpIdDraft, setMcpIdDraft, deployTag, setDeployTag,
    deployCpus, setDeployCpus, deployMemory, setDeployMemory, deployVolumeSizes, setDeployVolumeSizes,
    deployEnvOverrides, setDeployEnvOverrides } = publish;
  const { task, taskSeq, setTask, retryTask } = taskState;
  const { sync, deployBuild, retryBuild, cancelBuild, readBuildLog, act, retryDeployment, buildMcp, deployMcp, pipelineMcp } = actions;

  return <PageBody className="overflow-hidden max-lg:overflow-visible">
    {error && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
    {runtimeError && <InlineNotice className="mb-4" tone="danger">读取任务状态失败：{runtimeError}{overview && "。当前显示上次成功读取的数据。"}<Button type="button" size="sm" className="ml-3" onClick={() => void loadRuntime()} disabled={runtimeBusy}>重新读取</Button></InlineNotice>}
    {!selected ? <><PageIntro className="mb-4" title="仓库列表" description="从 Git 仓库同步 MCP 源码，检查版本、构建和部署状态。" />
      {repoId ? <EmptyState icon={BookOpen} title="仓库不存在" text={`找不到仓库 ${repoId}，它可能已被移除。请从侧栏选择其他仓库，或查看仓库配置。`}
        action={<>{onChooseRepository && repos.length > 0 && <Button variant="primary" onClick={onChooseRepository}>选择其他仓库</Button>}<Button onClick={onOpenSettings}>{repositoriesManaged ? "查看仓库配置" : "管理仓库"}</Button></>} />
        : <EmptyState icon={BookOpen} title="还没有仓库" text={repositoriesManaged ? "仓库由配置文件管理。配置并重启 Manager 后，在这里同步仓库。" : "先在平台设置中注册 Git 仓库，之后这里会列出扫描到的 MCP。"} action={<><Button variant="primary" onClick={onOpenSettings}>{repositoriesManaged ? "查看仓库配置" : "注册仓库"}</Button><Button onClick={() => setSpecOpen(true)}><BookOpen size={15} />查看接入规范</Button></>} />}
    </> : <>
      <PageIntro
        className="pb-1"
        eyebrow={<>{selected.spec.auth === "ssh-key" ? "SSH Key" : "HTTPS Token"} · {selected.spec.ref}</>}
        title={selected.spec.displayName ?? selected.spec.id}
        description={<p className="mono truncate" title={selected.spec.url}>{[selected.spec.url, selected.spec.username && `@${selected.spec.username}`].filter(Boolean).join("")}</p>}
        actions={<Button onClick={() => void sync(selected.spec.id)} disabled={busy || !selected.spec.enabled || !canManage}><RefreshCw aria-hidden="true" className={syncing ? "animate-spin" : undefined} size={15} />{syncing ? "检查中…" : "检查更新"}</Button>}
      />

      <section className="mt-4" aria-label="仓库版本概览">
        <MetricStrip label="仓库版本数据" items={[
          { label: "源码版本", value: currentCommit ? currentCommit.slice(0, 12) : selected.checkout?.error ? "检查失败" : "尚未检查", title: currentCommit, valueClassName: "font-mono text-base text-ink" },
          { label: "服务", value: repoMcps.length },
          { label: "当前源码已构建", value: overview?.summary.currentBuilds ?? "—" },
          { label: "当前版本运行中", value: overview?.summary.currentDeployments ?? "—" },
        ]} />
        <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
          {overview && overview.summary.outdatedDeployments > 0 && <span className="text-warning">{overview.summary.outdatedDeployments} 个待更新</span>}
          {overview && overview.summary.unknownDeployments > 0 && <span className="text-warning">{overview.summary.unknownDeployments} 个版本来源未知</span>}
          <span className="sm:ml-auto">{selected.checkout?.syncedAt ? `同步于 ${new Date(selected.checkout.syncedAt).toLocaleString()}` : `跟踪 ${selected.spec.ref}`}</span>
        </div>
      </section>
      {overviewUnavailable && <InlineNotice className="mt-3" tone="warning">当前 Manager 未提供仓库运行概览。可查看历史和日志，请升级 Manager 后重新读取以进行构建和部署。<Button size="sm" className="ml-3" onClick={() => void loadRuntime()} disabled={runtimeBusy}>重新读取概览</Button></InlineNotice>}
      {!overview && !overviewUnavailable && !runtimeError && <p className="mt-2 text-xs text-muted">正在读取版本与运行状态…</p>}
      {syncNotice && <InlineNotice className="mt-3" tone={syncNotice.tone} onDismiss={dismissSyncNotice} autoDismissMs={syncNotice.tone === "success" ? 4_000 : undefined}>{syncNotice.text}</InlineNotice>}

      <PageTabGroup>
        <PageTabBar className="!my-4" label="仓库内容">
          <Tab className={primaryTabClass}><Boxes size={15} />服务<span className={primaryTabCountClass}>{repoMcps.length}</span></Tab>
          <Tab className={primaryTabClass}><Hammer aria-hidden="true" size={15} />构建<span className={primaryTabCountClass}>{overview?.buildCount ?? "—"}</span></Tab>
          <Tab className={primaryTabClass}><Rocket aria-hidden="true" size={15} />部署<span className={primaryTabCountClass}>{overview?.deploymentCount ?? "—"}</span></Tab>
          {selected?.spec.content === "both" && <Tab className={primaryTabClass}><BookOpen size={15} />Skills<span className={primaryTabCountClass}>{selected.checkout?.skills?.length ?? 0}</span></Tab>}
          <Tab className={primaryTabClass}><Settings2 size={15} />仓库设置</Tab>
        </PageTabBar>

        <PageTabPanels>
          <PageTabPanel><McpWorkspace repoMcps={repoMcps} runtime={overview?.services} onSelect={(mcp) => void openPublish(mcp)} loadingMcpId={publishLoading ? selectedMcpId : undefined} checkoutError={selected.checkout?.error} issues={selected.checkout?.issues ?? []} canManage={canManage} /></PageTabPanel>
          <PageTabPanel>
            <section>{!buildsLoaded ? <RuntimePlaceholder label="构建记录" error={runtimeError} /> : <><SectionHeading className="mb-3" title="构建记录" aside={<span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">本页 {visibleBuilds.length}</span>} /><BuildsPanel jobs={visibleBuilds} canManage={canManage} busy={busy} onDeploy={deployBuild} onRetry={retryBuild} onCancel={cancelBuild} readLog={readBuildLog} /><HistoryPagination label="构建历史" page={buildPage} count={visibleBuilds.length} pageSize={BUILD_PAGE_SIZE} busy={runtimeBusy} onPage={setBuildPage} /></>}</section>
          </PageTabPanel>
          <PageTabPanel>{!deploymentsLoaded ? <RuntimePlaceholder label="部署记录" error={runtimeError} /> : <><DeploymentsPanel deployments={visibleDeployments} services={overview?.services} canManage={canManage} busy={busy} act={act} onRetry={retryDeployment} /><HistoryPagination label="部署历史" page={deploymentPage} count={visibleDeployments.length} pageSize={DEPLOYMENT_PAGE_SIZE} busy={runtimeBusy} onPage={setDeploymentPage} /></>}</PageTabPanel>
          {selected?.spec.content === "both" && <PageTabPanel><SkillsView api={skillsApi} repositoryId={selected.spec.id} repositoriesEnabled onSelect={(id) => { if (id) onOpenSkill?.(id); }} onOpenRepository={() => {}} /></PageTabPanel>}
          <PageTabPanel>
            <section className="rounded-card border border-border bg-surface shadow-card">
              <div className="border-b border-border-subtle px-5 py-4 max-sm:px-4"><h2 className="text-sm font-semibold text-ink">仓库连接与同步</h2><p className="mt-1 text-xs text-muted">{`当前连接信息只读，修改请前往${repositoriesManaged ? "仓库配置" : "管理仓库"}。`}</p></div>
              <dl className="space-y-4 px-5 py-5 text-[13px] max-sm:px-4">
                {([
                  ["仓库 ID", selected.spec.id, true],
                  ["Git URL", selected.spec.url, true],
                  ["跟踪分支", selected.spec.ref, true],
                  ["认证方式", selected.spec.auth === "ssh-key" ? "SSH Key" : "HTTPS Token", false],
                  ["自动同步", selected.spec.enabled ? "已启用" : "已停用", false],
                ] as const).map(([label, value, mono]) => <div key={label} className="grid grid-cols-[120px_minmax(0,1fr)] gap-x-5 gap-y-1 max-sm:grid-cols-1"><dt className="text-muted">{label}</dt><dd className={`min-w-0 break-all text-ink${mono ? " font-mono" : ""}`}>{value}</dd></div>)}
              </dl>
              <div className="flex flex-wrap justify-end gap-2 border-t border-border-subtle px-6 py-4 max-sm:px-4"><Button onClick={() => setSpecOpen(true)}><BookOpen size={15} />查看接入规范</Button><Button variant="primary" onClick={onOpenSettings}><Settings2 size={15} />{repositoriesManaged ? "查看仓库配置" : "管理仓库"}</Button></div>
            </section>
          </PageTabPanel>
        </PageTabPanels>
      </PageTabGroup>
    </>}

    {specOpen && <RepositorySpecDialog onClose={() => setSpecOpen(false)} />}
    {canManage && publishOpen && publishMcp && <McpPublishDialog mcp={publishMcp} pipIndexPreset={pipIndexPreset} setPipIndexPreset={setPipIndexPreset} mcpIdDraft={mcpIdDraft} setMcpIdDraft={setMcpIdDraft} deployTag={deployTag} setDeployTag={setDeployTag} deployCpus={deployCpus} setDeployCpus={setDeployCpus} deployMemory={deployMemory} setDeployMemory={setDeployMemory} deployVolumeSizes={deployVolumeSizes} setDeployVolumeSizes={setDeployVolumeSizes} invalidVolumeSizeNames={invalidVolumeSizes(deployVolumeSizes)} envOverrides={deployEnvOverrides} setEnvOverrides={setDeployEnvOverrides} build={buildMcp} deploy={deployMcp} oneClick={pipelineMcp} busy={busy} syncedAt={selected?.checkout?.syncedAt} onClose={() => setPublishOpen(false)} />}
    {task && <TaskDialog key={`${task.kind}:${task.kind === "deploy" ? task.operation.id : task.id}:${taskSeq}`} canManage={canManage} api={api} task={task} onClose={() => { setTask(undefined); void loadRuntime(); }} onRetry={retryTask} />}
  </PageBody>;
}

function RuntimePlaceholder({ label, error }: { label: string; error?: string }) {
  return error ? <EmptyState title={`${label}暂不可用`} text="请重新读取任务状态后再查看记录。" />
    : <div className="flex items-center justify-center gap-2 rounded-card border border-border bg-surface px-6 py-12 text-sm text-muted" role="status" aria-busy="true"><RefreshCw aria-hidden="true" className="animate-spin" size={16} />正在读取{label}…</div>;
}
