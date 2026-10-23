import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Tab } from "@headlessui/react";
import { BookOpen, Boxes, Hammer, RefreshCw, Rocket, Settings2 } from "lucide-react";
import { apiErrorMessage, useApi } from "../../api";
import { createSelectionRequests } from "../../lib/selection-requests";
import { primaryTabClass, primaryTabCountClass } from "../../components/common";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { PageBody } from "../../components/page-shell";
import { PageTabBar, PageTabGroup, PageTabPanel, PageTabPanels } from "../../components/page-tabs";
import { EmptyState } from "../../components/empty-state";
import { SectionHeading } from "../../components/section-heading";
import { MetricStrip } from "../../components/metric-strip";
import type { BuildJob, CatalogMcp, Deployment, DeploymentEnvOverrides, Pipeline, RepositoryView } from "../../model";
import { BuildsPanel } from "./builds-panel";
import { createDeploymentWatch } from "./deployment-watch";
import { deployedVolumeSizes, deploymentOverrides, invalidVolumeSizes } from "./deployment-inputs";
import { DeploymentsPanel } from "./deployments-panel";
import { logQuery, type ByteLogCursor, type LogSlice } from "./log-tailing";
import { HistoryPagination } from "./history-pagination";
import { McpPublishDialog } from "./mcp-publish-dialog";
import { McpWorkspace } from "./mcp-workspace";
import type { PipIndexPreset } from "./pip-index";
import { RepositorySpecDialog } from "./repository-spec-dialog";
import { repositorySyncNotice, type RepositorySyncNotice } from "./repository-sync";
import { sourceRevisionState } from "./source-revision";
import { buildImageRefs } from "./build-image-refs";
import { TaskDialog, type WatchTask } from "./task-dialog";
import { BUILD_PAGE_SIZE, DEPLOYMENT_PAGE_SIZE, useRepositoryRuntime } from "./use-repository-runtime";

/**
 * Detail view for a single selected repository. The repository registry lives
 * in the left sidebar (managed by the shell); this component renders the
 * selected repository's MCP list, builds and deployments.
 */
