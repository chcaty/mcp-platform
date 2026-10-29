import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Copy, KeyRound, Plus, RefreshCw } from "lucide-react";
import type { ApiClient } from "../../api";
import type { components } from "../../generated/manager-api";
import type { RepositoryView, ServiceCatalogEntry } from "../../model";
import { copyText } from "../../components/common";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { EmptyState } from "../../components/empty-state";
import { EntityCard } from "../../components/entity-card";
import { FormDialog } from "../../components/form-dialog";
import { TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { SectionHeading } from "../../components/section-heading";

export type AuthorizationPermission = components["schemas"]["AuthorizationCodePermission"];
export type ModelAuthorization = components["schemas"]["AuthorizationCodeRecord"];
type CreatedAuthorization = components["schemas"]["AuthorizationCodeCreated"];
type ManagementMcpStatus = components["schemas"]["AuthorizationCodeStatus"];
type McpOption = { id: string; label: string };
const permissionLabels: Record<AuthorizationPermission, string> = { deploy: "部署 MCP", publish: "发布 MCP" };
const messageOf = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);

/** Repository declarations include MCPs which have not been deployed yet. */
export function authorizationMcpOptions(catalog: ServiceCatalogEntry[], repositories: RepositoryView[]): McpOption[] {
  const options = new Map<string, McpOption>();
  for (const entry of catalog) {
    const sources = entry.origins.flatMap((origin) => origin.type === "repository" || origin.type === "deployment" ? [origin.mcpId] : []);
    for (const id of sources.length ? sources : [entry.id]) options.set(id, { id, label: entry.displayName || id });
  }
  for (const repository of repositories) {
    for (const mcp of repository.checkout?.mcps ?? []) options.set(mcp.id, { id: mcp.id, label: mcp.displayName || mcp.id });
  }
  return [...options.values()].sort((left, right) => left.id.localeCompare(right.id));
}

