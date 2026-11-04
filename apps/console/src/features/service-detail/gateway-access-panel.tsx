import { Check, Copy } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { ServerProvenance } from "../../model";
import { cx } from "../../components/common";
import { Button } from "../../components/button";

export function gatewayServiceUrl(publicBaseUrl: string, serverId: string): string {
  return `${publicBaseUrl.replace(/\/+$/, "")}/mcp/${encodeURIComponent(serverId)}`;
}

export function gatewayAggregateUrl(publicBaseUrl: string): string {
  return `${publicBaseUrl.replace(/\/+$/, "")}/mcp`;
}

/**
 * Aggregate `/mcp` entry of the Gateway Service itself, addressed from inside the
 * cluster (`http://<gateway-svc>:8090/mcp`). Unlike the public origin it needs no
 * ingress/DNS, so it is the address another workload in the same cluster calls.
 */
export function gatewayClusterAggregateUrl(clusterBaseUrl: string): string {
  return `${clusterBaseUrl.replace(/\/+$/, "")}/mcp`;
}

/**
 * Per-server `/mcp/<id>` entry of the Gateway Service, addressed from inside the
 * cluster — the in-cluster counterpart of {@link gatewayServiceUrl}. Same route
 * and same server, reached without the public ingress.
 */
export function gatewayClusterServiceUrl(clusterBaseUrl: string, serverId: string): string {
  return `${gatewayClusterAggregateUrl(clusterBaseUrl)}/${encodeURIComponent(serverId)}`;
}

/**
 * In-cluster address of a Kubernetes-deployed server: the Service DNS name the
 * Gateway dials (`http://<name>.<namespace>.svc:<port>/mcp`), which keeps
 * working across pod restarts.
 *
 * Deliberately kubernetes-only. A docker deployment also records an internal
 * URL, but it is the container's bridge IP (`http://172.17.0.5:8080/mcp`) taken
 * from `docker inspect`, which changes on every recreate — offering that as a
 * copyable call address would hand out a link that breaks on the next deploy.
 * Servers registered as configuration only (external or source-discovered) have
 * no deployment at all and get no row either.
 */
export function internalAddress(deployment?: ServerProvenance["deployment"]): string | undefined {
  if (deployment?.driver !== "kubernetes") return undefined;
  return deployment.internalUrl?.trim() || undefined;
}

async function copyText(value: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
      return true;
    }
  } catch { /* fall through to the legacy clipboard path */ }
  try {
    const area = document.createElement("textarea");
    area.value = value;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.top = "-1000px";
    document.body.appendChild(area);
    area.select();
    const copied = document.execCommand("copy");
    document.body.removeChild(area);
    return copied;
  } catch { return false; }
}

function CopyAddressButton({ value, label }: { value: string; label: string }) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => { if (timer.current) clearTimeout(timer.current); }, []);
  const copy = async () => {
    setState(await copyText(value) ? "copied" : "failed");
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setState("idle"), 1600);
  };
  return <Button type="button" size="sm" className={cx(state === "copied" && "border-success-border text-success", state === "failed" && "border-danger-border text-danger")} onClick={() => void copy()} aria-label={`${label}：${value}`} title={`${label}：${value}`}>
    {state === "copied" ? <Check size={14} /> : <Copy size={14} />}{state === "copied" ? "已复制" : state === "failed" ? "复制失败" : "复制"}
  </Button>;
}

function AddressRow({ label, value, copyLabel, badge, warning = false }: { label: string; value: string; copyLabel: string; badge?: string; warning?: boolean }) {
  return <div className="flex flex-wrap items-center gap-3 border-t border-border-subtle py-2.5 first:border-0">
    <span className="w-24 flex-none text-[13px] text-copy">{label}</span>
    {badge && <span className={cx("flex-none rounded-full px-2 py-0.5 text-[10px] font-medium", warning ? "bg-warning-soft text-warning" : "bg-accent-soft text-accent")}>{badge}</span>}
    <code className="min-w-0 flex-1 overflow-x-auto whitespace-nowrap font-mono text-xs text-ink">{value}</code>
    <CopyAddressButton value={value} label={copyLabel} />
  </div>;
}

