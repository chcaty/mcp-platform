import { Boxes, Rocket } from "lucide-react";
import type { CatalogMcp, RepositoryServiceRuntime } from "../../model";
import { EmptyState } from "../../components/empty-state";
import { SectionHeading } from "../../components/section-heading";
import { StatePill } from "../../components/state-pill";
import { Button } from "../../components/button";

/**
 * Repository service roster without a second navigation sidebar. Publishing
 * is an explicit card action so reading/selecting a row never unexpectedly
 * opens a modal.
 */
export function McpWorkspace({ repoMcps, runtime, onSelect, checkoutError, issues, loadingMcpId, canManage = true }: {
  repoMcps: CatalogMcp[];
  runtime?: RepositoryServiceRuntime[];
  loadingMcpId?: string;
  canManage?: boolean;
  onSelect: (mcp: CatalogMcp) => void;
  checkoutError?: string;
  issues: Array<{ subdir: string; message: string }>;
}) {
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
          const build = service?.latestBuild;
          const deployment = service?.deployment;
          const sourceState = service?.buildSourceState;
          const building = Boolean(build && ["queued", "cloning", "building", "pushing", "canceling"].includes(build.phase));
          const buildTone = !mcp.dockerfilePresent || build?.phase === "failed" ? "danger" : build?.phase === "canceled" ? "neutral" : sourceState === "current" ? "success" : building || sourceState === "outdated" ? "warning" : "neutral";
          const buildProgressLabel = build?.phase === "canceling" ? "正在取消构建" : build?.phase === "canceled" ? "构建已取消" : building ? "正在构建" : undefined;
          const buildLabel = !mcp.dockerfilePresent ? "缺少 Dockerfile" : build?.phase === "failed" ? "构建失败" : buildProgressLabel ?? (sourceState === "current" ? "当前源码已构建" : sourceState === "outdated" ? "源码有更新" : build?.phase === "done" ? "版本待确认" : service ? "等待构建" : "构建状态待确认");
          const deployTone = deployment?.state === "healthy" ? "success" : deployment?.state === "error" ? "danger" : deployment && deployment.state !== "stopped" ? "warning" : "neutral";
          const deployLabel = deployment?.state === "healthy" ? "运行中" : deployment?.state === "starting" ? "部署中" : deployment?.state === "unhealthy" ? "运行异常" : deployment?.state === "error" ? "部署失败" : service ? "未部署" : "部署状态待确认";
          return <article key={mcp.id} className="min-w-0 rounded-card border border-border bg-surface text-left">
            <div className="flex items-start gap-3 p-4">
              <span aria-hidden="true" className="grid size-9 flex-none place-items-center rounded-ui bg-surface-muted text-copy"><Boxes size={17} /></span>
              <div className="min-w-0 flex-1">
                <h3 title={mcp.displayName} className="truncate text-sm font-semibold text-ink">{mcp.displayName}</h3>
                <p title={`${mcp.id} · ${mcp.subdir || "仓库根目录"}`} className="mt-0.5 truncate font-mono text-xs text-muted">{mcp.id} · {mcp.subdir || "仓库根目录"}</p>
              </div>
              {canManage && service && <Button size="sm" className="flex-none" onClick={() => onSelect(mcp)} disabled={loadingMcpId === mcp.id}><Rocket aria-hidden="true" size={14} />{loadingMcpId === mcp.id ? "读取中…" : "构建与部署"}</Button>}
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
