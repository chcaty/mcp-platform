import { useCallback, useEffect, useState } from "react";
import { AlertTriangle, Check, CheckCircle2, Container, Copy, Info, KeyRound, RefreshCw, ScrollText, Settings2, XCircle } from "lucide-react";
import type { ApiClient, DeploymentEnvOverrides, LocalRuntimeConfig, McpServiceCheckReport, PlatformMode, ServerProvenance, ServerSnapshot } from "../model";
import { CATALOG_OBSERVED_LABEL, CATALOG_ORIGIN_LABEL } from "../features/service-catalog";
import { cx, SelectControl } from "./common";
import { GatewayAccessPanel } from "./gateway-access-panel";
import { FormDialog } from "./form-dialog";
import { LogDialog } from "./log-dialog";
import { RemoveServerPanel } from "./remove-server-panel";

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

const RUNTIME_STATE_LABELS: Record<string, string> = {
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

function LocalRuntimeConfigDialog({ open, server, api, onClose }: {
  open: boolean;
  server: ServerSnapshot;
  api: ApiClient;
  onClose: () => void;
}) {
  const [config, setConfig] = useState<LocalRuntimeConfig>();
  const [jsonDraft, setJsonDraft] = useState("{}");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  useEffect(() => {
    if (!open) return;
    setConfig(undefined); setJsonDraft("{}"); setBusy(true); setError(undefined);
    void api<LocalRuntimeConfig>(`/api/servers/${encodeURIComponent(server.id)}/local-runtime-config`)
      .then((result) => {
        setConfig(result);
        const editable: Record<string, unknown> = { ...result.declaredEnv };
        for (const [name, override] of Object.entries(result.envOverrides)) {
          editable[name] = override.kind === "literal" ? override.value
            : override.kind === "secret" ? { $secret: override.secretRef }
              : null;
        }
        setJsonDraft(JSON.stringify(editable, null, 2));
      })
      .catch((reason) => setError(reason instanceof Error ? reason.message : String(reason)))
      .finally(() => setBusy(false));
  }, [api, open, server.id]);

  const save = async () => {
    if (!config) return;
    let parsed: unknown;
    try { parsed = JSON.parse(jsonDraft); }
    catch (reason) { setError(`JSON 格式错误：${reason instanceof Error ? reason.message : String(reason)}`); return; }
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) { setError("环境配置必须是 JSON 对象"); return; }
    const values = parsed as Record<string, unknown>;
    const overrides: DeploymentEnvOverrides = {};
    for (const [name, value] of Object.entries(values)) {
      if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) { setError(`环境变量名称格式不正确：${name}`); return; }
      if (config.reservedNames.includes(name)) { setError(`${name} 由本地托管进程管理，不能覆盖`); return; }
      if (typeof value === "string") {
        if (config.declaredEnv[name] !== value) overrides[name] = { kind: "literal", value };
        continue;
      }
      if (value === null) { overrides[name] = { kind: "remove" }; continue; }
      if (typeof value === "object" && !Array.isArray(value)) {
        const marker = value as Record<string, unknown>;
        if (marker.$inherit === true && config.inheritEnv.includes(name)) continue;
        if (typeof marker.$secret === "string" && marker.$secret.trim()) {
          overrides[name] = { kind: "secret", secretRef: marker.$secret.trim() }; continue;
        }
      }
      setError(`${name} 必须是字符串、null、{"$secret":"引用"} 或 {"$inherit":true}`); return;
    }
    for (const name of Object.keys(config.declaredEnv)) {
      if (!(name in values)) overrides[name] = { kind: "remove" };
    }
    setBusy(true); setError(undefined);
    try {
      const updated = await api<LocalRuntimeConfig>(`/api/servers/${encodeURIComponent(server.id)}/local-runtime-config`, {
        method: "PUT", headers: { "content-type": "application/json" }, body: JSON.stringify({ envOverrides: overrides }),
      });
      setConfig(updated); onClose();
    } catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setBusy(false); }
  };

  const formatJson = () => {
    try {
      const parsed = JSON.parse(jsonDraft) as unknown;
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        setError("环境配置必须是 JSON 对象");
        return;
      }
      setJsonDraft(JSON.stringify(parsed, null, 2));
      setError(undefined);
    } catch (reason) {
      setError(`JSON 格式错误：${reason instanceof Error ? reason.message : String(reason)}`);
    }
  };

  return <FormDialog
    open={open}
    onClose={() => { if (!busy) onClose(); }}
    icon={Settings2}
    title="本地运行环境"
    description="保存后重启当前 MCP；Secret 仅保存引用。"
    closeLabel="关闭本地运行环境配置"
    panelClassName="h-[min(760px,calc(100vh-40px))] max-w-[780px]"
    bodyClassName="flex min-w-0 flex-col gap-3 overflow-x-hidden"
    footer={<><button className="secondary-button" onClick={onClose} disabled={busy}>取消</button><button className="primary-button" onClick={() => void save()} disabled={busy || !config}>{busy ? "应用中…" : "保存并重启"}</button></>}
  >
    {error && <p className="rounded-ui bg-danger-soft px-3 py-2 text-xs text-danger">{error}</p>}
    <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-ui border border-border bg-surface">
      <div className="flex flex-none items-center justify-between border-b border-border bg-surface-subtle px-4 py-2">
        <span className="font-mono text-xs text-copy">runtime.env.json</span>
        <button type="button" className="text-xs text-copy hover:text-ink disabled:opacity-50" onClick={formatJson} disabled={busy || !config}>格式化</button>
      </div>
      <textarea className="block min-h-[300px] min-w-0 flex-1 resize-none overflow-auto bg-surface p-4 font-mono text-xs leading-5 text-ink outline-none" value={jsonDraft} onChange={(event) => setJsonDraft(event.target.value)} spellCheck={false} disabled={busy || !config} aria-label="本地运行环境 JSON" />
    </div>
  </FormDialog>;
}

/** Runtime details are server-centric: Manager resolves endpoint ids back to the owning container. */
function RuntimeInstancePanel({ server, provenance, api }: { server: ServerSnapshot; provenance?: ServerProvenance; api: ApiClient }) {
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

export function ServiceCheckPanel({ server, api }: { server: ServerSnapshot; api: ApiClient }) {
  const [report, setReport] = useState<McpServiceCheckReport>();
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string>();
  const load = async (runPing: boolean) => {
    setChecking(runPing); setError(undefined);
    try {
      setReport(await api<McpServiceCheckReport>(`/api/servers/${encodeURIComponent(server.id)}/check`, { method: runPing ? "POST" : "GET" }));
    } catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setChecking(false); }
  };
  useEffect(() => { void load(false); }, [server.id, server.protocol?.connectedAt]);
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
