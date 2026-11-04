import type { ServerProvenance, ServerSnapshot } from "../../model";
import { CATALOG_OBSERVED_LABEL, CATALOG_ORIGIN_LABEL } from "../service-catalog/model";
import { RUNTIME_STATE_LABELS } from "./runtime-instance-panel";
export function ServiceOverview({ server, provenance }: { server: ServerSnapshot; provenance?: ServerProvenance }) {
  const catalog = server.catalog;
  const state = catalog?.observedState ?? server.status;
  const stateLabel = catalog ? CATALOG_OBSERVED_LABEL[catalog.observedState] : server.status === "connected" ? "已连接" : server.status === "error" ? "异常" : "已停用";
  const healthy = server.status === "connected" && !catalog?.conflicts.length;
  const source = catalog?.originTypes.map((origin) => CATALOG_ORIGIN_LABEL[origin]).join("、")
    ?? (provenance?.origin === "deployment" ? "平台托管" : provenance?.origin === "source" ? "本地源码" : provenance?.origin === "config" ? "外部接入" : "来源未知");
  const directTarget = provenance?.deployment ? undefined : server.config.url ?? server.config.command;
  return <section className="col-span-full rounded-card border border-border bg-surface px-4 py-3 text-xs text-copy shadow-card">
    <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
      <span className="inline-flex items-center gap-2 font-medium"><span className={`size-2 rounded-full ${healthy ? "bg-success" : state === "error" ? "bg-danger" : "bg-warning"}`} />{catalog?.conflicts.length ? "来源冲突" : stateLabel}</span>
      <span><span className="text-muted">连接方式</span> <strong className="ml-1 font-medium text-ink">{server.config.transport.toUpperCase()}</strong></span>
      <span><span className="text-muted">来源</span> <strong className="ml-1 font-medium text-ink">{source}</strong></span>
      <span><span className="text-muted">注册</span> <strong className="ml-1 font-medium text-ink">{server.config.enabled ? "已启用" : "已停用"}</strong></span>
      <span><span className="text-muted">Gateway</span> <strong className="ml-1 font-medium text-ink">{server.config.expose ? "已加入" : "未加入"}</strong></span>
      {provenance?.deployment?.state && <span><span className="text-muted">实例</span> <strong className="ml-1 font-medium text-ink">{RUNTIME_STATE_LABELS[provenance.deployment.state] ?? provenance.deployment.state}</strong></span>}
      <span className="ml-auto max-sm:ml-0"><span className="text-muted">最近连接</span> <strong className="ml-1 font-medium text-ink">{catalog?.lastConnectedAt ? new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "short" }).format(new Date(catalog.lastConnectedAt)) : "尚未连接"}</strong></span>
    </div>
    {directTarget && <div className="mt-2 flex min-w-0 items-center gap-2 border-t border-border-subtle pt-2"><span className="flex-none text-muted">下游目标</span><code className="min-w-0 truncate font-mono text-xs text-ink" title={directTarget}>{directTarget}</code></div>}
  </section>;
}

