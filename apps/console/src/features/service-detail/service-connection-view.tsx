import { useCallback, useEffect, useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, Info, KeyRound, RefreshCw, XCircle } from "lucide-react";
import type { ApiClient, McpServiceCheckReport, PlatformMode, ServerProvenance, ServerSnapshot } from "../../model";
import { CATALOG_OBSERVED_LABEL, CATALOG_ORIGIN_LABEL } from "../service-catalog";
import { SelectControl } from "../../components/common";
import { GatewayAccessPanel } from "./gateway-access-panel";
import { FormDialog } from "../../components/form-dialog";
import { SectionHeading } from "../../components/section-heading";
import { RemoveServerPanel } from "./remove-server-panel";
import { RUNTIME_STATE_LABELS, RuntimeInstancePanel } from "./runtime-instance-panel";

type AuthenticationType = "none" | "bearer" | "api-key";

const inputClass = "h-10 w-full rounded-control border border-border bg-surface px-3 text-[13px] text-ink outline-none focus:border-border-strong focus:ring-2 focus:ring-accent/30";

function ServiceOverview({ server, provenance }: { server: ServerSnapshot; provenance?: ServerProvenance }) {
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

export function ServiceCheckPanel({ server, api }: { server: ServerSnapshot; api: ApiClient }) {
  const [report, setReport] = useState<McpServiceCheckReport>();
  const [checking, setChecking] = useState(false);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [error, setError] = useState<string>();
  const requestVersion = useRef(0);
  const load = useCallback(async (runPing: boolean) => {
    const version = ++requestVersion.current;
    setChecking(runPing); setError(undefined);
    try {
      const result = await api<McpServiceCheckReport>(`/api/servers/${encodeURIComponent(server.id)}/check`, { method: runPing ? "POST" : "GET" });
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
    return () => { requestVersion.current += 1; };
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

export function ServiceConnectionView({
  server,
  api,
  platformMode,
  canManage,
  authenticationType,
  secretRef,
  header,
  busy,
  provenance,
  removeArmed,
  removing,
  purgeStorage,
  onPurgeStorageChange,
  onAuthenticationTypeChange,
  onSecretRefChange,
  onHeaderChange,
  onSaveAuthentication,
  onRequestRemove,
  onConfirmRemove,
  onCancelRemove,
}: {
  server: ServerSnapshot;
  api: ApiClient;
  platformMode?: PlatformMode;
  canManage: boolean;
  authenticationType: AuthenticationType;
  secretRef: string;
  header: string;
  busy: boolean;
  provenance?: ServerProvenance;
  removeArmed: boolean;
  removing: boolean;
  purgeStorage?: boolean;
  onPurgeStorageChange?: (value: boolean) => void;
  onAuthenticationTypeChange: (value: AuthenticationType) => void;
  onSecretRefChange: (value: string) => void;
  onHeaderChange: (value: string) => void;
  onSaveAuthentication: () => void;
  onRequestRemove: () => void;
  onConfirmRemove: () => void;
  onCancelRemove: () => void;
}) {
  const [authenticationOpen, setAuthenticationOpen] = useState(false);

  useEffect(() => {
    setAuthenticationOpen(false);
  }, [server.id]);

  return <div className="grid grid-cols-1 items-start gap-4 sm:grid-cols-2">
    <ServiceOverview server={server} provenance={provenance} />

    <GatewayAccessPanel
      serverId={server.id}
      publicBaseUrl={platformMode?.gatewayPublicBaseUrl ?? ""}
      clusterBaseUrl={platformMode?.gatewayClusterUrl}
      provenance={provenance}
    />

    <RuntimeInstancePanel server={server} provenance={provenance} api={api} canManage={canManage} />

    {canManage && server.config.transport === "http" && <>
      <section className="col-span-full flex min-w-0 items-center gap-3 rounded-card border border-border bg-surface p-4 shadow-card max-sm:flex-wrap">
        <span className="grid size-10 flex-none place-items-center rounded-ui bg-surface-muted text-copy"><KeyRound size={18} /></span>
        <div className="min-w-0 flex-1"><span className="section-kicker">下游认证</span><h2 className="text-[14px] font-semibold">平台访问下游 MCP 的凭据</h2><p className="mt-0.5 truncate text-xs text-copy">{authenticationType === "none" ? "当前无认证" : authenticationType === "bearer" ? `Bearer Token · ${secretRef || "尚未配置 Secret"}` : `API Key · ${header || "X-API-Key"} · ${secretRef || "尚未配置 Secret"}`}</p></div>
        <button className="secondary-button flex-none max-sm:w-full" onClick={() => setAuthenticationOpen(true)}>配置凭据</button>
      </section>
      <FormDialog
        open={authenticationOpen}
        onClose={() => { if (!busy) setAuthenticationOpen(false); }}
        icon={KeyRound}
        title="下游 MCP 访问凭据"
        description="仅用于 Platform 连接下游 MCP，与调用身份 JWT 无关。"
        closeLabel="关闭下游认证配置"
        panelClassName="max-w-[640px]"
        bodyClassName="grid gap-4"
        footer={<><button className="secondary-button" onClick={() => setAuthenticationOpen(false)} disabled={busy}>取消</button><button className="primary-button" onClick={onSaveAuthentication} disabled={busy}>{busy ? "连接中…" : "保存并测试"}</button></>}
      >
              <div className="flex min-w-0 flex-col gap-2 text-[13px] font-medium text-copy"><span>认证方式</span><SelectControl value={authenticationType} options={[{ value: "none", label: "无认证" }, { value: "bearer", label: "Bearer Token" }, { value: "api-key", label: "API Key Header" }]} onChange={onAuthenticationTypeChange} disabled={busy} ariaLabel="下游认证方式" /></div>
              {authenticationType !== "none" && <label className="flex min-w-0 flex-col gap-2 text-[13px] font-medium text-copy"><span>Secret 引用</span><input className={inputClass} value={secretRef} onChange={(event) => onSecretRefChange(event.target.value)} placeholder="env:EXCEL_MCP_TOKEN 或密钥名" disabled={busy} /></label>}
              {authenticationType === "api-key" && <label className="flex min-w-0 flex-col gap-2 text-[13px] font-medium text-copy"><span>Header 名称</span><input className={inputClass} value={header} onChange={(event) => onHeaderChange(event.target.value)} placeholder="X-API-Key" disabled={busy} /></label>}
      </FormDialog>
    </>}

    {canManage && <RemoveServerPanel provenance={provenance} armed={removeArmed} removing={removing} purgeStorage={purgeStorage} onPurgeStorageChange={onPurgeStorageChange} onRequest={onRequestRemove} onConfirm={onConfirmRemove} onCancel={onCancelRemove} />}
  </div>;
}