export function RepositoriesView({ repos, repoId, isAdmin, repositoriesManaged = false, onReposChanged, onOpenSettings }: {
  repos: RepositoryView[];
  repoId?: string;
  isAdmin: boolean;
  repositoriesManaged?: boolean;
  onReposChanged: () => Promise<void>;
  onOpenSettings: () => void;
}) {
  const api = useApi();
  const { repoBuilds, repoDeployments, visibleBuilds, visibleDeployments, buildsComplete, deploymentsComplete, buildPage, deploymentPage, setBuildPage, setDeploymentPage, runtimeBusy, runtimeError, loadRuntime } = useRepositoryRuntime(api, repoId);

  // MCP master-detail state within the "mcps" tab.
  const [selectedMcpId, setSelectedMcpId] = useState<string>();
  const [mcpIdDraft, setMcpIdDraft] = useState("");
  // The publish panel is a modal (same 880×620 box as the log dialogs) rather
  // than an inline expansion under the roster.
  const [publishOpen, setPublishOpen] = useState(false);
  const [pipIndexPreset, setPipIndexPreset] = useState<PipIndexPreset | "">("");
  const [publishMcp, setPublishMcp] = useState<CatalogMcp>();
  const [publishLoading, setPublishLoading] = useState(false);
  const publishRequests = useRef(createSelectionRequests());
  const publishController = useRef<AbortController | undefined>(undefined);

  const [deployTag, setDeployTag] = useState("");
  const [deployCpus, setDeployCpus] = useState("");
  const [deployMemory, setDeployMemory] = useState("");
  const [deployVolumeSizes, setDeployVolumeSizes] = useState<Record<string, string>>({});
  const [deployEnvOverrides, setDeployEnvOverrides] = useState<DeploymentEnvOverrides>({});

  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [specOpen, setSpecOpen] = useState(false);
  const [task, setTask] = useState<WatchTask>();
  const [syncNotice, setSyncNotice] = useState<RepositorySyncNotice>();
  // Bumped on every (re)start so TaskDialog remounts and re-polls a retried run
  // even when it watches the same instance id.
  const [taskSeq, setTaskSeq] = useState(0);
  const operationVersion = useRef(0);
  const deploymentRequest = useRef(0);

  const selected = repos.find((entry) => entry.spec.id === repoId);

  const repoMcps: CatalogMcp[] = useMemo(() => selected?.checkout?.mcps ?? [], [selected]);
  const currentCatalog = useRef(repoMcps);
  currentCatalog.current = repoMcps;
  const currentCommit = selected?.checkout?.commit;
  const mcpById = useMemo(() => new Map(repoMcps.map((mcp) => [mcp.id, mcp])), [repoMcps]);
  const completedCurrentBuilds = useMemo(() => repoBuilds.filter((job) => sourceRevisionState(mcpById.get(job.mcpId), job) === "current"), [repoBuilds, mcpById]);
  const currentBuildMcpIds = useMemo(() => new Set(completedCurrentBuilds.map((job) => job.mcpId)), [completedCurrentBuilds]);
  const currentImages = useMemo(() => new Set(completedCurrentBuilds.flatMap(buildImageRefs)), [completedCurrentBuilds]);
  const successfulBuildByImage = useMemo(() => new Map(repoBuilds.filter((job) => job.phase === "done")
    .flatMap((job) => buildImageRefs(job).map((image) => [image, job] as const))), [repoBuilds]);
  const activeDeployments = useMemo(() => repoDeployments.filter((item) => item.state !== "stopped" && item.state !== "error"), [repoDeployments]);
  const currentDeploymentMcpIds = useMemo(() => new Set(activeDeployments.filter((item) => currentImages.has(item.image)).map((item) => item.mcpId)), [activeDeployments, currentImages]);
  const outdatedDeploymentMcpIds = useMemo(() => new Set(activeDeployments.filter((item) => {
    const build = successfulBuildByImage.get(item.image);
    return sourceRevisionState(mcpById.get(item.mcpId), build) === "outdated";
  }).map((item) => item.mcpId)), [activeDeployments, mcpById, successfulBuildByImage]);
  const unknownDeploymentMcpIds = useMemo(() => new Set(activeDeployments.filter((item) => sourceRevisionState(mcpById.get(item.mcpId), successfulBuildByImage.get(item.image)) === "unknown").map((item) => item.mcpId)), [activeDeployments, mcpById, successfulBuildByImage]);

  const selectedMcp = repoMcps.find((mcp) => mcp.id === selectedMcpId) ?? repoMcps[0];
  const latestCurrentBuildTag = useMemo(() => repoBuilds.find((job) => job.mcpId === selectedMcp?.id && sourceRevisionState(selectedMcp, job) === "current")?.tag, [repoBuilds, selectedMcp]);
  // The edited deploy id: fall back to the yml-derived MCP id when cleared/changed-back.
  const activeDeployId = mcpIdDraft.trim() || publishMcp?.id || selectedMcp?.id || "";

  const openPublish = async (mcp: CatalogMcp, tag?: string) => {
    if (!repoId) return;
    publishController.current?.abort();
    const controller = new AbortController();
    publishController.current = controller;
    publishRequests.current.select(`${repoId}:${mcp.id}`);
    const isCurrent = publishRequests.current.begin();
    setSelectedMcpId(mcp.id);
    setPublishLoading(true);
    setError(undefined);
    try {
      // A bounded history page cannot prove that no older/custom-ID instance
      // exists. Resolve this service before prefilling resource/env settings.
      const instances = await api<Deployment[]>(`/api/deployments?repoId=${encodeURIComponent(repoId)}&mcpId=${encodeURIComponent(mcp.id)}&current=true`, { signal: controller.signal });
      if (!isCurrent()) return;
      if (!currentCatalog.current.some((item) => item.id === mcp.id && item.repoId === repoId && item.commit === mcp.commit && item.sourceRevision === mcp.sourceRevision)) {
        setError("仓库源码在读取发布配置期间发生变化，请重新打开发布设置。");
        return;
      }
      if (instances.some((item) => item.repoId !== repoId || item.mcpId !== mcp.id)) throw new Error("部署配置查询返回了其他服务的记录，请刷新后重试。");
      const previous = instances[0];
      setPipIndexPreset("");
      setMcpIdDraft(previous?.id ?? mcp.id);
      setDeployCpus(previous?.runtime?.docker?.resources?.cpus ? String(previous.runtime.docker.resources.cpus) : "");
      setDeployMemory(previous?.runtime?.docker?.resources?.memory ?? "");
      setDeployVolumeSizes(deployedVolumeSizes(previous?.runtime?.docker?.volumes));
      setDeployEnvOverrides(structuredClone(previous?.envOverrides ?? {}));
      setDeployTag(tag ?? repoBuilds.find((job) => job.mcpId === mcp.id && sourceRevisionState(mcp, job) === "current")?.tag ?? "");
      setPublishMcp(mcp);
      setPublishOpen(true);
    } catch (reason) {
      if (isCurrent()) setError(`无法读取现有部署配置：${apiErrorMessage(reason)}`);
    } finally {
      if (isCurrent()) setPublishLoading(false);
    }
  };

  // Keep the MCP roster selection valid when the repository (or its scan) changes.
  useEffect(() => {
    const ids = repoMcps.map((mcp) => mcp.id);
    if (!ids.length) { setSelectedMcpId(undefined); return; }
    if (!selectedMcpId || !ids.includes(selectedMcpId)) setSelectedMcpId(ids[0]);
  }, [repoId, repoMcps.map((mcp) => mcp.id).join(",")]); // eslint-disable-line react-hooks/exhaustive-deps

  // Follow the selected MCP to set the editable id (default from mcp.yaml).
  useEffect(() => {
    if (selectedMcp?.id && !publishOpen) {
      setMcpIdDraft(selectedMcp.id);
    }
  }, [selectedMcp?.id, publishOpen]);

  useEffect(() => {
    if (!publishOpen) setDeployTag(latestCurrentBuildTag ?? "");
  }, [repoId, selectedMcp?.id, currentCommit, latestCurrentBuildTag, publishOpen]);

  useEffect(() => setSyncNotice(undefined), [repoId]);
  const dismissSyncNotice = useCallback(() => setSyncNotice(undefined), []);
  // Switching repositories (or losing the selected MCP from the scan) must not
  // leave a publish dialog pointing at another repository's service.
  useEffect(() => {
    operationVersion.current += 1;
    deploymentRequest.current += 1;
    setTask(undefined);
    setBusy(false);
    setSyncing(false);
    setError(undefined);
    setPublishOpen(false);
    setPublishMcp(undefined);
    setPublishLoading(false);
    return () => {
      publishRequests.current.invalidate();
      publishController.current?.abort();
    };
  }, [repoId]);
  useEffect(() => {
    if (publishOpen && !repoMcps.some((mcp) => mcp.id === selectedMcpId)) setPublishOpen(false);
  }, [publishOpen, repoMcps, selectedMcpId]);

  const withError = async (action: () => Promise<void>) => {
    const version = operationVersion.current;
    setBusy(true); setError(undefined);
    try { await action(); }
    catch (reason) { if (version === operationVersion.current) setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (version === operationVersion.current) setBusy(false); }
  };

  const sync = async (id: string) => {
    const version = operationVersion.current;
    setSyncing(true);
    try {
      await withError(async () => {
        const next = await api<RepositoryView>(`/api/repositories/${encodeURIComponent(id)}/sync`, { method: "POST" });
        await onReposChanged();
        if (version === operationVersion.current) setSyncNotice(repositorySyncNotice(selected, next));
      });
    } finally {
      if (version === operationVersion.current) setSyncing(false);
    }
  };

  const fail = apiErrorMessage;

  // The synchronous POST owns completion. GET can still expose the previous
  // run during Git sync, so every deploy/rollback/retry carries its own gate.
  const startDeployment = (id: string, title: string, path: string, options: RequestInit = {}) => {
    const request = ++deploymentRequest.current;
    const version = operationVersion.current;
    setBusy(true); setError(undefined);
    const completion = api<Deployment>(path, { ...options, method: "POST" });
    setTask(createDeploymentWatch(id, title, completion));
    void completion.catch((reason) => {
      if (request === deploymentRequest.current && version === operationVersion.current) setError(fail(reason));
    }).finally(() => {
      if (request === deploymentRequest.current && version === operationVersion.current) {
        setBusy(false);
        void loadRuntime();
      }
    });
  };

  /**
   * Reject a deploy whose declared volume size cannot be parsed. The dialog
   * shows the same problem inline and disables its buttons; this guard keeps the
   * request from being sent when the click comes from anywhere else.
   */
  const volumeSizeError = (invalid: string[]): string | undefined => invalid.length
    ? `卷 ${invalid.join("、")} 的容量格式不合法，请填写如 5Gi / 500Mi 的容量值。`
    : undefined;

  const buildMcp = () => {
    if (!repoId || !publishMcp) { setError("请选择要构建的 MCP。"); return; }
    // Validation passed: hand the screen over to the live log dialog.
    setPublishOpen(false);
    setBusy(true); setError(undefined);
    const version = operationVersion.current;
    void api<BuildJob>("/api/builds", { method: "POST", body: JSON.stringify({ repoId, mcpId: publishMcp.id, ref: publishMcp.commit, ...(pipIndexPreset ? { pipIndexPreset } : {}) }) })
      .then((job) => { if (version === operationVersion.current) setTask({ kind: "build", id: job.id, title: `构建 ${publishMcp.displayName ?? publishMcp.id}` }); })
      .catch((reason) => { if (version === operationVersion.current) setError(fail(reason)); })
      .finally(() => { if (version === operationVersion.current) { setBusy(false); void loadRuntime(); } });
  };

  const deployMcp = () => {
    if (!repoId || !publishMcp) { setError("请选择要部署的 MCP。"); return; }
    if (!deployTag.trim()) { setError("请填写镜像 tag（默认使用构建生成的时间戳 tag）。"); return; }
    const options = deploymentOverrides({ mcp: publishMcp, activeDeployId, cpus: deployCpus, memory: deployMemory, volumeSizes: deployVolumeSizes, envOverrides: deployEnvOverrides });
    const invalidSizes = volumeSizeError(options.invalidVolumeSizes);
    if (invalidSizes) { setError(invalidSizes); return; }
    setPublishOpen(false);
    const watchId = options.overrides.id ?? publishMcp.id;
    startDeployment(watchId, `部署 ${publishMcp.displayName ?? publishMcp.id} @ ${deployTag.trim()}`, "/api/deployments", {
      method: "POST", body: JSON.stringify({ repoId, mcpId: publishMcp.id, tag: deployTag.trim(), ...options.overrides }),
    });
  };

  const pipelineMcp = () => {
    if (!repoId || !publishMcp) { setError("请选择要发布的 MCP。"); return; }
    const options = deploymentOverrides({ mcp: publishMcp, activeDeployId, cpus: deployCpus, memory: deployMemory, volumeSizes: deployVolumeSizes, envOverrides: deployEnvOverrides });
    const invalidSizes = volumeSizeError(options.invalidVolumeSizes);
    if (invalidSizes) { setError(invalidSizes); return; }
    setPublishOpen(false);
    setBusy(true); setError(undefined);
    const version = operationVersion.current;
    void api<Pipeline>("/api/pipelines", {
      method: "POST", body: JSON.stringify({ repoId, mcpId: publishMcp.id, ref: publishMcp.commit, ...(pipIndexPreset ? { pipIndexPreset } : {}), ...options.overrides }),
    }).then((pipeline) => { if (version === operationVersion.current) setTask({ kind: "pipeline", id: pipeline.id, title: `一键部署 ${publishMcp.displayName ?? publishMcp.id}` }); })
      .catch((reason) => { if (version === operationVersion.current) setError(fail(reason)); })
      .finally(() => { if (version === operationVersion.current) { setBusy(false); void loadRuntime(); } });
  };

  /** Deploy a successfully built image directly from its build record. */
  const deployBuild = (job: BuildJob) => {
    const mcp = repoMcps.find((item) => item.id === job.mcpId);
    if (!mcp) { setError(`当前仓库中找不到 MCP “${job.mcpId}”，无法配置部署。`); return; }
    void openPublish(mcp, job.tag);
  };

  /**
   * Read a slice of a build log for the in-page viewer. The popup tails it, so
   * it asks for the lines *after* the ones it already has; the reply carries the
   * file's total line count so a replaced log can be detected.
   */
  const readBuildLog = (jobId: string, offset: number, cursor?: ByteLogCursor, signal?: AbortSignal): Promise<LogSlice> =>
    api<LogSlice>(`/api/builds/${encodeURIComponent(jobId)}/log?${logQuery(offset, cursor, 400)}`, { signal });

  const act = (action: "rollback" | "remove", id: string) => {
    if (action === "rollback") {
      startDeployment(id, `回滚 ${id}`, `/api/deployments/${encodeURIComponent(id)}/rollback`);
      return;
    }
    return withError(async () => {
      await api(`/api/deployments/${encodeURIComponent(id)}`, { method: "DELETE" });
      await loadRuntime();
    });
  };

  /** “重试” from a failed run dialog, resuming from the failure point. */
  const retryTask = () => {
    if (!task) return;
    if (task.kind === "deploy") {
      startDeployment(task.id, task.title, `/api/deployments/${encodeURIComponent(task.id)}/retry`);
      return;
    }
    setBusy(true); setError(undefined);
    const version = operationVersion.current;
    const run = async (): Promise<WatchTask> => {
      if (task.kind === "build") {
        const job = await api<BuildJob>(`/api/builds/${encodeURIComponent(task.id)}/retry`, { method: "POST" });
        return { kind: "build", id: job.id, title: task.title };
      }
      const pipeline = await api<Pipeline>(`/api/pipelines/${encodeURIComponent(task.id)}/retry`, { method: "POST" });
      return { kind: "pipeline", id: pipeline.id, title: task.title };
    };
    run()
      .then((next) => { if (version === operationVersion.current) { setTask(next); setTaskSeq((seq) => seq + 1); void loadRuntime(); } })
      .catch((reason) => { if (version === operationVersion.current) setError(fail(reason)); })
      .finally(() => { if (version === operationVersion.current) setBusy(false); });
  };

  /** Retry a failed build record: a new build job reuses the warm BuildKit cache. */
  const retryBuild = (job: BuildJob) => {
    setBusy(true); setError(undefined);
    const version = operationVersion.current;
    void api<BuildJob>(`/api/builds/${encodeURIComponent(job.id)}/retry`, { method: "POST" })
      .then((next) => {
        if (version !== operationVersion.current) return;
        setTask({ kind: "build", id: next.id, title: `重新构建 ${job.mcpId}` });
        setTaskSeq((seq) => seq + 1);
        void loadRuntime();
      })
      .catch((reason) => { if (version === operationVersion.current) setError(fail(reason)); })
      .finally(() => { if (version === operationVersion.current) setBusy(false); });
  };

  /** Retry a failed deployment from where it stopped (container kept if it runs the same image). */
  const retryDeployment = (item: Deployment) => {
    startDeployment(item.id, `重试部署 ${item.id}`, `/api/deployments/${encodeURIComponent(item.id)}/retry`);
  };

  return <PageBody className="overflow-hidden max-lg:overflow-visible">
    {(error || runtimeError) && <InlineNotice className="mb-4" tone="danger">{error || runtimeError}</InlineNotice>}
    {!selected ? <><PageIntro className="mb-4" title="仓库列表" description="从 Git 仓库同步 MCP 源码，检查版本、构建和部署状态。" /><EmptyState icon={BookOpen} title="还没有可访问的仓库" text={isAdmin ? repositoriesManaged ? "仓库由配置文件管理。配置并重启 Manager 后，在这里同步仓库。" : "先在平台设置中注册 Git 仓库，之后这里会列出扫描到的 MCP。" : "请让平台管理员为当前账号分配仓库中的 MCP。"} action={<>{isAdmin && <button className="primary-button" onClick={onOpenSettings}>{repositoriesManaged ? "查看仓库配置" : "注册仓库"}</button>}<button className="secondary-button" onClick={() => setSpecOpen(true)}><BookOpen size={15} />查看接入规范</button></>} /></> : <>
      <PageIntro
        className="border-b border-border-subtle pb-4"
        eyebrow={<>{selected.spec.auth === "ssh-key" ? "SSH Key" : "HTTPS Token"} · {selected.spec.ref}</>}
        title={selected.spec.displayName ?? selected.spec.id}
        description={<p className="mono truncate">{[selected.spec.url, selected.spec.username && `@${selected.spec.username}`].filter(Boolean).join("")}</p>}
        actions={isAdmin ? <button className="secondary-button" onClick={() => void sync(selected.spec.id)} disabled={busy || !selected.spec.enabled}><RefreshCw aria-hidden="true" className={syncing ? "animate-spin" : undefined} size={15} />{syncing ? "检查中…" : "检查更新"}</button> : undefined}
      />

      <section className="mt-4" aria-label="仓库版本概览">
        <MetricStrip label="仓库版本数据" items={[
          { label: "源码版本", value: currentCommit ? currentCommit.slice(0, 12) : selected.checkout?.error ? "检查失败" : "尚未检查", title: currentCommit, valueClassName: "font-mono text-base text-ink" },
          { label: "服务", value: repoMcps.length },
          { label: "当前源码已构建", value: currentBuildMcpIds.size },
          { label: "当前版本运行中", value: currentDeploymentMcpIds.size },
        ]} />
        <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
          {outdatedDeploymentMcpIds.size > 0 && <span className="text-warning">{outdatedDeploymentMcpIds.size} 个待更新</span>}
          {unknownDeploymentMcpIds.size > 0 && <span className="text-warning">{unknownDeploymentMcpIds.size} 个版本来源未知</span>}
          <span className="sm:ml-auto">{selected.checkout?.syncedAt ? `同步于 ${new Date(selected.checkout.syncedAt).toLocaleString()}` : `跟踪 ${selected.spec.ref}`}</span>
        </div>
      </section>
      <p className="mt-2 text-xs text-muted">概览基于最近 {BUILD_PAGE_SIZE} 条构建和 {DEPLOYMENT_PAGE_SIZE} 条部署记录；未出现在这些记录中的服务状态待确认。历史可在下方分页查看。</p>
      {syncNotice && <InlineNotice className="mt-3" tone={syncNotice.tone} onDismiss={dismissSyncNotice} autoDismissMs={syncNotice.tone === "success" ? 4_000 : undefined}>{syncNotice.text}</InlineNotice>}

      <PageTabGroup>
        <PageTabBar className="!my-4" label="仓库内容">
          <Tab className={primaryTabClass}><Boxes size={15} />服务<span className={primaryTabCountClass}>{repoMcps.length}</span></Tab>
          <Tab className={primaryTabClass}><Hammer size={15} />构建<span className={primaryTabCountClass}>{repoBuilds.length}{!buildsComplete ? "+" : ""}</span></Tab>
          <Tab className={primaryTabClass}><Rocket size={15} />部署<span className={primaryTabCountClass}>{repoDeployments.length}{!deploymentsComplete ? "+" : ""}</span></Tab>
          <Tab className={primaryTabClass}><Settings2 size={15} />仓库设置</Tab>
        </PageTabBar>

        <PageTabPanels>
          <PageTabPanel><McpWorkspace repoMcps={repoMcps} builds={repoBuilds} deployments={repoDeployments} selectedMcpId={selectedMcp?.id} onSelect={(mcp) => void openPublish(mcp)} loadingMcpId={publishLoading ? selectedMcpId : undefined} checkoutError={selected.checkout?.error} issues={selected.checkout?.issues ?? []} buildsComplete={buildsComplete} deploymentsComplete={deploymentsComplete} canManage={isAdmin} /></PageTabPanel>
          <PageTabPanel>
            <section><SectionHeading className="mb-3" eyebrow="镜像构建" title="构建记录" aside={<span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">本页 {visibleBuilds.length}</span>} /><BuildsPanel jobs={visibleBuilds} busy={busy} onDeploy={deployBuild} onRetry={retryBuild} readLog={readBuildLog} canManage={isAdmin} /><HistoryPagination label="构建历史" page={buildPage} count={visibleBuilds.length} pageSize={BUILD_PAGE_SIZE} busy={runtimeBusy} onPage={setBuildPage} /></section>
          </PageTabPanel>
          <PageTabPanel><DeploymentsPanel deployments={visibleDeployments} builds={repoBuilds} mcps={repoMcps} busy={busy} act={act} onRetry={retryDeployment} canManage={isAdmin} /><HistoryPagination label="部署历史" page={deploymentPage} count={visibleDeployments.length} pageSize={DEPLOYMENT_PAGE_SIZE} busy={runtimeBusy} onPage={setDeploymentPage} /></PageTabPanel>
          <PageTabPanel>
            <section className="rounded-card border border-border bg-surface shadow-card">
              <div className="border-b border-border-subtle px-6 py-5 max-sm:px-4"><span className="section-kicker">仓库设置</span><h2 className="mt-1 text-lg font-semibold text-ink">仓库连接与同步</h2></div>
              <dl className="grid grid-cols-[140px_minmax(0,1fr)] gap-x-5 gap-y-4 px-6 py-5 text-[13px] max-sm:grid-cols-1 max-sm:gap-y-1 max-sm:px-4 [&_dt]:text-muted [&_dd]:min-w-0 [&_dd]:break-all [&_dd]:text-ink"><dt>仓库 ID</dt><dd className="font-mono">{selected.spec.id}</dd><dt>Git URL</dt><dd className="font-mono">{selected.spec.url}</dd><dt>跟踪分支</dt><dd className="font-mono">{selected.spec.ref}</dd><dt>认证方式</dt><dd>{selected.spec.auth}</dd><dt>自动同步</dt><dd>{selected.spec.enabled ? "已启用" : "已停用"}</dd></dl>
              <div className="flex flex-wrap justify-end gap-2 border-t border-border-subtle px-6 py-4 max-sm:px-4"><button className="secondary-button" onClick={() => setSpecOpen(true)}><BookOpen size={15} />查看接入规范</button>{isAdmin && <button className="primary-button" onClick={onOpenSettings}><Settings2 size={15} />{repositoriesManaged ? "查看仓库配置" : "管理仓库"}</button>}</div>
            </section>
          </PageTabPanel>
        </PageTabPanels>
      </PageTabGroup>
    </>}

    {specOpen && <RepositorySpecDialog onClose={() => setSpecOpen(false)} />}
    {publishOpen && publishMcp && <McpPublishDialog mcp={publishMcp} pipIndexPreset={pipIndexPreset} setPipIndexPreset={setPipIndexPreset} mcpIdDraft={mcpIdDraft} setMcpIdDraft={setMcpIdDraft} deployTag={deployTag} setDeployTag={setDeployTag} deployCpus={deployCpus} setDeployCpus={setDeployCpus} deployMemory={deployMemory} setDeployMemory={setDeployMemory} deployVolumeSizes={deployVolumeSizes} setDeployVolumeSizes={setDeployVolumeSizes} invalidVolumeSizeNames={invalidVolumeSizes(deployVolumeSizes)} envOverrides={deployEnvOverrides} setEnvOverrides={setDeployEnvOverrides} build={buildMcp} deploy={deployMcp} oneClick={pipelineMcp} busy={busy} syncedAt={selected?.checkout?.syncedAt} onClose={() => setPublishOpen(false)} />}
    {task && <TaskDialog key={`${task.kind}:${task.kind === "deploy" ? task.operation.id : task.id}:${taskSeq}`} api={api} task={task} onClose={() => { setTask(undefined); void loadRuntime(); }} onRetry={retryTask} />}
  </PageBody>;
}