export function GatewayAccessPanel({ serverId, publicBaseUrl, clusterBaseUrl, provenance }: {
  serverId: string;
  publicBaseUrl: string;
  /** In-cluster Gateway Service base URL reported by the Manager (`gatewayClusterUrl`). */
  clusterBaseUrl?: string;
  /** Deployment-backed servers also expose the address the Gateway dials internally. */
  provenance?: ServerProvenance;
}) {
  const internal = internalAddress(provenance?.deployment);
  const directRow = internal
    ? <AddressRow label="服务直连" value={internal} copyLabel="复制K8s 内部直连地址" badge="绕过网关" warning />
    : undefined;
  // The Gateway Service carries the same two routes the public origin does, so
  // the in-cluster pair mirrors 当前服务 / 聚合入口.
  const clusterServiceRow = clusterBaseUrl?.trim()
    ? <AddressRow label="当前服务" value={gatewayClusterServiceUrl(clusterBaseUrl, serverId)} copyLabel="复制集群内服务地址" />
    : undefined;
  const clusterAggregateRow = clusterBaseUrl?.trim()
    ? <AddressRow label="聚合入口" value={gatewayClusterAggregateUrl(clusterBaseUrl)} copyLabel="复制集群内网关地址" />
    : undefined;
  // In-cluster entries are listed last, after the public Gateway addresses.
  const clusterRows = clusterServiceRow || clusterAggregateRow || directRow
    ? <>{clusterServiceRow}{clusterAggregateRow}{directRow}</>
    : undefined;
  if (!publicBaseUrl.trim()) {
    // No usable GATEWAY_PUBLIC_BASE_URL: the public rows cannot be built, so the
    // card lists only what is callable from inside the cluster.
    if (!clusterRows) return <section className="col-span-full min-w-0 rounded-card border border-warning-border bg-warning-soft p-5 max-sm:p-4">
      <span className="section-kicker">网关接入</span><h2 className="text-base font-semibold">调用地址不可用</h2><p className="mt-1 text-[13px] text-copy">平台没有返回可用的 GATEWAY_PUBLIC_BASE_URL，请更新配置并重启 Manager。</p>
    </section>;
    return <section className="col-span-full min-w-0 rounded-card border border-border bg-surface p-5 shadow-card max-sm:p-4">
      <div><span className="section-kicker">网关接入</span><h2 className="text-base font-semibold">调用地址</h2><p className="mt-1 text-[13px] leading-5 text-copy">未配置可用的 GATEWAY_PUBLIC_BASE_URL，只显示集群内调用地址。</p></div>
      <div className="mt-3">{clusterRows}</div>
    </section>;
  }
  const serviceUrl = gatewayServiceUrl(publicBaseUrl, serverId);
  const aggregateUrl = gatewayAggregateUrl(publicBaseUrl);
  return <section className="col-span-full min-w-0 rounded-card border border-border bg-surface p-5 shadow-card max-sm:p-4">
    <div><span className="section-kicker">网关接入</span><h2 className="text-base font-semibold">调用地址</h2></div>
    <div className={cx("mt-4 grid gap-3", clusterRows && "lg:grid-cols-2")}>
      <section className="min-w-0 rounded-ui border border-border-subtle bg-surface-subtle px-3">
        <h3 className="border-b border-border-subtle py-2.5 text-[13px] font-semibold text-ink">外部访问</h3>
        <AddressRow label="当前服务" value={serviceUrl} copyLabel="复制服务地址" badge="推荐" />
        <AddressRow label="聚合入口" value={aggregateUrl} copyLabel="复制聚合地址" />
      </section>
      {clusterRows && <section className="min-w-0 rounded-ui border border-border-subtle bg-surface-subtle px-3">
        <h3 className="border-b border-border-subtle py-2.5 text-[13px] font-semibold text-ink">集群内访问</h3>
        {clusterServiceRow}
        {clusterAggregateRow}
        {directRow}
      </section>}
    </div>
  </section>;
}