export function AuthorizationCodesView({ api, repositoriesEnabled = false }: { api: ApiClient; repositoriesEnabled?: boolean }) {
  const [items, setItems] = useState<ModelAuthorization[]>([]);
  const [options, setOptions] = useState<McpOption[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [optionsError, setOptionsError] = useState("");
  const [status, setStatus] = useState<ManagementMcpStatus>();
  const [statusError, setStatusError] = useState("");
  const [addressCopied, setAddressCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [editorOpen, setEditorOpen] = useState(false);
  const [name, setName] = useState("");
  const [mcpIds, setMcpIds] = useState<string[]>([]);
  const [permissions, setPermissions] = useState<AuthorizationPermission[]>(["deploy", "publish"]);
  const [expiresAt, setExpiresAt] = useState("");
  const [created, setCreated] = useState<CreatedAuthorization>();
  const [copied, setCopied] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<ModelAuthorization>();

  const load = useCallback(async () => {
    setLoading(true);
    try { setItems(await api<ModelAuthorization[]>("/api/authorization-codes")); setError(""); }
    catch (reason) { setError(messageOf(reason)); }
    finally { setLoading(false); }
  }, [api]);
  const loadStatus = useCallback(async (signal?: AbortSignal) => {
    try {
      const result = await api<ManagementMcpStatus>("/api/authorization-codes/status", { signal });
      if (!signal?.aborted) { setStatus(result); setStatusError(""); }
    } catch (reason) { if (!signal?.aborted) setStatusError(messageOf(reason)); }
  }, [api]);
  const loadOptions = useCallback(async (signal?: AbortSignal) => {
    const [catalog, repositories] = await Promise.allSettled([
      api<ServiceCatalogEntry[]>("/api/service-catalog", { signal }),
      repositoriesEnabled ? api<RepositoryView[]>("/api/repositories", { signal }) : Promise.resolve([] as RepositoryView[]),
    ]);
    if (signal?.aborted) return;
    setOptions(authorizationMcpOptions(catalog.status === "fulfilled" ? catalog.value : [], repositories.status === "fulfilled" ? repositories.value : []));
    const failure = [catalog, repositories].find((result) => result.status === "rejected");
    setOptionsError(failure?.status === "rejected" ? `读取 MCP 范围失败：${messageOf(failure.reason)}` : "");
  }, [api, repositoriesEnabled]);
  useEffect(() => { void load(); }, [load]);
  useEffect(() => {
    const controller = new AbortController();
    void loadStatus(controller.signal);
    return () => controller.abort();
  }, [loadStatus]);
  useEffect(() => {
    const controller = new AbortController();
    void loadOptions(controller.signal);
    return () => controller.abort();
  }, [loadOptions]);

  const openCreate = () => {
    setName(""); setMcpIds([]); setPermissions(["deploy", "publish"]); setExpiresAt(""); setError("");
    setCreated(undefined); setCopied(false); setEditorOpen(true);
  };
  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    if (!name.trim() || !mcpIds.length || !permissions.length) { setError("请填写名称，并至少选择一个 MCP 和一项权限。"); return; }
    const expiry = expiresAt ? new Date(expiresAt) : undefined;
    if (expiry && (!Number.isFinite(expiry.getTime()) || expiry.getTime() <= Date.now())) { setError("有效期必须晚于当前时间。"); return; }
    setBusy(true); setError("");
    try {
      const result = await api<CreatedAuthorization>("/api/authorization-codes", {
        method: "POST", body: JSON.stringify({ name: name.trim(), mcpIds, permissions, ...(expiry ? { expiresAt: expiry.toISOString() } : {}) }),
      });
      setItems((previous) => [result.authorization, ...previous]);
      setEditorOpen(false); setCopied(false); setCreated(result);
    } catch (reason) { setError(messageOf(reason)); }
    finally { setBusy(false); }
  };
  const toggle = async (item: ModelAuthorization) => {
    setBusy(true); setError("");
    try { await api(`/api/authorization-codes/${encodeURIComponent(item.id)}`, { method: "PUT", body: JSON.stringify({ enabled: !item.enabled }) }); await load(); }
    catch (reason) { setError(messageOf(reason)); }
    finally { setBusy(false); }
  };
  const remove = async () => {
    if (!pendingDelete) return;
    setBusy(true); setError("");
    try {
      await api(`/api/authorization-codes/${encodeURIComponent(pendingDelete.id)}`, { method: "DELETE" });
      setItems((previous) => previous.filter((item) => item.id !== pendingDelete.id));
      setPendingDelete(undefined);
    } catch (reason) { setError(messageOf(reason)); }
    finally { setBusy(false); }
  };
  const closeCreated = () => { setCreated(undefined); setCopied(false); setError(""); };
  const copyCreated = async () => {
    if (!created) return;
    if (await copyText(created.code)) { setCopied(true); setError(""); }
    else setError("复制失败，请手动复制授权码。");
  };
  const copyEndpoint = async () => {
    if (status && await copyText(status.endpoint)) setAddressCopied(true);
    else setError("复制失败，请手动复制调用地址。");
  };

  return <div className="space-y-5 pb-1">
    <PageIntro title="模型授权码" description="为模型创建授权码，限定可部署、发布的 MCP 范围和操作权限。" actions={<button className="primary-button" onClick={openCreate}><Plus aria-hidden="true" size={15} />创建授权码</button>} />
    {error && !editorOpen && <InlineNotice tone="danger">{error}</InlineNotice>}
    <section className="rounded-card border border-border bg-surface p-5">
      <SectionHeading className="mb-3" title="模型接入" aside={status && <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-copy"><span>管理 MCP：<strong className="font-medium text-ink">{status.enabled ? "已启用" : "未启用"}</strong></span><span>写操作：<strong className="font-medium text-ink">{status.writeEnabled ? "已启用" : "已关闭"}</strong></span></div>} />
      {statusError ? <InlineNotice tone="danger">读取管理 MCP 状态失败：{statusError}</InlineNotice> : !status ? <p className="text-xs text-muted">正在读取调用地址…</p> : <>
        <div className="flex flex-wrap items-end gap-2"><TextField className="min-w-0 flex-1 basis-48" label="模型调用地址" readOnly value={status.endpoint} inputClassName="font-mono text-xs" /><button className="secondary-button flex-none" onClick={() => void copyEndpoint()}><Copy aria-hidden="true" size={15} />{addressCopied ? "已复制" : "复制地址"}</button></div>
        <details className="mt-3 border-t border-border-subtle pt-2">
          <summary className="min-h-8 cursor-pointer rounded-ui py-1.5 text-xs text-copy marker:text-muted focus-visible:outline-2 focus-visible:outline-accent">客户端配置示例</summary>
        <p className="mb-2 mt-2 text-xs leading-5 text-muted">将以下地址与请求头配置到模型的 MCP 客户端，并将占位符替换为创建时保存的授权码。</p>
        <pre className="overflow-x-auto rounded-ui border border-border-subtle bg-surface-subtle p-3 font-mono text-xs leading-5 text-copy">{JSON.stringify({ url: status.endpoint, headers: { Authorization: "Bearer <授权码>" } }, null, 2)}</pre>
        </details>
        {!status.enabled || !status.writeEnabled ? <p className="mt-3 text-xs text-muted">可先创建授权码；管理 MCP 和写操作均启用后，模型即可执行授权范围内的部署与发布。</p> : null}
      </>}
    </section>
    <section>
      <SectionHeading className="mb-3" title="授权码列表" aside={<button className="secondary-button compact" disabled={loading || busy} onClick={() => { void load(); void loadStatus(); }}><RefreshCw aria-hidden="true" size={14} />刷新</button>} />
      {loading && !items.length ? <div role="status" className="rounded-card border border-border bg-surface p-6 text-sm text-muted">正在读取授权码…</div>
        : !items.length ? <EmptyState className="min-h-36 py-5" icon={KeyRound} title="还没有授权码" text="点击上方“创建授权码”，为模型分配管理 MCP 的范围和权限。" />
        : <div className="grid gap-3 xl:grid-cols-2">{items.map((item) => {
          const expired = Boolean(item.expiresAt && new Date(item.expiresAt).getTime() <= Date.now());
          return <EntityCard key={item.id} title={item.name} eyebrow={!item.enabled ? "已停用" : expired ? "已过期" : "已启用"}
            description={<span className="break-all text-xs">MCP：{item.mcpIds.join("、")}</span>}
            actions={<><button className="secondary-button compact" disabled={busy} onClick={() => void toggle(item)}>{item.enabled ? "停用" : "启用"}</button><button className="secondary-button compact danger" disabled={busy} onClick={() => setPendingDelete(item)}>删除</button></>}
            meta={<><span>{item.permissions.map((permission) => permissionLabels[permission]).join(" · ")}</span><span>{item.expiresAt ? `有效期至 ${new Date(item.expiresAt).toLocaleString()}` : "长期有效"}</span><span>创建于 {new Date(item.createdAt).toLocaleString()}</span></>} />;
        })}</div>}
    </section>

    <FormDialog open={editorOpen} onClose={() => { if (!busy) setEditorOpen(false); }} icon={KeyRound} title="创建模型授权码" description="选择模型可以管理的 MCP 和操作。" closeLabel="关闭授权码创建" panelClassName="max-w-[720px]"
      footer={<><button className="secondary-button" disabled={busy} onClick={() => setEditorOpen(false)}>取消</button><button className="primary-button" form="authorization-code-form" type="submit" disabled={busy || !name.trim() || !mcpIds.length || !permissions.length}>{busy ? "创建中…" : "生成授权码"}</button></>}>
      <form id="authorization-code-form" onSubmit={save} className="space-y-5">
        {error && <InlineNotice tone="danger">{error}</InlineNotice>}
        <TextField label="授权名称" required maxLength={100} value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：天气服务部署助手" />
        <fieldset><legend className="mb-2 text-[13px] font-medium text-ink">MCP 范围</legend>
          {optionsError && <InlineNotice className="mb-2" tone="danger">{optionsError}<button type="button" className="secondary-button compact ml-2" onClick={() => void loadOptions()}>重试</button></InlineNotice>}
          {!options.length ? <p className="text-xs text-muted">暂无可选择的 MCP，请先接入服务或同步仓库。</p> : <div className="grid max-h-52 gap-2 overflow-y-auto rounded-ui border border-border p-3 sm:grid-cols-2">{options.map((option) => <label key={option.id} className="flex min-w-0 cursor-pointer items-start gap-2 text-[13px] text-copy"><input type="checkbox" className="mt-1" checked={mcpIds.includes(option.id)} onChange={(event) => setMcpIds((previous) => event.target.checked ? [...previous, option.id] : previous.filter((id) => id !== option.id))} /><span className="min-w-0"><strong className="block truncate font-medium">{option.label}</strong><code className="block break-all text-xs text-muted">{option.id}</code></span></label>)}</div>}
          <p className="mt-2 text-xs text-muted">已选择 {mcpIds.length} 个 MCP。</p>
        </fieldset>
        <fieldset><legend className="mb-2 text-[13px] font-medium text-ink">操作权限</legend><div className="flex flex-wrap gap-5">{(["deploy", "publish"] as const).map((permission) => <label key={permission} className="flex cursor-pointer items-center gap-2 text-[13px] text-copy"><input type="checkbox" checked={permissions.includes(permission)} onChange={(event) => setPermissions((previous) => event.target.checked ? [...previous, permission] : previous.filter((value) => value !== permission))} />{permissionLabels[permission]}</label>)}</div></fieldset>
        <TextField label="有效期（可选）" type="datetime-local" value={expiresAt} onChange={(event) => setExpiresAt(event.target.value)} hint="留空则长期有效。" />
      </form>
    </FormDialog>
    <FormDialog open={Boolean(created)} onClose={closeCreated} icon={KeyRound} title="授权码已创建" description="完整授权码仅在本次创建后显示，请现在复制并妥善保存。" closeLabel="关闭新授权码"
      footer={<><button className="secondary-button" onClick={() => void copyCreated()}><Copy aria-hidden="true" size={15} />{copied ? "已复制" : "复制授权码"}</button><button className="primary-button" onClick={closeCreated}>我已保存</button></>}>
      {created && <>{error && <InlineNotice className="mb-3" tone="danger">{error}</InlineNotice>}<p className="mb-3 text-sm font-medium text-ink">{created.authorization.name}</p><textarea aria-label="新授权码" readOnly spellCheck={false} className="form-field__control min-h-28 resize-none font-mono text-xs" value={created.code} /><p className="mt-3 text-xs leading-5 text-muted">关闭后无法再次查看原码；如遗失，请删除并重新创建。</p></>}
    </FormDialog>
    <ConfirmDialog open={Boolean(pendingDelete)} title={`删除授权码 ${pendingDelete?.name ?? ""}`} description="删除后，使用该授权码的模型将无法继续部署或发布 MCP。" confirmLabel="删除授权码" busy={busy} onClose={() => { if (!busy) setPendingDelete(undefined); }} onConfirm={() => void remove()} />
  </div>;
}
