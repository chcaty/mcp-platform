import { deploymentActions } from "./actions";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Check, Copy, RefreshCw, Rocket, ScrollText } from "lucide-react";
import { apiErrorMessage, useApi } from "../../api";
import type { BuildJob, CatalogMcp, Deployment } from "../../model";
import { cx } from "../../components/common";
import { LogDialog } from "../../components/log-dialog";
import { EmptyState } from "../../components/empty-state";
import { SectionHeading } from "../../components/section-heading";
import { createSelectionRequests } from "../../lib/selection-requests";
import { appendLogWindow, LOG_WINDOW_NOTICE } from "./log-tailing";
import { STATE_LABELS, statusPillClass } from "./repository-status";
import { sourceRevisionState } from "./source-revision";
import { buildImageRefs } from "./build-image-refs";

const RUNNING_DEPLOYMENT_STATES: ReadonlySet<string> = new Set(["starting", "healthy", "unhealthy"]);

/** 一条部署记录：状态/标题/时间在表头对齐，正文独立成块，失败信息不会挤乱排版。 */
function DeploymentRecordCard({ item, sourceBuild, currentMcp, busy, act, onRetry, onOpenLog, canManage }: {
  item: Deployment;
  sourceBuild?: BuildJob;
  currentMcp?: CatalogMcp;
  busy: boolean;
  act: (action: "rollback" | "remove", id: string) => void;
  onRetry?: (item: Deployment) => void;
  onOpenLog: (item: Deployment) => void;
  canManage: boolean;
}) {
  const actions = deploymentActions(item);
  const resources = item.runtime?.docker?.resources;
  const sourceState = sourceRevisionState(currentMcp, sourceBuild);
  return <section className="min-w-0 overflow-hidden rounded-card border border-border bg-surface shadow-card" data-state={item.state}>
    <header className="flex items-start justify-between gap-4 px-5 py-4 max-sm:flex-col max-sm:gap-2 max-sm:px-4">
      <div className="flex min-w-0 items-start gap-3">
        <span className={cx(statusPillClass(item.state), "mt-0.5 flex-none")}>{STATE_LABELS[item.state] ?? item.state}</span>
        <div className="flex min-w-0 flex-col gap-1 [&>h2]:truncate [&>h2]:text-sm [&>h2]:font-semibold [&>p]:m-0 [&>p]:text-xs [&>p]:text-copy">
          <h2 title={item.id}>{item.id}</h2>
          <p className="truncate font-mono" title={item.image}>{item.mcpId !== item.id ? `源码 ${item.mcpId} · ` : ""}{item.image}</p>
          <p className="flex flex-wrap items-center gap-2"><span className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${sourceState === "current" ? "bg-success-soft text-success" : sourceState === "outdated" ? "bg-warning-soft text-warning" : "bg-surface-muted text-muted"}`}>{sourceState === "current" ? "当前源码版本" : sourceState === "outdated" ? "源码有更新" : "版本来源未知"}</span>{sourceBuild?.commit && <span className="font-mono">commit {sourceBuild.commit.slice(0, 12)}</span>}</p>
        </div>
      </div>
      <time dateTime={item.updatedAt} className="flex-none whitespace-nowrap text-xs leading-[18px] text-muted">更新于 {item.updatedAt ? new Date(item.updatedAt).toLocaleString() : "—"}</time>
    </header>
    <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border-subtle bg-surface-subtle px-5 py-3 max-sm:px-4">
      <div className="flex min-w-0 flex-1 flex-wrap gap-x-4 gap-y-1 text-xs text-copy">
        {item.internalUrl && <span className="break-all font-mono">{item.internalUrl}</span>}
        {item.containerId && <span className="font-mono">容器 {item.containerId.slice(0, 12)}</span>}
        {item.deployedAt && <span>部署于 {new Date(item.deployedAt).toLocaleString()}</span>}
        {resources && <span className="font-mono">CPU {resources.cpus ?? "—"} · 内存 {resources.memory ?? "—"}</span>}
      </div>
      <div className="repo-actions ml-auto flex-wrap justify-end">
        {item.state !== "stopped" && <button className="secondary-button compact" onClick={() => onOpenLog(item)} title="查看该实例的运行时输出"><ScrollText size={15} />运行日志</button>}
        {canManage && actions.retry.allowed && onRetry && <button className="secondary-button compact" onClick={() => onRetry(item)} disabled={busy} title="从失败处重试：同镜像容器已在运行则保留并只续等健康检查，不重新拉取/重建"><RefreshCw size={15} />重试</button>}
        {canManage && actions.rollback.allowed && <button className="secondary-button compact" onClick={() => void act("rollback", item.id)} disabled={busy} title={`回滚到上一镜像 ${item.previousImage}`}>回滚</button>}
        {canManage && actions.remove.allowed && <button className="secondary-button compact danger" onClick={() => void act("remove", item.id)} disabled={busy}>移除</button>}
      </div>
    </div>
    {item.previousImage && <div className="border-t border-border-subtle px-5 py-2 text-xs text-muted max-sm:px-4">上一镜像 <span className="break-all font-mono">{item.previousImage}</span></div>}
    {item.verification && <div className="border-t border-border-subtle px-5 py-3 text-xs max-sm:px-4">
      <strong className={item.verification.status === "passed" ? "text-success" : "text-danger"}>上线验证{item.verification.status === "passed" ? "通过" : "失败"}</strong>
      <span className="ml-2 text-muted">{new Date(item.verification.checkedAt).toLocaleString()}</span>
      <ul className="mt-2 space-y-2 text-copy">{item.verification.endpoints.map((endpoint) => <li className="flex flex-wrap items-baseline gap-x-2 gap-y-1 break-all" key={endpoint.serverId}>
        <span className={endpoint.status === "passed" ? "text-success" : "text-danger"}>{endpoint.status === "passed" ? "已连接" : "未连接"}</span>
        <span className="ml-2 font-mono">{endpoint.serverId}</span>
        {endpoint.status === "passed" ? <span className="ml-2">工具 {endpoint.tools} · 资源 {endpoint.resources} · 提示词 {endpoint.prompts}</span>
          : endpoint.error ? <span className="ml-2 break-all">{endpoint.error}</span> : null}
      </li>)}</ul>
    </div>}
    {item.error ? <div className="border-t border-danger-border bg-danger-soft px-5 py-3 max-sm:px-4 [&>strong]:mb-1 [&>strong]:block [&>strong]:text-xs [&>strong]:font-medium [&>strong]:text-danger [&>pre]:m-0 [&>pre]:max-h-40 [&>pre]:overflow-auto [&>pre]:whitespace-pre-wrap [&>pre]:break-all [&>pre]:font-mono [&>pre]:text-xs [&>pre]:leading-5 [&>pre]:text-danger"><strong>失败原因</strong><pre>{item.error}</pre></div>
      : item.state === "stopped" ? <div className="border-t border-border-subtle px-5 py-3 text-xs text-muted max-sm:px-4">实例已移除；该条保留为部署日志。</div> : null}
  </section>;
}

/** 部署页签：只保留运行实例与部署历史（失败/已停止记录），含重试、回滚与移除。 */
export function DeploymentsPanel({ deployments, builds, mcps, busy, act, onRetry, canManage = true }: {
  deployments: Deployment[];
  builds: BuildJob[];
  mcps: CatalogMcp[];
  busy: boolean;
  act: (action: "rollback" | "remove", id: string) => void;
  onRetry?: (item: Deployment) => void;
  canManage?: boolean;
}) {
  const api = useApi();
  const [logDeploymentId, setLogDeploymentId] = useState<string>();
  const [logLines, setLogLines] = useState<string[]>([]);
  const [logBusy, setLogBusy] = useState(false);
  const [logMissing, setLogMissing] = useState(false);
  const [logError, setLogError] = useState<string>();
  const [lineLimit, setLineLimit] = useState(500);
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [copied, setCopied] = useState(false);
  const requests = useRef(createSelectionRequests());
  const activeRequest = useRef<{ key: string; controller: AbortController; promise: Promise<void> } | undefined>(undefined);
  const selectionKey = `${logDeploymentId ?? ""}:${lineLimit}`;
  requests.current.select(selectionKey);
  const currentSelection = useRef(selectionKey);
  currentSelection.current = selectionKey;
  const running = deployments.filter((item) => RUNNING_DEPLOYMENT_STATES.has(item.state));
  const history = deployments.filter((item) => !RUNNING_DEPLOYMENT_STATES.has(item.state));
  const buildByImage = new Map(builds.filter((job) => job.phase === "done")
    .flatMap((job) => buildImageRefs(job).map((image) => [image, job] as const)));
  const mcpById = new Map(mcps.map((mcp) => [mcp.id, mcp]));
  const logDeployment = useMemo(() => deployments.find((item) => item.id === logDeploymentId), [deployments, logDeploymentId]);

  const loadRuntimeLog = useCallback((): Promise<void> => {
    if (!logDeploymentId) return Promise.resolve();
    if (activeRequest.current?.key === selectionKey) return activeRequest.current.promise;
    activeRequest.current?.controller.abort();
    const controller = new AbortController();
    const isCurrent = requests.current.begin();
    setLogBusy(true);
    setLogError(undefined);
    const promise = (async () => {
      try {
        const result = await api<{ lines: string[]; missing?: boolean }>(`/api/deployments/${encodeURIComponent(logDeploymentId)}/container-log?lines=${lineLimit}`, { signal: controller.signal });
        if (!isCurrent()) return;
        setLogLines(appendLogWindow([], result.lines ?? []));
        setLogMissing(Boolean(result.missing));
      } catch (reason) {
        if (isCurrent()) setLogError(apiErrorMessage(reason));
      } finally {
        if (isCurrent()) setLogBusy(false);
        if (activeRequest.current?.controller === controller) activeRequest.current = undefined;
      }
    })();
    activeRequest.current = { key: selectionKey, controller, promise };
    return promise;
  }, [api, lineLimit, logDeploymentId, selectionKey]);

  useEffect(() => {
    if (!logDeploymentId) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      await loadRuntimeLog();
      if (!cancelled && autoRefresh && logDeployment?.state !== "stopped") timer = setTimeout(() => void tick(), 3_000);
    };
    void tick();
    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
      requests.current.invalidate();
      activeRequest.current?.controller.abort();
      activeRequest.current = undefined;
    };
  }, [autoRefresh, loadRuntimeLog, logDeployment?.state, logDeploymentId]);

  const openRuntimeLog = (item: Deployment) => {
    setLogDeploymentId(item.id);
    setLogLines([]);
    setLogMissing(false);
    setLogError(undefined);
    setCopied(false);
  };

  const closeRuntimeLog = () => {
    requests.current.invalidate();
    activeRequest.current?.controller.abort();
    setLogDeploymentId(undefined);
    setCopied(false);
  };

  const copyRuntimeLog = async () => {
    if (!logLines.length) return;
    try {
      await navigator.clipboard.writeText(logLines.join("\n"));
      if (currentSelection.current !== selectionKey) return;
      setCopied(true);
      window.setTimeout(() => { if (currentSelection.current === selectionKey) setCopied(false); }, 1_500);
    } catch (reason) {
      if (currentSelection.current === selectionKey) setLogError(reason instanceof Error ? reason.message : "复制失败，请手动选择日志内容。");
    }
  };

  if (deployments.length === 0) {
    return <EmptyState icon={Rocket} title="还没有部署记录" text="先在“服务”页选择 MCP 完成构建，或者在“构建”页部署已有镜像。" />;
  }

  return <div className="flex flex-col gap-4">
    <section className="flex flex-col gap-3">
      <SectionHeading title="运行中的部署" aside={<span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">{running.length}</span>} />
      {running.length === 0 ? <p className="text-xs text-muted">暂无运行中的部署。</p> : running.map((item) => <DeploymentRecordCard key={item.id} item={item} sourceBuild={buildByImage.get(item.image)} currentMcp={mcpById.get(item.mcpId)} busy={busy} act={act} onRetry={onRetry} onOpenLog={openRuntimeLog} canManage={canManage} />)}
    </section>

    <section className="flex flex-col gap-3">
      <SectionHeading title="失败与已停止" aside={<span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">{history.length}</span>} />
      {history.length === 0 ? <p className="text-xs text-muted">暂无失败或已停止的部署记录。</p> : history.map((item) => <DeploymentRecordCard key={item.id} item={item} sourceBuild={buildByImage.get(item.image)} currentMcp={mcpById.get(item.mcpId)} busy={busy} act={act} onRetry={onRetry} onOpenLog={openRuntimeLog} canManage={canManage} />)}
    </section>

    <LogDialog
      open={Boolean(logDeploymentId)}
      onClose={closeRuntimeLog}
      kicker="运行时日志"
      title={logDeployment?.id ?? logDeploymentId ?? ""}
      subtitle={logDeployment ? [logDeployment.containerId, logDeployment.image].filter(Boolean).join(" · ") : undefined}
      status={logDeployment && <span className={statusPillClass(logDeployment.state)}>{STATE_LABELS[logDeployment.state] ?? logDeployment.state}</span>}
      lines={logLines}
      busy={logBusy}
      placeholder={logError
        ? `读取失败：${logError}`
        : logMissing
          ? "容器实例不存在或已被移除。"
          : "暂无运行日志输出。"}
      footer={logError ? `读取失败：${logError}` : `${autoRefresh ? "每次读取完成 3 秒后刷新" : "自动刷新已暂停"} · ${LOG_WINDOW_NOTICE}`}
      controls={<>
        <select className="h-9 rounded-control border border-border bg-surface px-2 text-xs text-ink" aria-label="日志行数" value={lineLimit} onChange={(event) => setLineLimit(Number(event.target.value))}><option value={100}>最近 100 行</option><option value={500}>最近 500 行</option><option value={1000}>最近 1000 行</option></select>
        <label className="inline-flex min-h-8 cursor-pointer items-center gap-1.5 whitespace-nowrap text-xs text-copy"><input type="checkbox" checked={autoRefresh} onChange={(event) => setAutoRefresh(event.target.checked)} />自动刷新</label>
        <button className="secondary-button compact" onClick={() => void loadRuntimeLog()} disabled={logBusy}><RefreshCw className={logBusy ? "animate-spin" : ""} size={14} />刷新</button>
        <button className="secondary-button compact" onClick={() => void copyRuntimeLog()} disabled={!logLines.length}>{copied ? <Check size={14} /> : <Copy size={14} />}{copied ? "已复制" : "复制"}</button>
      </>}
    />
  </div>;
}
