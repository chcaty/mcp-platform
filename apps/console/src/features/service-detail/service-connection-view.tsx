import { useCallback, useEffect, useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, Info, KeyRound, RefreshCw, XCircle } from "lucide-react";
import type { ApiClient, McpServiceCheckReport, PlatformMode, ServerProvenance, ServerSnapshot } from "../../model";
import { CATALOG_OBSERVED_LABEL, CATALOG_ORIGIN_LABEL } from "../service-catalog";
import { SelectControl } from "../../components/common";
import { GatewayAccessPanel } from "./gateway-access-panel";
import { FormDialog } from "../../components/form-dialog";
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
    void load(false);
    return () => { requestVersion.current += 1; };
  }, [load, server.protocol?.connectedAt]);
  const protocol = server.protocol;
  const badge = report?.status === "pass" ? "bg-success-soft text-success" : report?.status === "fail" ? "bg-danger-soft text-danger" : "bg-warning-soft text-warning";
  return <section className="col-span-full min-w-0 rounded-card border border-border bg-surface p-5 shadow-card max-sm:p-4">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div><span className="section-kicker">协议与兼容性</span><h2 className="text-base font-semibold">服务检查</h2></div>
      <div className="flex items-center gap-2">
        {report && <span className={`rounded-full px-2.5 py-1 text-xs font-medium ${badge}`}>{report.status === "pass" ? "检查通过" : report.status === "fail" ? "需要修复" : "可以完善"}</span>}
        <button className="secondary-button" onClick={() => void load(true)} disabled={checking}><RefreshCw className={checking ? "animate-spin" : ""} size={15} />{checking ? "检查中…" : "重新检查"}</button>
      </div>
    </div>
    <div className="mt-4 grid gap-3 border-t border-border-subtle pt-4 lg:grid-cols-[minmax(0,1fr)_minmax(280px,0.55fr)]">
      <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {report?.checks.map((check) => {
          const Icon = check.status === "pass" ? CheckCircle2 : check.status === "fail" ? XCircle : check.status === "warning" ? AlertTriangle : Info;
          const color = check.status === "pass" ? "text-success" : check.status === "fail" ? "text-danger" : check.status === "warning" ? "text-warning" : "text-muted";
          return <div className="rounded-ui bg-surface-subtle px-3.5 py-3" key={check.id}><div className="flex items-center gap-2"><Icon className={color} size={15} /><strong className="text-[13px] font-medium">{check.label}</strong></div><p className="mt-1.5 text-xs leading-[18px] text-copy">{check.message}</p></div>;
        })}
        {!report && !error && <p className="text-sm text-muted">正在读取检查结果…</p>}
        {error && <p className="text-sm text-danger">{error}</p>}
      </div>
      <dl className="grid content-start grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-ui border border-border-subtle px-4 py-3 text-xs">
        <dt className="text-muted">协商版本</dt><dd className="m-0 text-right font-mono">{protocol?.negotiatedVersion ?? "—"}</dd>
        <dt className="text-muted">连接模式</dt><dd className="m-0 text-right">{protocol?.era === "modern" ? "现代无状态" : protocol?.era === "legacy" ? "兼容会话" : "—"}</dd>
        <dt className="text-muted">服务身份</dt><dd className="m-0 truncate text-right font-mono" title={protocol?.serverInfo ? `${protocol.serverInfo.name}@${protocol.serverInfo.version}` : undefined}>{protocol?.serverInfo ? `${protocol.serverInfo.name}@${protocol.serverInfo.version}` : "—"}</dd>
        <dt className="text-muted">Discover</dt><dd className="m-0 text-right">{protocol?.supportedVersions.length ? `${protocol.supportedVersions.length} 个版本` : "未提供"}</dd>
      </dl>
    </div>
  </section>;
}

export function ServiceConnectionView({
  server,
  api,
  platformMode,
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

    <RuntimeInstancePanel server={server} provenance={provenance} api={api} />

    {server.config.transport === "http" && <>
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

    <RemoveServerPanel provenance={provenance} armed={removeArmed} removing={removing} purgeStorage={purgeStorage} onPurgeStorageChange={onPurgeStorageChange} onRequest={onRequestRemove} onConfirm={onConfirmRemove} onCancel={onCancelRemove} />
  </div>;
}
