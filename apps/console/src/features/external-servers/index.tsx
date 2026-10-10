import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Globe, KeyRound, Plus, Trash2 } from "lucide-react";
import { cx, SelectControl, ToggleField } from "../../components/common";
import { FormDialog } from "../../components/form-dialog";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import type { ApiClient, DownstreamAuthentication, ExternalServerEntry, HttpServerConfig, ServerSnapshot } from "../../model";

const ID_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]*$/;
const SECRET_PREFIX = "secret:";
const fieldClass = "flex min-w-0 flex-col gap-1 text-xs font-medium text-copy";
const inputClass = "h-10 w-full rounded-control border border-border bg-surface px-3 text-[13px] text-ink outline-none focus:border-border-strong focus:ring-2 focus:ring-accent/30 disabled:opacity-60";

type HeaderRow = { name: string; value: string; secret: boolean };
type AuthKind = "none" | "bearer" | "api-key";

function parseHeaderRows(headers?: Record<string, string>): HeaderRow[] {
  return Object.entries(headers ?? {}).map(([name, value]) => ({
    name,
    value: value.startsWith(SECRET_PREFIX) ? value.slice(SECRET_PREFIX.length) : value,
    secret: value.startsWith(SECRET_PREFIX),
  }));
}

function serializeHeaderRows(rows: HeaderRow[]): Record<string, string> | undefined {
  const headers: Record<string, string> = {};
  for (const row of rows) {
    const name = row.name.trim();
    const value = row.value.trim();
    if (!name || !value) continue;
    headers[name] = row.secret ? `${SECRET_PREFIX}${value}` : value;
  }
  return Object.keys(headers).length ? headers : undefined;
}

