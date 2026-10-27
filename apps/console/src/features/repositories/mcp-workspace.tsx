import { Gamepad2, Rocket } from "lucide-react";
import type { BuildJob, CatalogMcp, Deployment, RepositoryServiceRuntime } from "../../model";
import { cx } from "../../components/common";
import { EmptyState } from "../../components/empty-state";
import { SectionHeading } from "../../components/section-heading";
import { StatePill } from "./state-pill";
import { sourceRevisionState } from "./source-revision";

const ACTIVE_DEPLOYMENT_STATES = new Set(["starting", "healthy", "unhealthy"]);

function serviceState(mcp: CatalogMcp, builds: BuildJob[], deployments: Deployment[]) {
  const build = builds.find((item) => item.mcpId === mcp.id);
  const deployment = deployments.find((item) => item.mcpId === mcp.id && ACTIVE_DEPLOYMENT_STATES.has(item.state));
  return { build, deployment, sourceState: sourceRevisionState(mcp, build) };
}

/**
 * Repository service roster without a second navigation sidebar. Publishing
 * is an explicit card action so reading/selecting a row never unexpectedly
 * opens a modal.
 */
export function McpWorkspace({ repoMcps, builds, deployments, runtime, selectedMcpId, onSelect, checkoutError, issues, loadingMcpId, buildsComplete = true, deploymentsComplete = true, canManage = true }: {
  repoMcps: CatalogMcp[];
  builds: BuildJob[];
  deployments: Deployment[];
  runtime?: RepositoryServiceRuntime[];
  selectedMcpId?: string;
  loadingMcpId?: string;
  buildsComplete?: boolean;
  deploymentsComplete?: boolean;
  canManage?: boolean;
  onSelect: (mcp: CatalogMcp) => void;
  checkoutError?: string;
  issues: Array<{ subdir: string; message: string }>;
}) {
  const selected = repoMcps.find((mcp) => mcp.id === selectedMcpId);
  const serviceById = new Map(runtime?.map((service) => [service.mcpId, service]));

  if (checkoutError) return <EmptyState title="同步失败" text={checkoutError} />;
  if (!repoMcps.length) return <EmptyState title="还没有扫描到 MCP" text={canManage ? "点击顶部“检查更新”拉取仓库并扫描子目录。" : "请联系平台管理员检查仓库同步与 mcp.yaml。"} />;

  return <div className="flex min-h-0 flex-col gap-4">
    <section className="rounded-card border border-border bg-surface shadow-card">
      <header className="flex items-center justify-between gap-3 border-b border-border-subtle px-5 py-4 max-sm:px-4">
        <SectionHeading eyebrow="仓库服务" title="仓库中的 MCP" />
        <span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">{repoMcps.length}</span>
      </header>
      <div className="grid grid-cols-2 gap-3 p-4 max-[860px]:grid-cols-1">
        {repoMcps.map((mcp) => {
          const service = serviceById.get(mcp.id);
          const state = service ? { build: service.latestBuild, deployment: service.deployment, sourceState: service.buildSourceState } : serviceState(mcp, builds, deployments);
          const building = Boolean(state.build && ["queued", "cloning", "building", "pushing", "canceling"].includes(state.build.phase));
          const buildTone = !mcp.dockerfilePresent || state.build?.phase === "failed" ? "danger" : state.build?.phase === "canceled" ? "neutral" : state.sourceState === "current" ? "success" : building || state.sourceState === "outdated" ? "warning" : "neutral";
          const buildProgressLabel = state.build?.phase === "canceling" ? "正在取消构建" : state.build?.phase === "canceled" ? "构建已取消" : building ? "正在构建" : undefined;
          const buildLabel = !mcp.dockerfilePresent ? "缺少 Dockerfile" : state.build?.phase === "failed" ? "构建失败" : buildProgressLabel ?? (state.sourceState === "current" ? "当前源码已构建" : state.sourceState === "outdated" ? "源码有更新" : state.build?.phase === "done" ? "版本待确认" : buildsComplete ? "等待构建" : "构建状态待确认");
          const deployTone = state.deployment?.state === "healthy" ? "success" : state.deployment?.state === "error" ? "danger" : state.deployment && state.deployment.state !== "stopped" ? "warning" : "neutral";
          const deployLabel = state.deployment?.state === "healthy" ? "运行中" : state.deployment?.state === "starting" ? "部署中" : state.deployment?.state === "unhealthy" ? "运行异常" : state.deployment?.state === "error" ? "部署失败" : deploymentsComplete ? "未部署" : "部署状态待确认";
          return <article key={mcp.id} className={cx("flex min-w-0 items-start gap-3 rounded-ui border bg-surface px-4 py-3 text-left transition-colors hover:border-border-strong [content-visibility:auto] [contain-intrinsic-size:auto_92px]", selected?.id === mcp.id ? "border-accent/50 bg-accent-soft shadow-sm" : "border-border-subtle")}>
            <span className={cx("mt-0.5 grid size-9 flex-none place-items-center rounded-ui", selected?.id === mcp.id ? "bg-surface-strong text-ink" : "bg-surface-muted text-copy")}><Gamepad2 size={17} /></span>
            <span className="min-w-0 flex-1"><span className="block truncate text-[13px] font-semibold text-ink">{mcp.displayName}</span><span className="mt-0.5 block truncate font-mono text-xs text-muted">{mcp.id} · {mcp.subdir || "仓库根目录"}</span><span className="mt-2 flex flex-wrap gap-1.5"><StatePill tone={buildTone}>{buildLabel}</StatePill><StatePill tone={deployTone}>{deployLabel}</StatePill>{mcp.endpoints?.length ? <StatePill tone="neutral">{mcp.endpoints.length} 个端点</StatePill> : null}</span></span>
            {canManage && <button className="secondary-button compact flex-none" onClick={() => onSelect(mcp)} disabled={loadingMcpId === mcp.id}><Rocket size={14} />{loadingMcpId === mcp.id ? "读取配置…" : "发布"}</button>}
          </article>;
        })}
      </div>
    </section>

    {issues.length > 0 && <section className="rounded-card border border-warning-border bg-warning-soft px-5 py-4"><strong className="text-[13px] font-semibold text-warning">发现 {issues.length} 个仓库配置问题</strong><div className="mt-2 space-y-1">{issues.slice(0, 6).map((issue, index) => <div key={index} className="font-mono text-xs text-warning">{issue.subdir}: {issue.message}</div>)}</div>{issues.length > 6 && <p className="mt-2 text-xs text-warning">另有 {issues.length - 6} 个问题未显示。</p>}</section>}
  </div>;
}
