import { Boxes, Rocket } from "lucide-react";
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
 * Repository service roster without a second navigation sidebar. The card body
 * selects a service (so the highlight follows the reader) and publishing stays
 * a separate card action, so selecting a row never unexpectedly opens a modal.
 */
export function McpWorkspace({ repoMcps, builds, deployments, selectedMcpId, runtime, onSelect, onPublish, checkoutError, issues, loadingMcpId, buildsComplete = true, deploymentsComplete = true, canManage = true }: {
  repoMcps: CatalogMcp[];
  builds: BuildJob[];
  deployments: Deployment[];
  selectedMcpId?: string;
  runtime?: RepositoryServiceRuntime[];
  loadingMcpId?: string;
  buildsComplete?: boolean;
  deploymentsComplete?: boolean;
  canManage?: boolean;
  onSelect: (mcp: CatalogMcp) => void;
  onPublish: (mcp: CatalogMcp) => void;
  checkoutError?: string;
  issues: Array<{ subdir: string; message: string }>;
}) {
  const selected = repoMcps.find((mcp) => mcp.id === selectedMcpId);
  const serviceById = new Map(runtime?.map((service) => [service.mcpId, service]));

  if (checkoutError) return <EmptyState title="同步失败" text={checkoutError} />;

  return <div className="flex min-h-0 flex-col gap-4">
    {!repoMcps.length ? <EmptyState title="还没有扫描到 MCP" text={canManage ? "点击顶部“检查更新”拉取仓库并扫描子目录。" : "请联系平台管理员检查仓库同步与 mcp.yaml。"} /> : <section className="flex flex-col gap-3">
      <header className="flex items-center justify-between gap-3">
        <SectionHeading title="仓库服务" />
        <span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">{repoMcps.length}</span>
      </header>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,400px),1fr))] gap-3">
        {repoMcps.map((mcp) => {
          const service = serviceById.get(mcp.id);
          const state = service ? { build: service.latestBuild, deployment: service.deployment, sourceState: service.buildSourceState } : serviceState(mcp, builds, deployments);
          const building = Boolean(state.build && ["queued", "cloning", "building", "pushing", "canceling"].includes(state.build.phase));
          const buildTone = !mcp.dockerfilePresent || state.build?.phase === "failed" ? "danger" : state.build?.phase === "canceled" ? "neutral" : state.sourceState === "current" ? "success" : building || state.sourceState === "outdated" ? "warning" : "neutral";
          const buildProgressLabel = state.build?.phase === "canceling" ? "正在取消构建" : state.build?.phase === "canceled" ? "构建已取消" : building ? "正在构建" : undefined;
          const buildLabel = !mcp.dockerfilePresent ? "缺少 Dockerfile" : state.build?.phase === "failed" ? "构建失败" : buildProgressLabel ?? (state.sourceState === "current" ? "当前源码已构建" : state.sourceState === "outdated" ? "源码有更新" : state.build?.phase === "done" ? "版本待确认" : buildsComplete ? "等待构建" : "构建状态待确认");
          const deployTone = state.deployment?.state === "healthy" ? "success" : state.deployment?.state === "error" ? "danger" : state.deployment && state.deployment.state !== "stopped" ? "warning" : "neutral";
          const deployLabel = state.deployment?.state === "healthy" ? "运行中" : state.deployment?.state === "starting" ? "部署中" : state.deployment?.state === "unhealthy" ? "运行异常" : state.deployment?.state === "error" ? "部署失败" : deploymentsComplete ? "未部署" : "部署状态待确认";
          const active = selected?.id === mcp.id;
          return <article key={mcp.id} className={cx("min-w-0 rounded-card border bg-surface text-left transition-colors", active ? "border-accent/50 bg-accent-soft shadow-sm" : "border-border")}>
            <div className="flex items-start gap-3 p-4">
              <button type="button" className="flex min-w-0 flex-1 items-start gap-3 rounded-ui text-left outline-none focus-visible:ring-2 focus-visible:ring-accent/30" onClick={() => onSelect(mcp)} aria-pressed={active} aria-label={`选择 ${mcp.displayName ?? mcp.id}`}>
                <span aria-hidden="true" className={cx("grid size-9 flex-none place-items-center rounded-ui", active ? "bg-surface-strong text-ink" : "bg-surface-muted text-copy")}><Boxes size={17} /></span>
                <span className="min-w-0 flex-1">
                  <span title={mcp.displayName} className="block truncate text-sm font-semibold text-ink">{mcp.displayName}</span>
                  <span title={`${mcp.id} · ${mcp.subdir || "仓库根目录"}`} className="mt-0.5 block truncate font-mono text-xs text-muted">{mcp.id} · {mcp.subdir || "仓库根目录"}</span>
                </span>
              </button>
              {canManage && <button type="button" className="secondary-button compact flex-none" onClick={() => onPublish(mcp)} disabled={loadingMcpId === mcp.id} aria-label={`发布 ${mcp.displayName ?? mcp.id}`}><Rocket aria-hidden="true" size={14} />{loadingMcpId === mcp.id ? "读取配置…" : "发布"}</button>}
            </div>
            <dl className="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border-subtle px-4 py-3 text-xs">
              <div className="flex items-center gap-2"><dt className="text-muted">构建</dt><dd><StatePill tone={buildTone}>{buildLabel}</StatePill></dd></div>
              <div className="flex items-center gap-2"><dt className="text-muted">部署</dt><dd><StatePill tone={deployTone}>{deployLabel}</StatePill></dd></div>
              {mcp.endpoints?.length ? <div className="flex items-center gap-1 text-muted"><dt>端点</dt><dd>{mcp.endpoints.length}</dd></div> : null}
            </dl>
          </article>;
        })}
      </div>
    </section>}

    {issues.length > 0 && <details open className="rounded-card border border-warning-border bg-warning-soft px-5 py-4"><summary className="cursor-pointer text-[13px] font-semibold text-warning">发现 {issues.length} 个仓库配置问题</summary><ul className="mt-2 max-h-60 space-y-2 overflow-auto">{issues.map((issue, index) => <li key={index} className="break-all font-mono text-xs leading-5 text-warning">{issue.subdir || "仓库根目录"}: {issue.message}</li>)}</ul></details>}
  </div>;
}