export function ExternalServersDialog({ open, onClose, api, onChanged, inline = false, eyebrow, leading }: {
  open: boolean;
  onClose: () => void;
  api: ApiClient;
  /** Called after a successful save/delete so the service overview refreshes. */
  onChanged: () => void | Promise<void>;
  /** Render the management list inline (Settings page) instead of in a dialog. */
  inline?: boolean;
  /** Inline only: kicker shown beside the 接入方式 title. */
  eyebrow?: ReactNode;
  /** Inline only: row rendered above the list, e.g. the local-source entry. */
  leading?: ReactNode;
}) {
  const [entries, setEntries] = useState<ExternalServerEntry[]>([]);
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(false);
  const [editingId, setEditingId] = useState<string>();
  const [pendingDeleteId, setPendingDeleteId] = useState<string>();

  const loadEntries = useCallback(async () => {
    setLoading(true); setError(undefined);
    try {
      setEntries(await api<ExternalServerEntry[]>("/api/external-servers"));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setLoading(false); }
  }, [api]);

  useEffect(() => { if (open) { setEditingId(undefined); setNotice(undefined); void loadEntries(); } }, [open, loadEntries]);
  const dismissNotice = useCallback(() => setNotice(undefined), []);

  const beginEdit = (id: string) => { setEditingId(id); setNotice(undefined); setError(undefined); };
  const beginNew = () => { setEditingId(""); setNotice(undefined); setError(undefined); };

  const removeServer = async (id: string) => {
    setBusy(true); setError(undefined); setNotice(undefined);
    try {
      await api(`/api/servers/${encodeURIComponent(id)}`, { method: "DELETE" });
      setPendingDeleteId(undefined);
      await loadEntries(); await onChanged();
      setNotice(`已删除 ${id}。`);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  // Editing stays a modal in both modes, so the list keeps its place underneath.
  const editor = editingId === undefined ? null : <ExternalServerForm
    key={editingId}
    api={api}
    id={editingId}
    onCancel={() => { setEditingId(undefined); }}
    onSaved={async () => { await loadEntries(); setEditingId(undefined); await onChanged(); }}
    onError={setError}
    error={error}
    notify={setNotice}
  />;
  const confirmDelete = <ConfirmDialog
    open={Boolean(pendingDeleteId)}
    title="删除外部 MCP 服务"
    description={`删除 ${pendingDeleteId ?? "当前服务"} 后，其 ACL、下游认证配置和服务注册会一并移除。`}
    confirmLabel="删除服务"
    busy={busy}
    onClose={() => setPendingDeleteId(undefined)}
    onConfirm={() => { if (pendingDeleteId) void removeServer(pendingDeleteId); }}
  />;

  // Cards mirror the Git repository list: kicker, name, url, then the actions.
  // Inline mode owns the whole tab, so its empty state leans on the page-level
  // 注册外部服务 button rather than repeating one.
  const list = entries.length === 0 && !loading
    ? <div className="flex min-h-72 flex-col items-center justify-center rounded-card border border-dashed border-border bg-surface p-8 text-center">
        <strong className="text-sm font-medium text-ink">还没有外部服务</strong>
        {!inline && <>
          <p className="mt-2 max-w-[520px] text-[13px] leading-5 text-copy">接入已有的 Streamable HTTP MCP 服务。</p>
          <button className="primary-button mt-4" onClick={beginNew} disabled={busy}><Plus size={15} />注册外部服务</button>
        </>}
      </div>
    : <section className="flex flex-col gap-3">
      {entries.map(({ id, config }) => (
        <div className={cx("panel repo-card", editingId === id && "border-accent")} key={id}>
          <div className="panel-heading">
            <div>
              <span className="section-kicker">{config.authentication ? config.authentication.type === "bearer" ? "Bearer Token" : `API Key · ${config.authentication.header}` : "无下游认证"}</span>
              <h2>{config.displayName}</h2>
              <p className="mono">{config.url}</p>
            </div>
            <div className="repo-actions">
              <button className="secondary-button" onClick={() => beginEdit(id)} disabled={busy}>{editingId === id ? "编辑中" : "编辑"}</button>
              <button className="secondary-button danger" onClick={() => setPendingDeleteId(id)} disabled={busy}>删除</button>
            </div>
          </div>
          <div className="repo-state">
            <span className="mono">{id}</span>
            <span>{config.enabled ? "已启用" : "已停用"} · {Object.keys(config.headers ?? {}).length} 个请求头</span>
          </div>
        </div>
      ))}
    </section>;

  if (inline) {
    return <>
      <PageIntro
        className="mb-4 px-1"
        eyebrow={eyebrow}
        title="接入方式"
        actions={<button className="primary-button" onClick={beginNew} disabled={busy}><Plus aria-hidden="true" size={15} />注册外部服务</button>}
      />
      {error && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
      {notice && <InlineNotice className="mb-4" tone="success" onDismiss={dismissNotice} autoDismissMs={4_000}>{notice}</InlineNotice>}
      {leading}
      {loading && entries.length === 0 && <p className="inline-note">加载中…</p>}
      {list}
      {editor}
      {confirmDelete}
    </>;
  }

  // ---- editor, in a dialog ----
  if (editingId !== undefined) return <>{editor}{confirmDelete}</>;

  // ---- management list, in a dialog ----
  return <><FormDialog open={open} onClose={onClose} icon={Globe} title="外部 MCP 服务" closeLabel="关闭外部 MCP 服务" panelClassName="max-w-[780px]" bodyClassName="flex flex-col">
      {error && <InlineNotice className="mb-3 flex-none" tone="danger">{error}</InlineNotice>}
      {notice && <InlineNotice className="mb-3 flex-none" tone="success" onDismiss={dismissNotice} autoDismissMs={4_000}>{notice}</InlineNotice>}

      {(entries.length > 0 || loading) && <div className="mb-3 flex flex-none items-center justify-between">
        {entries.length > 0 ? <><span className="text-xs text-muted">共 {entries.length} 个服务</span><button className="primary-button" onClick={beginNew} disabled={busy}><Plus size={15} />注册外部服务</button></> : <span />}
        {loading && <span className="inline-note">加载中…</span>}
      </div>}

      <div className="min-h-0 flex-1 overflow-auto pr-1">{list}</div>
  </FormDialog>{confirmDelete}</>;
}

/** Management list rendered inline on the Settings page's 服务接入 tab. */
export function ExternalServersPanel({ api, onChanged, eyebrow, leading }: {
  api: ApiClient;
  onChanged: () => void | Promise<void>;
  /** Kicker shown beside the 接入方式 title. */
  eyebrow?: ReactNode;
  /** Row rendered above the list, e.g. the local-source entry. */
  leading?: ReactNode;
}) {
  return <ExternalServersDialog open inline onClose={() => undefined} api={api} onChanged={onChanged} eyebrow={eyebrow} leading={leading} />;
}

function ExternalServerForm({ api, id, onCancel, onSaved, onError, error, notify }: {
  api: ApiClient;
  /** Empty string = create; otherwise edit the entry with this id. */
  id: string;
  onCancel: () => void;
  onSaved: (id: string) => void | Promise<void>;
  onError: (message: string | undefined) => void;
  error?: string;
  notify: (message: string | undefined) => void;
}) {
  const creating = id === "";
  const [draftId, setDraftId] = useState(id);
  const [displayName, setDisplayName] = useState("");
  const [url, setUrl] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [expose, setExpose] = useState(true);
  const [rows, setRows] = useState<HeaderRow[]>([]);
  const [authKind, setAuthKind] = useState<AuthKind>("none");
  const [authSecretRef, setAuthSecretRef] = useState("");
  const [authHeader, setAuthHeader] = useState("X-API-Key");
  const [loaded, setLoaded] = useState(!creating);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (creating) { setLoaded(true); return; }
    let active = true;
    void api<ExternalServerEntry[]>(`/api/external-servers`).then((list) => {
      const entry = list.find((item) => item.id === id);
      if (!active || !entry) return;
      const config = entry.config;
      setDisplayName(config.displayName);
      setUrl(config.url);
      setEnabled(config.enabled);
      setExpose(config.expose);
      setRows(parseHeaderRows(config.headers));
      const authentication = config.authentication;
      setAuthKind(authentication?.type ?? "none");
      setAuthSecretRef(authentication?.secretRef ?? "");
      setAuthHeader(authentication?.type === "api-key" ? authentication.header : "X-API-Key");
      setLoaded(true);
    }).catch((reason) => { if (active) onError(reason instanceof Error ? reason.message : String(reason)); });
    return () => { active = false; };
  }, [api, id, creating, onError]);

  const setRow = (index: number, patch: Partial<HeaderRow>) => setRows((current) =>
    current.map((row, rowIndex) => rowIndex === index ? { ...row, ...patch } : row));

  const save = async () => {
    const targetId = draftId.trim();
    if (!creating && !targetId) { onError("缺少服务 ID。"); return; }
    if (creating && (!targetId || !ID_PATTERN.test(targetId))) {
      onError("服务 ID 以字母/数字开头，只能包含字母、数字、-、_。");
      return;
    }
    if (!displayName.trim()) { onError("请填写显示名称。"); return; }
    try {
      const parsed = new URL(url.trim());
      if (parsed.protocol !== "http:" && parsed.protocol !== "https:") throw new Error();
    } catch {
      onError("请填写有效的 HTTP(S) URL。");
      return;
    }
    if (authKind !== "none" && !authSecretRef.trim()) { onError("请填写认证用 Secret 引用。"); return; }
    if (authKind === "api-key" && !authHeader.trim()) { onError("请填写 API Key 的 Header 名称。"); return; }
    const headers = serializeHeaderRows(rows);
    const authentication: DownstreamAuthentication | undefined =
      authKind === "none" ? undefined
        : authKind === "bearer" ? { type: "bearer", secretRef: authSecretRef.trim() }
          : { type: "api-key", secretRef: authSecretRef.trim(), header: authHeader.trim() };
    const config: HttpServerConfig = {
      displayName: displayName.trim(), transport: "http", url: url.trim(),
      headers, authentication, enabled, expose,
    };
    setBusy(true); onError(undefined); notify(undefined);
    try {
      const snapshot = await api<ServerSnapshot>(`/api/servers/${encodeURIComponent(targetId)}`, {
        method: "PUT", body: JSON.stringify(config),
      });
      await onSaved(targetId);
      if (snapshot.status === "error") notify(`已保存 ${targetId}，但连接测试失败：${snapshot.error ?? "未知错误"}`);
      else notify(`已保存 ${targetId}，MCP 连接成功（${snapshot.tools.length} 个工具）。`);
    } catch (reason) {
      onError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  return <FormDialog open onClose={onCancel} icon={Globe} title={creating ? "注册外部 MCP 服务" : `编辑外部服务 ${draftId}`} description="连接已有的 Streamable HTTP MCP 服务。" closeLabel="返回外部服务列表" panelClassName="max-w-[780px]" bodyClassName="space-y-4" footer={loaded ? <><button className="secondary-button" onClick={onCancel} disabled={busy}>取消</button><button className="primary-button" onClick={save} disabled={busy}>{busy ? "保存中…" : creating ? "注册并连接" : "保存并重连"}</button></> : undefined}>
      {!loaded ? <p className="inline-note">正在读取配置…</p> : <>
        {error && <InlineNotice tone="danger">{error}</InlineNotice>}
        <div className="flex flex-col gap-4">
          <div className="grid grid-cols-2 gap-3 max-sm:grid-cols-1">
            {creating ? <label className={fieldClass}>服务 ID<input className={inputClass} value={draftId} onChange={(event) => setDraftId(event.target.value)} placeholder="third-party-tools" disabled={busy} /></label>
              : <label className={fieldClass}>服务 ID<input className={inputClass} value={draftId} disabled /></label>}
            <label className={fieldClass}>显示名称<input className={inputClass} value={displayName} onChange={(event) => setDisplayName(event.target.value)} placeholder="第三方工具服务" disabled={busy} /></label>
          </div>
          <label className={`${fieldClass} flex-1`}>MCP URL<input className={inputClass} value={url} onChange={(event) => setUrl(event.target.value)} placeholder="https://mcp.example.com/mcp" disabled={busy} /></label>

          <div className="grid grid-cols-2 gap-2 rounded-ui bg-surface-subtle p-2 max-sm:grid-cols-1">
            <ToggleField className="min-h-10 rounded-ui border border-border-subtle bg-surface px-3 py-2" checked={enabled} onChange={setEnabled} disabled={busy} label="启用连接" />
            <ToggleField className="min-h-10 rounded-ui border border-border-subtle bg-surface px-3 py-2" checked={expose} onChange={setExpose} disabled={busy} label="加入服务概览/发现" />
          </div>

          <section className="flex flex-col gap-2">
            <div className="flex items-center justify-between"><strong className="text-[13px] text-ink">请求头</strong><button className="secondary-button compact" onClick={() => setRows((current) => [...current, { name: "", value: "", secret: false }])} disabled={busy}><Plus size={14} />添加请求头</button></div>
            {rows.length === 0 ? <p className="text-xs text-muted">暂无请求头。</p>
              : <div className="flex flex-col gap-2">{rows.map((row, index) => (
                <div className="grid grid-cols-[1fr_1.4fr_auto_auto] gap-2 max-sm:grid-cols-[1fr_1fr_auto_auto]" key={index}>
                  <input className={inputClass} value={row.name} placeholder="Header 名（如 X-API-Key）" onChange={(event) => setRow(index, { name: event.target.value })} disabled={busy} />
                  <input className={inputClass} value={row.value} placeholder={row.secret ? "env:TOKEN_NAME / 密钥名" : "值（字面量）"} onChange={(event) => setRow(index, { value: event.target.value })} disabled={busy} />
                  <button type="button" className={cx("inline-flex items-center gap-1 rounded-control border bg-transparent px-3 text-xs text-copy", row.secret ? "border-[var(--ui-action-primary)] bg-[var(--ui-action-primary-text)] text-[var(--ui-action-primary)]" : "border-border")} onClick={() => setRow(index, { secret: !row.secret })} title="切换为 Secret 引用"><KeyRound size={14} /><span>{row.secret ? "Secret" : "字面量"}</span></button>
                  <button type="button" className="icon-button" onClick={() => setRows((current) => current.filter((_, rowIndex) => rowIndex !== index))} aria-label="删除请求头"><Trash2 size={14} /></button>
                </div>
              ))}</div>}
          </section>

          <section className="flex flex-col gap-2">
            <div><strong className="text-[13px] text-ink">认证</strong><p className="mt-1 text-xs leading-5 text-muted">凭据使用 Secret 引用。</p></div>
            <div className="grid grid-cols-3 items-end gap-3 max-sm:grid-cols-1">
              <div className={fieldClass}><span>认证方式</span><SelectControl value={authKind} options={[{ value: "none", label: "无（如需凭据请放在请求头）" }, { value: "bearer", label: "Bearer Token" }, { value: "api-key", label: "API Key Header" }]} onChange={setAuthKind} disabled={busy} ariaLabel="外部服务认证方式" /></div>
              {authKind !== "none" && <label className={fieldClass}>Secret 引用<input className={inputClass} value={authSecretRef} onChange={(event) => setAuthSecretRef(event.target.value)} placeholder="env:DOWNSTREAM_TOKEN 或 密钥名" disabled={busy} /></label>}
              {authKind === "api-key" && <label className={fieldClass}>Header 名称<input className={inputClass} value={authHeader} onChange={(event) => setAuthHeader(event.target.value)} placeholder="X-API-Key" disabled={busy} /></label>}
            </div>
          </section>
        </div>
      </>}
  </FormDialog>;
}
