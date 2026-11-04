import { RefreshCw, Rocket, ScrollText, Square } from "lucide-react";
import type { BuildJob } from "../../../model";
import { Button } from "../../../components/button";
import { InlineNotice } from "../../../components/inline-notice";
import { StatePill } from "../../../components/state-pill";
import { buildActions } from "../actions";
import { PHASE_LABELS, statusTone } from "../repository-status";

/** A build record's status, available actions and validation details. */
export function BuildRecordCard({ job, busy, onDeploy, onRetry, onCancel, onOpenLog, canManage }: {
  job: BuildJob;
  busy: boolean;
  onDeploy: (job: BuildJob) => void;
  onRetry?: (job: BuildJob) => void;
  onCancel?: (job: BuildJob) => void;
  onOpenLog: (job: BuildJob) => void;
  canManage: boolean;
}) {
  const actions = buildActions(job);
  return <section className="min-w-0 overflow-hidden rounded-card border border-border bg-surface shadow-card">
    <header className="flex items-start justify-between gap-4 px-5 py-4 max-sm:flex-col max-sm:gap-2 max-sm:px-4">
      <div className="flex min-w-0 items-start gap-3">
        <StatePill tone={statusTone(job.phase)} className="mt-0.5 self-start flex-none px-2 text-xs">{PHASE_LABELS[job.phase] ?? job.phase}</StatePill>
        <div className="flex min-w-0 flex-col gap-1 [&>h2]:truncate [&>h2]:text-sm [&>h2]:font-semibold [&>p]:m-0 [&>p]:truncate [&>p]:text-xs [&>p]:text-copy">
          <h2 title={job.mcpId}>{job.mcpId}</h2>
          <p className="font-mono" title={`构建 ${job.id} · ${job.commit || job.ref}`}>{job.commit ? job.commit.slice(0, 12) : job.ref || "—"} · {job.id}</p>
        </div>
      </div>
      <time dateTime={job.createdAt} className="flex-none whitespace-nowrap text-xs leading-[18px] text-muted">创建于 {new Date(job.createdAt).toLocaleString()}</time>
    </header>
    <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border-subtle bg-surface-subtle px-5 py-3 max-sm:px-4">
      <div className="min-w-0 flex-1 space-y-1 text-xs text-copy">
        {job.imageRepository && <p className="truncate font-mono" title={`${job.imageRepository}:${job.tag || "—"}`}>{job.imageRepository}:{job.tag || "—"}</p>}
        <div className="flex flex-wrap gap-x-4 gap-y-1 text-muted">
        {job.pipIndexSource && <span>PyPI 来源：{job.pipIndexSource === "selection" ? "本次选择" : job.pipIndexSource === "project" ? "项目配置" : "默认"}</span>}
        {job.finishedAt && <span>结束于 {new Date(job.finishedAt).toLocaleString()}</span>}
        </div>
      </div>
      <div className="repo-actions ml-auto flex-wrap justify-end">
        {canManage && actions.cancel?.allowed && onCancel && <Button size="sm" onClick={() => onCancel(job)} disabled={busy} title="停止本次构建，等待执行器退出后可以重试"><Square size={15} />取消构建</Button>}
        {canManage && actions.deploy.allowed && <Button size="sm" onClick={() => onDeploy(job)} disabled={busy} title={`部署 ${job.imageRepository}:${job.tag}`}><Rocket size={15} />部署</Button>}
        {canManage && actions.retry.allowed && onRetry && <Button size="sm" onClick={() => onRetry(job)} disabled={busy} title="从失败处重试：复用 BuildKit 缓存（推送失败时镜像不会全量重建），可实时看日志"><RefreshCw size={15} />重试</Button>}
        <Button size="sm" onClick={() => onOpenLog(job)} title="查看该次构建的输出"><ScrollText size={15} />查看日志</Button>
      </div>
    </div>
    {job.checks && job.checks.length > 0 && <details className="border-t border-border-subtle px-5 py-2.5 text-xs max-sm:px-4" aria-label="构建校验">
      <summary className="cursor-pointer text-copy marker:text-muted">构建校验 · {job.checks.filter((check) => check.status === "passed").length} 项通过{job.checks.some((check) => check.status !== "passed") && <span className="ml-2 text-danger">存在失败项</span>}</summary>
      <dl className="mt-3 space-y-2">{job.checks.map((check) => <div key={check.id}>
        <dt className={check.status === "passed" ? "text-success" : "text-danger"}>{check.id === "source" ? "源码" : check.id === "configuration" ? "配置" : check.id === "image" ? "镜像" : check.id === "build" ? "构建" : check.id}：{check.status === "passed" ? "通过" : "失败"}</dt>
        {check.detail && <dd className="mt-1 break-all font-mono leading-5 text-muted">{check.detail}</dd>}
      </div>)}</dl>
    </details>}
    {job.error && <InlineNotice tone="danger" className="rounded-none border-x-0 border-b-0 px-5 py-3 max-sm:px-4"><strong className="mb-1 block text-xs font-medium">构建失败</strong><pre className="m-0 max-h-40 overflow-auto whitespace-pre-wrap break-all font-mono text-xs leading-5">{job.error}</pre></InlineNotice>}
  </section>;
}
