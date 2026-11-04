import { Rocket } from "lucide-react";
import { useApi } from "../../../api";
import type { BuildJob, CatalogMcp, Deployment } from "../../../model";
import { StatePill } from "../../../components/state-pill";
import { LogDialog } from "../../../components/log-dialog";
import { EmptyState } from "../../../components/empty-state";
import { SectionHeading } from "../../../components/section-heading";
import { RuntimeLogControls } from "../../../components/runtime-log-controls";
import { LOG_WINDOW_NOTICE } from "../log-tailing";
import { STATE_LABELS, statusTone } from "../repository-status";
import { indexBuildImages } from "../build-image-refs";
import { DeploymentRecordCard } from "./deployment-record";
import { useDeploymentLog } from "./use-deployment-log";

const RUNNING_DEPLOYMENT_STATES: ReadonlySet<string> = new Set(["starting", "healthy", "unhealthy"]);

/** Deployment history composes record actions and the selected instance's logs. */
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
  const { logDeploymentId, logDeployment, logLines, logBusy, logMissing, logError, lineLimit, setLineLimit,
    autoRefresh, setAutoRefresh, copied, loadRuntimeLog, openRuntimeLog, closeRuntimeLog, copyRuntimeLog } = useDeploymentLog(api, deployments);
  const running = deployments.filter((item) => RUNNING_DEPLOYMENT_STATES.has(item.state));
  const history = deployments.filter((item) => !RUNNING_DEPLOYMENT_STATES.has(item.state));
  const buildByImage = indexBuildImages(builds);
  const mcpById = new Map(mcps.map((mcp) => [mcp.id, mcp]));

  if (deployments.length === 0) {
    return <EmptyState icon={Rocket} title="还没有部署记录" text="先在“服务”页选择 MCP 完成构建，或者在“构建”页部署已有镜像。" />;
  }

  return <div className="flex flex-col gap-4">
    <section className="flex flex-col gap-3">
      <SectionHeading title="运行中的部署" aside={<span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">{running.length}</span>} />
      {running.length === 0 ? <p className="text-xs text-muted">暂无运行中的部署。</p> : running.map((item) => <DeploymentRecordCard key={item.id} item={item} sourceBuild={buildByImage.get(item.mcpId)?.get(item.image)} currentMcp={mcpById.get(item.mcpId)} busy={busy} act={act} onRetry={onRetry} onOpenLog={openRuntimeLog} canManage={canManage} />)}
    </section>

    <section className="flex flex-col gap-3">
      <SectionHeading title="失败与已停止" aside={<span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">{history.length}</span>} />
      {history.length === 0 ? <p className="text-xs text-muted">暂无失败或已停止的部署记录。</p> : history.map((item) => <DeploymentRecordCard key={item.id} item={item} sourceBuild={buildByImage.get(item.mcpId)?.get(item.image)} currentMcp={mcpById.get(item.mcpId)} busy={busy} act={act} onRetry={onRetry} onOpenLog={openRuntimeLog} canManage={canManage} />)}
    </section>

    <LogDialog
      open={Boolean(logDeploymentId)}
      onClose={closeRuntimeLog}
      kicker="运行时日志"
      title={logDeployment?.id ?? logDeploymentId ?? ""}
      subtitle={logDeployment ? [logDeployment.containerId, logDeployment.image].filter(Boolean).join(" · ") : undefined}
      status={logDeployment && <StatePill tone={statusTone(logDeployment.state)} className="self-start px-2 text-xs">{STATE_LABELS[logDeployment.state] ?? logDeployment.state}</StatePill>}
      lines={logLines}
      busy={logBusy}
      placeholder={logError
        ? `读取失败：${logError}`
        : logMissing
          ? "容器实例不存在或已被移除。"
          : "暂无运行日志输出。"}
      footer={logError ? `读取失败：${logError}` : `${autoRefresh ? "每次读取完成 3 秒后刷新" : "自动刷新已暂停"} · ${LOG_WINDOW_NOTICE}`}
      controls={<RuntimeLogControls lineLimit={lineLimit} onLineLimitChange={setLineLimit} autoRefresh={autoRefresh} onAutoRefreshChange={setAutoRefresh} busy={logBusy} onRefresh={() => void loadRuntimeLog()} copied={copied} hasLogs={logLines.length > 0} onCopy={() => void copyRuntimeLog()} />}
    />
  </div>;
}
