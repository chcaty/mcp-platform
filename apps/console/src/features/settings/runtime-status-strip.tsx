import { useEffect, useState } from "react";
import { ChevronDown, Hammer, RefreshCw, Server } from "lucide-react";
import type { InfraStatus } from "../../model";
import { cx } from "../../components/common";
import { Button } from "../../components/button";

/** Compact platform health summary for repository hosting; detail stays available on demand. */
export function RuntimeStatusStrip({ infra, busy, error, onRefresh }: {
  infra?: InfraStatus;
  busy: boolean;
  error?: string;
  onRefresh: () => void;
}) {
  const nodes = infra?.gateway.nodes ?? [];
  const healthy = nodes.filter((node) => node.status === "ok").length;
  const unhealthy = Boolean(error) || Boolean(infra && (nodes.length === 0 || healthy !== nodes.length || infra.buildkit.status !== "ok"));
  const [expanded, setExpanded] = useState(unhealthy);

  useEffect(() => { if (unhealthy) setExpanded(true); }, [unhealthy]);

  return <section className="panel mb-4 flex-none !p-3" aria-label="平台状态">
    <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
      <strong className="text-[13px] font-medium text-ink">平台状态</strong>
      <span className={cx("inline-flex items-center gap-1.5 text-xs", infra && (nodes.length === 0 || healthy !== nodes.length) ? "text-danger" : "text-copy")}><Server aria-hidden="true" size={14} />Gateway {infra ? nodes.length ? `${healthy}/${nodes.length} 节点运行中` : "无可探测节点" : "探测中…"}</span>
      <span className={cx("inline-flex items-center gap-1.5 text-xs", infra?.buildkit.status === "ok" ? "text-copy" : infra ? "text-danger" : "text-muted")}><Hammer aria-hidden="true" size={14} />BuildKit {infra ? infra.buildkit.status === "ok" ? "可用" : "不可用" : "探测中…"}</span>
      {error && <span className="text-xs text-danger" role="alert">{error}</span>}
      <div className="ml-auto flex items-center gap-1">
        <Button type="button" variant="icon" size="sm" onClick={onRefresh} disabled={busy} title="刷新平台状态" aria-label="刷新平台状态"><RefreshCw aria-hidden="true" size={14} className={busy ? "spin" : ""} /></Button>
        <Button type="button" size="sm" onClick={() => setExpanded((value) => !value)} aria-expanded={expanded} aria-controls="runtime-status-details"><ChevronDown aria-hidden="true" className={cx("transition-transform", expanded && "rotate-180")} size={14} />{expanded ? "收起详情" : "查看详情"}</Button>
      </div>
    </div>
    {expanded && <div id="runtime-status-details" className="mt-3 grid gap-4 border-t border-border-subtle pt-3 lg:grid-cols-2">
      <div className="min-w-0">
        <h3 className="mb-2 text-[13px] font-medium">Gateway 节点</h3>
        {nodes.length === 0 ? <p className="inline-note">无可探测节点</p> : <div className="divide-y divide-border-subtle">{nodes.map((node) => <div className="flex min-w-0 items-center gap-2 py-2 text-xs" key={node.id}>
          <span className={cx("size-1.5 flex-none rounded-full", node.status === "ok" ? "bg-success" : "bg-danger")} />
          <span className="min-w-0 max-w-32 truncate font-mono text-muted" title={node.id}>{node.id}</span>
          <code className="min-w-0 flex-1 truncate text-ink" title={node.error ? `${node.url}\n${node.error}` : node.url}>{node.url}</code>
          <span className={cx("flex-none whitespace-nowrap", node.status === "ok" ? "text-muted" : "text-danger")}>{node.status === "ok" ? node.latencyMs !== undefined ? `${node.latencyMs}ms` : "运行中" : "异常"}</span>
        </div>)}</div>}
      </div>
      <div className="min-w-0">
        <h3 className="mb-2 text-[13px] font-medium">BuildKit 构建引擎</h3>
        {infra ? <div className="flex min-w-0 items-center gap-2 border-t border-border-subtle py-2 text-xs"><span className={cx("size-1.5 flex-none rounded-full", infra.buildkit.status === "ok" ? "bg-success" : "bg-danger")} /><span className="max-w-32 truncate font-mono text-muted" title={infra.buildkit.builder}>{infra.buildkit.builder}</span><code className="min-w-0 flex-1 truncate text-ink" title={infra.buildkit.error ?? infra.buildkit.detail ?? infra.buildkit.builder}>{infra.buildkit.detail || "—"}</code></div> : <p className="inline-note">探测中…</p>}
      </div>
    </div>}
  </section>;
}
