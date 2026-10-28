import { useCallback, useEffect, useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, Info, RefreshCw, XCircle } from "lucide-react";
import type { ApiClient, McpServiceCheckReport, ServerSnapshot } from "../../model";
import { SectionHeading } from "../../components/section-heading";
export function ServiceCheckPanel({ server, api }: { server: ServerSnapshot; api: ApiClient }) {
  const [report, setReport] = useState<McpServiceCheckReport>();
  const [checking, setChecking] = useState(false);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [error, setError] = useState<string>();
  const requestVersion = useRef(0);
  const request = useRef<AbortController | undefined>(undefined);
  const load = useCallback(async (runPing: boolean) => {
    const version = ++requestVersion.current;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setChecking(runPing); setError(undefined);
    try {
      const result = await api<McpServiceCheckReport>(`/api/servers/${encodeURIComponent(server.id)}/check`, { method: runPing ? "POST" : "GET", signal: controller.signal });
      if (version === requestVersion.current) setReport(result);
    } catch (reason) {
      if (version === requestVersion.current) setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      if (version === requestVersion.current) setChecking(false);
    }
  }, [api, server.id]);
  useEffect(() => {
    setReport(undefined);
    setDetailsOpen(false);
    void load(false);
    return () => { requestVersion.current += 1; request.current?.abort(); };
  }, [load, server.protocol?.connectedAt]);
  const protocol = server.protocol;
  const badge = report?.status === "pass" ? "bg-success-soft text-success" : report?.status === "fail" ? "bg-danger-soft text-danger" : "bg-warning-soft text-warning";
  const showChecks = report?.status !== "pass" || detailsOpen;
  return <section className="panel min-w-0">
    <SectionHeading eyebrow="协议与兼容性" title="服务检查" aside={
      <div className="flex flex-wrap items-center gap-2">
        {report && <span className={`rounded-full px-2.5 py-1 text-xs font-medium ${badge}`}>{report.status === "pass" ? "检查通过" : report.status === "fail" ? "需要修复" : "可以完善"}</span>}
        <button className="secondary-button" onClick={() => void load(true)} disabled={checking}><RefreshCw className={checking ? "animate-spin" : ""} size={15} />{checking ? "检查中…" : "重新检查"}</button>
      </div>
    } />
    <div className="mt-4 flex flex-wrap items-center gap-x-5 gap-y-2 border-t border-border-subtle pt-3 text-xs text-copy">
      {report && <span className="font-medium">{report.status === "pass" ? `已完成 ${report.checks.length} 项检查` : `${report.checks.filter((check) => check.status === "pass").length}/${report.checks.length} 项通过`}</span>}
      {!report && !error && <span className="text-muted">正在读取检查结果…</span>}
      {error && <span className="text-danger" role="alert">{error}</span>}
      <dl className="flex min-w-0 flex-1 flex-wrap gap-x-5 gap-y-2">
        <div className="flex gap-1"><dt className="text-muted">协商版本</dt><dd className="font-mono">{protocol?.negotiatedVersion ?? "—"}</dd></div>
        <div className="flex gap-1"><dt className="text-muted">连接模式</dt><dd>{protocol?.era === "modern" ? "现代无状态" : protocol?.era === "legacy" ? "兼容会话" : "—"}</dd></div>
        <div className="flex min-w-0 gap-1"><dt className="flex-none text-muted">服务身份</dt><dd className="min-w-0 truncate font-mono" title={protocol?.serverInfo ? `${protocol.serverInfo.name}@${protocol.serverInfo.version}` : undefined}>{protocol?.serverInfo ? `${protocol.serverInfo.name}@${protocol.serverInfo.version}` : "—"}</dd></div>
        <div className="flex gap-1"><dt className="text-muted">Discover</dt><dd>{protocol?.supportedVersions.length ? `${protocol.supportedVersions.length} 个版本` : "未提供"}</dd></div>
      </dl>
      {report?.status === "pass" && <button className="secondary-button compact" onClick={() => setDetailsOpen((open) => !open)} aria-expanded={detailsOpen}>{detailsOpen ? "收起检查项" : "查看检查项"}</button>}
    </div>
    {report && showChecks && <div className="mt-4 grid gap-x-4 gap-y-3 border-t border-border-subtle pt-4 sm:grid-cols-2">
        {report.checks.map((check) => {
          const Icon = check.status === "pass" ? CheckCircle2 : check.status === "fail" ? XCircle : check.status === "warning" ? AlertTriangle : Info;
          const color = check.status === "pass" ? "text-success" : check.status === "fail" ? "text-danger" : check.status === "warning" ? "text-warning" : "text-muted";
          return <div className="border-l border-border-subtle py-1 pl-3" key={check.id}><div className="flex items-center gap-2"><Icon className={color} size={15} /><strong className="text-[13px] font-medium">{check.label}</strong></div><p className="mt-1 text-xs leading-[18px] text-copy">{check.message}</p></div>;
        })}
    </div>}
  </section>;
}

