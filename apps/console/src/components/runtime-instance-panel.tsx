import { useCallback, useEffect, useState } from "react";
import { Check, Container, Copy, RefreshCw, ScrollText, Settings2 } from "lucide-react";
import type { ApiClient, ServerProvenance, ServerSnapshot } from "../model";
import { LocalRuntimeConfigDialog } from "./local-runtime-config-dialog";
import { LogDialog } from "./log-dialog";

type RuntimeLogResponse = {
  available: boolean;
  reason?: "local-process" | "not-managed";
  lines: string[];
  missing?: boolean;
  deployment?: {
    id: string;
    state: string;
    image?: string;
    driver?: string;
    containerId?: string;
    internalUrl?: string;
    updatedAt?: string;
    shared?: boolean;
  };
};

export const RUNTIME_STATE_LABELS: Record<string, string> = {
  starting: "启动中",
  healthy: "运行中",
  unhealthy: "不健康",
  stopped: "已停止",
  error: "异常",
};

function runtimeStateClass(state: string): string {
  if (state === "healthy") return "bg-success-soft text-success";
  if (state === "unhealthy" || state === "error") return "bg-danger-soft text-danger";
  return "bg-warning-soft text-warning";
}

/** Runtime details are server-centric: Manager resolves endpoint ids back to the owning container. */
export function RuntimeInstancePanel({ server, provenance, api }: { server: ServerSnapshot; provenance?: ServerProvenance; api: ApiClient }) {
  const deployment = provenance?.deployment;
  const localSource = provenance?.origin === "source" || server.catalog?.originTypes.includes("local") === true;
  const [logOpen, setLogOpen] = useState(false);
  const [logLines, setLogLines] = useState<string[]>([]);
  const [logBusy, setLogBusy] = useState(false);
  const [logMissing, setLogMissing] = useState(false);
  const [logError, setLogError] = useState<string>();
  const [lineLimit, setLineLimit] = useState(500);
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [copied, setCopied] = useState(false);
  const [localConfigOpen, setLocalConfigOpen] = useState(false);

  const loadLogs = useCallback(async () => {
    if (!deployment) return;
    setLogBusy(true);
    setLogError(undefined);
    try {
      const result = await api<RuntimeLogResponse>(`/api/servers/${encodeURIComponent(server.id)}/runtime-log?lines=${lineLimit}`);
      setLogLines(result.lines ?? []);
      setLogMissing(Boolean(result.missing));
      if (!result.available) setLogError(result.reason === "local-process" ? "该服务由本地进程托管，不提供容器日志。" : "该服务不由平台容器运行时托管。");
    } catch (reason) {
      // Keep the last successful tail visible during a transient failure.
      setLogError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setLogBusy(false);
    }
  }, [api, deployment, lineLimit, server.id]);

  useEffect(() => {
    if (!logOpen || !deployment) return;
    void loadLogs();
    if (!autoRefresh || deployment.state === "stopped") return;
    const timer = window.setInterval(() => void loadLogs(), 3_000);
    return () => window.clearInterval(timer);
  }, [autoRefresh, deployment, loadLogs, logOpen]);

  useEffect(() => {
    setLogOpen(false);
    setLocalConfigOpen(false);
    setLogLines([]);
    setLogError(undefined);
    setCopied(false);
  }, [server.id]);

  const copyLogs = async () => {
    if (!logLines.length) return;
    await navigator.clipboard.writeText(logLines.join("\n"));
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1_500);
  };

  const unavailableText = localSource
    ? "该服务由本地进程托管，当前没有容器日志。"
    : provenance?.origin === "config"
      ? "该服务是外部注册服务，平台无法读取其运行日志。"
      : "当前服务没有关联的平台托管容器。";

  return <section className={`col-span-full min-w-0 rounded-card border border-border bg-surface shadow-card ${deployment ? "p-5 max-sm:p-4" : "px-4 py-3"}`}>
    <div className="flex flex-wrap items-center justify-between gap-4">
      <div className="flex min-w-0 items-start gap-3">
        <span className={`grid flex-none place-items-center rounded-ui bg-surface-muted text-copy ${deployment ? "size-10" : "size-9"}`}><Container size={deployment ? 18 : 16} /></span>
        <div className="min-w-0"><span className="section-kicker">运行实例</span><div className="flex flex-wrap items-center gap-2"><h2 className="text-base font-semibold">{deployment ? deployment.id ?? server.id : "未关联容器"}</h2>{deployment && <span className={`rounded-full px-2 py-0.5 text-xs font-medium ${runtimeStateClass(deployment.state)}`}>{RUNTIME_STATE_LABELS[deployment.state] ?? deployment.state}</span>}{deployment?.shared && <span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">共享运行实例</span>}</div>{!deployment && <p className="mt-1 text-[13px] leading-5 text-copy">{unavailableText}</p>}</div>
      </div>
      <div className="flex flex-wrap gap-2">
        {localSource && <button className="secondary-button" onClick={() => setLocalConfigOpen(true)}><Settings2 size={15} />编辑环境变量</button>}
        {deployment && <button className="secondary-button" onClick={() => setLogOpen(true)}><ScrollText size={15} />查看容器日志</button>}
      </div>
    </div>
    {deployment && <dl className="mt-4 grid grid-cols-[120px_minmax(0,1fr)_120px_minmax(0,1fr)] gap-x-4 gap-y-3 border-t border-border-subtle pt-4 text-[13px] max-lg:grid-cols-[110px_minmax(0,1fr)] max-sm:grid-cols-1 max-sm:gap-y-1 [&_dt]:text-muted [&_dd]:m-0 [&_dd]:min-w-0 [&_dd]:break-all [&_dd]:font-mono [&_dd]:text-xs [&_dd]:text-ink">
      <dt>运行方式</dt><dd>{deployment.driver ?? "—"}</dd>
      <dt>容器 ID</dt><dd>{deployment.containerId ?? (deployment.state === "starting" ? "正在创建" : "—")}</dd>
      <dt>镜像</dt><dd>{deployment.image ?? "—"}</dd>
      <dt>内部地址</dt><dd>{deployment.internalUrl ?? "—"}</dd>
    </dl>}
    {deployment && <LogDialog
      open={logOpen}
      onClose={() => setLogOpen(false)}
      kicker="容器日志"
      title={server.config.displayName ?? server.id}
      subtitle={[deployment.containerId ?? deployment.id ?? server.id, deployment.image].filter(Boolean).join(" · ")}
      status={<span className={`rounded-full px-2 py-0.5 text-xs font-medium ${runtimeStateClass(deployment.state)}`}>{RUNTIME_STATE_LABELS[deployment.state] ?? deployment.state}</span>}
      lines={logLines}
      busy={logBusy}
      placeholder={logError
        ? `读取失败：${logError}`
        : logMissing
          ? deployment.state === "starting" ? "容器尚未创建，等待运行时启动…" : "容器实例不存在或已被移除。"
          : "暂无日志输出。"}
      footer={logError ? `自动刷新暂时失败：${logError}` : autoRefresh && deployment.state !== "stopped" ? "每 3 秒自动刷新" : "自动刷新已暂停"}
      controls={<>
        <select className="h-9 rounded-control border border-border bg-surface px-2 text-xs text-ink" aria-label="日志行数" value={lineLimit} onChange={(event) => setLineLimit(Number(event.target.value))}><option value={100}>最近 100 行</option><option value={500}>最近 500 行</option><option value={1000}>最近 1000 行</option></select>
        <label className="inline-flex items-center gap-1.5 whitespace-nowrap text-xs text-copy"><input type="checkbox" checked={autoRefresh} onChange={(event) => setAutoRefresh(event.target.checked)} />自动刷新</label>
        <button className="secondary-button compact" onClick={() => void loadLogs()} disabled={logBusy}><RefreshCw className={logBusy ? "animate-spin" : ""} size={14} />刷新</button>
        <button className="secondary-button compact" onClick={() => void copyLogs()} disabled={!logLines.length}>{copied ? <Check size={14} /> : <Copy size={14} />}{copied ? "已复制" : "复制"}</button>
      </>}
    />}
    {localSource && <LocalRuntimeConfigDialog open={localConfigOpen} server={server} api={api} onClose={() => setLocalConfigOpen(false)} />}
  </section>;
}
