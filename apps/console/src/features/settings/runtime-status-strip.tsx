import { Hammer, RefreshCw, Server } from "lucide-react";
import type { InfraStatus } from "../../model";
import { cx } from "../../components/common";

/**
 * Runtime status pinned above the Settings tabs: Gateway and BuildKit each get
 * their own block, and each block lists one row per probe target.
 *
 * Every row keeps its values on a single line — the address stays visible text
 * because it is the point of the panel — and long names/addresses truncate into
 * their tooltip instead of reflowing, so nothing breaks mid-word. The grid only
 * stacks (two blocks side by side, then one) at narrow widths.
 */
export function RuntimeStatusStrip({ infra, busy, error, onRefresh }: {
  infra?: InfraStatus;
  busy: boolean;
  error?: string;
  onRefresh: () => void;
}) {
  const nodes = infra?.gateway.nodes ?? [];
  const healthy = nodes.filter((node) => node.status === "ok").length;
  return <section
    className="mb-4 flex-none rounded-card border border-border bg-surface p-4 shadow-card max-sm:p-3"
    aria-label="平台状态"
  >
    <div className="mb-3 flex items-center gap-3">
      <span className="section-kicker">平台状态</span>
      <button
        type="button"
        className="icon-button ml-auto flex-none"
        onClick={onRefresh}
        disabled={busy}
        title="刷新平台状态"
        aria-label="刷新平台状态"
      >
        <RefreshCw size={14} className={busy ? "spin" : ""} />
      </button>
    </div>

    {error
      ? <p className="m-0 text-[13px] text-danger">{error}</p>
      : <div className="grid gap-3 lg:grid-cols-2">
          <div className="min-w-0 rounded-ui border border-border-subtle bg-surface-subtle p-3">
            <div className="mb-2 flex items-center gap-2 text-[13px] font-medium text-copy">
              <Server size={15} className="flex-none text-muted" />
              <span className="flex-none">Gateway 节点</span>
              {infra && nodes.length > 0 && <em className={cx("ml-auto text-xs font-normal not-italic", healthy === nodes.length ? "text-muted" : "text-danger")}>{healthy}/{nodes.length} 运行中</em>}
            </div>
            {!infra
              ? <p className="inline-note">探测中…</p>
              : nodes.length === 0
                ? <p className="inline-note">无可探测节点</p>
                : <div className="flex flex-col gap-1">
                    {nodes.map((node) => (
                      <div className="flex items-center gap-2 rounded-ui bg-surface px-2.5 py-1.5" key={node.id}>
                        <span className={cx("size-1.5 flex-none rounded-full", node.status === "ok" ? "bg-success" : "bg-danger")} />
                        <span className="min-w-0 max-w-[180px] truncate font-mono text-[11px] text-muted" title={node.id}>{node.id}</span>
                        <code
                          className="min-w-0 flex-1 truncate font-mono text-xs text-ink"
                          title={node.error ? `${node.url}\n${node.error}` : node.url}
                        >
                          {node.url}
                        </code>
                        <span className={cx("flex-none whitespace-nowrap text-xs", node.status === "ok" ? "text-muted" : "text-danger")}>
                          {node.status === "ok" ? (node.latencyMs !== undefined ? `${node.latencyMs}ms` : "运行中") : "异常"}
                        </span>
                      </div>
                    ))}
                  </div>}
          </div>

          <div className="min-w-0 rounded-ui border border-border-subtle bg-surface-subtle p-3">
            <div className="mb-2 flex items-center gap-2 text-[13px] font-medium text-copy">
              <Hammer size={15} className="flex-none text-muted" />
              <span className="flex-none">BuildKit 构建引擎</span>
              {infra && <em className={cx("ml-auto text-xs font-normal not-italic", infra.buildkit.status === "ok" ? "text-muted" : "text-danger")}>{infra.buildkit.status === "ok" ? "可用" : "不可用"}</em>}
            </div>
            {!infra
              ? <p className="inline-note">探测中…</p>
              : <div className="flex items-center gap-2 rounded-ui bg-surface px-2.5 py-1.5">
                  <span className={cx("size-1.5 flex-none rounded-full", infra.buildkit.status === "ok" ? "bg-success" : "bg-danger")} />
                  <span className="min-w-0 max-w-[180px] truncate font-mono text-[11px] text-muted" title={infra.buildkit.builder}>{infra.buildkit.builder}</span>
                  <code
                    className="min-w-0 flex-1 truncate font-mono text-xs text-ink"
                    title={infra.buildkit.error ?? infra.buildkit.detail ?? infra.buildkit.builder}
                  >
                    {infra.buildkit.detail || "—"}
                  </code>
                </div>}
          </div>
        </div>}
  </section>;
}
