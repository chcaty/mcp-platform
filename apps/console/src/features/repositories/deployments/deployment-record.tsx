import { RefreshCw, ScrollText } from "lucide-react";
import type { Deployment, RepositoryServiceRuntime } from "../../../model";
import { Button } from "../../../components/button";
import { InlineNotice } from "../../../components/inline-notice";
import { StatePill } from "../../../components/state-pill";
import { STATE_LABELS, statusTone } from "../repository-status";

/** 一条部署记录：状态/标题/时间在表头对齐，正文独立成块，失败信息不会挤乱排版。 */
export function DeploymentRecordCard({ item, service, busy, act, onRetry, onOpenLog, canManage }: {
  item: Deployment;
  service?: RepositoryServiceRuntime;
  busy: boolean;
  act: (action: "rollback" | "remove", id: string) => void;
  onRetry?: (item: Deployment) => void;
  onOpenLog: (item: Deployment) => void;
  canManage: boolean;
}) {
  const resources = item.runtime?.docker?.resources;
  const selected = service?.deployment;
  // The verdict belongs to a deployment revision. Instances can use the same
  // image with different runtime manifests and source commits.
  const selectedRevision = selected?.repoId === item.repoId && selected.mcpId === item.mcpId &&
    selected.id === item.id && selected.image === item.image && selected.digest === item.digest &&
    selected.manifestCommit === item.manifestCommit && selected.deployedAt === item.deployedAt &&
    selected.updatedAt === item.updatedAt;
  const sourceState = selectedRevision ? service?.deploymentSourceState : undefined;
  const buildCommit = selectedRevision ? service?.deployedBuild?.commit : undefined;
  return <section className="min-w-0 overflow-hidden rounded-card border border-border bg-surface shadow-card" data-state={item.state}>
    <header className="flex items-start justify-between gap-4 px-5 py-4 max-sm:flex-col max-sm:gap-2 max-sm:px-4">
      <div className="flex min-w-0 items-start gap-3">
        <StatePill tone={statusTone(item.state)} className="mt-0.5 self-start flex-none px-2 text-xs">{STATE_LABELS[item.state] ?? item.state}</StatePill>
        <div className="flex min-w-0 flex-col gap-1 [&>h2]:truncate [&>h2]:text-sm [&>h2]:font-semibold [&>p]:m-0 [&>p]:text-xs [&>p]:text-copy">
          <h2 title={item.id}>{item.id}</h2>
          <p className="truncate font-mono" title={item.image}>{item.mcpId !== item.id ? `源码 ${item.mcpId} · ` : ""}{item.image}</p>
          <p className="flex flex-wrap items-center gap-2"><StatePill tone={sourceState === "current" ? "success" : sourceState === "outdated" ? "warning" : "neutral"} className="px-2 py-0.5 text-[11px]">{sourceState === "current" ? "当前源码版本" : sourceState === "outdated" ? "源码有更新" : "版本来源未知"}</StatePill>{buildCommit ? <span className="font-mono">commit {buildCommit.slice(0, 12)}</span> : item.manifestCommit && <span className="font-mono">配置 commit {item.manifestCommit.slice(0, 12)}</span>}</p>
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
        {item.state !== "stopped" && <Button size="sm" onClick={() => onOpenLog(item)} title="查看该实例的运行时输出"><ScrollText size={15} />运行日志</Button>}
        {canManage && item.actions?.retry?.allowed && onRetry && <Button size="sm" onClick={() => onRetry(item)} disabled={busy} title="从失败处重试：同镜像容器已在运行则保留并只续等健康检查，不重新拉取/重建"><RefreshCw size={15} />重试</Button>}
        {canManage && item.actions?.rollback?.allowed && <Button size="sm" onClick={() => void act("rollback", item.id)} disabled={busy} title={`回滚到上一镜像 ${item.previousImage}`}>回滚</Button>}
        {canManage && item.actions?.remove?.allowed && <Button size="sm" tone="danger" onClick={() => void act("remove", item.id)} disabled={busy}>移除</Button>}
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
    {item.error ? <InlineNotice tone="danger" className="rounded-none border-x-0 border-b-0"><strong className="mb-1 block text-xs font-medium">失败原因</strong><pre className="m-0 max-h-40 overflow-auto whitespace-pre-wrap break-all font-mono text-xs leading-5">{item.error}</pre></InlineNotice>
      : item.state === "stopped" ? <div className="border-t border-border-subtle px-5 py-3 text-xs text-muted max-sm:px-4">实例已移除；该条保留为部署日志。</div> : null}
  </section>;
}
